package httpserver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/clock"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/httpserver"
)

// readEvents streams server-sent events into a channel, one per event.
func readEvents(t *testing.T, ctx context.Context, rawURL string) (<-chan map[string]string, <-chan struct{}) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || ct != "text/event-stream" {
		t.Fatalf("events: status %d, content type %q", resp.StatusCode, ct)
	}
	out, done := make(chan map[string]string, 64), make(chan struct{})
	go func() {
		defer close(done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		ev := map[string]string{}
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if ev["event"] != "" {
					out <- ev
				}
				ev = map[string]string{}
				continue
			}
			if k, v, ok := strings.Cut(line, ": "); ok && !strings.HasPrefix(line, ":") {
				ev[k] = v
			}
		}
	}()
	return out, done
}

func TestEventStream(t *testing.T) {
	e := start(t, "get")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evs, done := readEvents(t, ctx, e.platform+"/api/events")

	e.browse(t, "/launch")
	want := e.onlyExchange(t)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-evs:
			var got events.Exchange
			if err := json.Unmarshal([]byte(ev["data"]), &got); err != nil {
				t.Fatalf("event data: %v: %q", err, ev["data"])
			}
			if ev["event"] != "exchange" || got.ID != want.ID || ev["id"] == "" {
				t.Fatalf("unexpected event %v", ev)
			}
			if len(got.Steps) == len(want.Steps) {
				// The final state arrived. Closing the server must end the stream.
				e.srv.Close()
				select {
				case <-done:
					return
				case <-time.After(3 * time.Second):
					t.Fatal("the stream did not end when the server closed")
				}
			}
		case <-deadline:
			t.Fatal("no event with the finished exchange")
		}
	}
}

func TestEventStreamResumes(t *testing.T) {
	e := start(t, "get")
	e.browse(t, "/launch")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.platform+"/api/events", nil)
	req.Header.Set("Last-Event-ID", "0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "data: ") && strings.Contains(sc.Text(), e.onlyExchange(t).ID) {
			return // the missed exchange was replayed
		}
	}
	t.Fatal("Last-Event-ID: 0 did not replay the exchange")
}

func TestInspectorLoadsLiveScript(t *testing.T) {
	e := start(t, "get")
	_, page := e.browse(t, "/")
	if !strings.Contains(page, `<script src="/assets/live.js" defer></script>`) || !strings.Contains(page, `id="exchanges"`) {
		t.Fatal("the inspector does not load live.js or lacks the exchanges container")
	}
	resp, err := http.Get(e.platform + "/assets/live.js")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("live.js: status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// TestReproducible checks CFG-05: the same scenario, key, clock and seed give
// byte-identical messages.
func TestReproducible(t *testing.T) {
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	reToken := regexp.MustCompile(`name="id_token" value="([^"]+)"`)
	run := func() (login, token string) {
		srv, err := httpserver.New(httpserver.Config{
			Issuer: "http://localhost:7357", Scenario: testScenario("http://localhost:3000", "get"),
			Version: "test", Now: clock.Frozen(at), IDs: clock.Seeded(7),
		}, key)
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		h := srv.Handler()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost:7357/launch", nil))
		login = rec.Header().Get("Location")
		lu, err := url.Parse(login)
		if err != nil || login == "" {
			t.Fatalf("login initiation: %q %v", login, err)
		}
		q := url.Values{
			"scope": {"openid"}, "response_type": {"id_token"}, "response_mode": {"form_post"}, "prompt": {"none"},
			"client_id": {"client-1"}, "redirect_uri": {"http://localhost:3000/launch"}, "nonce": {"n-1"}, "state": {"s-1"},
			"login_hint": {lu.Query().Get("login_hint")}, "lti_message_hint": {lu.Query().Get("lti_message_hint")},
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost:7357/auth?"+q.Encode(), nil))
		m := reToken.FindStringSubmatch(rec.Body.String())
		if m == nil {
			t.Fatalf("no ID token: %d %s", rec.Code, rec.Body.String())
		}
		return login, html.UnescapeString(m[1])
	}
	l1, t1 := run()
	l2, t2 := run()
	if l1 != l2 || t1 != t2 {
		t.Fatalf("runs differ:\n%s\n%s\n%s\n%s", l1, l2, t1, t2)
	}
	if !strings.Contains(l1, "lti_message_hint=mh_") {
		t.Fatalf("login initiation: %s", l1)
	}
}
