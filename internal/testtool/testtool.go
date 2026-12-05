// Package testtool is a small, strict LTI 1.3 tool used by Greenroom's own tests.
//
// It does what a well-behaved tool should: it starts the OIDC login, binds
// state to the browser with a cookie, and checks the ID token's signature,
// issuer, audience, expiry, nonce, deployment, message type and version.
package testtool

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
)

const claimPrefix = "https://purl.imsglobal.org/spec/lti/claim/"

// Config is how the tool is registered with the platform.
type Config struct {
	Issuer       string
	ClientID     string
	DeploymentID string
	AuthURL      string
	JWKSURL      string
	// LaunchURL is this tool's redirect URI.
	LaunchURL  string
	HTTPClient *http.Client
	// StateSameSite is the SameSite attribute of the state cookie. Zero means
	// Lax; http.SameSiteDefaultMode sends no attribute.
	StateSameSite http.SameSite
	// StateSecure marks the state cookie Secure even over http (fine on localhost).
	StateSecure bool
	// HomeAfterLaunch makes a verified launch redirect to /home, a page marked
	// data-greenroom="launched", instead of answering directly.
	HomeAfterLaunch bool
}

// Tool is the test tool.
type Tool struct {
	cfg    Config
	mu     sync.Mutex
	nonces map[string]string // state -> nonce
}

// New returns a test tool.
func New(cfg Config) *Tool {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	return &Tool{cfg: cfg, nonces: make(map[string]string)}
}

// Handler serves /login and /launch.
func (t *Tool) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/login", t.login)
	m.HandleFunc("POST /launch", t.launch)
	m.HandleFunc("GET /home", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>Course home</title><main data-greenroom="launched">Course home</main>`)
	})
	return m
}

func (t *Tool) login(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if got := r.Form.Get("iss"); got != t.cfg.Issuer {
		http.Error(w, fmt.Sprintf("unknown issuer %q", got), http.StatusBadRequest)
		return
	}
	if got := r.Form.Get("client_id"); got != "" && got != t.cfg.ClientID {
		http.Error(w, fmt.Sprintf("unknown client_id %q", got), http.StatusBadRequest)
		return
	}
	if r.Form.Get("login_hint") == "" {
		http.Error(w, "login_hint is missing", http.StatusBadRequest)
		return
	}
	state, nonce := random(), random()
	t.mu.Lock()
	t.nonces[state] = nonce
	t.mu.Unlock()
	sameSite := t.cfg.StateSameSite
	if sameSite == 0 {
		sameSite = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{
		Name: "tt_state", Value: state, Path: "/", HttpOnly: true,
		SameSite: sameSite, Secure: r.TLS != nil || t.cfg.StateSecure, MaxAge: 300,
	})
	q := url.Values{}
	q.Set("scope", "openid")
	q.Set("response_type", "id_token")
	q.Set("response_mode", "form_post")
	q.Set("prompt", "none")
	q.Set("client_id", t.cfg.ClientID)
	q.Set("redirect_uri", t.cfg.LaunchURL)
	q.Set("login_hint", r.Form.Get("login_hint"))
	q.Set("lti_message_hint", r.Form.Get("lti_message_hint"))
	q.Set("state", state)
	q.Set("nonce", nonce)
	http.Redirect(w, r, t.cfg.AuthURL+"?"+q.Encode(), http.StatusFound)
}

func (t *Tool) launch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	state := r.PostForm.Get("state")
	c, err := r.Cookie("tt_state")
	if err != nil || c.Value != state {
		http.Error(w, "state does not match this browser", http.StatusUnauthorized)
		return
	}
	t.mu.Lock()
	nonce, ok := t.nonces[state]
	delete(t.nonces, state)
	t.mu.Unlock()
	if !ok {
		http.Error(w, "unknown or reused state", http.StatusUnauthorized)
		return
	}
	claims, err := t.verify(r.PostForm.Get("id_token"), nonce)
	if err != nil {
		http.Error(w, "launch rejected: "+err.Error(), http.StatusUnauthorized)
		return
	}
	if t.cfg.HomeAfterLaunch {
		http.Redirect(w, r, "/home", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprintf(w, "Hello, %v! Launch verified.\n", claims["name"])
}

func (t *Tool) verify(raw, nonce string) (map[string]any, error) {
	tok, err := jws.Parse(raw)
	if err != nil {
		return nil, err
	}
	set, err := t.fetchJWKS()
	if err != nil {
		return nil, err
	}
	jwk, ok := set.Find(tok.Header.Kid)
	if !ok {
		return nil, fmt.Errorf("no key with kid %q", tok.Header.Kid)
	}
	pub, err := jwk.RSA()
	if err != nil {
		return nil, err
	}
	if err := tok.VerifyRS256(pub); err != nil {
		return nil, err
	}
	c := tok.Claims
	exp, _ := c["exp"].(float64)
	switch {
	case c["iss"] != t.cfg.Issuer:
		return nil, fmt.Errorf("iss is %v", c["iss"])
	case !audienceHas(c["aud"], t.cfg.ClientID):
		return nil, fmt.Errorf("aud %v does not include %s", c["aud"], t.cfg.ClientID)
	case time.Now().Unix() >= int64(exp):
		return nil, errors.New("token expired")
	case c["nonce"] != nonce:
		return nil, errors.New("nonce does not match")
	case c[claimPrefix+"deployment_id"] != t.cfg.DeploymentID:
		return nil, fmt.Errorf("unknown deployment %v", c[claimPrefix+"deployment_id"])
	case c[claimPrefix+"message_type"] != "LtiResourceLinkRequest":
		return nil, fmt.Errorf("unexpected message type %v", c[claimPrefix+"message_type"])
	case c[claimPrefix+"version"] != "1.3.0":
		return nil, fmt.Errorf("unexpected version %v", c[claimPrefix+"version"])
	}
	return c, nil
}

func (t *Tool) fetchJWKS() (keys.Set, error) {
	var set keys.Set
	resp, err := t.cfg.HTTPClient.Get(t.cfg.JWKSURL)
	if err != nil {
		return set, fmt.Errorf("fetch JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return set, fmt.Errorf("fetch JWKS: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return set, fmt.Errorf("decode JWKS: %w", err)
	}
	return set, nil
}

func audienceHas(aud any, clientID string) bool {
	switch v := aud.(type) {
	case string:
		return v == clientID
	case []any:
		for _, a := range v {
			if a == clientID {
				return true
			}
		}
	}
	return false
}

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
