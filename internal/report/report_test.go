package report

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/launch"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

const ms = time.Millisecond

func lookup(t *testing.T, id string) *checks.Check {
	t.Helper()
	c, ok := checks.Lookup(id)
	if !ok {
		t.Fatalf("no check %s", id)
	}
	return c
}

func attempt(exchange, change string, v launch.Verdict, status int, path, reason string) checks.AttemptResult {
	return checks.AttemptResult{
		Change: change,
		As:     checks.Instructor,
		Observation: checks.Observation{
			Exchange:    exchange,
			ReachedTool: true,
			Outcome: launch.Outcome{
				Verdict:  v,
				Reason:   reason,
				Evidence: launch.Evidence{URL: "http://tool.test" + path, Status: status},
			},
		},
	}
}

// fixture is a run with one result of every kind: passed, a warning, failed,
// inconclusive and skipped, with CORE-01 added as the positive control.
func fixture(t *testing.T) (Run, *checks.Plan, *checks.Report) {
	t.Helper()
	core1, core4, sec2 := lookup(t, "CORE-01"), lookup(t, "CORE-04"), lookup(t, "SEC-02")
	sec5, sec10, sec12 := lookup(t, "SEC-05"), lookup(t, "SEC-10"), lookup(t, "SEC-12")
	const noMarkers = "Status 200 counts as accepted: the scenario sets no markers."
	plan := &checks.Plan{Checks: []*checks.Check{core1, core4, sec2, sec10, sec12}, Skipped: []*checks.Check{sec5}, Control: true}
	rep := &checks.Report{
		Tool:     "my-tool",
		Started:  time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Duration: 1400 * ms,
		Results: []checks.Result{
			{
				Check: core1, ID: "CORE-01", Status: checks.Passed, Got: launch.Accepted, Control: true, Duration: 38 * ms,
				Reason:   "The tool accepted the launch. " + noMarkers,
				Attempts: []checks.AttemptResult{attempt("ex-1", "", launch.Accepted, 200, "/launch", noMarkers)},
			},
			{
				Check: core4, ID: "CORE-04", Status: checks.Failed, Got: launch.Rejected, Duration: 12 * ms,
				Reason:   "Expected accepted, got rejected when two vendor extension claims added. Status 400 counts as rejected.",
				Attempts: []checks.AttemptResult{attempt("ex-2", "two vendor extension claims added", launch.Rejected, 400, "/launch", "Status 400 counts as rejected.")},
			},
			{
				Check: sec2, ID: "SEC-02", Status: checks.Passed, Got: launch.Rejected, Duration: 11 * ms,
				Reason:   "The tool rejected the launch. Status 401 counts as rejected.",
				Attempts: []checks.AttemptResult{attempt("ex-3", "alg set to none, signature removed", launch.Rejected, 401, "/launch", "Status 401 counts as rejected.")},
			},
			{
				Check: sec10, ID: "SEC-10", Status: checks.Failed, Got: launch.Accepted, Duration: 17 * ms,
				Reason: "Expected rejected, got accepted when the accepted launch's ID token sent in answer to a new login. " + noMarkers,
				Attempts: []checks.AttemptResult{
					attempt("ex-4", "the accepted launch posted again", launch.Rejected, 400, "/launch", "Status 400 counts as rejected."),
					attempt("ex-5", "the accepted launch's ID token sent in answer to a new login", launch.Accepted, 200, "/launch", noMarkers),
				},
			},
			{
				Check: sec12, ID: "SEC-12", Status: checks.Inconclusive, Got: launch.Inconclusive, Duration: 9 * ms,
				Reason:   "Expected rejected, but the response was unclear when deployment_id set to unknown-deployment. The response matched neither marker.",
				Attempts: []checks.AttemptResult{attempt("ex-6", "deployment_id set to unknown-deployment", launch.Inconclusive, 302, "/error", "The response matched neither marker.")},
			},
			{Check: sec5, ID: "SEC-05", Status: checks.Skipped, Reason: "Skipped with --skip."},
		},
	}
	return Run{Version: "1.2.3", Scenario: "greenroom.yaml", Tool: "my-tool", ToolURL: "http://tool.test/login"}, plan, rep
}

