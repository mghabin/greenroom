package inspector

import (
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
)

func TestServicesView(t *testing.T) {
	const (
		score    = "https://purl.imsglobal.org/spec/lti-ags/scope/score"
		lineItem = "https://purl.imsglobal.org/spec/lti-ags/scope/lineitem"
	)
	at := time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC)
	v := Services{
		Tool: "t1", TokenURL: "http://localhost:7357/token", AssertionType: "urn:ietf:params:oauth:client-assertion-type:jwt-bearer",
		ClientID: "client-1", Key: "the key set at http://localhost:9/jwks", Lifetime: time.Hour,
		Scopes:  []ServiceScope{{URI: score, Alias: "ags.score", Allows: "Post scores to a line item."}},
		Courses: []ServiceCourse{{Title: "Biology", LineItems: "http://localhost:7357/ags/bio/lineitems"}},
		Tokens: []ServiceToken{
			{Issued: at, Expires: at.Add(time.Hour), Scopes: []string{score, lineItem}, Calls: 2, Request: "ex_1"},
			{Issued: at.Add(-2 * time.Hour), Expires: at.Add(-time.Hour), Expired: true, Scopes: []string{score}},
		},
		MoreTokens: 3,
		Calls: []events.Exchange{{ID: "ex_2", Title: "POST score to Quiz (t1)", Kind: "AGS", Started: at,
			Steps: []events.Step{{Name: "Service call", OK: true}}}},
	}
	out := render(t, ServicesView(v))
	for _, want := range []string{
		"<code>http://localhost:7357/token</code>", "client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer",
		"<code>client-1</code>", "the key set at http://localhost:9/jwks", "1 hour (expires_in 3600)",
		"ags.score in the scenario", "Post scores to a line item.",
		"http://localhost:7357/ags/bio/lineitems", "Not sent: needs the contextmembership.readonly scope.",
		`hx-get="/fragments/services?tool=t1"`, `hx-trigger="gr:exchange from:body" hx-sync="this:replace" hx-swap="outerHTML settle:0ms" hx-disinherit="*"`,
		"10:30:00.000", "score, lineitem", "<td>2</td>", `href="/exchanges/ex_1"`,
		`<span class="muted">expired</span>`, "No longer in the log", "And 3 older.",
		`href="/exchanges/ex_2"`, "POST score to Quiz (t1)", "✓ Passed", `href="/tests?tool=t1#suite-services"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the view lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, `<span class="muted">expired</span>`); n != 1 {
		t.Errorf("%d tokens marked expired, want 1", n)
	}

	bare := render(t, ServicesView(Services{Tool: "t2", Lifetime: 90 * time.Second, Courses: []ServiceCourse{{Title: "Biology"}}}))
	for _, want := range []string{
		"<strong>No key.</strong>", "t2 has no scopes", "Not sent: needs the lineitem or lineitem.readonly scope.",
		"Greenroom has issued t2 no tokens yet.", "No token requests or service calls yet.", "<dd>expires_in 90</dd>",
	} {
		if !strings.Contains(bare, want) {
			t.Errorf("a tool with no key, scopes or calls lacks %q:\n%s", want, bare)
		}
	}
}

func TestLifetime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour:        "1 hour (expires_in 3600)",
		2 * time.Hour:    "2 hours (expires_in 7200)",
		30 * time.Minute: "30 minutes (expires_in 1800)",
		90 * time.Minute: "90 minutes (expires_in 5400)",
		45 * time.Second: "expires_in 45",
	} {
		if got := lifetime(d); got != want {
			t.Errorf("lifetime(%v) = %q, want %q", d, got, want)
		}
	}
}
