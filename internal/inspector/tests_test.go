package inspector

import (
	"strings"
	"testing"
	"time"
)

func TestTestsView(t *testing.T) {
	at := time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC)
	tests := Tests{Tool: "t1", Run: &TestRun{Tool: "t1", Started: at, Finished: 1, Total: 3}, Suites: []TestSuite{{
		ID: "core", Name: "Core", Intro: "valid launches your tool must accept",
		Checks: []TestCheck{
			{ID: "CORE-01", Title: "accepts an instructor launch", Severity: "error", Status: "passed", Exchanges: []string{"ex_1"}},
			{ID: "CORE-02", Title: "accepts a learner launch", Severity: "error", Status: "running"},
			{ID: "CORE-04", Title: "accepts unknown extra claims", Severity: "warning", Status: "queued"},
		},
	}}}
	out := render(t, TestsView(tests))
	for _, want := range []string{
		`hx-trigger="every 700ms"`, `hx-get="/fragments/tests?tool=t1"`, `hx-disinherit="*"`, "Running: 1 of 3 checks done.",
		"✓ Passed", "… Running", "Queued", `href="/exchanges/ex_1"`, ">Exchange</a>", `href="/tests/CORE-01?tool=t1"`,
		`name="suite" value="core"`, `name="check" value="CORE-04"`, " disabled>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a running view lacks %q:\n%s", want, out)
		}
	}

	// Once the run ends the view stops polling, and results read as words.
	tests.Run = &TestRun{Tool: "t1", Started: at, Finished: 3, Total: 3, Done: true, Summary: "3 checks · 1 passed · 1 failed · 0 inconclusive · 1 warning · 12 ms"}
	tests.Suites[0].Checks[1] = TestCheck{ID: "CORE-02", Status: "failed", Blocks: true, Reason: "Expected accepted, got rejected.", Exchanges: []string{"ex_2", "ex_3"}}
	tests.Suites[0].Checks[2] = TestCheck{ID: "CORE-04", Status: "failed", Warning: true}
	tests.Suites[0].Checks = append(tests.Suites[0].Checks, TestCheck{
		ID: "CORE-05", Status: "failed", Expected: true, Baseline: "Expected to fail until 2027-03-31: The fix ships in March.",
	})
	out = render(t, TestsView(tests))
	for _, want := range []string{
		"✗ Did not pass", "Last run at 09:30:00.000: 3 checks · 1 passed", "✗ Failed", "! Failed, warning", ">Launch 2</a>", `<tr class="fail">`,
		"~ Failed, expected", "Expected to fail until 2027-03-31: The fix ships in March.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a finished view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "every 700ms") {
		t.Errorf("a finished view still polls:\n%s", out)
	}
	// hx-disabled-elt is always there; a disabled button renders the bare attribute.
	if strings.Contains(out, " disabled>") {
		t.Errorf("a finished view disables its buttons:\n%s", out)
	}
	if n := strings.Count(out, `<tr class="fail">`); n != 1 {
		t.Errorf("%d rows marked as failing, want 1: neither a warning nor an expected failure fails the run:\n%s", n, out)
	}

	busy := render(t, TestsView(Tests{Tool: "t2", Busy: "t1"}))
	if !strings.Contains(busy, "A run against t1 is in progress.") || !strings.Contains(busy, "every 700ms") {
		t.Errorf("another tool's run:\n%s", busy)
	}

	d := render(t, TestDetailView(TestDetail{
		Tool: "t1", Suite: "Security", What: "Sends it twice.", Why: "Replays.", Fix: "Use nonces once.",
		Check:    TestCheck{ID: "SEC-10", Title: "rejects a replayed nonce", Severity: "error"},
		Basis:    []BasisLink{{Name: "SF", Title: "1EdTech Security Framework 1.0", URL: "https://www.imsglobal.org/spec/security/v1p0/"}},
		Launches: []string{"As Instructor: the accepted launch posted again."},
	}))
	for _, want := range []string{"SEC-10</span> rejects a replayed nonce", "Security suite · error · against t1", "Not run yet", "Run this check", "Use nonces once.", "1EdTech Security Framework 1.0"} {
		if !strings.Contains(d, want) {
			t.Errorf("the check's page lacks %q:\n%s", want, d)
		}
	}
}
