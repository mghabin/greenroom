package httpserver_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"html"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/devcert"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

type env struct {
	platform string
	tool     string
	srv      *httpserver.Server
	client   *http.Client
	// posts are the auto-submitting forms browse submitted, in order.
	posts []formPost
}

// formPost is one auto-submitting form: where it posted and what.
type formPost struct {
	action string
	form   url.Values
}

// testScenario is a small school: two courses, a teacher and two learners.
func testScenario(toolURL, loginMethod string) *scenario.Scenario {
	return &scenario.Scenario{
		Platform: scenario.Platform{Name: "Test School"},
		Tools: []scenario.Tool{{
			Name:          "t1",
			ClientID:      "client-1",
			LoginURL:      toolURL + "/login",
			LoginMethod:   loginMethod,
			TargetLinkURI: toolURL + "/launch",
			Deployments:   []string{"dep-1"},
			Custom:        map[string]string{"theme": "dark"},
			Scopes:        []string{"ags.score", "ags.lineitem.readonly"},
		}},
		Contexts: []scenario.Context{
			{ID: "c1", Label: "C 1", Title: "Course One"},
			{ID: "c2", Title: "Course Two", Links: []scenario.Link{{ID: "quiz", Title: "Quiz", ScoreMaximum: 10}}},
		},
		Users: []scenario.User{
			{ID: "learner", Name: "Pat Learner", Roles: []string{"Student"}},
			{ID: "teacher", Name: "Kim Teacher", Roles: []string{"Faculty"}},
			{ID: "other", Name: "Lou Other"},
		},
		Memberships: []scenario.Membership{
			{Context: "c1", User: "learner", Roles: []string{"Learner"}},
			{Context: "c2", User: "teacher", Roles: []string{"Instructor"}},
			{Context: "c2", User: "other", Roles: []string{"Learner"}},
		},
	}
}

// start runs Greenroom and the strict test tool on two loopback ports.
func start(t *testing.T, loginMethod string) *env {
	t.Helper()
	return startWith(t, loginMethod, nil)
}

// startWith is start with a change to the test scenario.
func startWith(t *testing.T, loginMethod string, change func(*scenario.Scenario)) *env {
	t.Helper()
	return startEnv(t, envOpts{loginMethod: loginMethod, scenario: change})
}

// envOpts change the test environment.
type envOpts struct {
	loginMethod string
	// scenario changes the test scenario; tool changes the test tool's configuration.
	scenario func(*scenario.Scenario)
	tool     func(*testtool.Config)
	// now is Greenroom's clock; nil is the real one.
	now func() time.Time
	// tls serves Greenroom over HTTPS with a development certificate,
	// which the tool, the test's browser and Greenroom's headless browser
	// trust (CMP-04).
	tls bool
}

