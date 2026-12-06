package checks

import (
	"fmt"
	"time"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

// A baseline lists the checks a project expects to fail for now, so that
// it can adopt Greenroom one fix at a time (CHK-06). Each entry says why,
// and until when:
//   - A failure the baseline expects does not fail the run.
//   - An entry past its date fails the run whenever its check runs, until
//     the check is fixed and the entry removed, or the entry is renewed
//     with a new reason and date.
//   - A check that passes despite its entry is reported, so the entry can
//     go.
//   - A check that could not run is never excused: that is an environment
//     problem, not the tool's.

// Expected is one baseline entry: a check expected to fail.
type Expected struct {
	Check string
	// Tool is the tool the check is expected to fail for; empty means any.
	Tool   string
	Reason string
	// Until is the last day the failure is expected. The entry expires
	// when that day ends, in UTC.
	Until time.Time
}

// Baselined is a result's baseline entry, as the result's report shows it.
type Baselined struct {
	Reason string `json:"reason"`
	// Until is the entry's last day, as YYYY-MM-DD.
	Until string `json:"until"`
	// Expired is true once that day has ended: the entry then fails the run.
	Expired bool `json:"expired,omitempty"`
}

// BaselineOf turns a scenario's baseline into a Runner's. An entry whose
// date does not parse, which the scenario reports when it loads, excuses
// nothing.
func BaselineOf(entries []scenario.BaselineEntry) []Expected {
	out := make([]Expected, 0, len(entries))
	for _, e := range entries {
		until, err := time.Parse(time.DateOnly, e.Until)
		if err != nil {
			continue
		}
		out = append(out, Expected{Check: e.Check, Tool: e.Tool, Reason: e.Reason, Until: until})
	}
	return out
}

// CheckBaseline is a scenario.Rule: it reports each baseline entry that
// names no check in the catalogue, with the nearest ID. The scenario checks
// the rest of each entry itself.
func CheckBaseline(s *scenario.Scenario) []scenario.Problem {
	var probs []scenario.Problem
	for i, e := range s.Baseline {
		if _, ok := Lookup(e.Check); ok || e.Check == "" {
			continue
		}
		probs = append(probs, scenario.Problem{
			Path:    fmt.Sprintf("baseline[%d].check", i),
			Message: fmt.Sprintf("there is no check %q.%s", e.Check, didYouMean(Canonical(e.Check))),
			Hint:    "Run greenroom explain to list the checks. A check's ID never changes, so an entry stays valid until it expires.",
		})
	}
	return probs
}

// baselined finds the baseline entry for a check run against a tool, as it
// stands at now. An entry for the tool comes before one for every tool.
func baselined(entries []Expected, check, tool string, now time.Time) *Baselined {
	var found *Expected
	for i, e := range entries {
		if e.Check != check || (e.Tool != "" && e.Tool != tool) {
			continue
		}
		if found == nil || e.Tool != "" {
			found = &entries[i]
		}
	}
	if found == nil {
		return nil
	}
	u := found.Until
	end := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	return &Baselined{Reason: found.Reason, Until: u.Format(time.DateOnly), Expired: !now.Before(end)}
}

// Expected reports whether the baseline excuses the result: it failed, or
// was inconclusive, as its entry expected, and the entry has not expired.
func (res Result) Expected() bool {
	return res.Baseline != nil && !res.Baseline.Expired && (res.Status == Failed || res.Status == Inconclusive)
}

// Lapsed reports whether the result's baseline entry has expired while the
// check ran: the run then fails, whatever the check did.
func (res Result) Lapsed() bool {
	return res.Baseline != nil && res.Baseline.Expired && res.Status != Skipped && res.Status != Errored
}

// Unneeded reports whether the check passed although the baseline expected
// it to fail, so its entry can go.
func (res Result) Unneeded() bool {
	return res.Baseline != nil && !res.Baseline.Expired && res.Status == Passed
}
