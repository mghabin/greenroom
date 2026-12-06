package inspector

import (
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/events"
)

func TestDeepLinkingReturnPage(t *testing.T) {
	out := render(t, DeepLinkingReturnPage(DeepLinkingReturn{
		OK: true, Tool: "my-tool", Course: "BIO 101", ExchangeHref: "/exchanges/ex_1",
		Messages: []events.Fact{{Label: "Message (msg)", Value: "Added <3> items"}},
		Added: []AddedItem{
			{Kind: "Resource link", Title: "Cell quiz", LaunchHref: "/launch?context=bio&link=rl_1&user=noor", Graded: "graded out of 20"},
			{Kind: "Link", Title: "Reading", URL: "https://example.com/reading"},
			{Kind: "Link", Title: "Trap", URL: "javascript:alert(1)"},
		},
	}))
	for _, want := range []string{
		"my-tool added 3 items to BIO 101", "Members of the course can launch", "my-tool says", "Added &lt;3&gt; items",
		`href="/launch?context=bio&amp;link=rl_1&amp;user=noor"`, "graded out of 20", `href="https://example.com/reading"`, `href="/exchanges/ex_1"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("return page lacks %q", want)
		}
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Error("the return page links to a javascript: URL")
	}

	none := render(t, DeepLinkingReturnPage(DeepLinkingReturn{OK: true, Tool: "my-tool", Course: "BIO 101"}))
	if !strings.Contains(none, "my-tool added nothing to BIO 101") || !strings.Contains(none, "the user picked nothing") {
		t.Errorf("no items:\n%s", none)
	}

	failed := render(t, DeepLinkingReturnPage(DeepLinkingReturn{Tool: "my-tool", Course: "BIO 101",
		Failed: []events.Check{{Param: "aud", Rule: "names the platform", Fix: "Set aud to the platform's issuer."}}}))
	for _, want := range []string{
		"Greenroom did not take this deep linking response", "failed 1 check, so nothing was added to BIO 101",
		"<code>aud</code>", "names the platform", "Set aud to the platform&#39;s issuer.",
	} {
		if !strings.Contains(failed, want) {
			t.Errorf("refused response page lacks %q", want)
		}
	}
}

func TestStepFacts(t *testing.T) {
	ex := sampleExchange()
	ex.Steps[0].Facts = []events.Fact{
		{Label: "Message (msg)", Value: "Added 1 item"},
		{Label: "Error message (errormsg)", Value: "Could not save", Problem: true},
	}
	out := render(t, ExchangeView(ex))
	for _, want := range []string{"<dt>Message (msg)</dt>", "<dd>Added 1 item</dd>", `<dd class="problem">Could not save</dd>`} {
		if !strings.Contains(out, want) {
			t.Errorf("exchange view lacks %q", want)
		}
	}
}
