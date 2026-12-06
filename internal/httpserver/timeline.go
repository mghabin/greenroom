package httpserver

import (
	"net/http"
	"strings"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/inspector"
)

// timelineLength is how many exchanges the timeline shows (PERF-05 keeps
// the page small; the API returns them all).
const timelineLength = 100

// timelineFilter is what the timeline shows: every exchange, or only those
// with every word of a search in their title, kind, tool or ID, and only
// the failures if asked. It searches the whole log, not only what is on
// screen (UI-05, PERF-07).
type timelineFilter struct {
	words    []string
	failures bool
}

// parseTimelineFilter reads the filter from ?q=words&failures=1.
func parseTimelineFilter(r *http.Request) timelineFilter {
	q := r.URL.Query()
	return timelineFilter{words: strings.Fields(strings.ToLower(q.Get("q"))), failures: q.Get("failures") == "1"}
}

func (f timelineFilter) active() bool { return f.failures || len(f.words) > 0 }

func (f timelineFilter) match(e *events.Exchange) bool {
	if f.failures && e.OK() {
		return false
	}
	if len(f.words) == 0 {
		return true
	}
	text := strings.ToLower(e.Title + " " + e.Kind + " " + e.Tool + " " + e.ID)
	for _, w := range f.words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// timeline returns the newest exchanges the filter lets through, copying
// only those it shows.
func (s *Server) timeline(f timelineFilter) []events.Exchange {
	var match func(*events.Exchange) bool
	if f.active() {
		match = f.match
	}
	return s.log.Latest(timelineLength, match)
}

// handleTimeline is GET /fragments/timeline?q=words&failures=1, which the
// timeline refetches on every change and whenever its filter changes.
func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	f := parseTimelineFilter(r)
	s.render(w, r, http.StatusOK, inspector.Timeline(s.timeline(f), f.active()))
}
