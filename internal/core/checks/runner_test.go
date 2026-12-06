package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
)

// fakeTool answers every launch from a table: by check ID and attempt
// change, falling back to a default verdict.
type fakeTool struct {
	verdicts map[string]launch.Verdict // key: check ID, or check ID + "|" + change
	errs     map[string]error
	problems map[string][]string // by check ID: what the tool sent broke
	fallback launch.Verdict
	calls    []LaunchRequest
}

func (f *fakeTool) Launch(_ context.Context, req LaunchRequest) (Observation, error) {
	f.calls = append(f.calls, req)
	key := req.Check + "|" + req.Mutation.Describe()
	for _, k := range []string{key, req.Check} {
		if err, ok := f.errs[k]; ok {
			return Observation{}, err
		}
	}
	v := f.fallback
	for _, k := range []string{req.Check, key} {
		if got, ok := f.verdicts[k]; ok {
			v = got
		}
	}
	return Observation{Exchange: "ex-" + req.Check, ReachedTool: true, Outcome: launch.Outcome{Verdict: v, Reason: "fake " + string(v) + "."},
		Problems: f.problems[req.Check]}, nil
}

// strictTool accepts valid launches and rejects changed ones: a well-behaved tool.
func strictTool() *fakeTool {
	f := &fakeTool{fallback: launch.Rejected, verdicts: map[string]launch.Verdict{}}
	for _, c := range All() {
		if !c.Negative() {
			f.verdicts[c.ID] = launch.Accepted
		}
	}
	return f
}

type recorder struct{ started, done []string }

func (r *recorder) CheckStarted(c *Check) { r.started = append(r.started, c.ID) }
func (r *recorder) CheckDone(res Result)  { r.done = append(r.done, res.ID+"="+string(res.Status)) }

func run(t *testing.T, tool Launcher, sel Selection, strict bool) (*Report, *recorder) {
	t.Helper()
	p, err := Select(sel)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	r := &Runner{Launcher: tool, Tool: "t1", Strict: strict, Observer: rec}
	return r.Run(context.Background(), p), rec
}

func statuses(rep *Report) map[string]Status {
	out := map[string]Status{}
	for _, r := range rep.Results {
		out[r.ID] = r.Status
	}
	return out
}

func TestRunnerStrictToolPasses(t *testing.T) {
	tool := strictTool()
	rep, rec := run(t, tool, Selection{}, true)
	c := rep.Counts()
	if !rep.OK() || rep.Environment() || c.Total != len(wantIDs) || c.Passed != c.Total {
		t.Fatalf("counts %+v, OK %v", c, rep.OK())
	}
	if strings.Join(rec.started, " ") != strings.Join(wantIDs, " ") || len(rec.done) != len(wantIDs) {
		t.Fatalf("observer: %v / %v", rec.started, rec.done)
	}
	// SEC-10, SEC-11, SEC-13 and SEC-14 make two launches each.
	if len(tool.calls) != len(wantIDs)+4 {
		t.Fatalf("%d launches", len(tool.calls))
	}
	for _, call := range tool.calls {
		if call.Tool != "t1" {
			t.Fatalf("launch for tool %q", call.Tool)
		}
	}
	for _, r := range rep.Results {
		if r.Got != r.Check.Expect || r.Reason == "" || len(r.Attempts) != len(r.Check.Attempts) || r.Attempts[0].Exchange == "" {
			t.Fatalf("%s: %+v", r.ID, r)
		}
	}
	for _, res := range rep.Results {
		want := "The tool accepted the launch."
		if res.Check.Negative() {
			want = "The tool rejected the launch."
		}
		if (len(res.Attempts) == 1) == !strings.HasPrefix(res.Reason, want) {
			t.Errorf("%s reason: %q", res.ID, res.Reason)
		}
	}
}