// play feeds a finished run to a pretty report, the way the runner would.
func play(p *Pretty, run Run, plan *checks.Plan, rep *checks.Report) {
	p.Begin(run, plan)
	for _, r := range rep.Results {
		p.CheckStarted(r.Check)
		p.CheckDone(r)
	}
	p.End(rep)
}

// golden compares got with testdata/name, line by line, so that a failure
// names each line that differs. go test -update rewrites the file.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(got, want) {
		return
	}
	gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	shown := 0
	for i := 0; i < max(len(gl), len(wl)) && shown < 10; i++ {
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			t.Errorf("%s:%d: got %q, want %q", name, i+1, g, w)
			shown++
		}
	}
}

func TestPrettyGolden(t *testing.T) {
	run, plan, rep := fixture(t)
	var b bytes.Buffer
	play(NewPretty(&b, PrettyOptions{}), run, plan, rep)
	golden(t, "pretty.golden", b.Bytes())
}

func TestPrettyColorAndLiveLine(t *testing.T) {
	run, plan, rep := fixture(t)
	var b bytes.Buffer
	play(NewPretty(&b, PrettyOptions{Color: true}), run, plan, rep)
	out := b.String()
	for _, want := range []string{
		"\x1b[2m…\x1b[0m CORE-01",             // the running line
		"\r\x1b[2K  \x1b[32m✓\x1b[0m CORE-01", // replaced by the result
		"\x1b[31m✗\x1b[0m SEC-10",
		"\x1b[33m?\x1b[0m SEC-12",
		"\x1b[33m!\x1b[0m CORE-04",
		"\x1b[31m1 failed\x1b[0m",
		"0 errors", // absent: no errors
	} {
		if want == "0 errors" {
			if strings.Contains(out, want) {
				t.Errorf("the summary shows %q", want)
			}
			continue
		}
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%q", want, out)
		}
	}
}

func TestPrettyFitsTheTerminal(t *testing.T) {
	run, plan, rep := fixture(t)
	var b bytes.Buffer
	play(NewPretty(&b, PrettyOptions{Width: 50}), run, plan, rep)
	if !strings.Contains(b.String(), "  ✓ CORE-01  accepts an instructor resou…  ") {
		t.Errorf("the long title was not shortened to fit 50 columns:\n%s", b.String())
	}
}

func TestStrictTurnsWarningsIntoFailures(t *testing.T) {
	_, _, rep := fixture(t)
	if c := Count(rep); c.Warnings != 1 || c.Failed != 1 || c.Passed != 2 || c.Inconclusive != 1 || c.Skipped != 1 || c.Total != 6 {
		t.Errorf("counts %+v", c)
	}
	rep.Strict = true
	if c := Count(rep); c.Warnings != 0 || c.Failed != 2 {
		t.Errorf("strict counts %+v", c)
	}
}

