package httpserver_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The Tests section runs the checks against the tool in the background and
// follows the run until it ends; each check keeps its latest result (UI-02).
func TestTestsSection(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	post := func(header map[string]string, f url.Values) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.platform+"/tests/run", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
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
	// wait polls the section, as the page does, until the run ends.
	wait := func() string {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			_, page := get(t, e.platform+"/fragments/tests?tool=t1", nil)
			if !strings.Contains(page, `hx-trigger="every 700ms"`) {
				return page
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the run did not end")
		return ""
	}

	if _, page := get(t, e.platform+"/tests", nil); !strings.Contains(page, "Run every check") || !strings.Contains(page, "No run yet.") ||
		!strings.Contains(page, `aria-current="page">Tests</a>`) || strings.Contains(page, "every 700ms") {
		t.Fatalf("before any run:\n%s", page)
	}
	if resp, _ := get(t, e.platform+"/tests/report?tool=t1", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a report before any run: %d, want 404", resp.StatusCode)
	}
	if resp, _ := post(map[string]string{"Sec-Fetch-Site": "cross-site"}, url.Values{"tool": {"t1"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a cross-site POST: %d, want 403", resp.StatusCode)
	}

	// One check: a plain form post is redirected to the section.
	resp, _ := post(nil, url.Values{"tool": {"t1"}, "check": {"CORE-02"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/tests?tool=t1" {
		t.Fatalf("form post: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	page := wait()
	if !strings.Contains(page, "Last run at ") || !strings.Contains(page, "1 check · 1 passed · 0 failed · 0 inconclusive · ") ||
		strings.Count(page, "✓ Passed") != 2 || !strings.Contains(page, `href="/exchanges/ex_`) || strings.Count(page, "Not run yet") != 28 {
		t.Fatalf("after CORE-02:\n%s", page)
	}

	// Every check, through htmx: the section comes back at once and follows the run.
	resp, page = post(map[string]string{"HX-Request": "true", "HX-Target": "detail"}, url.Values{"tool": {"t1"}})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Push-Url") != "/tests?tool=t1" || !strings.Contains(page, `hx-trigger="every 700ms"`) {
		t.Fatalf("htmx post: %d %q\n%s", resp.StatusCode, resp.Header.Get("HX-Push-Url"), page)
	}
	// A second run cannot start while one is in progress.
	if resp, page := post(map[string]string{"HX-Request": "true", "HX-Target": "detail"}, url.Values{"tool": {"t1"}, "suite": {"core"}}); resp.StatusCode != http.StatusConflict ||
		!strings.Contains(page, "disabled") {
		t.Fatalf("a second run: %d\n%s", resp.StatusCode, page)
	}
	page = wait()
	if !strings.Contains(page, "✓ Passed</span> Last run at ") || strings.Contains(page, "Not run yet") || strings.Contains(page, "✗") {
		t.Fatalf("after every check:\n%s", page)
	}

	// The run as one self-contained HTML file to download (UI-07).
	resp, report := get(t, e.platform+"/tests/report?tool=t1", nil)
	if !strings.Contains(page, `href="/tests/report?tool=t1" download`) || resp.StatusCode != http.StatusOK ||
		!regexp.MustCompile(`^attachment; filename="greenroom-t1-\d{8}-\d{6}Z\.html"$`).MatchString(resp.Header.Get("Content-Disposition")) ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("the report: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Security-Policy"))
	}
	if !strings.Contains(report, "<h1>Checks against t1</h1>") || !strings.Contains(report, "<style>") || strings.Contains(report, "<script") ||
		strings.Contains(report, `href="/`) || !strings.Contains(report, "SEC-10") {
		t.Errorf("the report is not self-contained or lacks the run:\n%s", report)
	}

	// One check's page, and the home page's last run.
	if _, page := get(t, e.platform+"/tests/sec-10", nil); !strings.Contains(page, "SEC-10</span> rejects a replayed nonce") ||
		!strings.Contains(page, "As Instructor: the accepted launch posted again.") || !strings.Contains(page, "Launch 2") ||
		!strings.Contains(page, "https://www.imsglobal.org/spec/security/v1p0/") {
		t.Fatalf("SEC-10's page:\n%s", page)
	}
	if resp, _ := get(t, e.platform+"/tests/SEC-99", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown check: %d", resp.StatusCode)
	}
	if _, page := get(t, e.platform+"/", nil); !strings.Contains(page, "Last test run") || !strings.Contains(page, `href="/tests?tool=t1"`) {
		t.Fatalf("home:\n%s", page)
	}
	// Run this check, on the check's page: the run stays on that page and the
	// page follows it, through htmx or as a plain form post.
	resp, page = post(map[string]string{"HX-Request": "true", "HX-Target": "detail"}, url.Values{"tool": {"t1"}, "check": {"CORE-02"}, "view": {"check"}})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Push-Url") != "/tests/CORE-02?tool=t1" ||
		!strings.Contains(page, "CORE-02</span> accepts a learner") || !strings.Contains(page, `hx-get="/fragments/tests/CORE-02?tool=t1"`) {
		t.Fatalf("run this check, htmx: %d %q\n%s", resp.StatusCode, resp.Header.Get("HX-Push-Url"), page)
	}
	deadline := time.Now().Add(30 * time.Second)
	for page = ""; time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, page = get(t, e.platform+"/fragments/tests/CORE-02?tool=t1", nil); !strings.Contains(page, "every 700ms") {
			break
		}
	}
	if !strings.Contains(page, `id="test-detail"`) || !strings.Contains(page, "✓ Passed") || strings.Contains(page, "every 700ms") {
		t.Fatalf("CORE-02's page after its run:\n%s", page)
	}
	if resp, _ := post(nil, url.Values{"tool": {"t1"}, "check": {"CORE-02"}, "view": {"check"}}); resp.StatusCode != http.StatusSeeOther ||
		resp.Header.Get("Location") != "/tests/CORE-02?tool=t1" {
		t.Fatalf("run this check, form post: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	wait()
	if resp, _ := get(t, e.platform+"/fragments/tests/SEC-99?tool=t1", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown check's fragment: %d", resp.StatusCode)
	}

	if resp, _ := post(nil, url.Values{"tool": {"t1"}, "suite": {"fast"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("an unknown suite: %d", resp.StatusCode)
	}
}
