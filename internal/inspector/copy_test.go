package inspector

import (
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/lti"
)

// A request copies as a curl command for a POSIX shell (UI-07): a query for
// a GET, form fields for a POST, headers curl does not set itself, and a
// body. The step's own token goes in whole; other shortened values stay
// shortened.
func TestCurlCommand(t *testing.T) {
	tok := &events.Token{Compact: "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJub29yIn0.c2lnbmF0dXJlLXRoYXQtaXMtbG9uZw"}
	for name, c := range map[string]struct {
		m    events.Message
		want string
	}{
		"launch post": {
			events.Message{Method: "POST", URL: "http://localhost:3000/launch", Params: map[string][]string{"id_token": {jws.Short(tok.Compact)}, "state": {"it's"}}},
			"curl 'http://localhost:3000/launch' \\\n  --data-urlencode 'id_token=" + tok.Compact + "' \\\n  --data-urlencode 'state=it'\\''s'",
		},
		"login GET": {
			events.Message{Method: "GET", URL: "http://localhost:3000/login", Params: map[string][]string{"login_hint": {"noor"}, "iss": {"http://localhost:7357"}}},
			"curl 'http://localhost:3000/login?iss=http%3A%2F%2Flocalhost%3A7357&login_hint=noor'",
		},
		"service call": {
			events.Message{
				Method: "PUT", URL: "http://localhost:7357/ags/c1/lineitems/1?x=1",
				Header: map[string][]string{"Authorization": {"Bearer abcdefghijkl…stuvwxyz"}, "Content-Type": {"application/json"}, "Content-Length": {"2"}, "Host": {"localhost:7357"}},
				Body:   "{}",
			},
			"curl -X PUT 'http://localhost:7357/ags/c1/lineitems/1?x=1' \\\n  -H 'Authorization: Bearer abcdefghijkl…stuvwxyz' \\\n  -H 'Content-Type: application/json' \\\n  --data-raw '{}'",
		},
		"empty POST": {events.Message{Method: "POST", URL: "http://localhost:3000/x"}, "curl -X POST 'http://localhost:3000/x'"},
		"a response": {events.Message{Status: 200, Body: "ok"}, ""},
	} {
		if got := curlCommand(c.m, tok); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

// An exchange's requests and tokens have copy buttons, which show only with
// the script (UI-07).
func TestExchangeCopyButtons(t *testing.T) {
	tok := &events.Token{Compact: "aaaa.bbbb.cccc", Header: map[string]any{"alg": "RS256"}, Claims: map[string]any{"sub": "noor"}}
	out := render(t, ExchangeView(events.Exchange{ID: "ex_1", Kind: "LtiResourceLinkRequest", Started: time.Now(), Steps: []events.Step{{
		Name: "Launch", OK: true, Token: tok,
		Request: &events.Message{Method: "GET", URL: "http://localhost:3000/login", Params: map[string][]string{"login_hint": {"noor"}}},
	}}}))
	for _, want := range []string{
		`class="secondary quiet copy" data-copy="curl &#39;http://localhost:3000/login?login_hint=noor&#39;">Copy as curl</button>`,
		`data-copy="aaaa.bbbb.cccc">Copy the encoded token</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the exchange lacks %s:\n%s", want, out)
		}
	}
}

// A run's report is one self-contained page (UI-07, UI-11): its style
// inline, no script, nothing to load, and a section with every step of each
// check that did not pass.
func TestReport(t *testing.T) {
	failed := TestCheck{ID: "SEC-10", Title: "rejects a replayed nonce", Severity: "error", Status: "failed", Blocks: true, Reason: "Expected rejected, got accepted."}
	expected := TestCheck{ID: "SEC-12", Title: "rejects an unknown deployment", Status: "failed", Expected: true, Baseline: "Expected to fail until 2027-03-31: later."}
	out := render(t, Report(RunReport{
		Version: "0.1.0", Scenario: "greenroom.yaml", Tool: "my-tool", ToolURL: "http://localhost:3000/login",
		Started: time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC), Summary: "3 checks · 1 passed · 1 failed", OK: false,
		Registration: []Fact{{"Client ID", "my-tool"}},
		Results: []ReportResult{
			{Check: TestCheck{ID: "CORE-01", Title: "accepts an instructor launch", Status: "passed", Reason: "Accepted."}},
			{Check: failed, Why: "Replays.", Fix: "Store each nonce.", Details: true, Exchanges: []events.Exchange{{
				ID: "ex_9", Kind: "LtiResourceLinkRequest", Title: "Pat in BIO 101 (my-tool)",
				Steps: []events.Step{{Name: "Authentication request", OK: true, Request: &events.Message{Method: "GET", URL: "http://localhost:7357/auth"}}},
			}}},
			{Check: expected, Details: true},
		},
	}))
	for _, want := range []string{
		"<!doctype html>", `content="default-src 'none'; style-src 'unsafe-inline'`, "<style>/* Greenroom inspector", "<h1>Checks against my-tool</h1>",
		"2026-12-06 09:30:00 UTC", "✗ Did not pass", `<a href="#SEC-10">`, `<section class="card" id="SEC-10"`, "Store each nonce.",
		"Pat in BIO 101 (my-tool)", "Authentication request", "~ Failed, expected", "Expected to fail until 2027-03-31: later.",
	} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("the report lacks %q", want)
		}
	}
	for _, unwanted := range []string{"<script", "src=", `href="/`, `id="CORE-01"`} {
		if strings.Contains(out, unwanted) {
			t.Errorf("the report has %q", unwanted)
		}
	}
}

// A launch with an ID token offers a replay with its claims to edit, as
// typed JSON; other exchanges do not (UI-08).
func TestReplayForm(t *testing.T) {
	ex := events.Exchange{ID: "ex_1", Kind: lti.MessageResourceLinkRequest, Started: time.Now(), Steps: []events.Step{
		{Name: "Login initiation", OK: true, Data: map[string]any{"launch": map[string]any{"tool": "t1", "check": "SEC-06"}}},
		{Name: "ID token", OK: true, Token: &events.Token{
			Compact: "a.b.c", Header: map[string]any{"alg": "RS256"},
			Claims: map[string]any{"sub": "noor", "target_link_uri": "http://localhost:3000/launch?a=1&b=2"},
		}},
	}}
	out := render(t, ExchangeView(ex))
	for _, want := range []string{
		"<summary>Replay with edits</summary>", `action="/exchanges/ex_1/replay"`, `hx-post="/exchanges/ex_1/replay"`,
		"Check SEC-06 built this launch", `&#34;target_link_uri&#34;: &#34;http://localhost:3000/launch?a=1&amp;b=2&#34;`,
		`name="mode" value="tab"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the launch lacks %q:\n%s", want, out)
		}
	}
	ex.Kind = "TokenRequest"
	if out := render(t, ExchangeView(ex)); strings.Contains(out, "Replay with edits") {
		t.Error("a token request offers a replay")
	}
}