func TestJSON(t *testing.T) {
	run, _, rep := fixture(t)
	var b bytes.Buffer
	if err := WriteJSON(&b, run, rep); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Format     string  `json:"format"`
		Version    int     `json:"version"`
		Greenroom  string  `json:"greenroom"`
		OK         bool    `json:"ok"`
		DurationMS float64 `json:"duration_ms"`
		Counts     Tally   `json:"counts"`
		Tool       struct {
			Name     string `json:"name"`
			LoginURL string `json:"login_url"`
		} `json:"tool"`
		Results []struct {
			ID         string  `json:"id"`
			Status     string  `json:"status"`
			Blocking   bool    `json:"blocking"`
			Control    bool    `json:"control"`
			Expect     string  `json:"expect"`
			Explain    string  `json:"explain"`
			DurationMS float64 `json:"duration_ms"`
			Attempts   []struct {
				Change   string `json:"change"`
				Exchange string `json:"exchange"`
				Verdict  string `json:"verdict"`
				Evidence *struct {
					Status int    `json:"status"`
					URL    string `json:"url"`
				} `json:"evidence"`
			} `json:"attempts"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b.Bytes(), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, b.String())
	}
	if doc.Format != JSONFormat || doc.Version != JSONVersion || doc.Greenroom != "1.2.3" || doc.OK || doc.DurationMS != 1400 ||
		doc.Tool.Name != "my-tool" || doc.Tool.LoginURL != "http://tool.test/login" || doc.Counts != Count(rep) || len(doc.Results) != 6 {
		t.Fatalf("report: %+v", doc)
	}
	core1, core4, sec10, sec5 := doc.Results[0], doc.Results[1], doc.Results[3], doc.Results[5]
	if !core1.Control || core1.Blocking || core1.Expect != "accepted" || core1.DurationMS != 38 {
		t.Errorf("CORE-01: %+v", core1)
	}
	if core4.Status != "failed" || core4.Blocking {
		t.Errorf("CORE-04 is a warning: %+v", core4)
	}
	a := sec10.Attempts
	if !sec10.Blocking || sec10.Explain != "greenroom explain SEC-10" || len(a) != 2 || a[1].Verdict != "accepted" ||
		a[1].Exchange != "ex-5" || a[1].Evidence == nil || a[1].Evidence.Status != 200 {
		t.Errorf("SEC-10: %+v", sec10)
	}
	if sec5.Status != "skipped" || sec5.Attempts == nil || len(sec5.Attempts) != 0 {
		t.Errorf("SEC-05: attempts must be an empty list, not null: %+v", sec5)
	}
	if !strings.Contains(b.String(), `"started": "2026-12-01T09:00:00Z"`) {
		t.Errorf("started time:\n%s", b.String())
	}
}

func TestJUnit(t *testing.T) {
	run, _, rep := fixture(t)
	var b bytes.Buffer
	if err := WriteJUnit(&b, run, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), xml.Header) {
		t.Errorf("no XML header:\n%s", b.String())
	}
	var doc junitSuites
	if err := xml.Unmarshal(b.Bytes(), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, b.String())
	}
	if doc.Tests != 6 || doc.Failures != 2 || doc.Errors != 0 || doc.Skipped != 1 || doc.Time != "1.400" || len(doc.Suites) != 2 {
		t.Fatalf("totals: %+v", doc)
	}
	core, sec := doc.Suites[0], doc.Suites[1]
	if core.Name != "core" || core.Tests != 2 || core.Failures != 0 || core.Timestamp != "2026-12-01T09:00:00" || core.Time != "0.050" {
		t.Errorf("core suite: %+v", core)
	}
	if sec.Name != "security" || sec.Tests != 4 || sec.Failures != 2 || sec.Skipped != 1 {
		t.Errorf("security suite: %+v", sec)
	}
	warning := core.Cases[1]
	if warning.Name != "CORE-04 accepts unknown extra claims" || warning.Classname != "greenroom.core" || warning.Failure != nil ||
		!strings.HasPrefix(warning.SystemOut, "Warning: ") || !strings.Contains(warning.SystemOut, "--strict") {
		t.Errorf("a warning passes, with the warning in system-out: %+v", warning)
	}
	failed := sec.Cases[1]
	if failed.Failure == nil || failed.Failure.Type != "failed" || !strings.Contains(failed.Failure.Text, "fix: Check that the token's nonce") ||
		!strings.Contains(failed.Failure.Text, "more: greenroom explain SEC-10") {
		t.Errorf("SEC-10: %+v", failed)
	}
	if unclear := sec.Cases[2]; unclear.Failure == nil || unclear.Failure.Type != "inconclusive" {
		t.Errorf("SEC-12: %+v", unclear)
	}
	if skipped := sec.Cases[3]; skipped.Name != "SEC-05 rejects the wrong issuer" || skipped.Skipped == nil || skipped.Skipped.Message != "Skipped with --skip." {
		t.Errorf("SEC-05: %+v", skipped)
	}
}

func TestGitHubAnnotations(t *testing.T) {
	_, _, rep := fixture(t)
	var b bytes.Buffer
	if err := GitHubAnnotations(&b, rep); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 annotations, got:\n%s", b.String())
	}
	for i, prefix := range []string{
		"::error title=SEC-10 rejects a replayed nonce::expected: rejected%0Agot: accepted: HTTP 200 from http://tool.test/launch%0Awhen: ",
		"::error title=SEC-12 rejects an unknown deployment::expected: rejected%0Agot: inconclusive",
		"::warning title=CORE-04 accepts unknown extra claims::",
	} {
		if !strings.HasPrefix(lines[i], prefix) {
			t.Errorf("annotation %d:\n%s\nwant prefix\n%s", i, lines[i], prefix)
		}
	}
	if got := escapeProperty("SEC-02 rejects an unsigned token (alg: none), 100%"); got != "SEC-02 rejects an unsigned token (alg%3A none)%2C 100%25" {
		t.Errorf("escapeProperty: %q", got)
	}
}

func TestGitHubSummary(t *testing.T) {
	run, _, rep := fixture(t)
	var b bytes.Buffer
	if err := GitHubSummary(&b, run, rep); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"### Greenroom: 2 checks did not pass\n",
		"Tool `my-tool` · 6 checks · 2 passed · 1 failed · 1 inconclusive · 1 warning · 1 skipped · 1.4 s\n",
		"| ❌ | `SEC-10` rejects a replayed nonce | Expected rejected, got accepted when",
		"Run `greenroom explain SEC-10`. |\n",
		"| ❔ | `SEC-12` rejects an unknown deployment |",
		"| ⚠️ | `CORE-04` accepts unknown extra claims |",
		"<details><summary>All 6 checks</summary>",
		"| ✅ | `SEC-02` rejects an unsigned token (alg: none) | 11 ms |\n",
		"| ⏭️ | `SEC-05` rejects the wrong issuer |  |\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary does not contain %q:\n%s", want, out)
		}
	}
	if i, j := strings.Index(out, "SEC-10"), strings.Index(out, "CORE-04"); i > j {
		t.Error("failures must come before warnings")
	}
}

// When the control fails, the negative checks it guards are inconclusive
// for one reason, and the summary says so once.
func TestFindingsGroupOneCause(t *testing.T) {
	core1 := lookup(t, "CORE-01")
	rep := &checks.Report{Results: []checks.Result{{
		Check: core1, ID: "CORE-01", Status: checks.Failed, Got: launch.Rejected,
		Reason:   "Expected accepted, got rejected. Status 401 counts as rejected.",
		Attempts: []checks.AttemptResult{attempt("ex-1", "", launch.Rejected, 401, "/launch", "Status 401 counts as rejected.")},
	}}}
	const why = "The positive control CORE-01 did not pass, so a rejection proves nothing."
	for _, id := range []string{"SEC-01", "SEC-02", "SEC-03", "SEC-04", "SEC-05"} {
		rep.Results = append(rep.Results, checks.Result{Check: lookup(t, id), ID: id, Status: checks.Inconclusive, Got: launch.Inconclusive, Reason: why})
	}
	fs := findings(rep)
	if len(fs) != 2 || fs[0].result.ID != "CORE-01" || fs[1].label() != "SEC-01, SEC-02, SEC-03 and 2 more" {
		t.Fatalf("findings: %+v", fs)
	}
	if f := (finding{ids: []string{"SEC-01", "SEC-02", "SEC-03"}}); f.label() != "SEC-01, SEC-02 and SEC-03" {
		t.Errorf("label: %q", f.label())
	}
	var b bytes.Buffer
	p := NewPretty(&b, PrettyOptions{})
	p.Begin(Run{Version: "dev", Scenario: "s.yaml", Tool: "t"}, &checks.Plan{Checks: []*checks.Check{core1}})
	p.End(rep)
	if !strings.Contains(b.String(), "  ? SEC-01, SEC-02, SEC-03 and 2 more\n") || strings.Count(b.String(), why) != 1 {
		t.Errorf("the group is not shown once:\n%s", b.String())
	}
	var a bytes.Buffer
	if err := GitHubAnnotations(&a, rep); err != nil || strings.Count(a.String(), "\n") != 2 {
		t.Errorf("want 2 annotations, got %v:\n%s", err, a.String())
	}
}

func TestEnvironmentError(t *testing.T) {
	core1, core2 := lookup(t, "CORE-01"), lookup(t, "CORE-02")
	const unreachable = "could not reach GET http://tool.test/login: connection refused"
	rep := &checks.Report{Duration: 20 * ms, Results: []checks.Result{
		{
			Check: core1, ID: "CORE-01", Status: checks.Errored, Got: launch.Inconclusive, Duration: 3 * ms,
			Reason:   "The launch could not finish: " + unreachable + ". This is an environment problem, not a verdict on the tool.",
			Attempts: []checks.AttemptResult{{As: checks.Instructor, Error: unreachable}},
		},
		{Check: core2, ID: "CORE-02", Status: checks.Skipped, Reason: "Not run: the tool could not be reached during CORE-01."},
	}}
	if c := Count(rep); c.Errors != 1 || c.Skipped != 1 || headline(c) != "the run could not finish" {
		t.Fatalf("counts %+v, headline %q", c, headline(c))
	}
	var b bytes.Buffer
	p := NewPretty(&b, PrettyOptions{})
	p.Begin(Run{Version: "dev", Scenario: "s.yaml", Tool: "t"}, &checks.Plan{Checks: []*checks.Check{core1, core2}})
	for _, r := range rep.Results {
		p.CheckDone(r)
	}
	p.End(rep)
	for _, want := range []string{
		"  ✗ CORE-01  accepts an instructor resource-link launch  ",
		"error     " + unreachable + "\n",
		"fix       " + environmentFix + "\n",
		"2 checks · 0 passed · 0 failed · 0 inconclusive · 1 skipped · 1 error · 20 ms\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("output does not contain %q:\n%s", want, b.String())
		}
	}
}

func TestHeadline(t *testing.T) {
	for _, c := range []struct {
		t    Tally
		want string
	}{
		{Tally{Total: 3, Passed: 3}, "every check passed"},
		{Tally{Total: 3, Passed: 2, Warnings: 1}, "passed, with 1 warning"},
		{Tally{Total: 3, Passed: 1, Failed: 1, Inconclusive: 1}, "2 checks did not pass"},
		{Tally{Total: 1, Failed: 1}, "1 check did not pass"},
		{Tally{Total: 2, Skipped: 2}, "no check ran"},
	} {
		if got := headline(c.t); got != c.want {
			t.Errorf("headline(%+v) = %q, want %q", c.t, got, c.want)
		}
	}
}

// A check that judged what the tool sent says what it broke.
func TestGotShowsWhatCameBack(t *testing.T) {
	a := checks.AttemptResult{Observation: checks.Observation{
		Outcome:  launch.Outcome{Verdict: launch.Accepted, Evidence: launch.Evidence{Status: 200, URL: "http://tool.test/launch"}},
		Problems: []string{"aud names the platform", "nonce is present"},
	}}
	if s := got(a); s != "accepted: HTTP 200 from http://tool.test/launch; what it sent failed: aud names the platform; nonce is present" {
		t.Errorf("got %q", s)
	}
}

// A launch the tool turned away quotes the start of what it said, as text.
func TestFindingQuotesTheResponse(t *testing.T) {
	for body, want := range map[string]string{
		"invalid id_token: ERR_JWKS_NO_MATCHING_KEY": `"invalid id_token: ERR_JWKS_NO_MATCHING_KEY"`,
		"<html><head><title>x</title><style>p{}</style></head><body>\n<h1>Launch failed</h1>\n<p>unknown issuer &amp; key</p><script>alert(1)</script></body></html>": `"Launch failed unknown issuer & key"`,
		strings.Repeat("a", 300): `"` + strings.Repeat("a", 200) + `…"`,
		"  \n ":                  "",
	} {
		if got := excerpt(body); got != want {
			t.Errorf("excerpt(%.40q) = %s, want %s", body, got, want)
		}
	}
	r := checks.Result{ID: "CORE-01", Check: lookup(t, "CORE-01"), Status: checks.Failed, Got: launch.Rejected, Attempts: []checks.AttemptResult{{Observation: checks.Observation{
		Outcome: launch.Outcome{Verdict: launch.Rejected, Evidence: launch.Evidence{Status: 401, URL: "http://tool.test/launch", Body: "no key"}},
	}}}}
	var quoted bool
	for _, d := range (finding{result: r, kind: kindFailed}).details() {
		quoted = quoted || d.label == "response" && d.text == `"no key"`
	}
	if !quoted {
		t.Errorf("a rejected launch's finding does not quote the response: %+v", (finding{result: r, kind: kindFailed}).details())
	}
}

// Checks skipped for a reason are explained once per reason, after what did
// not pass; checks skipped on request are not explained at all.
func TestSkippedReasons(t *testing.T) {
	const noActions = "Not run: the scenario gives my-tool no actions, so it calls no services during the checks."
	core1, core2 := lookup(t, "CORE-01"), lookup(t, "CORE-02")
	rep := &checks.Report{Results: []checks.Result{
		{Check: core1, ID: "CORE-01", Status: checks.Failed, Got: launch.Rejected, Reason: "Expected accepted, got rejected.",
			Attempts: []checks.AttemptResult{attempt("ex-1", "", launch.Rejected, 401, "/launch", "Status 401 counts as rejected.")}},
		{Check: core2, ID: "CORE-02", Status: checks.Skipped, Reason: checks.SkippedByChoice},
	}}
	plan := &checks.Plan{Checks: []*checks.Check{core1}, Skipped: []*checks.Check{core2}}
	for _, id := range []string{"SVC-01", "SVC-02", "SVC-03", "SVC-04", "SVC-05", "SVC-06"} {
		c := lookup(t, id)
		plan.Checks = append(plan.Checks, c)
		rep.Results = append(rep.Results, checks.Result{Check: c, ID: id, Status: checks.Skipped, Reason: noActions})
	}
	fs := findings(rep)
	if len(fs) != 2 || fs[0].result.ID != "CORE-01" || fs[1].kind != kindSkipped || fs[1].label() != "SVC-01, SVC-02, SVC-03 and 3 more" {
		t.Fatalf("findings: %+v", fs)
	}
	var b bytes.Buffer
	p := NewPretty(&b, PrettyOptions{})
	p.Begin(Run{Version: "dev", Scenario: "s.yaml", Tool: "my-tool"}, plan)
	p.End(rep)
	out := b.String()
	if !strings.Contains(out, "  - SVC-01, SVC-02, SVC-03 and 3 more\n") || strings.Count(out, noActions) != 1 ||
		strings.Contains(out, checks.SkippedByChoice) || strings.Index(out, "CORE-01") > strings.Index(out, "SVC-01") {
		t.Errorf("summary:\n%s", out)
	}
	var a bytes.Buffer
	if err := GitHubAnnotations(&a, rep); err != nil || !strings.Contains(a.String(), "\n::notice title=SVC-01%2C SVC-02%2C SVC-03 and 3 more::reason: Not run: ") {
		t.Errorf("annotations: %v\n%s", err, a.String())
	}

	// One skipped check says why it was skipped, not why the check matters.
	one := &checks.Report{Results: []checks.Result{{Check: lookup(t, "SVC-01"), ID: "SVC-01", Status: checks.Skipped, Reason: noActions}}}
	if fs := findings(one); len(fs) != 1 || len(fs[0].details()) != 1 || fs[0].details()[0].label != "reason" {
		t.Errorf("one skipped check: %+v", fs)
	}
}

// A baseline turns a failure it expects into an expected failure that does
// not fail the run; an entry that ran out fails the run again; and a check
// that passes despite its entry gets a note to remove it (CHK-06). Every
// report agrees.
func TestBaselineReports(t *testing.T) {
	core1, sec2, sec10, sec12 := lookup(t, "CORE-01"), lookup(t, "SEC-02"), lookup(t, "SEC-10"), lookup(t, "SEC-12")
	active := &checks.Baselined{Reason: "The nonce store lands in March.", Until: "2027-03-31"}
	lapsed := &checks.Baselined{Reason: "Deployments come later.", Until: "2026-11-30", Expired: true}
	accepted := attempt("ex-2", "the change", launch.Accepted, 200, "/launch", "Status 200 counts as accepted.")
	rejected := attempt("ex-3", "the change", launch.Rejected, 401, "/launch", "Status 401 counts as rejected.")
	rep := &checks.Report{Tool: "my-tool", Duration: 40 * ms, Results: []checks.Result{
		{Check: core1, ID: "CORE-01", Status: checks.Passed, Got: launch.Accepted, Reason: "Accepted.", Attempts: []checks.AttemptResult{accepted}},
		{Check: sec10, ID: "SEC-10", Status: checks.Failed, Got: launch.Accepted, Reason: "Expected rejected, got accepted.", Attempts: []checks.AttemptResult{accepted}, Baseline: active},
		{Check: sec12, ID: "SEC-12", Status: checks.Failed, Got: launch.Accepted, Reason: "Expected rejected, got accepted.", Attempts: []checks.AttemptResult{accepted}, Baseline: lapsed},
		{Check: sec2, ID: "SEC-02", Status: checks.Passed, Got: launch.Rejected, Reason: "Rejected.", Attempts: []checks.AttemptResult{rejected}, Baseline: active},
	}}
	if c := Count(rep); c != (Tally{Total: 4, Passed: 2, Failed: 1, Expected: 1}) || rep.OK() {
		t.Fatalf("counts %+v, ok %v", c, rep.OK())
	}
	if line := Count(rep).Line(rep.Duration); line != "4 checks · 2 passed · 1 failed · 0 inconclusive · 1 expected failure · 40 ms" {
		t.Errorf("line %q", line)
	}

	var gh bytes.Buffer
	if err := GitHubAnnotations(&gh, rep); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"::error title=SEC-12 ", "ran out on 2026-11-30", "::notice title=SEC-10 ", "Expected to fail until 2027-03-31: The nonce store lands in March.",
		"::notice title=SEC-02 ", "It passes now, though the baseline expects it to fail until 2027-03-31: remove the entry.",
	} {
		if !strings.Contains(gh.String(), want) {
			t.Errorf("annotations lack %q:\n%s", want, gh.String())
		}
	}
	if strings.Index(gh.String(), "SEC-12") > strings.Index(gh.String(), "SEC-10") {
		t.Error("the lapsed entry, which fails the run, must come first")
	}

	var junit bytes.Buffer
	if err := WriteJUnit(&junit, Run{Tool: "my-tool"}, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(junit.String(), `<skipped message="Expected to fail until 2027-03-31: The nonce store lands in March."`) ||
		!strings.Contains(junit.String(), "<failure") {
		t.Errorf("junit:\n%s", junit.String())
	}

	var js bytes.Buffer
	if err := WriteJSON(&js, Run{Tool: "my-tool"}, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js.String(), `"expected": 1`) || !strings.Contains(js.String(), `"until": "2026-11-30"`) || !strings.Contains(js.String(), `"expired": true`) {
		t.Errorf("json:\n%s", js.String())
	}

	var summary bytes.Buffer
	if err := GitHubSummary(&summary, Run{Tool: "my-tool"}, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary.String(), "### Greenroom: 1 check did not pass") || !strings.Contains(summary.String(), "🟨") {
		t.Errorf("summary:\n%s", summary.String())
	}
	rep.Results[2].Baseline = active // renewed
	if h := headline(Count(rep)); h != "passed, with 2 expected failures" {
		t.Errorf("headline %q", h)
	}
}