// A tool that rejects everything must not pass the security suite (CHK-04).
func TestRunnerPositiveControl(t *testing.T) {
	rejectAll := &fakeTool{fallback: launch.Rejected}
	rep, _ := run(t, rejectAll, Selection{Suites: []string{"security"}}, false)
	st := statuses(rep)
	if st["CORE-01"] != Failed || !rep.Results[0].Control {
		t.Fatalf("control: %+v", rep.Results[0])
	}
	for _, r := range rep.Results[1:] {
		if r.Status != Inconclusive || !strings.Contains(r.Reason, "did not pass") {
			t.Fatalf("%s: %s %q", r.ID, r.Status, r.Reason)
		}
	}
	if len(rejectAll.calls) != 1 {
		t.Fatalf("negative checks launched without a passing control: %d launches", len(rejectAll.calls))
	}
	if rep.OK() {
		t.Fatal("the run passed")
	}

	// Skipping the control leaves the negative checks inconclusive.
	rep, _ = run(t, strictTool(), Selection{Checks: []string{"SEC-01"}, Skip: []string{"CORE-01"}}, false)
	if st := statuses(rep); st["SEC-01"] != Inconclusive || st["CORE-01"] != Skipped {
		t.Fatalf("statuses %v", st)
	}
	if !strings.Contains(rep.Results[0].Reason, "skipped") {
		t.Fatalf("reason %q", rep.Results[0].Reason)
	}
}

func TestRunnerVerdicts(t *testing.T) {
	tool := strictTool()
	tool.verdicts["SEC-05"] = launch.Accepted                                     // a vulnerable tool
	tool.verdicts["SEC-06"] = launch.Inconclusive                                 // unclear page
	tool.verdicts["SEC-11|ID token posted with no login first"] = launch.Accepted // one of two attempts fails
	tool.verdicts["SEC-13|version set to 1.1.0"] = launch.Inconclusive            // a warning, unclear
	tool.verdicts["SEC-16"] = launch.Accepted                                     // a warning, failed
	tool.verdicts["CORE-02"] = launch.Inconclusive                                // positive, unclear
	rep, _ := run(t, tool, Selection{}, false)
	st := statuses(rep)
	want := map[string]Status{
		"SEC-05": Failed, "SEC-06": Inconclusive, "SEC-11": Failed, "SEC-13": Inconclusive,
		"SEC-16": Failed, "CORE-02": Inconclusive, "SEC-01": Passed,
	}
	for id, s := range want {
		if st[id] != s {
			t.Errorf("%s: %s, want %s", id, st[id], s)
		}
	}
	for _, r := range rep.Results {
		switch r.ID {
		case "SEC-05":
			if r.Got != launch.Accepted || !strings.Contains(r.Reason, "Expected rejected, got accepted when iss set to") || !rep.Blocking(r) {
				t.Errorf("SEC-05: blocking %v, reason %q", rep.Blocking(r), r.Reason)
			}
		case "SEC-11":
			if len(r.Attempts) != 2 || !strings.Contains(r.Reason, "no login first") {
				t.Errorf("SEC-11: %+v", r)
			}
		case "SEC-16":
			if rep.Blocking(r) {
				t.Error("a failed warning blocks the run without --strict")
			}
		case "CORE-02":
			if !rep.Blocking(r) {
				t.Error("an inconclusive error-severity check does not block the run")
			}
		}
	}
	c := rep.Counts()
	if c.Failed != 3 || c.Inconclusive != 3 || c.Passed != len(wantIDs)-6 || rep.OK() {
		t.Fatalf("counts %+v", c)
	}

	// Warnings alone fail the run only in strict mode.
	tool = strictTool()
	tool.verdicts["SEC-16"] = launch.Accepted
	if rep, _ := run(t, tool, Selection{}, false); !rep.OK() {
		t.Fatal("a failed warning failed the run")
	}
	if rep, _ := run(t, tool, Selection{}, true); rep.OK() {
		t.Fatal("a failed warning passed a strict run")
	}
}

