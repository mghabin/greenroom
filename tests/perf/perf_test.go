//go:build perf

// Package perf measures Greenroom against its performance budgets (PERF-01
// to PERF-09, and the scripted half of PERF-10) with the release build. Run
// it with
//
//	go test -tags perf -count=1 -v ./tests/perf
//
// It builds Greenroom with the release flags, unless GREENROOM_BIN names a
// binary. Memory is read from /proc, so the memory budgets are measured on
// Linux only. With PERF_SUMMARY set, each measurement is also appended to
// that file as a row of a Markdown table, for the CI job summary.
//
// PERF-04 is measured by the end-to-end tests, which run every suite against
// the .NET reference tool, and the time to interactive of PERF-05 by the
// browser tests (tests/ui).
package perf

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/testtool"
)

// bin is the Greenroom binary under test.
var bin string

func TestMain(m *testing.M) {
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	bin = os.Getenv("GREENROOM_BIN")
	if bin == "" {
		dir, err := os.MkdirTemp("", "greenroom-perf")
		if err != nil {
			return 0, err
		}
		defer os.RemoveAll(dir)
		bin = filepath.Join(dir, "greenroom")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		build := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", bin, "../../cmd/greenroom")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			return 0, fmt.Errorf("build greenroom: %w\n%s", err, out)
		}
	}
	return m.Run(), nil
}

// PERF-01: greenroom up answers within 150 ms of starting.
func TestStartToReady(t *testing.T) {
	var times []time.Duration
	for range 20 {
		addr := freeAddr(t)
		start := time.Now()
		cmd := exec.Command(bin, "up", "--addr", addr,
			"--tool-login-url", "http://localhost:3000/login", "--tool-launch-url", "http://localhost:3000/launch")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ready, err := waitReady("http://" + addr)
		stop(cmd)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, ready.Sub(start))
	}
	budget(t, "PERF-01", "start to ready, p95 of 20", ms(p95(times)), 150, "ms")
}

// PERF-02: greenroom --help prints within 100 ms.
func TestHelp(t *testing.T) {
	var times []time.Duration
	for range 20 {
		start := time.Now()
		out, err := exec.Command(bin, "--help").CombinedOutput()
		times = append(times, time.Since(start))
		if err != nil || !strings.Contains(string(out), "Usage") {
			t.Fatalf("greenroom --help: %v\n%s", err, out)
		}
	}
	budget(t, "PERF-02", "greenroom --help, p95 of 20", ms(p95(times)), 100, "ms")
}

// PERF-09: the binary is at most 40 MB. The release snapshot job in CI
// measures the container image against its budget of 60 MB.
func TestBinarySize(t *testing.T) {
	fi, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	budget(t, "PERF-09", "binary size", float64(fi.Size())/(1<<20), 40, "MB")
}

// PERF-10, its scripted half: the README's quick start, run as written,
// reaches a first accepted launch well within the five minutes a new user
// has. The commands come from the README, so the test fails when they stop
// working; only the tool's URL and Greenroom's address are the test's own.
// The other half is a person's: the usability test (USE-06).
func TestQuickStart(t *testing.T) {
	cmds := quickStartCommands(t)
	want := []string{"up", "init", "up --scenario greenroom.yaml"}
	if len(cmds) != len(want) {
		t.Fatalf("the README's quick start runs %q; this test follows %q", cmds, want)
	}
	for i, c := range cmds {
		if !strings.HasPrefix(strings.Join(c, " "), want[i]) {
			t.Fatalf("the README's quick start runs %q; this test follows %q", cmds, want)
		}
	}
	dir := t.TempDir()
	start := time.Now()

	// greenroom up: the demo school.
	addr := freeAddr(t)
	demo := exec.Command(bin, append(cmds[0], "--addr", addr)...)
	demo.Dir = dir
	if err := demo.Start(); err != nil {
		t.Fatal(err)
	}
	_, err := waitReady("http://" + addr)
	if err == nil && !bytes.Contains(get(t, "http://"+addr+"/"), []byte("Greenroom Academy")) {
		err = errors.New("the home page does not show Greenroom Academy")
	}
	stop(demo)
	if err != nil {
		t.Fatal("the demo: ", err)
	}

	// greenroom init, for a strict tool where the README's tool would be. It
	// shares Greenroom's host, localhost, so its SameSite state cookie comes
	// back with the launch.
	tts := httptest.NewUnstartedServer(nil)
	_, toolPort, _ := net.SplitHostPort(tts.Listener.Addr().String())
	toolURL := "http://localhost:" + toolPort
	args := slices.Clone(cmds[1])
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "http://localhost:3000", toolURL)
	}
	init := exec.Command(bin, args...)
	init.Dir = dir
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("greenroom %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	written, err := os.ReadFile(filepath.Join(dir, "greenroom.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`(?m)^\s*- name: "?([^"\n]+)"?`).FindSubmatch(written)
	if name == nil {
		t.Fatalf("greenroom.yaml names no tool:\n%s", written)
	}

	// greenroom up --scenario greenroom.yaml, and the first launch, as Run
	// headless makes it.
	// Greenroom's issuer, with no --issuer: localhost and the port it listens on.
	addr = freeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	issuer := "http://localhost:" + port
	tool := testtool.New(testtool.Config{
		Issuer: issuer, ClientID: string(name[1]), DeploymentID: "dep-1",
		AuthURL: issuer + "/auth", JWKSURL: issuer + "/.well-known/jwks.json", LaunchURL: toolURL + "/launch",
	})
	tts.Config.Handler = tool.Handler()
	tts.Start()
	t.Cleanup(tts.Close)
	up := exec.Command(bin, append(cmds[2], "--addr", addr)...)
	up.Dir = dir
	var logs bytes.Buffer
	up.Stdout, up.Stderr = &logs, &logs
	if err := up.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(up) })
	if _, err := waitReady(issuer); err != nil {
		t.Fatal(err, "\n", logs.String())
	}
	resp, err := client.Post(issuer+"/api/launches", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var launched struct{ Verdict, Reason string }
	if err := json.NewDecoder(resp.Body).Decode(&launched); err != nil || launched.Verdict != "accepted" {
		t.Fatalf("the first launch: %d %v %+v\n%s", resp.StatusCode, err, launched, logs.String())
	}
	budget(t, "PERF-10", "scripted quick start, to the first accepted launch", time.Since(start).Seconds(), 300, "s")
}

