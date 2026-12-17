package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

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
	if code, out, _ := runCmd("--version"); code != 0 || out != "greenroom dev\n" {
		t.Fatalf("--version: code %d, out %q", code, out)
	}
	code, out, _ := runCmd("version", "--json")
	var v struct{ Version, Go string }
	if err := json.Unmarshal([]byte(out), &v); code != 0 || err != nil || v.Version != "dev" || !strings.HasPrefix(v.Go, "go") {
		t.Fatalf("version --json: code %d, %v, out %q", code, err, out)
	}
	if code, _, errb := runCmd("nope"); code != exitUsage || !strings.Contains(errb, "unknown command") {
		t.Fatalf("unknown command: code %d, stderr %q", code, errb)
	}
	if code, _, errb := runCmd("up", "extra"); code != exitUsage || !strings.Contains(errb, "unexpected argument") {
		t.Fatalf("stray argument: code %d, stderr %q", code, errb)
	}
	// With no command, Greenroom shows its help.
	if code, out, _ := runCmd(); code != 0 || !strings.Contains(out, "Available Commands:") || !strings.Contains(out, "greenroom up") {
		t.Fatalf("no command: code %d, out %q", code, out)
	}
}

func TestDidYouMean(t *testing.T) {
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"upp"}, []string{`unknown command "upp"`, "Did you mean this?\n\tup\n", "Run 'greenroom --help' for usage."}},
		{[]string{"up", "--scenaro", "x.yaml"}, []string{"unknown flag: --scenaro", "Did you mean this?\n\t--scenario\n", "Run 'greenroom up --help' for usage."}},
		{[]string{"up", "-scenario", "x.yaml"}, []string{"Did you mean this?\n\t--scenario\n"}},
		{[]string{"init", "--login-url=http://a/login", "--lanch-url", "http://a/launch"}, []string{"\t--launch-url\n"}},
		{[]string{"init", "--jsn"}, []string{"\t--json\n"}}, // inherited flags count too
	}
	for _, c := range cases {
		code, _, errb := runCmd(c.args...)
		if code != exitUsage {
			t.Errorf("%v: code %d, want %d", c.args, code, exitUsage)
		}
		for _, w := range c.want {
			if !strings.Contains(errb, w) {
				t.Errorf("%v: stderr does not contain %q:\n%s", c.args, w, errb)
			}
		}
	}
	if _, _, errb := runCmd("up", "--zzz"); strings.Contains(errb, "Did you mean") {
		t.Errorf("a flag like no other got a suggestion:\n%s", errb)
	}
}

// Every command's help shows a runnable example (CLI-02).
func TestHelpHasExamples(t *testing.T) {
	root := newRoot(&app{stdout: io.Discard, stderr: io.Discard})
	for _, c := range append([]*cobra.Command{root}, root.Commands()...) {
		if c != root && !c.IsAvailableCommand() {
			continue
		}
		if !strings.Contains(c.Example, c.CommandPath()) {
			t.Errorf("%s: its help has no example that runs it", c.CommandPath())
		}
		args := append(strings.Fields(strings.TrimPrefix(c.CommandPath(), "greenroom")), "--help")
		code, out, _ := runCmd(args...)
		if code != 0 || !strings.Contains(out, "Examples:") || !strings.Contains(out, c.Long) {
			t.Errorf("%v: code %d, out:\n%s", args, code, out)
		}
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
		"clock":      {[]string{"--clock", "yesterday"}, "RFC 3339"},
		"seed":       {[]string{"--seed", "abc"}, "whole number"},
		"key folder": {[]string{"--key", filepath.Join(t.TempDir(), "no-such-folder", "key.pem")}, "create key"},
		"not a key":  {[]string{"--key", "main_test.go"}, "no PEM block"},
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
	if code, _, errb := runCmd("init", "--out", "-", "--json", "--login-url", "http://a/login", "--launch-url", "http://a/launch"); code != exitUsage || !strings.Contains(errb, "Choose one") {
		t.Fatalf("init --out - --json: code %d, stderr %q", code, errb)
	}
	other := filepath.Join(dir, "other.yaml")
	code, out, errb := runCmd("init", "--json", "--out", other, "--login-url", "http://a/login", "--launch-url", "http://a/launch")
	var res struct{ File string }
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || res.File != other {
		t.Fatalf("init --json: code %d, %v, out %q, stderr %q", code, err, out, errb)
	}
	missing := filepath.Join(dir, "missing", "g.yaml")
	if code, _, errb := runCmd("init", "--out", missing, "--login-url", "http://a/login", "--launch-url", "http://a/launch"); code != exitEnvironment || errb == "" {
		t.Fatalf("init into a missing directory: code %d, stderr %q", code, errb)
	}
}

// keyFile writes a new signing key to a file. A key file makes start-up
// skip key generation.
func keyFile(t *testing.T) (string, *keys.Key) {
	t.Helper()
	k, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.pem")
	pemData := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k.Private)})
	if err := os.WriteFile(path, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, k
}

