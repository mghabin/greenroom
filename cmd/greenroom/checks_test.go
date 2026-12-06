package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/testtool"
)

// toolEnv is Greenroom's own strict test tool, running, and a scenario
// file for it.
type toolEnv struct {
	scenario string // scenario file
	addr     string // where Greenroom must listen
	key      string // signing key file
	toolURL  string
}

// freeAddr returns a loopback address with a free port. The tool must know
// Greenroom's address before it starts, to fetch Greenroom's keys.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// writeScenario writes a starter scenario for a tool at toolURL.
func writeScenario(t *testing.T, toolURL string) string {
	t.Helper()
	return writeStarterScenario(t, scenario.StarterOptions{ToolName: "my-tool", LoginURL: toolURL + "/login", LaunchURL: toolURL + "/launch"})
}

// writeStarterScenario writes a starter scenario made with the options.
func writeStarterScenario(t *testing.T, o scenario.StarterOptions) string {
	t.Helper()
	data, err := scenario.Starter(o)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "greenroom.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// toolKeys is the test tool's own signing key, made once: RSA keys are slow to make.
var toolKeys struct {
	once sync.Once
	key  *keys.Key
	err  error
}

func startTool(t *testing.T, flaws ...testtool.Flaw) toolEnv {
	t.Helper()
	return startToolEnv(t, false, flaws...)
}

// startToolEnv starts the strict test tool. With deepLinking, its scenario
// gives it a deep_linking_url and a jwks_url, and it answers deep linking
// requests signed with its own key, so every check can run.
func startToolEnv(t *testing.T, deepLinking bool, flaws ...testtool.Flaw) toolEnv {
	t.Helper()
	// Outside GitHub Actions, unless a test says otherwise.
	t.Setenv("GITHUB_ACTIONS", "false")
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	addr := freeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	issuer := "http://localhost:" + port
	ts := httptest.NewUnstartedServer(nil)
	// The tool is on localhost too, so the launch's form post is same-site
	// and the tool's SameSite=Lax state cookie comes with it.
	toolURL := strings.Replace("http://"+ts.Listener.Addr().String(), "127.0.0.1", "localhost", 1)
	cfg := testtool.Config{
		Issuer: issuer, ClientID: "my-tool", DeploymentID: "dep-1",
		AuthURL: issuer + "/auth", JWKSURL: issuer + "/.well-known/jwks.json", LaunchURL: toolURL + "/launch",
		Flaws: flaws,
	}
	opts := scenario.StarterOptions{ToolName: "my-tool", LoginURL: toolURL + "/login", LaunchURL: toolURL + "/launch"}
	if deepLinking {
		toolKeys.once.Do(func() { toolKeys.key, toolKeys.err = keys.Generate() })
		if toolKeys.err != nil {
			t.Fatal(toolKeys.err)
		}
		cfg.Key = toolKeys.key
		opts.DeepLinkingURL, opts.JWKSURL = toolURL+"/deep-link", toolURL+"/jwks"
	}
	tool := testtool.New(cfg)
	ts.Config.Handler = tool.Handler()
	ts.Start()
	t.Cleanup(ts.Close)
	key, _ := keyFile(t)
	return toolEnv{scenario: writeStarterScenario(t, opts), addr: addr, key: key, toolURL: toolURL}
}

func (e toolEnv) test(extra ...string) (code int, stdout, stderr string) {
	return runCmd(append([]string{"test", "--scenario", e.scenario, "--addr", e.addr, "--key", e.key}, extra...)...)
}

func TestTestPasses(t *testing.T) {
	e := startToolEnv(t, true)
	junit := filepath.Join(t.TempDir(), "reports", "greenroom.xml")
	code, out, errb := e.test("--junit", junit)
	total := len(checks.All())
	if code != exitOK {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, want := range []string{
		"Greenroom dev · scenario " + e.scenario + " · tool my-tool (" + e.toolURL + "/login)\n\n",
		"  ✓ CORE-01  accepts an instructor resource-link launch  ",
		"  ✓ SEC-17   ",
		// The starter scenario has no actions, so the services suite is skipped.
		fmt.Sprintf("%d checks · %d passed · 0 failed · 0 inconclusive · 6 skipped · ", total, total-6),
		"  - SVC-01   requests tokens with a valid client assertion  ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(junit)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil || doc.Tests != total || doc.Failures != 0 {
		t.Errorf("JUnit report: %v %+v\n%s", err, doc, data)
	}
}

func TestTestFailsOnAFlaw(t *testing.T) {
	e := startTool(t, testtool.AllowAlgNone)
	code, out, errb := e.test("--suite", "security")
	if code != exitFailed {
		t.Fatalf("code %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitFailed, out, errb)
	}
	for _, want := range []string{
		"  ✓ CORE-01  accepts an instructor resource-link launch (control)  ", // added as the positive control
		"  ✗ SEC-02   rejects an unsigned token (alg: none)  ",
		"expected  rejected\n",
		"got       accepted",
		"more      greenroom explain SEC-02\n",
		"18 checks · 17 passed · 1 failed · 0 inconclusive · ", // the control and SEC-01 to SEC-17
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}
}

// A scenario's baseline turns a failure it expects into an expected one
// that passes the run, until the entry's day ends (CHK-06).
func TestTestBaseline(t *testing.T) {
	e := startTool(t, testtool.AllowAlgNone)
	starter, err := os.ReadFile(e.scenario)
	if err != nil {
		t.Fatal(err)
	}
	baseline := func(check, until string) {
		t.Helper()
		entry := fmt.Sprintf("\nbaseline:\n  - check: %s\n    reason: Our JWT library's alg none setting is fixed next sprint.\n    until: %s\n", check, until)
		if err := os.WriteFile(e.scenario, append(starter, entry...), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	baseline("SEC-02", "2099-12-31")
	code, out, errb := e.test("--check", "SEC-02")
	if code != exitOK {
		t.Fatalf("an expected failure: code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, want := range []string{
		"  ~ SEC-02 ", "Expected to fail until 2099-12-31: Our JWT library's alg none setting is fixed next sprint.",
		"2 checks · 1 passed · 0 failed · 0 inconclusive · 1 expected failure · ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}

	baseline("SEC-02", "2020-01-31")
	if code, out, errb := e.test("--check", "SEC-02"); code != exitFailed || !strings.Contains(out, "ran out on 2020-01-31") {
		t.Errorf("a lapsed entry: code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}

	baseline("SEC-2", "2099-12-31")
	if code, _, errb := e.test("--check", "SEC-02"); code != exitUsage || !strings.Contains(errb, "baseline[0].check: there is no check \"SEC-2\". Did you mean SEC-02?") {
		t.Errorf("a misspelt check: code %d, stderr %q", code, errb)
	}
}

// --html writes the run as one self-contained page, with every step of the
// launches of each check that did not pass (UI-07).
func TestTestHTML(t *testing.T) {
	e := startTool(t, testtool.AllowAlgNone)
	path := filepath.Join(t.TempDir(), "reports", "greenroom.html")
	if code, out, errb := e.test("--check", "SEC-02", "--html", path); code != exitFailed {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{
		"<h1>Checks against my-tool</h1>", "2 checks · 1 passed · 1 failed · ", `<section class="card" id="SEC-02"`,
		"Built for check SEC-02 with one change: alg set to none", "Tool response",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the report lacks %q", want)
		}
	}
	if strings.Contains(page, "<script") || strings.Contains(page, `id="CORE-01"`) {
		t.Error("the report has a script, or details for a check that passed")
	}
}

func TestTestJSON(t *testing.T) {
	e := startTool(t)
	code, out, errb := e.test("--json", "--check", "sec2")
	var doc struct {
		Format  string `json:"format"`
		OK      bool   `json:"ok"`
		Results []struct {
			ID      string `json:"id"`
			Status  string `json:"status"`
			Control bool   `json:"control"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK {
		t.Fatalf("code %d, %v\nstdout:\n%s\nstderr:\n%s", code, err, out, errb)
	}
	if doc.Format != "greenroom.report" || !doc.OK || len(doc.Results) != 2 ||
		doc.Results[0].ID != "CORE-01" || !doc.Results[0].Control || doc.Results[1].ID != "SEC-02" || doc.Results[1].Status != "passed" {
		t.Errorf("report: %+v", doc)
	}
}

func TestTestGitHub(t *testing.T) {
	e := startTool(t, testtool.AllowAlgNone)
	summary := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	code, out, _ := e.test("--check", "SEC-02")
	if code != exitFailed || !strings.Contains(out, "\n::error title=SEC-02 rejects an unsigned token (alg%3A none)::expected: rejected%0A") {
		t.Fatalf("code %d, stdout:\n%s", code, out)
	}
	data, err := os.ReadFile(summary)
	if err != nil || !strings.Contains(string(data), "### Greenroom: 1 check did not pass") {
		t.Fatalf("job summary: %v\n%s", err, data)
	}
	// --github=false turns it off, in GitHub Actions too.
	if _, out, _ := e.test("--check", "SEC-02", "--github=false"); strings.Contains(out, "::error") {
		t.Errorf("annotations with --github=false:\n%s", out)
	}
}

func TestTestToolUnreachable(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false")
	key, _ := keyFile(t)
	down := "http://localhost:" + strings.Split(freeAddr(t), ":")[1] // nothing listens there
	code, out, errb := runCmd("test", "--scenario", writeScenario(t, down), "--addr", freeAddr(t), "--key", key)
	if code != exitEnvironment {
		t.Fatalf("code %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitEnvironment, out, errb)
	}
	for _, want := range []string{"  ✗ CORE-01  ", "error     could not reach GET " + down + "/login", " skipped · 1 error · "} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}
}

func TestTestUsageErrors(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false")
	two := writeScenario(t, "http://localhost:3000")
	data, err := os.ReadFile(two)
	if err != nil {
		t.Fatal(err)
	}
	second := "  - { name: other-tool, login_url: http://localhost:3001/login, target_link_uri: http://localhost:3001/launch }\n\ncontexts:"
	if err := os.WriteFile(two, []byte(strings.Replace(string(data), "\ncontexts:", "\n"+second, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--check", "SEC-99"}, `there is no check "SEC-99". Did you mean SEC-09?`},
		{[]string{"--skip", "nope"}, `there is no check "nope"`},
		{[]string{"--suite", "fast"}, `there is no suite "fast"`},
		{[]string{"--check", "CORE-02", "--skip", "core-2"}, "nothing to run"},
		{[]string{"--tool", "my-tol"}, `the scenario has no tool "my-tol". Did you mean "my-tool"?`},
		{[]string{"--scenario", two}, "the scenario has 2 tools: my-tool, other-tool. Choose one with --tool."},
	}
	for _, c := range cases {
		args := append([]string{"test", "--addr", "127.0.0.1:0"}, c.args...)
		if len(c.args) > 0 && c.args[0] == "--tool" {
			args = append(args, "--scenario", writeScenario(t, "http://localhost:3000"))
		}
		code, _, errb := runCmd(args...)
		if code != exitUsage || !strings.Contains(errb, c.want) {
			t.Errorf("%v: code %d, stderr %q, want %q", c.args, code, errb, c.want)
		}
	}
}

func TestExplain(t *testing.T) {
	code, out, _ := runCmd("explain", "sec10")
	for _, want := range []string{
		"SEC-10  rejects a replayed nonce\n",
		"security suite · error · your tool must reject every launch it makes\n",
		"\nWhy it matters\n  Anyone who captures one launch can replay it as that user.\n",
		"\nLaunches\n  1. As Instructor: the accepted launch posted again\n",
		"\nBased on\n  SF, 1EdTech Security Framework 1.0\n  https://",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("explain sec10: code %d, stdout does not contain %q:\n%s", code, want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) > 80 {
			t.Errorf("line longer than 80 columns: %q", line)
		}
	}

	code, out, _ = runCmd("explain")
	if code != 0 || !strings.HasPrefix(out, "Core: valid launches your tool must accept\n  CORE-01  accepts") ||
		!strings.Contains(out, "\nSecurity: broken and forged launches your tool must reject\n  SEC-01 ") ||
		!strings.Contains(out, "CORE-04  accepts unknown extra claims (warning)\n") {
		t.Errorf("explain: code %d, stdout:\n%s", code, out)
	}

	code, out, _ = runCmd("explain", "SEC-02", "--json")
	var c struct {
		ID       string `json:"id"`
		Expect   string `json:"expect"`
		Attempts []struct {
			Mutation struct {
				Stage  string `json:"stage"`
				Change string `json:"change"`
			} `json:"mutation"`
		} `json:"attempts"`
	}
	if err := json.Unmarshal([]byte(out), &c); code != 0 || err != nil || c.ID != "SEC-02" || c.Expect != "rejected" ||
		len(c.Attempts) != 1 || c.Attempts[0].Mutation.Stage != "header" {
		t.Errorf("explain --json: code %d, %v, %+v", code, err, c)
	}
	if code, out, _ := runCmd("explain", "--json"); code != 0 || !strings.HasPrefix(out, "[") {
		t.Errorf("explain --json lists the checks: code %d, %.80q", code, out)
	}

	if code, _, errb := runCmd("explain", "SEC-99"); code != exitUsage || !strings.Contains(errb, "Did you mean SEC-09?") {
		t.Errorf("explain SEC-99: code %d, stderr %q", code, errb)
	}
	if code, _, _ := runCmd("explain", "SEC-01", "SEC-02"); code != exitUsage {
		t.Errorf("explain with two checks: code %d", code)
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two three four five six", 13, "  ")
	if want := "  one two\n  three four\n  five six"; got != want {
		t.Errorf("wrap = %q, want %q", got, want)
	}
	if got := wrap("a-very-long-word-indeed", 10, "  "); got != "  a-very-long-word-indeed" {
		t.Errorf("a long word = %q", got)
	}
}