// startEnv runs Greenroom and the test tool as the options say.
func startEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	pts := httptest.NewUnstartedServer(nil)
	tts := httptest.NewUnstartedServer(nil)
	pURL := "http://" + pts.Listener.Addr().String()
	tURL := "http://" + tts.Listener.Addr().String()
	var roots *x509.CertPool
	if o.tls {
		ca, err := devcert.LoadOrCreate(t.TempDir(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		cert, err := ca.Leaf([]string{"127.0.0.1"}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		// A tool that needs an HTTPS issuer is served over HTTPS itself; the
		// browser's site is schemeful, so the two must match.
		pts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		tts.TLS = pts.TLS.Clone()
		roots = x509.NewCertPool() // only the test CA: nothing passes on the system's
		roots.AddCert(ca.Cert)
		pURL = "https://" + pts.Listener.Addr().String()
		tURL = "https://" + tts.Listener.Addr().String()
	}

	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	sc := testScenario(tURL, o.loginMethod)
	if o.scenario != nil {
		o.scenario(sc)
	}
	srv, err := httpserver.New(httpserver.Config{
		Issuer:   pURL,
		Scenario: sc,
		Version:  "test",
		Now:      o.now,
		RootCAs:  roots,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testtool.Config{
		Issuer:       pURL,
		ClientID:     "client-1",
		DeploymentID: "dep-1",
		AuthURL:      pURL + "/auth",
		JWKSURL:      pURL + "/.well-known/jwks.json",
		LaunchURL:    tURL + "/launch",
	}
	if o.tls {
		cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	}
	if o.tool != nil {
		o.tool(&cfg)
	}
	tool := testtool.New(cfg)
	pts.Config.Handler = srv.Handler()
	tts.Config.Handler = tool.Handler()
	if o.tls {
		pts.StartTLS()
		tts.StartTLS()
	} else {
		pts.Start()
		tts.Start()
	}
	t.Cleanup(pts.Close)
	t.Cleanup(tts.Close)
	t.Cleanup(srv.Close) // runs first: ends event streams so the servers can close

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	if o.tls {
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	}
	return &env{platform: pURL, tool: tURL, srv: srv, client: client}
}

var (
	reAction = regexp.MustCompile(`<form method="post" action="([^"]+)"`)
	reInput  = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"\s*/?>`)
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

// browse does what a browser does: follow redirects, and submit Greenroom's
// auto-submitting forms, until it reaches a page that is not one.
func (e *env) browse(t *testing.T, path string) (*http.Response, string) {
	t.Helper()
	resp, err := e.client.Get(e.platform + path)
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, resp)
	for i := 0; i < 5; i++ {
		m := reAction.FindStringSubmatch(page)
		if m == nil || !strings.Contains(page, "document.forms[0].submit()") {
			return resp, page // not an auto-submitting page
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'nonce-") {
			t.Errorf("auto-post page CSP has no script nonce: %q", csp)
		}
		form := url.Values{}
		for _, in := range reInput.FindAllStringSubmatch(page, -1) {
			form.Set(html.UnescapeString(in[1]), html.UnescapeString(in[2]))
		}
		e.posts = append(e.posts, formPost{html.UnescapeString(m[1]), form})
		resp, err = e.client.PostForm(html.UnescapeString(m[1]), form)
		if err != nil {
			t.Fatal(err)
		}
		page = body(t, resp)
	}
	t.Fatal("too many auto-submitting forms")
	return nil, ""
}

func (e *env) onlyExchange(t *testing.T) events.Exchange {
	t.Helper()
	list := e.srv.Exchanges()
	if len(list) != 1 {
		t.Fatalf("want 1 exchange, got %d: %+v", len(list), list)
	}
	return list[0]
}

func claimsOf(t *testing.T, ex events.Exchange) map[string]any {
	t.Helper()
	for _, s := range ex.Steps {
		if s.Name == "ID token" {
			if s.Token == nil {
				t.Fatalf("ID token step has no token: %+v", s)
			}
			return s.Token.Claims
		}
	}
	t.Fatalf("no ID token step in %+v", ex)
	return nil
}

// strs converts a decoded JSON array of strings.
func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestResourceLinkLaunch(t *testing.T) {
	for _, method := range []string{"get", "post"} {
		t.Run("login "+method, func(t *testing.T) {
			e := start(t, method)
			resp, page := e.browse(t, "/launch")
			if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Launch verified") {
				t.Fatalf("tool response: status %d: %s", resp.StatusCode, page)
			}
			// LCH-04: the ID token and state reach the tool's redirect URI
			// in an auto-submitting form post, and nothing else does.
			if len(e.posts) == 0 {
				t.Fatal("no auto-submitting form")
			}
			last := e.posts[len(e.posts)-1]
			if fields := slices.Sorted(maps.Keys(last.form)); last.action != e.tool+"/launch" || !slices.Equal(fields, []string{"id_token", "state"}) {
				t.Fatalf("launch form posted %v to %s, want id_token and state to %s/launch", fields, last.action, e.tool)
			}
			ex := e.onlyExchange(t)
			if !ex.OK() || len(ex.Steps) != 3 {
				t.Fatalf("unexpected exchange: %+v", ex)
			}
			if got := ex.Steps[0].Request.Method; got != strings.ToUpper(method) {
				t.Fatalf("login initiation method %v, want %s", got, method)
			}

			// Defaults: the first membership, the context's first link, the tool's first deployment.
			c := claimsOf(t, ex)
			const p = "https://purl.imsglobal.org/spec/lti/claim/"
			if c["sub"] != "learner" || c["name"] != "Pat Learner" || c["given_name"] != "Pat" {
				t.Fatalf("user claims: %v", c)
			}
			if ctx := c[p+"context"].(map[string]any); ctx["id"] != "c1" {
				t.Fatalf("context claim: %v", ctx)
			}
			if rl := c[p+"resource_link"].(map[string]any); rl["id"] != "c1-link-1" {
				t.Fatalf("resource link claim: %v", rl)
			}
			roles := strs(c[p+"roles"])
			for _, want := range []string{
				"http://purl.imsglobal.org/vocab/lis/v2/membership#Learner",
				"http://purl.imsglobal.org/vocab/lis/v2/institution/person#Student",
			} {
				if !slices.Contains(roles, want) {
					t.Errorf("roles %v lack %s", roles, want)
				}
			}
			if cu := c[p+"custom"].(map[string]any); cu["theme"] != "dark" {
				t.Fatalf("custom claim: %v", cu)
			}
		})
	}
}

func TestLaunchAsChosenUser(t *testing.T) {
	e := start(t, "get")
	resp, page := e.browse(t, "/launch?context=c2&user=teacher&link=quiz")
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Hello, Kim Teacher") {
		t.Fatalf("tool response: status %d: %s", resp.StatusCode, page)
	}
	c := claimsOf(t, e.onlyExchange(t))
	const p = "https://purl.imsglobal.org/spec/lti/claim/"
	if !slices.Contains(strs(c[p+"roles"]), "http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor") {
		t.Fatalf("roles: %v", c[p+"roles"])
	}
	if c[p+"resource_link"].(map[string]any)["id"] != "quiz" || c[p+"context"].(map[string]any)["id"] != "c2" {
		t.Fatalf("link or context: %v %v", c[p+"resource_link"], c[p+"context"])
	}
}

func TestLaunchRejectsBadChoices(t *testing.T) {
	cases := map[string]string{
		"unknown tool":       "/launch?tool=nope",
		"unknown context":    "/launch?context=nope",
		"unknown user":       "/launch?user=nope",
		"user not in course": "/launch?context=c1&user=teacher",
		"unknown link":       "/launch?context=c2&user=teacher&link=nope",
		"unknown deployment": "/launch?deployment=nope",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			e := start(t, "get")
			resp, err := http.Get(e.platform + path)
			if err != nil {
				t.Fatal(err)
			}
			page := body(t, resp)
			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "could not start this launch") {
				t.Fatalf("status %d:\n%s", resp.StatusCode, page)
			}
			if len(e.srv.Exchanges()) != 0 {
				t.Fatal("a refused launch was recorded as an exchange")
			}
		})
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

// A launch in a tab whose browser has not come back from the tool's login
// is waiting, not passed: a tab can stop there for good.
func TestLaunchWaitsForTheBrowser(t *testing.T) {
	e := start(t, "get")
	auth := beginLogin(t, e)
	ex := e.onlyExchange(t)
	if !ex.Waiting() {
		t.Fatalf("a launch at its login is not waiting: %+v", ex)
	}
	if _, page := e.browse(t, "/"); !strings.Contains(page, `data-result="wait"`) || !strings.Contains(page, "… Waiting") {
		t.Errorf("the timeline does not show the launch as waiting:\n%s", page)
	}
	if _, page := e.browse(t, "/exchanges/"+ex.ID); !strings.Contains(page, "is waiting for it to come back") {
		t.Errorf("the exchange does not say what it waits for:\n%s", page)
	}

	resp, err := http.PostForm(e.platform+"/auth", auth)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ex := e.onlyExchange(t); ex.Waiting() || !ex.OK() {
		t.Errorf("a launch with its ID token: waiting %v, ok %v", ex.Waiting(), ex.OK())
	}
}

// The home page's Last exchange card refetches itself as exchanges change,
// from a container that is there before the first exchange (UI-04).
func TestLastExchangeCard(t *testing.T) {
	e := start(t, "get")
	if _, page := e.browse(t, "/"); !strings.Contains(page, `id="last-exchange" hx-get="/fragments/last-exchange"`) || strings.Contains(page, "Last exchange</h2>") {
		t.Fatalf("home before any exchange:\n%s", page)
	}
	e.browse(t, "/launch")
	ex := e.onlyExchange(t)
	if _, card := e.browse(t, "/fragments/last-exchange"); !strings.Contains(card, "Last exchange</h2>") ||
		!strings.Contains(card, `href="/exchanges/`+ex.ID+`"`) || !strings.Contains(card, "✓ Passed") {
		t.Errorf("the card after a launch:\n%s", card)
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
		{"changed login_hint", "login_hint", "teacher"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := start(t, "get")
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
			if ex := e.onlyExchange(t); ex.OK() {
				t.Fatalf("the failure was not recorded: %+v", ex)
			}
		})
	}
}

