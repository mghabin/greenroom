// Package testtool is a small, strict LTI 1.3 tool used by Greenroom's own tests.
//
// It does what a well-behaved tool should: it starts the OIDC login, binds
// state to the browser with a cookie, and checks the ID token's signature,
// issuer, audience, authorized party, issue and expiry times, nonce,
// deployment, message type, version, resource link, roles and target link.
// Given a key, it answers deep linking requests at once with content items
// signed by that key, which it publishes at /jwks. With the same key it asks
// the platform for access tokens: after a launch, POST /api/grade posts a
// score and GET /api/roster reads the roster, as scenario actions ask.
//
// Flaws switch single checks off, so that Greenroom's own tests can show
// each of its checks failing against a tool with exactly that bug.
package testtool

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
)

const (
	claimPrefix = "https://purl.imsglobal.org/spec/lti/claim/"
	dlPrefix    = "https://purl.imsglobal.org/spec/lti-dl/claim/"

	resourceLinkRequest = "LtiResourceLinkRequest"
	deepLinkingRequest  = "LtiDeepLinkingRequest"
)

// Config is how the tool is registered with the platform.
type Config struct {
	Issuer       string
	ClientID     string
	DeploymentID string
	AuthURL      string
	JWKSURL      string
	// TokenURL is the platform's token endpoint. Empty means Issuer + "/token".
	TokenURL string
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
	// Flaws are the bugs this tool has. None by default.
	Flaws []Flaw
	// Key signs the tool's deep linking responses and client assertions;
	// /jwks publishes it. Without a key the tool refuses deep linking
	// requests and calls no service.
	Key *keys.Key
	// ContentItems are what the tool sends back from a deep linking request.
	// Nil sends a graded resource link, which launches at the tool's launch
	// URL with ?quiz=7, and a link.
	ContentItems []map[string]any
	// PickManually shows a content picker for a deep linking request, as
	// most tools do, instead of answering at once.
	PickManually bool
	// EditResponse changes a deep linking response's claims before the tool
	// signs them, to make a response that breaks one rule.
	EditResponse func(claims map[string]any)
}

// Flaw is one deliberate bug.
type Flaw string

