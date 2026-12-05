package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// keepAlive is how often an idle event stream sends a comment, so proxies
// and browsers keep the connection open.
const keepAlive = 15 * time.Second

// handleEvents is GET /api/events: a server-sent events stream with one
// "exchange" event, carrying the exchange as JSON, each time an exchange
// starts or gains a step (UI-04). A client that reconnects with
// Last-Event-ID gets what it missed, as long as the log still holds it.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	// The stream outlives the server's write timeout. Errors only mean the
	// writer cannot change its deadline, which is fine without one.
	_ = rc.SetWriteDeadline(time.Time{})

	last := s.log.Seq()
	if id, err := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && id <= last {
		last = id
	}
	signals, cancel := s.log.Subscribe()
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, "retry: 1000\n\n"); err != nil {
		return
	}
	send := func() bool {
		for _, e := range s.log.Since(last) {
			data, err := json.Marshal(e)
			if err != nil {
				return false
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: exchange\ndata: %s\n\n", e.Seq, data); err != nil {
				return false
			}
			last = e.Seq
		}
		return rc.Flush() == nil
	}
	if !send() {
		return
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-signals:
			if !ok || !send() {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}
