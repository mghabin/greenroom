package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/mghabin/greenroom/internal/core/events"
)

// The timeline's search needs every word, in any case, somewhere in an
// exchange's title, kind, tool or ID; failures only leaves out what passed.
func TestTimelineFilter(t *testing.T) {
	passed := events.Exchange{ID: "ex_1", Title: "Dana Rivera in Biology (t1)", Kind: "Launch", Tool: "t1", Steps: []events.Step{{OK: true}}}
	failed := events.Exchange{ID: "ex_2", Title: "Token request from an unknown client", Kind: "TokenRequest", Steps: []events.Step{{OK: false}}}
	for _, c := range []struct {
		q              string
		failures       bool
		passed, failed bool
	}{
		{"", false, true, true},
		{"", true, false, true},
		{"rivera", false, true, false},
		{"  RIVERA   biology ", false, true, false},
		{"rivera chemistry", false, false, false},
		{"token unknown", false, false, true},
		{"tokenrequest", false, false, true},
		{"ex_1", false, true, false},
		{"t1", false, true, false},
		{"rivera", true, false, false},
	} {
		v := url.Values{"q": {c.q}}
		if c.failures {
			v.Set("failures", "1")
		}
		f := parseTimelineFilter(httptest.NewRequest(http.MethodGet, "/fragments/timeline?"+v.Encode(), nil))
		if got := f.match(&passed); got != c.passed {
			t.Errorf("q=%q failures=%v: the passed launch matches %v, want %v", c.q, c.failures, got, c.passed)
		}
		if got := f.match(&failed); got != c.failed {
			t.Errorf("q=%q failures=%v: the failed token request matches %v, want %v", c.q, c.failures, got, c.failed)
		}
		if want := c.failures || len(f.words) > 0; f.active() != want {
			t.Errorf("q=%q failures=%v: active %v", c.q, c.failures, f.active())
		}
	}
}
