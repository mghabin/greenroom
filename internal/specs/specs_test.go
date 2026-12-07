package specs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// serve publishes body at a test URL, and counts the downloads.
func serve(t *testing.T, body string) (Spec, *atomic.Int32) {
	t.Helper()
	var downloads atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openapi.yaml" {
			http.NotFound(w, r)
			return
		}
		downloads.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	sum := sha256.Sum256([]byte(body))
	return Spec{Title: "the test description", File: "test.yaml", URL: ts.URL + "/openapi.yaml", SHA256: hex.EncodeToString(sum[:])}, &downloads
}

// A description is downloaded once, kept only when it is the pinned one,
// and loaded only after its hash is checked.
func TestFetchAndLoad(t *testing.T) {
	s, downloads := serve(t, "openapi: 3.0.0\n")
	dir := t.TempDir()
	if _, err := s.Load(dir); !errors.Is(err, ErrMissing) {
		t.Fatalf("before the download: %v", err)
	}
	for i, want := range []bool{true, false} {
		got, err := s.Fetch(context.Background(), http.DefaultClient, dir)
		if err != nil || got != want {
			t.Fatalf("fetch %d: downloaded %v, %v", i, got, err)
		}
	}
	if n := downloads.Load(); n != 1 {
		t.Errorf("%d downloads, want 1: the second fetch finds the pinned file", n)
	}
	if data, err := s.Load(dir); err != nil || string(data) != "openapi: 3.0.0\n" {
		t.Fatalf("load: %q, %v", data, err)
	}

	// A file someone changed is refused, and fetched again.
	path := filepath.Join(dir, s.File)
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(dir); !errors.Is(err, ErrMismatch) {
		t.Errorf("a changed file: %v", err)
	}
	if got, err := s.Fetch(context.Background(), http.DefaultClient, dir); err != nil || !got {
		t.Errorf("fetching over a changed file: %v, %v", got, err)
	}
}

// A download that is not the pinned description, or that fails, leaves no
// file behind.
func TestFetchRefuses(t *testing.T) {
	s, _ := serve(t, "openapi: 3.1.0\n")
	s.SHA256 = strings.Repeat("0", 64)
	dir := t.TempDir()
	if _, err := s.Fetch(context.Background(), http.DefaultClient, dir); !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "1EdTech may have published a new version") {
		t.Errorf("a new version: %v", err)
	}
	missing := s
	missing.URL = strings.Replace(s.URL, "/openapi.yaml", "/gone.yaml", 1)
	if _, err := missing.Fetch(context.Background(), http.DefaultClient, dir); err == nil || !strings.Contains(err.Error(), "status 404") {
		t.Errorf("a missing file: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

// Every pinned description has what a fetch needs.
func TestPins(t *testing.T) {
	for _, s := range All {
		if s.Title == "" || s.File == "" || !strings.HasPrefix(s.URL, "https://") || len(s.SHA256) != 64 {
			t.Errorf("incomplete: %+v", s)
		}
	}
}
