package httpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/testtool"
)

func runChecks(t *testing.T, e *headlessEnv, sel checks.Selection) *checks.Report {
	t.Helper()
	p, err := checks.Select(sel)
	if err != nil {
		t.Fatal(err)
	}
	r := &checks.Runner{Launcher: e.srv.CheckLauncher(), Tool: "t1", Strict: true}
	return r.Run(context.Background(), p)
}

// A strict tool passes every check, through real launches (CHK-03, CHK-04).
func TestChecksPassAgainstStrictTool(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	rep := runChecks(t, e, checks.Selection{})
	for _, r := range rep.Results {
		if r.Status != checks.Passed {
			t.Errorf("%s %s: %s", r.ID, r.Status, r.Reason)
		}
	}
	if !rep.OK() || rep.Counts().Total != len(checks.All()) {
		t.Fatalf("counts %+v", rep.Counts())
	}

	// Every launch is in the event log under its check, and its tool
	// response step is OK because the verdict is the one the check wants.
	seen := map[string]bool{}
	for _, ex := range e.srv.Exchanges() {
		id, _, ok := strings.Cut(ex.Title, ": ")
		if !ok {
			t.Fatalf("exchange %q does not name its check", ex.Title)
		}
		seen[id] = true
		for _, st := range ex.Steps {
			if st.Name == "Tool response" && !st.OK {
				t.Errorf("%s: tool response step not OK: %s", ex.Title, st.Detail)
			}
		}
	}
	if len(seen) != len(checks.All()) {
		t.Fatalf("exchanges for %d checks, want %d", len(seen), len(checks.All()))
	}
}

// flaws maps each check to the tool bugs it must catch. Every check except
// the positive control has at least one, and checks with several attempts
// have one per attempt, so every attempt is shown to matter (QLT-03).
var flaws = map[string][]testtool.Flaw{
	"CORE-02": {testtool.InstructorsOnly},
	"CORE-03": {testtool.RequireOptionalClaims},
	"CORE-04": {testtool.RejectUnknownClaims},
	"CORE-05": {testtool.DropDeepLinkingData},
	"CORE-06": {testtool.UnnamedKey},
	"SEC-01":  {testtool.TrustUnknownKeys},
	"SEC-02":  {testtool.AllowAlgNone},
	"SEC-03":  {testtool.AlgFromHeader},
	"SEC-04":  {testtool.SkipSignature},
	"SEC-05":  {testtool.SkipIssuer},
	"SEC-06":  {testtool.SkipAudience},
	"SEC-07":  {testtool.SkipAuthorizedParty},
	"SEC-08":  {testtool.SkipExpiry},
	"SEC-09":  {testtool.SkipIssuedAt},
	"SEC-10":  {testtool.ReusableState, testtool.SkipNonce},
	"SEC-11":  {testtool.SkipStateMatch, testtool.StateOptional},
	"SEC-12":  {testtool.SkipDeployment},
	"SEC-13":  {testtool.VersionOptional, testtool.AnyVersion},
	"SEC-14":  {testtool.MessageTypeOptional, testtool.AnyMessageType},
	"SEC-15":  {testtool.SkipResourceLink},
	"SEC-16":  {testtool.SkipRoles},
	"SEC-17":  {testtool.SkipTargetLink},
	"SVC-01":  {testtool.LongAssertion},
	"SVC-02":  {testtool.ExtraScope},
	"SVC-03":  {testtool.PlainJSON},
	"SVC-04":  {testtool.WholeSecondTimestamps},
	"SVC-05":  {testtool.FirstPageOnly},
	"SVC-06":  {testtool.AppendToURL},
}

// Each flaw makes exactly its own check fail, and every other check pass:
// one failure points at one rule (CHK-03).
func TestEachFlawFailsExactlyItsCheck(t *testing.T) {
	for _, c := range checks.All() {
		if c.ID == checks.ControlID {
			continue
		}
		fs := flaws[c.ID]
		if len(fs) == 0 {
			t.Errorf("%s has no flaw that makes it fail", c.ID)
			continue
		}
		if len(c.Attempts) > 1 && len(fs) != len(c.Attempts) {
			t.Errorf("%s makes %d attempts but has %d flaws", c.ID, len(c.Attempts), len(fs))
		}
		for i, flaw := range fs {
			t.Run(string(flaw), func(t *testing.T) {
				t.Parallel()
				e := startHeadless(t, headlessOpts{flaws: []testtool.Flaw{flaw}})
				rep := runChecks(t, e, checks.Selection{})
				for _, r := range rep.Results {
					switch {
					case r.ID != c.ID && r.Status != checks.Passed:
						t.Errorf("%s: %s, want passed: %s", r.ID, r.Status, r.Reason)
					case r.ID == c.ID && r.Status != checks.Failed:
						t.Errorf("%s: %s, want failed: %s", r.ID, r.Status, r.Reason)
					case r.ID == c.ID:
						// The attempt the flaw targets is the one that fails.
						want := c.Expect
						if len(c.Attempts) > 1 {
							for j, a := range r.Attempts {
								if (a.Verdict == want) == (j == i) {
									t.Errorf("%s attempt %d (%s): %s", r.ID, j, a.Change, a.Verdict)
								}
							}
						}
					}
				}
				if rep.OK() {
					t.Error("the run passed")
				}
			})
		}
	}
}

// A rejection while the control fails proves nothing (CHK-04).
func TestChecksNeedTheControl(t *testing.T) {
	e := startHeadless(t, headlessOpts{badRedir: true})
	rep := runChecks(t, e, checks.Selection{Checks: []string{"SEC-05"}})
	if len(rep.Results) != 2 || rep.Results[0].Status != checks.Inconclusive || rep.Results[1].Status != checks.Inconclusive {
		t.Fatalf("results %+v", rep.Results)
	}
	if !strings.Contains(rep.Results[1].Reason, checks.ControlID) {
		t.Fatalf("reason %q", rep.Results[1].Reason)
	}
	if rep.Results[0].Attempts[0].ReachedTool || rep.Results[0].Got != launch.Inconclusive {
		t.Fatalf("control: %+v", rep.Results[0])
	}
}

// A check whose role the scenario lacks is skipped, not failed.
func TestCheckLauncherWithoutTheRole(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	_, err := e.srv.CheckLauncher().Launch(context.Background(), checks.LaunchRequest{
		Tool: "t1", Check: "CORE-02", Attempt: checks.Attempt{As: "Mentor"},
	})
	if !checks.IsUnavailable(err) || !strings.Contains(err.Error(), "no Mentor") {
		t.Fatalf("got %v, want an UnavailableError", err)
	}
}
