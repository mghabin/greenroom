package httpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

type headlessOpts struct {
	loginMethod string
	// crossSite reaches the tool as localhost while Greenroom is 127.0.0.1,
	// so the launch's form post is cross-site as it is with a real LMS.
	crossSite bool
	sameSite  http.SameSite
	secure    bool
	home      bool
	markers   *scenario.Markers
	badRedir  bool // the tool sends an unregistered redirect_uri
	flaws     []testtool.Flaw
	// ownJWKS gives the tool Greenroom's own key set URL as its jwks_url,
	// a key set that is sure to parse.
	ownJWKS bool
	// noActions leaves the tool without actions, so the services suite has
	// nothing to judge.
	noActions bool
	// actions, if set, replaces the tool's actions.
	actions []scenario.Action
}

type headlessEnv struct {
	srv      *httpserver.Server
	platform string
	tool     *httptest.Server
}

var shared struct {
	once sync.Once
	key  *keys.Key
	err  error
}

// sharedKey is one signing key for every headless test server: RSA key
// generation is slow under the race detector, and each server publishes
// only its own JWKS, so sharing a key cannot mix them up.
func sharedKey(t *testing.T) *keys.Key {
	t.Helper()
	shared.once.Do(func() { shared.key, shared.err = keys.Generate() })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.key
}

func startHeadless(t *testing.T, o headlessOpts) *headlessEnv {
	t.Helper()
	pts := httptest.NewUnstartedServer(nil)
	tts := httptest.NewUnstartedServer(nil)
	pURL := "http://" + pts.Listener.Addr().String()
	tURL := "http://" + tts.Listener.Addr().String()
	if o.crossSite {
		tURL = strings.Replace(tURL, "127.0.0.1", "localhost", 1)
	}
	if o.loginMethod == "" {
		o.loginMethod = "get"
	}
	sc := testScenario(tURL, o.loginMethod)
	sc.Tools[0].Markers = o.markers
	deepLinkingTool(sc) // the strict tool takes deep linking requests, for CORE-05 and CORE-06
	if !o.noActions {
		servicesTool(sc) // and calls the services when the services suite asks
	}
	if o.ownJWKS {
		sc.Tools[0].JWKSURL = pURL + "/.well-known/jwks.json"
	}
	if o.actions != nil {
		sc.Tools[0].Actions = &scenario.Actions{AfterLaunch: o.actions}
	}
	srv, err := httpserver.New(httpserver.Config{Issuer: pURL, Scenario: sc, Version: "test"}, sharedKey(t))
	if err != nil {
		t.Fatal(err)
	}
	launchURL := tURL + "/launch"
	if o.badRedir {
		launchURL = tURL + "/launch-elsewhere"
	}
	tool := testtool.New(testtool.Config{
		Issuer: pURL, ClientID: "client-1", DeploymentID: "dep-1",
		AuthURL: pURL + "/auth", JWKSURL: pURL + "/.well-known/jwks.json", LaunchURL: launchURL,
		StateSameSite: o.sameSite, StateSecure: o.secure, HomeAfterLaunch: o.home, Flaws: o.flaws, Key: toolKey(t),
	})
	pts.Config.Handler = srv.Handler()
	tts.Config.Handler = tool.Handler()
	pts.Start()
	tts.Start()
	t.Cleanup(pts.Close)
	t.Cleanup(tts.Close)
	t.Cleanup(srv.Close)
	return &headlessEnv{srv: srv, platform: pURL, tool: tts}
}

func TestHeadlessLaunch(t *testing.T) {
	launched := &scenario.Markers{Accepted: &scenario.Marker{Status: 200, BodyContains: `data-greenroom="launched"`}}
	cases := []struct {
		name    string
		opts    headlessOpts
		want    launch.Verdict
		reason  string
		reached bool
	}{
		{"same site, login by GET", headlessOpts{}, launch.Accepted, "no markers", true},
		{"same site, login by POST", headlessOpts{loginMethod: "post"}, launch.Accepted, "no markers", true},
		{"cross-site, SameSite=Lax state cookie", headlessOpts{crossSite: true}, launch.Rejected, "401", true},
		{"cross-site, SameSite=None; Secure", headlessOpts{crossSite: true, sameSite: http.SameSiteNoneMode, secure: true}, launch.Accepted, "", true},
		{"cross-site, no SameSite, within two minutes", headlessOpts{crossSite: true, sameSite: http.SameSiteDefaultMode}, launch.Accepted, "", true},
		{"marker after a redirect", headlessOpts{home: true, markers: launched}, launch.Accepted, "accepted marker matched", true},
		{"marker missing", headlessOpts{markers: launched}, launch.Inconclusive, "did not match", true},
		{"stopped at Greenroom", headlessOpts{badRedir: true}, launch.Inconclusive, "redirect_uri", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := startHeadless(t, c.opts)
			res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Verdict != c.want || !strings.Contains(res.Reason, c.reason) || res.ReachedTool != c.reached {
				t.Fatalf("verdict %s, reached %v: %s\nwant %s, reached %v, mentioning %q\nbrowser: %+v",
					res.Verdict, res.ReachedTool, res.Reason, c.want, c.reached, c.reason, res.Browser)
			}
			ex := e.srv.Exchanges()
			if len(ex) != 1 {
				t.Fatalf("want one exchange, got %+v", ex)
			}
			ok := false
			for _, st := range ex[0].Steps {
				if st.Name == "Tool response" {
					ok = st.OK == (c.want == launch.Accepted)
				}
			}
			if ex[0].ID != res.Exchange || !ok {
				t.Fatalf("exchange log: %+v (result exchange %s)", ex, res.Exchange)
			}
		})
	}
}

