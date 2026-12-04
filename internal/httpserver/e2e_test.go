package httpserver_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

type env struct {
	platform string
	tool     string
	srv      *httpserver.Server
	client   *http.Client
}

// start runs Greenroom and the strict test tool on two loopback ports.
func start(t *testing.T) *env {
	t.Helper()
	pts := httptest.NewUnstartedServer(nil)
	tts := httptest.NewUnstartedServer(nil)
	pURL := "http://" + pts.Listener.Addr().String()
	tURL := "http://" + tts.Listener.Addr().String()

	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := httpserver.New(httpserver.Config{
		Issuer: pURL,
		Tool: httpserver.Tool{
			ClientID:      "client-1",
			DeploymentID:  "dep-1",
			LoginURL:      tURL + "/login",
			TargetLinkURI: tURL + "/launch",
		},
		Version: "test",
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	tool := testtool.New(testtool.Config{
		Issuer:       pURL,
		ClientID:     "client-1",
		DeploymentID: "dep-1",
		AuthURL:      pURL + "/auth",
		JWKSURL:      pURL + "/.well-known/jwks.json",
		LaunchURL:    tURL + "/launch",
	})
	pts.Config.Handler = srv.Handler()
	tts.Config.Handler = tool.Handler()
	pts.Start()
	tts.Start()
	t.Cleanup(pts.Close)
	t.Cleanup(tts.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &env{platform: pURL, tool: tURL, srv: srv, client: &http.Client{Jar: jar}}
}

var (
	reAction = regexp.MustCompile(`action="([^"]+)"`)
	reToken  = regexp.MustCompile(`name="id_token" value="([^"]+)"`)
	reState  = regexp.MustCompile(`name="state" value="([^"]+)"`)
)

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func match(t *testing.T, re *regexp.Regexp, s string) string {
	t.Helper()
	m := re.FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("%s not found in:\n%s", re, s)
	}
	return m[1]
}

// TestResourceLinkLaunch runs a whole launch, as a browser would, against a strict tool.
func TestResourceLinkLaunch(t *testing.T) {
	e := start(t)

	// Greenroom -> tool login -> Greenroom auth: the client follows the redirects.
	resp, err := e.client.Get(e.platform + "/launch")
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth response: status %d\n%s", resp.StatusCode, page)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'nonce-") {
		t.Errorf("auto-post page CSP has no script nonce: %q", csp)
	}
	action := match(t, reAction, page)
	if action != e.tool+"/launch" {
		t.Fatalf("form posts to %q, want the registered redirect URI", action)
	}

	// The auto-submitting form posts the ID token to the tool.
	resp, err = e.client.PostForm(action, url.Values{
		"id_token": {match(t, reToken, page)},
		"state":    {match(t, reState, page)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(got, "Launch verified") {
		t.Fatalf("tool response: status %d: %s", resp.StatusCode, got)
	}

	// The inspector API shows one passed exchange with all three steps.
	resp, err = e.client.Get(e.platform + "/api/exchanges")
	if err != nil {
		t.Fatal(err)
	}
	var list []events.Exchange
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list) != 1 || !list[0].OK() || len(list[0].Steps) != 3 {
		t.Fatalf("unexpected exchanges: %+v", list)
	}

	// The inspector page renders the exchange.
	resp, err = e.client.Get(e.platform + "/")
	if err != nil {
		t.Fatal(err)
	}
	if html := body(t, resp); !strings.Contains(html, list[0].ID) || !strings.Contains(html, "Passed") {
		t.Fatalf("inspector does not show the exchange:\n%s", html)
	}
}

// beginLogin starts a launch without following redirects and returns the
// parameters a correct tool would send to the authorization endpoint.
func beginLogin(t *testing.T, e *env) url.Values {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(e.platform + "/launch")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("launch: status %d, want 302", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	for _, k := range []string{"iss", "login_hint", "target_link_uri", "lti_message_hint", "client_id", "lti_deployment_id"} {
		if q.Get(k) == "" {
			t.Fatalf("login initiation is missing %s: %s", k, loc)
		}
	}
	return url.Values{
		"scope":            {"openid"},
		"response_type":    {"id_token"},
		"response_mode":    {"form_post"},
		"prompt":           {"none"},
		"client_id":        {q.Get("client_id")},
		"redirect_uri":     {e.tool + "/launch"},
		"login_hint":       {q.Get("login_hint")},
		"lti_message_hint": {q.Get("lti_message_hint")},
		"state":            {"s1"},
		"nonce":            {"n1"},
	}
}

func TestAuthRejectsBadRequests(t *testing.T) {
	cases := []struct {
		name  string
		param string
		value string
	}{
		{"wrong redirect_uri", "redirect_uri", "http://attacker.example/launch"},
		{"redirect_uri prefix only", "redirect_uri", "http://127.0.0.1/launch"},
		{"wrong client_id", "client_id", "someone-else"},
		{"missing nonce", "nonce", ""},
		{"code flow", "response_type", "code"},
		{"query response mode", "response_mode", "query"},
		{"no openid scope", "scope", "profile"},
		{"interactive prompt", "prompt", "login"},
		{"changed login_hint", "login_hint", "gr-teacher-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := start(t)
			p := beginLogin(t, e)
			p.Set(tc.param, tc.value)
			resp, err := http.PostForm(e.platform+"/auth", p)
			if err != nil {
				t.Fatal(err)
			}
			page := body(t, resp)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d, want 400", resp.StatusCode)
			}
			if !strings.Contains(page, "<code>"+tc.param+"</code>") {
				t.Fatalf("error page does not name %s:\n%s", tc.param, page)
			}
			if strings.Contains(page, `name="id_token"`) {
				t.Fatal("an ID token was issued for a bad request")
			}
			list := e.srv.Exchanges()
			if len(list) != 1 || list[0].OK() {
				t.Fatalf("the failure was not recorded: %+v", list)
			}
		})
	}
}

func TestAuthHintIsSingleUse(t *testing.T) {
	e := start(t)
	p := beginLogin(t, e)
	for i, want := range []int{http.StatusOK, http.StatusBadRequest} {
		resp, err := http.PostForm(e.platform+"/auth", p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("attempt %d: status %d, want %d", i+1, resp.StatusCode, want)
		}
	}
}

func TestHostGuard(t *testing.T) {
	e := start(t)
	req, err := http.NewRequest(http.MethodGet, e.platform+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "rebind.attacker.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d for a foreign Host, want 403", resp.StatusCode)
	}
}

func TestJWKSAndRegistration(t *testing.T) {
	e := start(t)
	resp, err := http.Get(e.platform + "/.well-known/jwks.json")
	if err != nil {
		t.Fatal(err)
	}
	var set keys.Set
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(set.Keys) != 1 || set.Keys[0].Kid == "" || set.Keys[0].Alg != "RS256" {
		t.Fatalf("unexpected key set: %+v", set)
	}
	reg := e.srv.Registration()
	if reg.JWKSURL != e.platform+"/.well-known/jwks.json" || reg.RedirectURIs[0] != e.tool+"/launch" {
		t.Fatalf("unexpected registration: %+v", reg)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	good := httpserver.Tool{LoginURL: "http://localhost:3000/login", TargetLinkURI: "http://localhost:3000/launch"}
	bad := []httpserver.Config{
		{Issuer: "localhost:7357", Tool: good},
		{Issuer: "http://localhost:7357", Tool: httpserver.Tool{LoginURL: "/login", TargetLinkURI: good.TargetLinkURI}},
		{Issuer: "http://localhost:7357", Tool: httpserver.Tool{LoginURL: good.LoginURL, TargetLinkURI: "javascript:alert(1)"}},
	}
	for i, cfg := range bad {
		if _, err := httpserver.New(cfg, key); err == nil {
			t.Errorf("config %d was accepted", i)
		}
	}
	if _, err := httpserver.New(httpserver.Config{Issuer: "http://localhost:7357", Tool: good}, nil); err == nil {
		t.Error("a nil key was accepted")
	}
}
