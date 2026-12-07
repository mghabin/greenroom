package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/devcert"
)

// upTLS runs greenroom up with args until it prints its banner, and
// returns the URL it serves at, what it wrote to standard error, and a
// function that stops it.
func upTLS(t *testing.T, args ...string) (base, stderr string, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var out, errb syncBuffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, append([]string{"up", "--addr", "127.0.0.1:0"}, args...), &out, &errb) }()
	for deadline := time.Now().Add(10 * time.Second); base == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if i := strings.Index(out.String(), "running at "); i >= 0 {
			if line, _, ok := strings.Cut(out.String()[i+len("running at "):], "\n"); ok {
				base = line
			}
		}
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("greenroom up did not stop")
			}
		})
	}
	if base == "" {
		stop()
		t.Fatalf("no banner; stderr:\n%s", errb.String())
	}
	return base, errb.String(), stop
}

// CMP-04: greenroom up --tls serves HTTPS with a certificate from the
// development CA, made once and reused.
func TestUpTLS(t *testing.T) {
	keyPath, _ := keyFile(t)
	dir := t.TempDir()
	base, stderr, stop := upTLS(t, "--key", keyPath, "--tls", "--tls-ca-dir", dir)
	defer stop()
	caPath := filepath.Join(dir, devcert.CertFile)
	if !strings.HasPrefix(base, "https://localhost:") || !strings.Contains(stderr, "Made Greenroom's development CA") || !strings.Contains(stderr, caPath) {
		t.Fatalf("banner %s; stderr:\n%s", base, stderr)
	}

	// A client that trusts the CA file it was told about, and nothing else.
	pem, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("the CA file holds no certificate")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz over HTTPS: %d", resp.StatusCode)
	}
	resp, err = client.Get(base + "/api/registration")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	stop()

	// The second run reuses the CA, which the tool already trusts.
	_, stderr, stop2 := upTLS(t, "--key", keyPath, "--tls", "--tls-ca-dir", dir)
	stop2()
	if strings.Contains(stderr, "Made Greenroom's development CA") || !strings.Contains(stderr, "Serving HTTPS with Greenroom's development CA") {
		t.Fatalf("second run's stderr:\n%s", stderr)
	}
}

func TestUpTLSMistakes(t *testing.T) {
	keyPath, _ := keyFile(t)
	dir := t.TempDir()
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"cert without key": {[]string{"--tls-cert", "cert.pem"}, "--tls-cert and --tls-key go together"},
		"http issuer":      {[]string{"--tls", "--issuer", "http://localhost:7357"}, "starts with http://, but Greenroom serves HTTPS"},
		"real domain":      {[]string{"--tls", "--allow-host", "lms.school.edu"}, "cannot vouch for lms.school.edu"},
		"missing files":    {[]string{"--tls-cert", "nope.pem", "--tls-key", "nope-key.pem"}, "--tls-cert nope.pem"},
	} {
		code, _, errb := runCmd(append([]string{"up", "--addr", "127.0.0.1:0", "--key", keyPath, "--tls-ca-dir", dir}, c.args...)...)
		if code != exitUsage || !strings.Contains(errb, c.want) {
			t.Errorf("%s: exit code %d, stderr %q; want %d and %q", name, code, errb, exitUsage, c.want)
		}
	}
}
