package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

func runCmd(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestVersionAndUsage(t *testing.T) {
	if code, out, _ := runCmd("version"); code != 0 || !strings.HasPrefix(out, "greenroom ") {
		t.Fatalf("version: code %d, out %q", code, out)
	}
	if code, _, errb := runCmd("nope"); code != exitUsage || !strings.Contains(errb, "unknown command") {
		t.Fatalf("unknown command: code %d, stderr %q", code, errb)
	}
	if code, _, errb := runCmd("up", "extra"); code != exitUsage || !strings.Contains(errb, "unexpected argument") {
		t.Fatalf("stray argument: code %d, stderr %q", code, errb)
	}
}

func TestUpRejectsInvalidScenario(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("tools:\n  - name: t\n    login_url: nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errb := runCmd("up", "--scenario", path)
	if code != exitUsage || !strings.Contains(errb, path+":3:") || !strings.Contains(errb, "fix:") {
		t.Fatalf("code %d, stderr:\n%s", code, errb)
	}
	code, _, errb = runCmd("up", "--tool-login-url", "not-a-url")
	if code != exitUsage || !strings.Contains(errb, "tools[0].login_url") {
		t.Fatalf("bad override: code %d, stderr:\n%s", code, errb)
	}
}

func TestUpRejectsBadRunFlags(t *testing.T) {
	cases := map[string]struct {
		args []string
		want string
	}{
		"clock":       {[]string{"--clock", "yesterday"}, "RFC 3339"},
		"seed":        {[]string{"--seed", "abc"}, "whole number"},
		"missing key": {[]string{"--key", filepath.Join(t.TempDir(), "nope.pem")}, "read key"},
	}
	for name, c := range cases {
		code, _, errb := runCmd(append([]string{"up", "--addr", "127.0.0.1:0"}, c.args...)...)
		if code != exitUsage || !strings.Contains(errb, c.want) {
			t.Errorf("%s: code %d, stderr %q", name, code, errb)
		}
	}
}

func TestInit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "greenroom.yaml")
	args := []string{"init", "--out", path, "--login-url", "http://localhost:5000/login", "--launch-url", "http://localhost:5000/launch"}
	if code, out, errb := runCmd(args...); code != 0 || !strings.Contains(out, "greenroom up --scenario") {
		t.Fatalf("init: code %d, out %q, stderr %q", code, out, errb)
	}
	s, err := scenario.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Tools[0].LoginURL != "http://localhost:5000/login" {
		t.Fatalf("unexpected tool: %+v", s.Tools[0])
	}
	if code, _, errb := runCmd(args...); code != exitUsage || !strings.Contains(errb, "already exists") {
		t.Fatalf("second init: code %d, stderr %q", code, errb)
	}
	if code, _, _ := runCmd(append(args, "--force")...); code != 0 {
		t.Fatalf("init --force: code %d", code)
	}
	if code, _, errb := runCmd("init"); code != exitUsage || !strings.Contains(errb, "required") {
		t.Fatalf("init without URLs: code %d, stderr %q", code, errb)
	}
	if code, out, _ := runCmd("init", "--out", "-", "--login-url", "http://a/login", "--launch-url", "http://a/launch"); code != 0 || !strings.Contains(out, "tools:") {
		t.Fatalf("init to stdout: code %d, out %q", code, out)
	}
}

func TestUpServesDemoAndStops(t *testing.T) {
	// A key file makes start-up skip key generation.
	k, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "key.pem")
	pemData := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k.Private)})
	if err := os.WriteFile(keyFile, pemData, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errb syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"up", "--addr", "127.0.0.1:0", "--key", keyFile, "--seed", "1", "--clock", "2026-12-01T09:00:00Z"}, &out, &errb)
	}()

	// The banner prints the issuer, which carries the chosen port.
	var base string
	deadline := time.Now().Add(10 * time.Second)
	for base == "" && time.Now().Before(deadline) {
		if i := strings.Index(out.String(), "running at "); i >= 0 {
			line := out.String()[i+len("running at "):]
			if j := strings.IndexByte(line, '\n'); j > 0 {
				base = line[:j]
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if base == "" {
		t.Fatalf("no banner; stderr: %s", errb.String())
	}
	if !strings.Contains(out.String(), "Greenroom Academy") {
		t.Fatalf("banner does not name the demo:\n%s", out.String())
	}
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz: status %d", resp.StatusCode)
	}

	// The server signs with the key from the file.
	resp, err = http.Get(base + "/.well-known/jwks.json")
	if err != nil {
		t.Fatal(err)
	}
	var set keys.Set
	err = json.NewDecoder(resp.Body).Decode(&set)
	resp.Body.Close()
	if err != nil || len(set.Keys) != 1 || set.Keys[0].Kid != k.ID {
		t.Fatalf("JWKS: %v %+v, want kid %s", err, set, k.ID)
	}

	// An open event stream must not hold up shutdown (REL-04).
	events, err := http.Get(base + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	streamDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, events.Body)
		events.Body.Close()
		close(streamDone)
	}()

	cancel()
	select {
	case <-streamDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream stayed open after shutdown")
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code %d; stderr: %s", code, errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}
