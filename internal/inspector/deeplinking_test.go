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

func TestHomeDeepLinking(t *testing.T) {
	h := home()
	c := &h.Courses[0]
	c.Links = append(c.Links,
		CourseLink{ID: "rl_1", Title: "Cell quiz", Added: "added through deep linking", Graded: "graded out of 20",
			Launches: []Launch{{Name: "Pat Learner", BrowserHref: "/launch?context=c1&link=rl_1&user=learner", Tool: "t1", Context: "c1", User: "learner", Link: "rl_1"}}},
		CourseLink{Title: "Reading", Added: "added through deep linking", URL: "https://example.com/reading"})
	c.DeepLinking = []Launch{{Name: "Pat Learner", BrowserHref: "/launch?context=c1&message_type=LtiDeepLinkingRequest&user=learner",
		Tool: "t1", Context: "c1", User: "learner", MessageType: "LtiDeepLinkingRequest"}}
	out := render(t, HomeView(h))
	for _, want := range []string{
		"Cell quiz", "added through deep linking", "graded out of 20", `name="link" value="rl_1"`, `href="https://example.com/reading"`,
		"Add content", `name="message_type" value="LtiDeepLinkingRequest"`, "as Pat Learner, deep linking request",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	// Week 1 and the added resource link launch a link; the deep linking request launches none.
	if n := strings.Count(out, `name="link"`); n != 2 {
		t.Errorf("%d link fields, want 2", n)
	}
	if strings.Contains(out, "deep_linking_url") {
		t.Error("a hint for a tool that takes deep linking requests")
	}
	h.DeepLinkingHint = "To add content to courses through deep linking, give t1 a deep_linking_url in the scenario."
	if out := render(t, HomeView(h)); !strings.Contains(out, "give t1 a deep_linking_url") {
		t.Error("no deep linking hint")
	}
}
