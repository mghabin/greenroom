package checks

import (
	"time"

	"github.com/mghabin/greenroom/internal/core/launch"
)

// Status is how a check ended.
type Status string

// Statuses. Only passed counts as a pass (CHK-04).
const (
	Passed       Status = "passed"
	Failed       Status = "failed"
	Inconclusive Status = "inconclusive"
	Skipped      Status = "skipped"
	// Errored means the check could not run to the end: the tool could not
	// be reached, or a launch could not be built. It is an environment
	// problem, never a verdict on the tool (REL-03).
	Errored Status = "error"
)

// AttemptResult is one launch of a check and what came of it.
type AttemptResult struct {
	// Change is the mutation's description; empty for a valid launch.
	Change string `json:"change,omitempty"`
	As     Role   `json:"as"`
	Observation
	// Error is set when the launch could not finish.
	Error string `json:"error,omitempty"`
}

// Result is the outcome of one check.
type Result struct {
	Check  *Check `json:"-"`
	ID     string `json:"id"`
	Status Status `json:"status"`
	// Got is the verdict that decided the status: the first attempt that
	// reached the opposite of the expected outcome, else the first that was
	// inconclusive, else the expected verdict.
	Got launch.Verdict `json:"got,omitempty"`
	// Reason says, in a sentence or two, why the check ended as it did.
	Reason   string          `json:"reason"`
	Attempts []AttemptResult `json:"attempts,omitempty"`
	// Control is true when the check ran only as the positive control for
	// the negative checks (CHK-04).
	Control  bool          `json:"control,omitempty"`
	Duration time.Duration `json:"duration_ns"`
	// Baseline is the baseline's entry for the check, if it has one (CHK-06).
	Baseline *Baselined `json:"baseline,omitempty"`
}

// Counts tallies results by status.
type Counts struct {
	Total        int `json:"total"`
	Passed       int `json:"passed"`
	Failed       int `json:"failed"`
	Inconclusive int `json:"inconclusive"`
	Skipped      int `json:"skipped"`
	Errored      int `json:"errors"`
}

// Report is the outcome of a run.
type Report struct {
	Tool     string        `json:"tool"`
	Strict   bool          `json:"strict"`
	Results  []Result      `json:"results"`
	Started  time.Time     `json:"started"`
	Duration time.Duration `json:"duration_ns"`
}

// Counts tallies the report's results.
func (r *Report) Counts() Counts {
	var c Counts
	for _, res := range r.Results {
		c.Total++
		switch res.Status {
		case Passed:
			c.Passed++
		case Failed:
			c.Failed++
		case Inconclusive:
			c.Inconclusive++
		case Skipped:
			c.Skipped++
		case Errored:
			c.Errored++
		}
	}
	return c
}

// Blocks reports whether the result fails a run. A check of severity error
// fails it when it failed, was inconclusive or could not run; a warning does
// so only in strict mode. Skipped and passed checks never do. A baseline
// entry excuses a failure until it expires, and fails the run once it has,
// whatever the check did (CHK-06).
func (res Result) Blocks(strict bool) bool {
	if res.Lapsed() {
		return true
	}
	if res.Status != Failed && res.Status != Inconclusive && res.Status != Errored {
		return false
	}
	if res.Expected() {
		return false
	}
	return res.Check == nil || res.Check.Severity == Error || strict
}

// Blocking reports whether a result fails this run (see Result.Blocks).
func (r *Report) Blocking(res Result) bool { return res.Blocks(r.Strict) }

// OK reports whether the run passed: no result blocks it.
func (r *Report) OK() bool {
	for _, res := range r.Results {
		if r.Blocking(res) {
			return false
		}
	}
	return true
}

// Environment reports whether any check could not run because of an
// environment problem, such as an unreachable tool (CLI-03 exit code 3).
func (r *Report) Environment() bool {
	for _, res := range r.Results {
		if res.Status == Errored {
			return true
		}
	}
	return false
}
