package httpserver_test

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/httpserver"
)

const scoreScope = "https://purl.imsglobal.org/spec/lti-ags/scope/score"

// jtiSeq makes each assertion's jti unique.
var jtiSeq atomic.Int64

var toolKeyOnce struct {
	once sync.Once
	key  *keys.Key
	err  error
}

// toolKey is the tool's own signing key, made once for these tests.
func toolKey(t *testing.T) *keys.Key {
	t.Helper()
	toolKeyOnce.once.Do(func() { toolKeyOnce.key, toolKeyOnce.err = keys.Generate() })
	if toolKeyOnce.err != nil {
		t.Fatal(toolKeyOnce.err)
	}
	return toolKeyOnce.key
}

// toolPublicKey is toolKey's public half as PEM, for a scenario's public_key.
func toolPublicKey(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&toolKey(t).Private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

type tokenEnv struct {
	srv      *httpserver.Server
	platform string
	fetches  *atomic.Int32
}

// startTokenEnv starts Greenroom with one tool whose key comes from its key
// set URL, or from public_key in the scenario.
func startTokenEnv(t *testing.T, inline bool) *tokenEnv {
	t.Helper()
	key := toolKey(t)
	fetches := &atomic.Int32{}
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jwks" {
			http.NotFound(w, r)
			return
		}
		fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(keys.Set{Keys: []keys.JWK{key.Public()}})
	}))
	t.Cleanup(tool.Close)

	pts := httptest.NewUnstartedServer(nil)
	platform := "http://" + pts.Listener.Addr().String()
	t1 := scenario.Tool{
		Name: "t1", ClientID: "client-1", LoginURL: tool.URL + "/login", TargetLinkURI: tool.URL + "/launch",
		Deployments: []string{"dep-1"}, Scopes: []string{"ags.score", "nrps.membership.readonly"},
	}
	if inline {
		t1.PublicKey = toolPublicKey(t)
	} else {
		t1.JWKSURL = tool.URL + "/jwks"
	}
	sc := &scenario.Scenario{
		Platform:    scenario.Platform{Name: "Token School"},
		Tools:       []scenario.Tool{t1},
		Contexts:    []scenario.Context{{ID: "c1", Title: "Course One", Links: []scenario.Link{{ID: "l1", Title: "Week 1"}}}},
		Users:       []scenario.User{{ID: "u1", Name: "Pat Learner"}},
		Memberships: []scenario.Membership{{Context: "c1", User: "u1", Roles: []string{"Learner"}}},
	}
	srv, err := httpserver.New(httpserver.Config{Issuer: platform, Scenario: sc, Version: "test"}, sharedKey(t))
	if err != nil {
		t.Fatal(err)
	}
	pts.Config.Handler = srv.Handler()
	pts.Start()
	t.Cleanup(pts.Close)
	t.Cleanup(srv.Close)
	return &tokenEnv{srv: srv, platform: platform, fetches: fetches}
}

func (e *tokenEnv) assertion(t *testing.T, edit func(map[string]any)) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss": "client-1", "sub": "client-1", "aud": e.platform + "/token",
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "jti": fmt.Sprintf("jti-%d", jtiSeq.Add(1)),
	}
	if edit != nil {
		edit(claims)
	}
	key := toolKey(t)
	token, err := jws.SignRS256(key.ID, claims, key.Private)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (e *tokenEnv) post(t *testing.T, contentType, body string) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.Post(e.platform+"/token", contentType, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return resp, out
}

func tokenForm(assertion string) string {
	return url.Values{
		"grant_type":            {"client_credentials"},
		"client_assertion_type": {services.AssertionType},
		"client_assertion":      {assertion},
		"scope":                 {scoreScope},
	}.Encode()
}

func TestTokenEndpoint(t *testing.T) {
	for _, inline := range []bool{false, true} {
		e := startTokenEnv(t, inline)
		for i := 0; i < 2; i++ {
			resp, out := e.post(t, "application/x-www-form-urlencoded", tokenForm(e.assertion(t, nil)))
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" ||
				out["token_type"] != "Bearer" || out["expires_in"] != 3600.0 || out["scope"] != scoreScope || !strings.HasPrefix(out["access_token"].(string), "at_") {
				t.Fatalf("inline %v: status %d, %v", inline, resp.StatusCode, out)
			}
		}
		// The key set is fetched once and then cached; an inline key is never fetched.
		want := int32(1)
		if inline {
			want = 0
		}
		if got := e.fetches.Load(); got != want {
			t.Errorf("inline %v: key set fetched %d times, want %d", inline, got, want)
		}

		ex := e.srv.Exchanges()[0]
		if ex.Kind != "TokenRequest" || ex.Title != "Token request from t1" || ex.Tool != "t1" || len(ex.Steps) != 2 || !ex.OK() {
			t.Fatalf("exchange: %+v", ex)
		}
		req := ex.Steps[0]
		if req.Name != "Token request" || req.Token == nil || req.Token.Claims["iss"] != "client-1" || len(req.Checks) != 12 ||
			!strings.HasPrefix(req.Detail, "All 12 checks passed. Granted 1 scope until ") || !strings.Contains(req.Request.Params["client_assertion"][0], "…") {
			t.Errorf("request step: %+v", req)
		}
		if res := ex.Steps[1]; res.Name != "Token response" || res.Response.Status != http.StatusOK || !strings.Contains(res.Response.Body, `"access_token": "at_`) {
			t.Errorf("response step: %+v", res)
		}
	}
}

func TestTokenEndpointRefuses(t *testing.T) {
	e := startTokenEnv(t, false)
	resp, out := e.post(t, "application/x-www-form-urlencoded", tokenForm(e.assertion(t, func(c map[string]any) { c["aud"] = "http://elsewhere.test/token" })))
	if resp.StatusCode != http.StatusUnauthorized || out["error"] != "invalid_client" || !strings.Contains(out["error_description"].(string), "aud names the token endpoint") {
		t.Errorf("wrong audience: %d %v", resp.StatusCode, out)
	}
	ex := e.srv.Exchanges()[0]
	if ex.OK() || ex.Title != "Token request from t1" || !strings.HasPrefix(ex.Steps[0].Detail, "Refused: ") || ex.Steps[1].Response.Status != http.StatusUnauthorized {
		t.Errorf("refused exchange: %+v", ex)
	}

	resp, out = e.post(t, "application/json", `{"grant_type":"client_credentials"}`)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_request" {
		t.Errorf("a JSON body: %d %v", resp.StatusCode, out)
	}
	ex = e.srv.Exchanges()[0]
	if ex.Title != "Token request from an unknown client" || len(ex.Steps[0].Checks) != 1 || ex.Steps[0].Checks[0].Param != "Content-Type" || ex.Steps[0].Checks[0].Got != "application/json" {
		t.Errorf("JSON body exchange: %+v", ex)
	}

	if regs := e.srv.Registrations(); regs[0].TokenURL != e.platform+"/token" {
		t.Errorf("registration token URL %q", regs[0].TokenURL)
	}
}
