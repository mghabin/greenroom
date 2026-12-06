package httpserver_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/httpserver"
)

// A Greenroom whose signing key is still being made serves at once; what
// publishes the key, or signs with it, waits for it (PERF-01).
func TestKeyPending(t *testing.T) {
	if _, err := httpserver.NewKeyPending(httpserver.Config{}, nil); err == nil {
		t.Error("no key source: no error")
	}

	want := sharedKey(t)
	made := make(chan struct{})
	key := sync.OnceValues(func() (*keys.Key, error) {
		<-made
		return want, nil
	})
	srv, err := httpserver.NewKeyPending(httpserver.Config{Issuer: "http://127.0.0.1:7357", Scenario: testScenario("http://127.0.0.1:3000", "get")}, key)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)

	if resp, _ := get(t, ts.URL+"/healthz", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz before the key is made: %d", resp.StatusCode)
	}
	published := make(chan string, 1)
	go func() {
		resp, err := http.Get(ts.URL + "/.well-known/jwks.json")
		if err != nil {
			published <- err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		published <- string(b)
	}()
	select {
	case body := <-published:
		t.Fatalf("the key set was published before the key was made: %s", body)
	case <-time.After(100 * time.Millisecond):
	}
	close(made)
	if body := <-published; !strings.Contains(body, `"kid": "`+want.ID+`"`) {
		t.Errorf("the key set once the key is made: %s", body)
	}
}
