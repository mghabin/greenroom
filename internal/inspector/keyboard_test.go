package inspector

import (
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/events"
)

// The page carries what app.js needs for the keyboard (UI-05); the controls
// that work only with JavaScript start hidden.
func TestKeyboardMarkup(t *testing.T) {
	sh := shell()
	sh.Timeline = []events.Exchange{
		{ID: "ex_1", Title: "Pat Learner in Course One (t1)", Kind: "Launch", Steps: []events.Step{{Name: "Launch", OK: true}}},
		{ID: "ex_2", Title: "Token request from an unknown client", Kind: "TokenRequest", Steps: []events.Step{{Name: "Token request"}}},
	}
	out := render(t, Page(sh, HomeView(home())))
	for _, want := range []string{
		`data-key="l"`, `data-key="c"`, `<main class="detail" id="detail" tabindex="0">`,
		`<li data-result="ok">`, `<li data-result="fail">`, `<span class="title">Token request from an unknown client</span>`,
		`id="timeline-search" name="q"`, `aria-keyshortcuts="/"`, `id="timeline-failures" name="failures"`, `id="failures-only"`, `aria-pressed="false"`,
		`hx-trigger="gr:exchange from:body, gr:filter delay:120ms"`, `hx-include="#timeline-search, #timeline-failures"`, `hx-disinherit="*"`,
		`hx-swap="outerHTML settle:0ms"`,
		`<dialog id="shortcuts"`, `<kbd>c</kbd>`, "Go to Scenario", "Command palette: any section, course, check or exchange",
		`<dialog id="palette"`, `role="combobox"`, `aria-controls="palette-list"`, `<ul id="palette-list" role="listbox"`,
		`<div id="palette-links" hidden>`, `<a href="/tests/SEC-10" hx-get="/tests/SEC-10" hx-target="#detail" hx-push-url="true" data-group="Check">SEC-10 rejects a replayed nonce</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, control := range []string{
		`data-dialog="palette" aria-keyshortcuts="Control+K Meta+K" hidden`, `data-dialog="shortcuts" hidden`,
		`id="failures-only" aria-pressed="false" hidden`, `<div class="timeline-search" hidden>`,
	} {
		if !strings.Contains(out, control) {
			t.Errorf("a control that needs JavaScript is not hidden: %q", control)
		}
	}

	// htmx navigation swaps only the detail pane; the dialogs and the
	// palette's places stay from the first load.
	frag := render(t, Fragment(sh, HomeView(home())))
	for _, unwanted := range []string{"<dialog", "palette-data", "timeline-search"} {
		if strings.Contains(frag, unwanted) {
			t.Errorf("the fragment carries %q", unwanted)
		}
	}
	if !strings.Contains(frag, `data-key="l"`) {
		t.Error("the fragment's navigation lost its letters")
	}
}