func TestAuthHintIsSingleUse(t *testing.T) {
	e := start(t, "get")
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
	e := start(t, "get")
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

func TestJWKSRegistrationAndInspector(t *testing.T) {
	e := start(t, "get")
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

	resp, err = http.Get(e.platform + "/api/registration")
	if err != nil {
		t.Fatal(err)
	}
	var regs []httpserver.Registration
	if err := json.NewDecoder(resp.Body).Decode(&regs); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(regs) != 1 || regs[0].ClientID != "client-1" || regs[0].DeploymentIDs[0] != "dep-1" ||
		regs[0].JWKSURL != e.platform+"/.well-known/jwks.json" || regs[0].RedirectURIs[0] != e.tool+"/launch" {
		t.Fatalf("unexpected registration: %+v", regs)
	}

	e.browse(t, "/launch")
	_, page := e.browse(t, "/")
	for _, want := range []string{"Test School", "Course Two", "Open in a tab as Kim Teacher", "Instructor", "client-1", "Passed", e.onlyExchange(t).ID, "give t1 a deep_linking_url"} {
		if !strings.Contains(page, want) {
			t.Errorf("inspector does not show %q", want)
		}
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	good := func() *scenario.Scenario { return testScenario("http://localhost:3000", "get") }
	if _, err := httpserver.New(httpserver.Config{Issuer: "localhost:7357", Scenario: good()}, key); err == nil {
		t.Error("an issuer without a scheme was accepted")
	}
	if _, err := httpserver.New(httpserver.Config{Issuer: "http://localhost:7357"}, key); err == nil {
		t.Error("a missing scenario was accepted")
	}
	bad := good()
	bad.Tools[0].LoginURL = "javascript:alert(1)"
	if _, err := httpserver.New(httpserver.Config{Issuer: "http://localhost:7357", Scenario: bad}, key); err == nil {
		t.Error("an invalid scenario was accepted")
	}
	if _, err := httpserver.New(httpserver.Config{Issuer: "http://localhost:7357", Scenario: good()}, nil); err == nil {
		t.Error("a nil key was accepted")
	}
}

// CMP-04: over HTTPS, launches work end to end, in a browser and headless.
// Every party trusts only the CA that signed the certificates, so a
// connection that skipped verification or fell back to the system's roots
// would fail.
func TestLaunchOverHTTPS(t *testing.T) {
	e := startEnv(t, envOpts{loginMethod: "post", tls: true})
	if !strings.HasPrefix(e.platform, "https://") || !strings.HasPrefix(e.tool, "https://") {
		t.Fatalf("platform %s, tool %s", e.platform, e.tool)
	}

	resp, page := e.browse(t, "/launch")
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Launch verified") {
		t.Fatalf("in a browser: status %d: %s", resp.StatusCode, page)
	}
	if last := e.posts[len(e.posts)-1]; last.action != e.tool+"/launch" {
		t.Fatalf("the ID token went to %s", last.action)
	}

	// Greenroom's own headless browser trusts the CA through Config.RootCAs.
	req, _ := http.NewRequest(http.MethodPost, e.platform+"/api/launches", strings.NewReader(`{"context":"c2","user":"teacher"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || out["verdict"] != "accepted" {
		t.Fatalf("headless: %d %v", resp.StatusCode, out)
	}
}