func TestUpJSON(t *testing.T) {
	keyPath, _ := keyFile(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errb syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"up", "--json", "--addr", "127.0.0.1:0", "--key", keyPath}, &out, &errb)
	}()
	var line string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if i := strings.IndexByte(out.String(), '\n'); i > 0 {
			line = out.String()[:i]
			break
		}
	}
	var ready struct {
		URL           string
		Scenario      string
		Registrations []struct {
			Tool     string `json:"tool"`
			ClientID string `json:"client_id"`
			JWKSURL  string `json:"jwks_url"`
		}
	}
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatalf("ready line %q: %v; stderr: %s", line, err, errb.String())
	}
	if !strings.HasPrefix(ready.URL, "http://localhost:") || ready.Scenario != scenario.DemoName ||
		len(ready.Registrations) == 0 || ready.Registrations[0].JWKSURL != ready.URL+"/.well-known/jwks.json" {
		t.Fatalf("ready line: %+v", ready)
	}
	resp, err := http.Get(ready.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cancel()
	select {
	case code := <-done:
		if code != 0 || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("exit code %d; stdout must hold only the ready line: %q", code, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestUpPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	keyPath, _ := keyFile(t)
	code, _, errb := runCmd("up", "--addr", ln.Addr().String(), "--key", keyPath)
	if code != exitEnvironment || !strings.Contains(errb, "cannot listen on") || !strings.Contains(errb, "--addr") {
		t.Fatalf("code %d, stderr %q", code, errb)
	}
	// greenroom test says to stop greenroom up, since another address
	// changes the issuer the tool trusts.
	code, _, errb = runCmd("test", "--addr", ln.Addr().String(), "--key", keyPath, "--tool-login-url", "http://127.0.0.1:9/login", "--tool-launch-url", "http://127.0.0.1:9/launch")
	if code != exitEnvironment || !strings.Contains(errb, "If greenroom up is running there, stop it") || !strings.Contains(errb, "changes the issuer") {
		t.Fatalf("test: code %d, stderr %q", code, errb)
	}
}

// --key names a file that is not there: Greenroom makes the key, writes it
// there and says so, and the next run signs with the same key (KEY-01).
func TestKeyFileMadeOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "greenroom-key.pem")
	kid := func() (string, string) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out, errb syncBuffer
		done := make(chan int, 1)
		go func() {
			done <- run(ctx, []string{"up", "--json", "--addr", "127.0.0.1:0", "--key", path}, &out, &errb)
		}()
		var ready struct{ URL string }
		for deadline := time.Now().Add(10 * time.Second); ready.URL == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if line, _, ok := strings.Cut(out.String(), "\n"); ok {
				if err := json.Unmarshal([]byte(line), &ready); err != nil {
					t.Fatalf("ready line %q: %v", line, err)
				}
			}
		}
		if ready.URL == "" {
			t.Fatalf("not ready; stderr: %s", errb.String())
		}
		resp, err := http.Get(ready.URL + "/.well-known/jwks.json")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var set struct{ Keys []struct{ Kid string } }
		if err := json.NewDecoder(resp.Body).Decode(&set); err != nil || len(set.Keys) != 1 {
			t.Fatalf("key set: %v %+v", err, set)
		}
		cancel()
		<-done
		return set.Keys[0].Kid, errb.String()
	}
	first, errb := kid()
	if !strings.Contains(errb, "Made a signing key and wrote it to "+path) {
		t.Fatalf("first run's stderr: %q", errb)
	}
	second, errb := kid()
	if second != first || strings.Contains(errb, "Made a signing key") {
		t.Fatalf("second run: kid %s, want %s; stderr %q", second, first, errb)
	}
}

// SAFE-01: Greenroom listens on loopback unless --addr says otherwise, and
// says so when it does.
func TestUpWarnsBeyondLoopback(t *testing.T) {
	up, _, _ := newRoot(&app{stdout: io.Discard, stderr: io.Discard}).Find([]string{"up"})
	if def := up.Flags().Lookup("addr").DefValue; def != "127.0.0.1:7357" {
		t.Errorf("--addr defaults to %s, want loopback", def)
	}
	keyPath, _ := keyFile(t)
	for addr, warns := range map[string]bool{"127.0.0.1:0": false, "localhost:0": false, "0.0.0.0:0": true, ":0": true} {
		ctx, cancel := context.WithCancel(context.Background())
		var out, errb syncBuffer
		done := make(chan int, 1)
		go func() { done <- run(ctx, []string{"up", "--addr", addr, "--key", keyPath}, &out, &errb) }()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "running at ") && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		select {
		case code := <-done:
			if code != exitOK {
				t.Errorf("--addr %s: exit code %d; stderr %q", addr, code, errb.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("--addr %s: the server did not stop", addr)
		}
		if got := strings.Contains(errb.String(), "which other machines may reach"); got != warns {
			t.Errorf("--addr %s: warned %v, want %v; stderr %q", addr, got, warns, errb.String())
		}
	}
}

func TestUpServesDemoAndStops(t *testing.T) {
	keyPath, k := keyFile(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errb syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"up", "--addr", "127.0.0.1:0", "--key", keyPath, "--seed", "1", "--clock", "2026-12-01T09:00:00Z"}, &out, &errb)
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