func TestHeadlessExplainsDroppedCookie(t *testing.T) {
	e := startHeadless(t, headlessOpts{crossSite: true})
	res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var post *events.Hop
	for i := range res.Browser {
		if res.Browser[i].Via == "form" && strings.HasSuffix(res.Browser[i].URL, "/launch") {
			post = &res.Browser[i]
		}
	}
	if post == nil || !post.CrossSite || len(post.Notes) != 1 || post.Notes[0].Cookie != "tt_state" ||
		!strings.Contains(post.Notes[0].Message, "SameSite=Lax") {
		t.Fatalf("launch post step: %+v", post)
	}
	if strings.Join(post.Fields, ",") != "id_token,state" {
		t.Fatalf("form fields %v: values must not be copied, names must be", post.Fields)
	}
}

func TestHeadlessChoicesAndErrors(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c2", User: "teacher", Link: "quiz"})
	if err != nil || res.Verdict != launch.Accepted || !strings.Contains(res.Evidence.Body, "Kim Teacher") {
		t.Fatalf("chosen user: %v %+v", err, res)
	}

	_, err = e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{User: "nope"})
	var bad *httpserver.BadLaunchError
	if !errors.As(err, &bad) || bad.Param != "user" {
		t.Fatalf("unknown user: %v", err)
	}

	// A role picks the first member with it, in file order.
	res, err = e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Role: "Learner"})
	if err != nil || res.Verdict != launch.Accepted || !strings.Contains(res.Evidence.Body, "Pat Learner") {
		t.Fatalf("role Learner: %v %+v", err, res)
	}
	res, err = e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Role: "Learner", Context: "c2"})
	if err != nil || !strings.Contains(res.Evidence.Body, "Lou Other") {
		t.Fatalf("role Learner in c2: %v %+v", err, res)
	}
	for role, rule := range map[string]string{"Mentor": "has the role", "Wizard": "context role"} {
		_, err = e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Role: role})
		if !errors.As(err, &bad) || bad.Param != "role" || !strings.Contains(bad.Rule, rule) {
			t.Fatalf("role %s: %v", role, err)
		}
	}

	e.tool.Close()
	res, err = e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{})
	var unreachable *launch.UnreachableError
	// The agent goes straight to the tool's login URL, so no hop succeeded.
	if !errors.As(err, &unreachable) || res == nil || res.Verdict != launch.Inconclusive || len(res.Browser) != 0 || res.Exchange == "" {
		t.Fatalf("tool down: %v %+v", err, res)
	}
}

func TestLaunchAPI(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	post := func(contentType, body string) (*http.Response, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.platform+"/api/launches", strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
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
	resp, out := post("application/json", `{"context":"c2","user":"teacher"}`)
	if resp.StatusCode != http.StatusOK || out["verdict"] != "accepted" || out["reached_tool"] != true {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	if resp, out = post("application/json", ""); resp.StatusCode != http.StatusOK || out["verdict"] != "accepted" {
		t.Fatalf("empty body uses defaults: %d %v", resp.StatusCode, out)
	}
	if resp, _ = post("text/plain", `{}`); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain must be refused, got %d", resp.StatusCode)
	}
	if resp, out = post("application/json", `{"usr":"x"}`); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(out["error"].(string), "usr") {
		t.Fatalf("unknown field: %d %v", resp.StatusCode, out)
	}
	if resp, out = post("application/json", `{"user":"nope"}`); resp.StatusCode != http.StatusBadRequest || out["param"] != "user" {
		t.Fatalf("unknown user: %d %v", resp.StatusCode, out)
	}
	e.tool.Close()
	if resp, out = post("application/json; charset=utf-8", `{}`); resp.StatusCode != http.StatusBadGateway || out["verdict"] != "inconclusive" {
		t.Fatalf("tool down: %d %v", resp.StatusCode, out)
	}
}

// A tool whose login page moves on only in JavaScript, as ltijs 7's does,
// stops a headless launch, and the launch says why (LCH-10).
func TestScriptOnlyLogin(t *testing.T) {
	scripted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<script>localStorage.setItem("state", "s1"); window.location.href = "/auth";</script>`))
	}))
	t.Cleanup(scripted.Close)
	e := startEnv(t, envOpts{loginMethod: "get", scenario: func(sc *scenario.Scenario) {
		sc.Tools[0].LoginURL = scripted.URL + "/lti/login"
		sc.Tools[0].TargetLinkURI = scripted.URL + "/lti/launch"
	}})
	res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c2", User: "teacher"})
	if err != nil || res.ReachedTool || res.Verdict != launch.Inconclusive ||
		!strings.HasPrefix(res.Reason, "The launch never reached the tool's launch URL. The browser stopped at "+scripted.URL+"/lti/login?") ||
		!strings.HasSuffix(res.Reason, ": the page continues only in JavaScript (it sets window.location and keeps state in browser storage), "+
			"which Greenroom's headless browser does not run; open the launch in a browser tab from the inspector.") {
		t.Fatalf("launch: %v %+v", err, res)
	}
}