// quickStartCommands are the greenroom commands of the README's quick start,
// each split into its arguments, without "greenroom".
func quickStartCommands(t *testing.T) [][]string {
	t.Helper()
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(readme), "\n## Quick start\n")
	if ok {
		_, after, ok = strings.Cut(after, "```sh\n")
	}
	block, _, closed := strings.Cut(after, "```")
	if !ok || !closed {
		t.Fatal("README.md has no sh block in its quick start")
	}
	var cmds [][]string
	for _, line := range strings.Split(block, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "greenroom "); ok {
			cmds = append(cmds, strings.Fields(rest))
		}
	}
	return cmds
}

// logCapacity is how many exchanges the event log keeps by default.
const logCapacity = 10000

// TestServing measures one Greenroom as it fills its event log with
// launches from a strict tool: its own time per launch (PERF-03), the
// inspector's size (PERF-05), opening an exchange (PERF-06), searching
// the full log (PERF-07) and memory, idle and full (PERF-08).
func TestServing(t *testing.T) {
	ctx := context.Background()
	addr := freeAddr(t)
	issuer := "http://" + addr

	// The tool shares Greenroom's host, so its SameSite state cookie comes
	// back with the launch.
	tts := httptest.NewUnstartedServer(nil)
	toolURL := "http://" + tts.Listener.Addr().String()
	tool := testtool.New(testtool.Config{
		Issuer: issuer, ClientID: "perf-tool", DeploymentID: "dep-1",
		AuthURL: issuer + "/auth", JWKSURL: issuer + "/.well-known/jwks.json", LaunchURL: toolURL + "/launch",
	})
	tts.Config.Handler = tool.Handler()
	tts.Start()
	t.Cleanup(tts.Close)

	dir := t.TempDir()
	scenario := filepath.Join(dir, "greenroom.yaml")
	if err := os.WriteFile(scenario, []byte(fmt.Sprintf(scenarioYAML, toolURL)), 0o644); err != nil {
		t.Fatal(err)
	}
	logs, err := os.Create(filepath.Join(dir, "greenroom.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	cmd := exec.Command(bin, "up", "--scenario", scenario, "--addr", addr, "--issuer", issuer)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(cmd) })
	if _, err := waitReady(issuer); err != nil {
		t.Fatal(err, "\n", readFile(logs.Name()))
	}

	if runtime.GOOS == "linux" {
		time.Sleep(500 * time.Millisecond)
		budget(t, "PERF-08", "memory when idle", rssMB(t, cmd.Process.Pid), 60, "MB")
	}

	// One transport for every launch, and a new browser profile for each.
	transport := &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 30 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	launchAs := func(user string) (time.Duration, error) {
		a := launch.NewAgent(launch.Options{Transport: transport})
		tr, err := a.Navigate(ctx, http.MethodGet, issuer+"/launch?context=c1&link=l1&user="+user, nil, issuer)
		if err != nil {
			return 0, err
		}
		last := tr.Last()
		if last == nil || last.Status != http.StatusOK || !strings.HasPrefix(last.URL, toolURL+"/launch") {
			return 0, fmt.Errorf("the launch did not end at the tool's launch URL with 200: %+v", last)
		}
		// Greenroom's own time is the time its responses took; the rest is
		// the tool's.
		var own time.Duration
		for _, h := range tr.Hops {
			if strings.HasPrefix(h.URL, issuer+"/") {
				own += h.Duration
			}
		}
		return own, nil
	}

	// The oldest exchange, which the search must find at the far end of a
	// full log.
	if _, err := launchAs("u2"); err != nil {
		t.Fatal(err, "\n", readFile(logs.Name()))
	}
	var own []time.Duration
	for range 200 {
		d, err := launchAs("u1")
		if err != nil {
			t.Fatal(err)
		}
		own = append(own, d)
	}
	budget(t, "PERF-03", "Greenroom's own time per launch, p95 of 200", ms(p95(own)), 5, "ms")

	// Fill the log, with as many launches at a time as there are CPUs.
	var remaining atomic.Int64
	remaining.Store(int64(logCapacity - 1 - len(own)))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var fillErr error
	for range runtime.NumCPU() {
		wg.Go(func() {
			for remaining.Add(-1) >= 0 {
				if _, err := launchAs("u1"); err != nil {
					mu.Lock()
					fillErr = errors.Join(fillErr, err)
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	if fillErr != nil {
		t.Fatal(fillErr)
	}
	if runtime.GOOS == "linux" {
		budget(t, "PERF-08", "memory holding 10,000 launches", rssMB(t, cmd.Process.Pid), 250, "MB")
	}

	page := get(t, issuer+"/")
	budget(t, "PERF-05", "inspector page, with a full timeline", float64(len(page))/1024, 100, "KB")
	js := 0
	for _, path := range []string{"/assets/vendor/htmx.min.js", "/assets/app.js"} {
		js += gzipped(t, get(t, issuer+path))
	}
	budget(t, "PERF-05", "JavaScript, gzipped", float64(js)/1024, 50, "KB")

	id := regexp.MustCompile(`data-id="([^"]+)"`).FindSubmatch(page)
	if id == nil {
		t.Fatalf("no exchange in the timeline:\n%s", page)
	}
	var open []time.Duration
	for range 50 {
		start := time.Now()
		get(t, issuer+"/exchanges/"+string(id[1]))
		open = append(open, time.Since(start))
	}
	budget(t, "PERF-06", "opening an exchange, p95 of 50", ms(p95(open)), 50, "ms")

	var search []time.Duration
	for range 20 {
		start := time.Now()
		found := get(t, issuer+"/fragments/timeline?q=kim+teacher")
		search = append(search, time.Since(start))
		if n := bytes.Count(found, []byte(`data-id="`)); n != 1 {
			t.Fatalf("the search found %d exchanges, want the one launch as Kim Teacher:\n%s", n, found)
		}
	}
	budget(t, "PERF-07", "search across 10,000 exchanges, p95 of 20", ms(p95(search)), 100, "ms")
}

// scenarioYAML is the scenario TestServing runs, with the tool's URL.
const scenarioYAML = `platform:
  name: Greenroom performance
tools:
  - name: perf-tool
    client_id: perf-tool
    login_url: %[1]s/login
    target_link_uri: %[1]s/launch
    deployments: [dep-1]
contexts:
  - id: c1
    title: Course One
    links:
      - { id: l1, title: "Week 1" }
users:
  - { id: u1, name: Pat Learner }
  - { id: u2, name: Kim Teacher }
memberships:
  - { context: c1, user: u1, roles: [Learner] }
  - { context: c1, user: u2, roles: [Instructor] }
`

// budget records a measurement against its budget, and fails the test when
// it is over.
func budget(t *testing.T, id, what string, got, limit float64, unit string) {
	t.Helper()
	verdict := "within"
	if got > limit {
		verdict = "over"
		t.Errorf("%s %s: %.1f %s, over the budget of %g %s", id, what, got, unit, limit, unit)
	} else {
		t.Logf("%s %s: %.1f %s, within the budget of %g %s", id, what, got, unit, limit, unit)
	}
	path := os.Getenv("PERF_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "| %s | %s | %.1f %s | %g %s | %s |\n", id, what, got, unit, limit, unit, verdict); err != nil {
		t.Fatal(err)
	}
}

// p95 is the 95th percentile, nearest rank.
func p95(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[int(math.Ceil(0.95*float64(len(s))))-1]
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// freeAddr returns a loopback address with a port nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// waitReady polls /healthz until Greenroom answers, and returns when it did.
func waitReady(base string) (time.Time, error) {
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/healthz")
		if err == nil {
			ready := time.Now()
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return ready, nil
			}
		}
		time.Sleep(time.Millisecond)
	}
	return time.Time{}, fmt.Errorf("%s/healthz did not answer within 10 s", base)
}

func stop(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

var client = &http.Client{Timeout: 30 * time.Second}

// get returns the body of a GET that must answer 200.
func get(t *testing.T, rawURL string) []byte {
	t.Helper()
	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", rawURL, resp.StatusCode, body)
	}
	return body
}

// gzipped is the size of b gzipped at the default level, as a server would.
func gzipped(t *testing.T, b []byte) int {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Len()
}

// rssMB is a process's resident memory, from /proc.
func rssMB(t *testing.T, pid int) float64 {
	t.Helper()
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`VmRSS:\s+(\d+) kB`).FindSubmatch(status)
	if m == nil {
		t.Fatalf("no VmRSS in /proc/%d/status", pid)
	}
	kb, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return float64(kb) / 1024
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