// The flaws. Each one makes exactly one check fail and leaves every other
// check passing, which Greenroom's tests verify.
const (
	// InstructorsOnly rejects launches without an instructor role (fails CORE-02).
	InstructorsOnly Flaw = "instructors-only"
	// RequireOptionalClaims rejects launches without name or context (fails CORE-03).
	RequireOptionalClaims Flaw = "require-optional-claims"
	// RejectUnknownClaims rejects claims outside a fixed list (fails CORE-04).
	RejectUnknownClaims Flaw = "reject-unknown-claims"
	// TrustUnknownKeys skips verification when kid names no key in the JWKS (fails SEC-01).
	TrustUnknownKeys Flaw = "trust-unknown-keys"
	// AllowAlgNone accepts unsigned tokens (fails SEC-02).
	AllowAlgNone Flaw = "allow-alg-none"
	// AlgFromHeader verifies HS256 tokens with the public key's PEM as the secret (fails SEC-03).
	AlgFromHeader Flaw = "alg-from-header"
	// SkipSignature checks alg and kid but never the signature itself (fails SEC-04).
	SkipSignature Flaw = "skip-signature"
	// SkipIssuer does not check iss (fails SEC-05).
	SkipIssuer Flaw = "skip-issuer"
	// SkipAudience does not check aud (fails SEC-06).
	SkipAudience Flaw = "skip-audience"
	// SkipAuthorizedParty does not check azp (fails SEC-07).
	SkipAuthorizedParty Flaw = "skip-azp"
	// SkipExpiry does not check exp (fails SEC-08).
	SkipExpiry Flaw = "skip-expiry"
	// SkipIssuedAt does not check iat (fails SEC-09).
	SkipIssuedAt Flaw = "skip-issued-at"
	// ReusableState keeps state and its nonce after use (fails SEC-10).
	ReusableState Flaw = "reusable-state"
	// SkipNonce checks state but never compares the token's nonce with the
	// one issued for it (fails SEC-10).
	SkipNonce Flaw = "skip-nonce"
	// SkipStateMatch finds the nonce through the state cookie and never
	// compares the posted state with it (fails SEC-11).
	SkipStateMatch Flaw = "skip-state-match"
	// StateOptional skips state and nonce when a launch carries no state (fails SEC-11).
	StateOptional Flaw = "state-optional"
	// SkipDeployment does not check deployment_id (fails SEC-12).
	SkipDeployment Flaw = "skip-deployment"
	// VersionOptional checks the version claim only when it is present (fails SEC-13).
	VersionOptional Flaw = "version-optional"
	// AnyVersion requires the version claim but accepts any value (fails SEC-13).
	AnyVersion Flaw = "any-version"
	// MessageTypeOptional checks message_type only when it is present (fails SEC-14).
	MessageTypeOptional Flaw = "message-type-optional"
	// AnyMessageType requires message_type but accepts any value (fails SEC-14).
	AnyMessageType Flaw = "any-message-type"
	// SkipResourceLink does not require resource_link.id (fails SEC-15).
	SkipResourceLink Flaw = "skip-resource-link"
	// SkipRoles does not require the roles claim (fails SEC-16).
	SkipRoles Flaw = "skip-roles"
	// SkipTargetLink does not check target_link_uri (fails SEC-17).
	SkipTargetLink Flaw = "skip-target-link"
	// DropDeepLinkingData leaves the request's data out of its deep linking
	// responses (fails CORE-05).
	DropDeepLinkingData Flaw = "drop-deep-linking-data"
	// UnnamedKey signs deep linking responses without a kid and publishes its
	// key without one (fails CORE-06).
	UnnamedKey Flaw = "unnamed-key"
	// LongAssertion signs client assertions that last a day (fails SVC-01).
	LongAssertion Flaw = "long-assertion"
	// ExtraScope asks for a scope no platform registered for it, besides the
	// one a call needs (fails SVC-02).
	ExtraScope Flaw = "extra-scope"
	// PlainJSON sends application/json as the Accept and Content-Type of its
	// grade and roster calls (fails SVC-03).
	PlainJSON Flaw = "plain-json"
	// WholeSecondTimestamps sends score timestamps without fractions of a
	// second (fails SVC-04).
	WholeSecondTimestamps Flaw = "whole-second-timestamps"
	// FirstPageOnly reads the first page of a roster and stops (fails SVC-05).
	FirstPageOnly Flaw = "first-page-only"
	// AppendToURL makes a line item's scores URL by adding /scores to the end
	// of the URL, after any query, instead of to its path (fails SVC-06).
	AppendToURL Flaw = "append-to-url"
)

// knownClaims is the closed list RejectUnknownClaims allows.
var knownClaims = map[string]bool{
	"iss": true, "aud": true, "azp": true, "sub": true, "exp": true, "iat": true, "nonce": true,
	"name": true, "given_name": true, "family_name": true, "email": true,
	claimPrefix + "message_type": true, claimPrefix + "version": true, claimPrefix + "deployment_id": true,
	claimPrefix + "target_link_uri": true, claimPrefix + "resource_link": true, claimPrefix + "roles": true,
	claimPrefix + "context": true, claimPrefix + "tool_platform": true, claimPrefix + "launch_presentation": true,
	claimPrefix + "custom": true, dlPrefix + "deep_linking_settings": true,
	// The LTI Advantage service claims are standard too.
	"https://purl.imsglobal.org/spec/lti-ags/claim/endpoint":          true,
	"https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice": true,
}

// skew is how far the tool lets the platform's clock differ from its own.
const skew = time.Minute

// Tool is the test tool.
type Tool struct {
	cfg      Config
	flaws    map[Flaw]bool
	mu       sync.Mutex
	nonces   map[string]string         // state -> nonce
	sessions map[string]map[string]any // session cookie -> the launch's claims
	tokens   map[string]keptToken      // scope -> access token
}

// New returns a test tool.
func New(cfg Config) *Tool {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	t := &Tool{
		cfg: cfg, nonces: make(map[string]string), sessions: make(map[string]map[string]any),
		tokens: make(map[string]keptToken), flaws: map[Flaw]bool{},
	}
	for _, f := range cfg.Flaws {
		t.flaws[f] = true
	}
	return t
}

