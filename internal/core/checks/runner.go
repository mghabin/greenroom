package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/launch"
)

// DefaultLaunchTimeout bounds one launch, end to end.
const DefaultLaunchTimeout = 30 * time.Second

// SkippedByChoice is the reason of a check the selection skipped, as with --skip.
const SkippedByChoice = "Skipped with --skip."

// Observer follows a run as it happens, for live output (CLI-05). Every
// check in the plan gets CheckStarted, then CheckDone. Calls come from the
// goroutine that called Run, in order.
type Observer interface {
	CheckStarted(c *Check)
	CheckDone(r Result)
}

// Runner plays a plan against one tool.
type Runner struct {
	Launcher Launcher
	// Tool is the name of the tool under test.
	Tool string
	// Strict makes failed warnings fail the run.
	Strict bool
	// LaunchTimeout bounds each launch. Zero means DefaultLaunchTimeout.
	LaunchTimeout time.Duration
	// Observer, if set, hears about each check as it starts and ends.
	Observer Observer
	// Baseline lists the checks expected to fail for now (CHK-06).
	Baseline []Expected
	// Now is the clock the baseline's dates are read against, the
	// platform's. Nil means time.Now.
	Now func() time.Time
}

// Run makes the plan's checks one after another, in plan order, and
// reports every one. Checks run in sequence because tools keep state
// between launches (nonces, sessions), and a fixed order makes runs
// repeatable.
//
// A negative check counts only if the positive control passed earlier in
// the same run (CHK-04); otherwise it is inconclusive. Once the tool cannot
// be reached, the remaining checks are skipped.
func (r *Runner) Run(ctx context.Context, plan *Plan) *Report {
	start := time.Now()
	rep := &Report{Tool: r.Tool, Strict: r.Strict, Started: start}
	now := start
	if r.Now != nil {
		now = r.Now()
	}
	control := ""
	if skipped(plan, ControlID) {
		control = "The positive control " + ControlID + " was skipped, so a rejection proves nothing. Run without --skip " + ControlID + "."
	}
	controlDone := false
	halted := ""
	for _, c := range plan.Checks {
		r.started(c)
		var res Result
		switch {
		case halted != "":
			res = Result{Status: Skipped, Reason: "Not run: " + halted}
		case ctx.Err() != nil:
			halted = "the run was interrupted."
			res = Result{Status: Skipped, Reason: "Not run: " + halted}
		case c.Negative() && control != "":
			res = Result{Status: Inconclusive, Got: launch.Inconclusive, Reason: control}
		case c.Negative() && !controlDone:
			res = Result{Status: Inconclusive, Got: launch.Inconclusive,
				Reason: "The positive control " + ControlID + " did not run before this check, so a rejection proves nothing."}
		default:
			res = r.run(ctx, c)
			if res.Status == Errored && ctx.Err() != nil {
				// The launch failed because the run was stopped, not because of the tool.
				halted = "the run was interrupted."
				res = Result{Status: Skipped, Reason: "Not run: " + halted, Duration: res.Duration}
			}
		}
		res.Check, res.ID = c, c.ID
		res.Control = c.ID == ControlID && plan.Control
		if c.ID == ControlID {
			controlDone = true
			if res.Status != Passed {
				control = "The positive control " + ControlID + " did not pass, so a rejection proves nothing: a tool that rejects every launch would pass. Make " + ControlID + " pass first."
			}
		}
		if res.Status == Errored && halted == "" {
			halted = "the tool could not be reached during " + c.ID + "."
		}
		res.Baseline = baselined(r.Baseline, c.ID, r.Tool, now)
		rep.Results = append(rep.Results, res)
		r.done(res)
	}
	for _, c := range plan.Skipped {
		r.started(c)
		res := Result{Check: c, ID: c.ID, Status: Skipped, Reason: SkippedByChoice, Baseline: baselined(r.Baseline, c.ID, r.Tool, now)}
		rep.Results = append(rep.Results, res)
		r.done(res)
	}
	rep.Duration = time.Since(start)
	return rep
}

func skipped(plan *Plan, id string) bool {
	for _, c := range plan.Skipped {
		if c.ID == id {
			return true
		}
	}
	return false
}

func (r *Runner) started(c *Check) {
	if r.Observer != nil {
		r.Observer.CheckStarted(c)
	}
}

func (r *Runner) done(res Result) {
	if r.Observer != nil {
		r.Observer.CheckDone(res)
	}
}

// run makes every attempt of one check and decides its status. All
// attempts run, so a report shows each one even after the first failure.
func (r *Runner) run(ctx context.Context, c *Check) Result {
	start := time.Now()
	res := Result{}
	timeout := r.LaunchTimeout
	if timeout <= 0 {
		timeout = DefaultLaunchTimeout
	}
	failed, unclear := -1, -1
	for _, a := range c.Attempts {
		lctx, cancel := context.WithTimeout(ctx, timeout)
		o, err := r.Launcher.Launch(lctx, LaunchRequest{Tool: r.Tool, Check: c.ID, Expect: c.Expect, Attempt: a})
		cancel()
		ar := AttemptResult{Change: a.Mutation.Describe(), As: a.As, Observation: o}
		if err != nil {
			var u *UnavailableError
			if errors.As(err, &u) {
				res.Status, res.Reason = Skipped, "Not run: "+u.Reason
				res.Duration = time.Since(start)
				return res
			}
			ar.Error = err.Error()
			res.Attempts = append(res.Attempts, ar)
			res.Status, res.Got = Errored, launch.Inconclusive
			res.Reason = "The launch could not finish: " + err.Error() + ". This is an environment problem, not a verdict on the tool."
			res.Duration = time.Since(start)
			return res
		}
		res.Attempts = append(res.Attempts, ar)
		i := len(res.Attempts) - 1
		switch {
		case o.Verdict == c.Expect && len(o.Problems) == 0:
		case o.Verdict == launch.Inconclusive:
			if unclear < 0 {
				unclear = i
			}
		default: // the opposite verdict, or what the tool sent broke a rule
			if failed < 0 {
				failed = i
			}
		}
	}
	switch {
	case failed >= 0 && len(res.Attempts[failed].Problems) > 0:
		a := res.Attempts[failed]
		res.Status, res.Got = Failed, a.Verdict
		res.Reason = fmt.Sprintf("The tool accepted the launch%s, but what it sent failed: %s.", when(a), strings.Join(a.Problems, "; "))
	case failed >= 0:
		a := res.Attempts[failed]
		res.Status, res.Got = Failed, a.Verdict
		res.Reason = fmt.Sprintf("Expected %s, got %s%s. %s", c.Expect, a.Verdict, when(a), a.Reason)
	case unclear >= 0:
		a := res.Attempts[unclear]
		res.Status, res.Got = Inconclusive, launch.Inconclusive
		res.Reason = fmt.Sprintf("Expected %s, but the response was unclear%s. %s", c.Expect, when(a), a.Reason)
	default:
		res.Status, res.Got = Passed, c.Expect
		res.Reason = passedReason(c, res.Attempts)
	}
	res.Duration = time.Since(start)
	return res
}

func when(a AttemptResult) string {
	if a.Change == "" {
		return ""
	}
	return " when " + a.Change
}

func passedReason(c *Check, attempts []AttemptResult) string {
	verb := "accepted"
	if c.Negative() {
		verb = "rejected"
	}
	if len(attempts) == 1 {
		return "The tool " + verb + " the launch. " + attempts[0].Reason
	}
	return fmt.Sprintf("The tool %s all %d launches.", verb, len(attempts))
}
