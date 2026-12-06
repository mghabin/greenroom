package checks

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// An entry covers its last day, in UTC, and lapses when the day ends. An
// entry for one tool leaves the others alone.
func TestBaselined(t *testing.T) {
	entries := []Expected{
		{Check: "SEC-10", Reason: "The nonce store lands in March.", Until: day(t, "2026-12-31")},
		{Check: "SEC-12", Tool: "other", Reason: "Deployments come later.", Until: day(t, "2026-12-31")},
	}
	last := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	next := last.Add(time.Second)
	if b := baselined(entries, "SEC-10", "t1", last); b == nil || b.Expired || b.Until != "2026-12-31" || b.Reason != entries[0].Reason {
		t.Errorf("on its last day: %+v", b)
	}
	if b := baselined(entries, "SEC-10", "t1", next); b == nil || !b.Expired {
		t.Errorf("the day after: %+v", b)
	}
	if b := baselined(entries, "SEC-12", "t1", last); b != nil {
		t.Errorf("another tool's entry: %+v", b)
	}
	if b := baselined(entries, "SEC-12", "other", last); b == nil {
		t.Error("the tool's own entry did not match")
	}
	if b := baselined(entries, "SEC-02", "t1", last); b != nil {
		t.Errorf("a check with no entry: %+v", b)
	}

	// An entry for the tool beats one for every tool, wherever it is.
	both := []Expected{
		{Check: "SEC-10", Reason: "every tool", Until: day(t, "2026-12-31")},
		{Check: "SEC-10", Tool: "t1", Reason: "t1's own", Until: day(t, "2027-06-30")},
	}
	for _, order := range [][]Expected{both, {both[1], both[0]}} {
		if b := baselined(order, "SEC-10", "t1", last); b == nil || b.Reason != "t1's own" {
			t.Errorf("the tool's own entry lost: %+v", b)
		}
		if b := baselined(order, "SEC-10", "t2", last); b == nil || b.Reason != "every tool" {
			t.Errorf("another tool: %+v", b)
		}
	}
}

// A scenario's baseline becomes the runner's; an entry with no date, which
// the scenario reports, excuses nothing. An entry must name a check in the
// catalogue, and a near miss gets a suggestion.
func TestScenarioBaseline(t *testing.T) {
	entries := []scenario.BaselineEntry{
		{Check: "SEC-10", Tool: "t1", Reason: "The nonce store lands in March.", Until: "2027-03-31"},
		{Check: "SEC-12", Reason: "No date.", Until: "soon"},
	}
	got := BaselineOf(entries)
	if len(got) != 1 || got[0].Check != "SEC-10" || got[0].Tool != "t1" || !got[0].Until.Equal(day(t, "2027-03-31")) {
		t.Fatalf("BaselineOf: %+v", got)
	}

	sc := &scenario.Scenario{Baseline: []scenario.BaselineEntry{{Check: "SEC-10"}, {Check: "SEC-99"}, {Check: "CORE-1"}, {}}}
	probs := CheckBaseline(sc)
	if len(probs) != 2 || probs[0].Path != "baseline[1].check" || probs[1].Path != "baseline[2].check" {
		t.Fatalf("CheckBaseline: %+v", probs)
	}
	if !strings.Contains(probs[0].Message, `there is no check "SEC-99".`) || !strings.Contains(probs[1].Message, "Did you mean CORE-01?") {
		t.Errorf("messages: %q, %q", probs[0].Message, probs[1].Message)
	}
}

// An entry excuses a failure until it lapses, then fails the run whatever
// the check did; it never excuses a check that could not run.
func TestBaselineBlocks(t *testing.T) {
	sec := &Check{ID: "SEC-10", Severity: Error}
	active := &Baselined{Reason: "later", Until: "2026-12-31"}
	lapsed := &Baselined{Reason: "later", Until: "2026-12-31", Expired: true}
	for _, c := range []struct {
		name                               string
		res                                Result
		blocks, expected, lapses, unneeded bool
	}{
		{"expected failure", Result{Check: sec, Status: Failed, Baseline: active}, false, true, false, false},
		{"expected inconclusive", Result{Check: sec, Status: Inconclusive, Baseline: active}, false, true, false, false},
		{"lapsed failure", Result{Check: sec, Status: Failed, Baseline: lapsed}, true, false, true, false},
		{"lapsed pass", Result{Check: sec, Status: Passed, Baseline: lapsed}, true, false, true, false},
		{"pass despite the entry", Result{Check: sec, Status: Passed, Baseline: active}, false, false, false, true},
		{"could not run", Result{Check: sec, Status: Errored, Baseline: active}, true, false, false, false},
		{"skipped with a lapsed entry", Result{Check: sec, Status: Skipped, Baseline: lapsed}, false, false, false, false},
		{"failure with no entry", Result{Check: sec, Status: Failed}, true, false, false, false},
	} {
		if got := c.res.Blocks(false); got != c.blocks {
			t.Errorf("%s: blocks %v, want %v", c.name, got, c.blocks)
		}
		if c.res.Expected() != c.expected || c.res.Lapsed() != c.lapses || c.res.Unneeded() != c.unneeded {
			t.Errorf("%s: expected %v lapsed %v unneeded %v", c.name, c.res.Expected(), c.res.Lapsed(), c.res.Unneeded())
		}
	}
}

// The runner marks each result with its entry, against the clock it is
// given, so a frozen clock gives the same run every time.
func TestRunnerBaseline(t *testing.T) {
	p, err := Select(Selection{Checks: []string{"CORE-01", "SEC-10", "SEC-12"}})
	if err != nil {
		t.Fatal(err)
	}
	tool := strictTool()
	tool.verdicts["SEC-10"] = launch.Accepted // the tool's bug: it accepts a replayed nonce
	r := &Runner{
		Launcher: tool, Tool: "t1",
		Baseline: []Expected{{Check: "SEC-10", Reason: "The nonce store lands in March.", Until: day(t, "2026-12-31")}},
		Now:      func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) },
	}
	rep := r.Run(context.Background(), p)
	st := statuses(rep)
	if st["SEC-10"] != Failed || !rep.OK() {
		t.Fatalf("an expected failure fails the run: %v", st)
	}
	for _, res := range rep.Results {
		if (res.ID == "SEC-10") != (res.Baseline != nil) {
			t.Errorf("%s: baseline %+v", res.ID, res.Baseline)
		}
	}

	r.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if rep := r.Run(context.Background(), p); rep.OK() {
		t.Fatal("a lapsed entry did not fail the run")
	}
}
