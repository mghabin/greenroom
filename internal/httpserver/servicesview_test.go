package httpserver_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/services"
)

// The Services section says how a tool gets a token and where its services
// are, and follows the tokens and calls the tool makes (UI-02).
func TestServicesSection(t *testing.T) {
	_, platform := startAGS(t)

	_, page := get(t, platform+"/services", nil)
	for _, want := range []string{
		`aria-current="page">Services</a>`, `href="/services?tool=t2"`,
		"<code>" + platform + "/token</code>", "<code>t1</code>", "the public_key in the scenario",
		"ags.lineitem in the scenario", "ags.score in the scenario", "ags.result.readonly in the scenario",
		platform + "/ags/c1/lineitems", "Not sent: needs the contextmembership.readonly scope.",
		"Greenroom has issued t1 no tokens yet.", "No token requests or service calls yet.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("before any call, the section lacks %q:\n%s", want, page)
		}
	}

	token := accessToken(t, platform, "t1", services.ScopeLineItem, services.ScopeScore)
	if resp, body := do(t, http.MethodGet, platform+"/ags/c1/lineitems", token, "", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("line items: %d %s", resp.StatusCode, body)
	}
	resp, activity := get(t, platform+"/fragments/services?tool=t1", nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(activity, "<html") || strings.Contains(activity, "<h1>") {
		t.Fatalf("the activity fragment: %d\n%s", resp.StatusCode, activity)
	}
	for _, want := range []string{
		"lineitem, score", "<td>1</td>", ">Exchange</a>", "Token request from t1", "GET line items in c1 (t1)",
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("after a token request and a call, the activity lacks %q:\n%s", want, activity)
		}
	}

	// Each tool has its own tokens and calls.
	if _, other := get(t, platform+"/services?tool=t2", nil); !strings.Contains(other, "Greenroom has issued t2 no tokens yet.") ||
		!strings.Contains(other, "No token requests or service calls yet.") || !strings.Contains(other, "Not sent: needs the lineitem or lineitem.readonly scope.") {
		t.Errorf("t2, which may only post scores:\n%s", other)
	}
	if resp, _ := get(t, platform+"/services?tool=nope", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown tool: %d, want 404", resp.StatusCode)
	}
	if resp, _ := get(t, platform+"/fragments/services?tool=nope", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown tool's activity: %d, want 404", resp.StatusCode)
	}
}