// Handler serves /login, /launch, where deep linking requests arrive too,
// /jwks, and, after a launch, /api/session, which says who the session's
// launch was for, and /api/grade and /api/roster, which call the platform's
// services.
func (t *Tool) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/login", t.login)
	m.HandleFunc("POST /launch", t.launch)
	m.HandleFunc("GET /jwks", t.jwks)
	m.HandleFunc("GET /api/session", t.session)
	m.HandleFunc("POST /api/grade", t.postGrade)
	m.HandleFunc("GET /api/roster", t.readRoster)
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
	// stateful is false only for the StateOptional flaw's stateless launches.
	stateful := !t.flaws[StateOptional] || state != ""
	checkNonce := stateful && !t.flaws[SkipNonce]
	nonce := ""
	if stateful {
		c, err := r.Cookie("tt_state")
		if err != nil || (c.Value != state && !t.flaws[SkipStateMatch]) {
			http.Error(w, "state does not match this browser", http.StatusUnauthorized)
			return
		}
		t.mu.Lock()
		n, ok := t.nonces[c.Value]
		if !t.flaws[ReusableState] {
			delete(t.nonces, c.Value)
		}
		t.mu.Unlock()
		if !ok {
			http.Error(w, "unknown or reused state", http.StatusUnauthorized)
			return
		}
		nonce = n
	}
	claims, err := t.verify(r.PostForm.Get("id_token"), nonce, checkNonce)
	if err != nil {
		http.Error(w, "launch rejected: "+err.Error(), http.StatusUnauthorized)
		return
	}
	if claims[claimPrefix+"message_type"] == deepLinkingRequest {
		t.deepLink(w, claims)
		return
	}
	t.startSession(w, r, claims)
	if t.cfg.HomeAfterLaunch {
		http.Redirect(w, r, "/home", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprintf(w, "Hello, %v! Launch verified.\n", claims["name"])
}

func (t *Tool) verify(raw, nonce string, checkNonce bool) (map[string]any, error) {
	tok, err := jws.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := t.verifySignature(tok); err != nil {
		return nil, err
	}
	return tok.Claims, t.checkClaims(tok.Claims, nonce, checkNonce)
}

func (t *Tool) verifySignature(tok *jws.Token) error {
	if t.flaws[AllowAlgNone] && tok.Header.Alg == "none" {
		return nil
	}
	set, err := t.fetchJWKS()
	if err != nil {
		return err
	}
	jwk, ok := set.Find(tok.Header.Kid)
	if !ok {
		if t.flaws[TrustUnknownKeys] {
			return nil
		}
		return fmt.Errorf("no key with kid %q", tok.Header.Kid)
	}
	pub, err := jwk.RSA()
	if err != nil {
		return err
	}
	switch {
	case t.flaws[AlgFromHeader] && tok.Header.Alg == "HS256":
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return err
		}
		m := hmac.New(sha256.New, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		m.Write([]byte(tok.SigningInput))
		if !hmac.Equal(m.Sum(nil), tok.Signature) {
			return errors.New("HS256 signature does not verify")
		}
		return nil
	case t.flaws[SkipSignature]:
		if tok.Header.Alg != "RS256" {
			return fmt.Errorf("%w: got %q, want RS256", jws.ErrAlg, tok.Header.Alg)
		}
		return nil
	}
	return tok.VerifyRS256(pub)
}

func (t *Tool) checkClaims(c map[string]any, nonce string, checkNonce bool) error {
	exp, _ := c["exp"].(float64)
	iat, _ := c["iat"].(float64)
	now := time.Now()
	aud, multi := audience(c["aud"])
	azp, hasAzp := c["azp"]
	version, hasVersion := c[claimPrefix+"version"]
	msgType, hasMsgType := c[claimPrefix+"message_type"]
	rl, _ := c[claimPrefix+"resource_link"].(map[string]any)
	roles, hasRoles := c[claimPrefix+"roles"].([]any)
	target, _ := c[claimPrefix+"target_link_uri"].(string)
	switch {
	case !t.flaws[SkipIssuer] && c["iss"] != t.cfg.Issuer:
		return fmt.Errorf("iss is %v", c["iss"])
	case !t.flaws[SkipAudience] && !slices.Contains(aud, any(t.cfg.ClientID)):
		return fmt.Errorf("aud %v does not include %s", c["aud"], t.cfg.ClientID)
	case !t.flaws[SkipAuthorizedParty] && (multi || hasAzp) && azp != t.cfg.ClientID:
		return fmt.Errorf("azp is %v, want %s", azp, t.cfg.ClientID)
	case !t.flaws[SkipExpiry] && now.Add(-skew).Unix() >= int64(exp):
		return errors.New("token expired")
	case !t.flaws[SkipIssuedAt] && int64(iat) > now.Add(skew).Unix():
		return errors.New("token issued in the future")
	case checkNonce && c["nonce"] != nonce:
		return errors.New("nonce does not match")
	case !t.flaws[SkipDeployment] && c[claimPrefix+"deployment_id"] != t.cfg.DeploymentID:
		return fmt.Errorf("unknown deployment %v", c[claimPrefix+"deployment_id"])
	case !hasMsgType && !t.flaws[MessageTypeOptional]:
		return errors.New("the message_type claim is missing")
	case hasMsgType && msgType != resourceLinkRequest && msgType != deepLinkingRequest && !t.flaws[AnyMessageType]:
		return fmt.Errorf("unexpected message type %v", msgType)
	case !hasVersion && !t.flaws[VersionOptional]:
		return errors.New("the version claim is missing")
	case hasVersion && version != "1.3.0" && !t.flaws[AnyVersion]:
		return fmt.Errorf("unexpected version %v", version)
	case !t.flaws[SkipResourceLink] && msgType != deepLinkingRequest && (rl == nil || rl["id"] == nil || rl["id"] == ""):
		return errors.New("resource_link.id is missing")
	case !t.flaws[SkipRoles] && !hasRoles:
		return errors.New("the roles claim is missing")
	case !t.flaws[SkipTargetLink] && !sameOrigin(target, t.cfg.LaunchURL):
		return fmt.Errorf("target_link_uri %q is not this tool", target)
	case t.flaws[RequireOptionalClaims] && (c["name"] == nil || c[claimPrefix+"context"] == nil):
		return errors.New("name and context are required")
	case t.flaws[InstructorsOnly] && !hasRole(roles, "membership#Instructor"):
		return errors.New("only instructors may launch")
	}
	if t.flaws[RejectUnknownClaims] {
		for name := range c {
			if !knownClaims[name] {
				return fmt.Errorf("unknown claim %s", name)
			}
		}
	}
	return nil
}

// deepLink answers a deep linking request. Unless the user picks by hand,
// it answers at once, as if the user had picked the configured content
// items: an auto-submitting form posts the signed response to the request's
// return URL (Deep Linking 2.0, section 2.3).
func (t *Tool) deepLink(w http.ResponseWriter, req map[string]any) {
	settings, _ := req[dlPrefix+"deep_linking_settings"].(map[string]any)
	returnURL, _ := settings["deep_link_return_url"].(string)
	switch {
	case returnURL == "":
		http.Error(w, "deep linking request rejected: deep_linking_settings has no deep_link_return_url", http.StatusBadRequest)
		return
	case t.cfg.Key == nil:
		http.Error(w, "deep linking request rejected: this tool has no key to sign a response with", http.StatusBadRequest)
		return
	case t.cfg.PickManually:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>Pick content</title><main data-greenroom="launched"><form method="post" action="/pick"><button>Add</button></form></main>`)
		return
	}
	items := t.cfg.ContentItems
	if items == nil {
		quiz, err := url.Parse(t.cfg.LaunchURL)
		if err != nil {
			http.Error(w, "the tool's launch URL: "+err.Error(), http.StatusInternalServerError)
			return
		}
		quiz.RawQuery = url.Values{"quiz": {"7"}}.Encode()
		items = []map[string]any{
			{"type": "ltiResourceLink", "title": "Cell quiz", "text": "Ten questions on cells", "url": quiz.String(),
				"custom":   map[string]string{"quiz": "7"},
				"lineItem": map[string]any{"scoreMaximum": 20, "label": "Cell quiz", "resourceId": "quiz-7", "tag": "grade"}},
			{"type": "link", "title": "Reading", "url": "https://example.com/reading"},
		}
	}
	now := time.Now()
	claims := map[string]any{
		"iss": t.cfg.ClientID, "aud": t.cfg.Issuer, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": random(),
		claimPrefix + "deployment_id": req[claimPrefix+"deployment_id"],
		claimPrefix + "message_type":  "LtiDeepLinkingResponse",
		claimPrefix + "version":       "1.3.0",
		dlPrefix + "content_items":    items,
		dlPrefix + "msg":              fmt.Sprintf("Added %d items", len(items)),
	}
	if data, ok := settings["data"]; ok && !t.flaws[DropDeepLinkingData] {
		claims[dlPrefix+"data"] = data
	}
	if t.cfg.EditResponse != nil {
		t.cfg.EditResponse(claims)
	}
	token, err := jws.SignRS256(t.keyID(), claims, t.cfg.Key.Private)
	if err != nil {
		http.Error(w, "sign the deep linking response: "+err.Error(), http.StatusInternalServerError)
		return
	}
	nonce := random()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'")
	_, _ = fmt.Fprintf(w, `<!doctype html><title>Returning to the platform</title>`+
		`<form method="post" action="%s"><input type="hidden" name="JWT" value="%s"></form>`+
		`<script nonce="%s">document.forms[0].submit()</script>`,
		html.EscapeString(returnURL), html.EscapeString(token), nonce)
}

// maxSessions bounds the sessions the tool keeps.
const maxSessions = 1000

// startSession remembers a verified launch in a session cookie, as a tool
// logs the user in, so requests after the launch know who it was for.
func (t *Tool) startSession(w http.ResponseWriter, r *http.Request, claims map[string]any) {
	id := random()
	t.mu.Lock()
	if len(t.sessions) >= maxSessions {
		clear(t.sessions)
	}
	t.sessions[id] = claims
	t.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: "tt_session", Value: id, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || t.cfg.StateSecure,
	})
}

// launchOf returns the claims of the launch that started the request's session.
func (t *Tool) launchOf(r *http.Request) (map[string]any, bool) {
	c, err := r.Cookie("tt_session")
	if err != nil {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	claims, ok := t.sessions[c.Value]
	return claims, ok
}

// session says who the session's launch was for: 401 without a session.
func (t *Tool) session(w http.ResponseWriter, r *http.Request) {
	claims, ok := t.launchOf(r)
	if !ok {
		http.Error(w, "no session: launch first", http.StatusUnauthorized)
		return
	}
	ctx, _ := claims[claimPrefix+"context"].(map[string]any)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"sub": claims["sub"], "context": ctx["id"]})
}

// keyID is the kid of the tool's key: none with the UnnamedKey flaw.
func (t *Tool) keyID() string {
	if t.flaws[UnnamedKey] {
		return ""
	}
	return t.cfg.Key.ID
}

// jwks publishes the key the tool signs its deep linking responses with.
func (t *Tool) jwks(w http.ResponseWriter, _ *http.Request) {
	set := keys.Set{Keys: []keys.JWK{}}
	if t.cfg.Key != nil {
		k := t.cfg.Key.Public()
		k.Kid = t.keyID()
		set.Keys = append(set.Keys, k)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(set)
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

// audience returns the values of aud and whether there is more than one.
func audience(aud any) ([]any, bool) {
	switch v := aud.(type) {
	case string:
		return []any{v}, false
	case []any:
		return v, len(v) > 1
	}
	return nil, false
}

func hasRole(roles []any, suffix string) bool {
	for _, r := range roles {
		if s, ok := r.(string); ok && strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

// sameOrigin reports whether two URLs have the same scheme, host and port.
func sameOrigin(a, b string) bool {
	ua, err := url.Parse(a)
	if err != nil {
		return false
	}
	ub, err := url.Parse(b)
	if err != nil {
		return false
	}
	return ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
