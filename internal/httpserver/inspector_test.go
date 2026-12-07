package httpserver_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
)

func get(t *testing.T, rawURL string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body(t, resp)
}

var htmxDetail = map[string]string{"HX-Request": "true", "HX-Target": "detail"}

func TestInspectorPages(t *testing.T) {
	e := start(t, "get")
	e.browse(t, "/launch?context=c2&user=teacher&link=quiz")
	ex := e.onlyExchange(t)

	cases := []struct {
		path   string
		status int
		want   []string
	}{
		{"/", http.StatusOK, []string{"<html", "Course Two", "Quiz", "Open in a tab as Kim Teacher", "Run headless", "client-1", ex.ID, "Kim Teacher in Course Two (t1)",
			`data-key="s"`, `<div id="palette-links" hidden>`, `<a href="/roster/c2" hx-get="/roster/c2" hx-target="#detail" hx-push-url="true" data-group="Course">Roster: Course Two</a>`, `href="/tests/CORE-01"`, `>CORE-01 `}},
		{"/exchanges/" + ex.ID, http.StatusOK, []string{"<html", `data-exchange-detail="` + ex.ID + `"`, "Login initiation", "Authentication request", "ID token",
			"redirect_uri exactly matches", "membership#Instructor", "#roles-claim", "RS256"}},
		{"/exchanges/ex_nope", http.StatusNotFound, []string{"No exchange ex_nope"}},
		{"/roster/c2", http.StatusOK, []string{"Roster: Course Two", "Kim Teacher", "membership#Instructor", "institution/person#Faculty"}},
		{"/roster/nope", http.StatusNotFound, []string{"no context nope"}},
		{"/gradebook/c2", http.StatusOK, []string{"Gradebook: Course Two", "Quiz", "t1 · out of 10", "Kim Teacher", "Lou Other", ">none<"}},
		{"/gradebook/c1", http.StatusOK, []string{"Gradebook: Course One", "No line items in this course yet"}},
		{"/services", http.StatusOK, []string{"<html", "Getting a token", "<code>client-1</code>", "No token requests or service calls yet."}},
		{"/services?tool=nope", http.StatusNotFound, []string{"no tool named nope"}},
		{"/keys", http.StatusOK, []string{"Signing key (kid)", "RS256", "/.well-known/jwks.json", "Rotate the signing key"}},
		{"/scenario", http.StatusOK, []string{"Scenario", "t1", "client-1", "Course One", "Pat Learner"}},
		{"/fragments/timeline", http.StatusOK, []string{`id="timeline"`, ex.ID}},
		{"/fragments/timeline?q=KIM+course+two", http.StatusOK, []string{`id="timeline"`, ex.ID, `hx-include="#timeline-search, #timeline-failures"`}},
		{"/fragments/timeline?q=nobody-here", http.StatusOK, []string{`id="timeline"`, "No exchange matches."}},
		{"/?tool=nope", http.StatusNotFound, []string{"no tool named nope"}},
	}
	for _, c := range cases {
		resp, page := get(t, e.platform+c.path, nil)
		if resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", c.path, resp.StatusCode, c.status)
		}
		for _, w := range c.want {
			if !strings.Contains(page, w) {
				t.Errorf("%s lacks %q", c.path, w)
			}
		}
	}

	// htmx navigation gets the detail pane only, with the section list out of band.
	resp, page := get(t, e.platform+"/keys", htmxDetail)
	if resp.StatusCode != http.StatusOK || strings.Contains(page, "<html") || !strings.Contains(page, `hx-swap-oob="true"`) ||
		strings.Contains(page, "palette-links") || !strings.Contains(resp.Header.Get("Vary"), "HX-Request") {
		t.Fatalf("fragment: %d %q\n%s", resp.StatusCode, resp.Header.Get("Vary"), page)
	}
	// A history restore wants the whole page.
	if _, page := get(t, e.platform+"/keys", map[string]string{"HX-Request": "true", "HX-Target": "detail", "HX-History-Restore-Request": "true"}); !strings.Contains(page, "<html") {
		t.Fatal("history restore did not get the full page")
	}
	// /gradebook and /roster go to the first context.
	if resp, _ := get(t, e.platform+"/gradebook", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/gradebook/c1" {
		t.Fatalf("/gradebook: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, page := get(t, e.platform+"/gradebook", htmxDetail); !strings.Contains(page, "Gradebook: Course One") {
		t.Fatal("/gradebook fragment does not show the first context")
	}
	if resp, _ := get(t, e.platform+"/roster", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/roster/c1" {
		t.Fatalf("/roster: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, page := get(t, e.platform+"/roster", htmxDetail); !strings.Contains(page, "Roster: Course One") {
		t.Fatal("/roster fragment does not show the first context")
	}
}

func TestInspectorAssets(t *testing.T) {
	e := start(t, "get")
	for path, typ := range map[string]string{
		"/assets/app.css": "text/css", "/assets/app.js": "javascript", "/assets/vendor/htmx.min.js": "javascript",
	} {
		resp, page := get(t, e.platform+path, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), typ) || page == "" {
			t.Errorf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	resp, _ := get(t, e.platform+"/", nil)
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe") {
		t.Fatalf("inspector CSP: %q", csp)
	}
}

func TestRunFromInspector(t *testing.T) {
	e := start(t, "get")
	form := url.Values{"context": {"c2"}, "user": {"teacher"}, "link": {"quiz"}}
	post := func(header map[string]string, f url.Values) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.platform+"/launches/run", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp, body(t, resp)
	}

	// Another site cannot start launches (DESIGN §8).
	if resp, _ := post(map[string]string{"Sec-Fetch-Site": "cross-site"}, form); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d, want 403", resp.StatusCode)
	}
	if resp, _ := post(map[string]string{"Origin": "http://evil.example"}, form); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST from another origin: %d, want 403", resp.StatusCode)
	}

	// A plain form post is redirected to the exchange.
	resp, _ := post(map[string]string{"Sec-Fetch-Site": "same-origin"}, form)
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/exchanges/ex_") {
		t.Fatalf("form post: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// htmx gets the exchange in the detail pane and the URL to push.
	h := map[string]string{"Sec-Fetch-Site": "same-origin", "HX-Request": "true", "HX-Target": "detail"}
	resp, page := post(h, form)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("HX-Push-Url"), "/exchanges/ex_") ||
		!strings.Contains(page, "Tool response") || !strings.Contains(page, "Hello, Kim Teacher") || strings.Contains(page, "<html") {
		t.Fatalf("htmx post: %d %s\n%s", resp.StatusCode, resp.Header.Get("HX-Push-Url"), page)
	}

	// A bad choice explains itself in the pane.
	resp, page = post(h, url.Values{"user": {"nope"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "could not start this launch") || !strings.Contains(page, "<code>user</code>") {
		t.Fatalf("bad user: %d\n%s", resp.StatusCode, page)
	}
}

// TestInspectorPageWeight checks PERF-05's page budget with the demo school
// and a full timeline.
func TestInspectorPageWeight(t *testing.T) {
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := httpserver.New(httpserver.Config{Issuer: "http://localhost:7357", Scenario: scenario.Demo()}, key)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h := srv.Handler()
	for i := 0; i < 150; i++ {
		rec := newRecorder()
		h.ServeHTTP(rec, newRequest("http://localhost:7357/launch"))
	}
	rec := newRecorder()
	h.ServeHTTP(rec, newRequest("http://localhost:7357/"))
	b, _ := io.ReadAll(rec.Result().Body)
	if rec.Code != http.StatusOK || len(b) > 100<<10 {
		t.Fatalf("home page: status %d, %d bytes (budget 100 KB)", rec.Code, len(b))
	}
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func newRequest(rawURL string) *http.Request { return httptest.NewRequest(http.MethodGet, rawURL, nil) }