func TestRunnerEnvironment(t *testing.T) {
	tool := strictTool()
	tool.errs = map[string]error{
		"CORE-02": &UnavailableError{Reason: "the scenario has no learner in a context of t1."},
		"SEC-03":  &launch.UnreachableError{Method: http.MethodGet, URL: "http://localhost:5000/login", Err: errors.New("connection refused")},
	}
	rep, _ := run(t, tool, Selection{}, false)
	st := statuses(rep)
	if st["CORE-02"] != Skipped || st["SEC-02"] != Passed || st["SEC-03"] != Errored || st["SEC-04"] != Skipped || st["SEC-17"] != Skipped {
		t.Fatalf("statuses %v", st)
	}
	for _, r := range rep.Results {
		switch r.ID {
		case "CORE-02":
			if !strings.Contains(r.Reason, "no learner") || rep.Blocking(r) {
				t.Errorf("CORE-02: %q", r.Reason)
			}
		case "SEC-03":
			if !strings.Contains(r.Reason, "connection refused") || r.Attempts[0].Error == "" || !rep.Blocking(r) {
				t.Errorf("SEC-03: %+v", r)
			}
		case "SEC-04":
			if !strings.Contains(r.Reason, "could not be reached during SEC-03") {
				t.Errorf("SEC-04: %q", r.Reason)
			}
		}
	}
	if !rep.Environment() || rep.OK() {
		t.Fatal("an unreachable tool must be an environment problem")
	}

	// A cancelled run stops launching.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, _ := Select(Selection{Suites: []string{"core"}})
	tool = strictTool()
	rep = (&Runner{Launcher: tool, Tool: "t1"}).Run(ctx, p)
	if len(tool.calls) != 0 || statuses(rep)["CORE-01"] != Skipped || !strings.Contains(rep.Results[0].Reason, "interrupted") {
		t.Fatalf("cancelled run: %d launches, %+v", len(tool.calls), rep.Results[0])
	}

	// Stopping the run during a launch skips the rest without blaming the tool.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	interrupting := launcherFunc(func(lctx context.Context, req LaunchRequest) (Observation, error) {
		if req.Check == "CORE-03" {
			cancel()
			return Observation{}, &launch.UnreachableError{Method: http.MethodGet, URL: "http://localhost:5000/login", Err: lctx.Err()}
		}
		return Observation{Outcome: launch.Outcome{Verdict: launch.Accepted}}, nil
	})
	rep = (&Runner{Launcher: interrupting, Tool: "t1"}).Run(ctx, p)
	st = statuses(rep)
	if st["CORE-02"] != Passed || st["CORE-03"] != Skipped || st["CORE-04"] != Skipped || rep.Environment() {
		t.Fatalf("interrupted run: %v", st)
	}
}

type launcherFunc func(context.Context, LaunchRequest) (Observation, error)

func (f launcherFunc) Launch(ctx context.Context, req LaunchRequest) (Observation, error) {
	return f(ctx, req)
}

// What the tool sends back can fail a check the tool's verdict passes.
func TestRunnerJudgesWhatComesBack(t *testing.T) {
	tool := strictTool()
	tool.problems = map[string][]string{"CORE-05": {"aud names the platform", "nonce is present"}}
	rep, _ := run(t, tool, Selection{Checks: []string{"CORE-05", "CORE-06"}}, false)
	if st := statuses(rep); st["CORE-05"] != Failed || st["CORE-06"] != Passed || rep.OK() {
		t.Fatalf("statuses %v, OK %v", st, rep.OK())
	}
	r := rep.Results[0]
	if r.ID != "CORE-05" || r.Got != launch.Accepted || len(r.Attempts[0].Problems) != 2 ||
		r.Reason != "The tool accepted the launch, but what it sent failed: aud names the platform; nonce is present." {
		t.Fatalf("result: %+v", r)
	}
	for _, call := range tool.calls {
		if call.Message != lti.MessageDeepLinkingRequest || call.Judge == "" {
			t.Errorf("%s asked for %q judged by %q", call.Check, call.Message, call.Judge)
		}
	}
}
