package httpserver_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/testtool"
)

// servicesTool gives the scenario's tool the roster scope and the actions
// that make the test tool read the roster and post a grade, for the
// services suite. The grade comes last: a check stops at the first action
// that fails, and a flaw in the score must not keep the roster unread.
func servicesTool(sc *scenario.Scenario) {
	t := &sc.Tools[0]
	t.Scopes = append(t.Scopes, "nrps.membership.readonly")
	t.Actions = &scenario.Actions{AfterLaunch: []scenario.Action{
		{Name: "read the roster", Request: scenario.ActionRequest{Path: "/api/roster"}},
		{Name: "post a grade", Request: scenario.ActionRequest{Method: http.MethodPost, Path: "/api/grade"}},
	}}
}

// The services suite judges the calls the actions make the tool send, and
// titles each with its check. The tool keeps its tokens, so only SVC-01's
// actions ask for them; the later checks judge the token requests behind
// the tokens their calls use.
func TestServicesChecks(t *testing.T) {
	e := startHeadless(t, headlessOpts{})
	rep := runChecks(t, e, checks.Selection{Suites: []string{"services"}})
	if outcome(rep) != "SVC-01 passed, SVC-02 passed, SVC-03 passed, SVC-04 passed" {
		t.Fatalf("services suite: %s: %+v", outcome(rep), rep.Results)
	}
	titles := map[string]int{}
	for _, ex := range e.srv.Exchanges() {
		check, rest, _ := strings.Cut(ex.Title, ": ")
		what, _, _ := strings.Cut(rest, " ")
		titles[check+" "+ex.Kind+" "+what]++
	}
	for title, want := range map[string]int{
		"SVC-01 TokenRequest Token": 2, "SVC-01 NRPS GET": 1, "SVC-01 AGS POST": 1,
		"SVC-02 TokenRequest Token": 0, "SVC-02 NRPS GET": 1, "SVC-02 AGS POST": 1,
		"SVC-04 TokenRequest Token": 0, "SVC-04 AGS POST": 1,
	} {
		if titles[title] != want {
			t.Errorf("%d exchanges titled %q, want %d: %v", titles[title], title, want, titles)
		}
	}
}

// A judged call names itself and the rule it broke.
func TestServicesCheckProblems(t *testing.T) {
	e := startHeadless(t, headlessOpts{flaws: []testtool.Flaw{testtool.PlainJSON}})
	rep := runChecks(t, e, checks.Selection{Checks: []string{"SVC-03"}})
	r := rep.Results[0]
	if r.Status != checks.Failed || !strings.HasPrefix(r.Reason, "The tool accepted the launch, but what it sent failed: "+
		"GET /nrps/c2/memberships: Accept asks for application/vnd.ims.lti-nrps.v2.membershipcontainer+json; POST /ags/c2/lineitems/") ||
		!strings.HasSuffix(r.Reason, "/scores: Content-Type is application/vnd.ims.lis.v1.score+json.") {
		t.Errorf("SVC-03: %s: %s", r.Status, r.Reason)
	}
}

// With nothing to judge, a services check is skipped, which does not fail
// the run, and says why.
func TestServicesChecksSkip(t *testing.T) {
	none := startHeadless(t, headlessOpts{noActions: true})
	rep := runChecks(t, none, checks.Selection{Suites: []string{"services"}})
	for _, r := range rep.Results {
		if r.Status != checks.Skipped || r.Reason != "Not run: the scenario gives t1 no actions, so it calls no services during the checks. "+
			"Add actions.after_launch with the requests that make it post a grade or read the roster." {
			t.Errorf("%s without actions: %s: %s", r.ID, r.Status, r.Reason)
		}
	}
	if !rep.OK() {
		t.Error("skipped checks failed the run")
	}

	idle := startHeadless(t, headlessOpts{actions: []scenario.Action{{Name: "look", Request: scenario.ActionRequest{Path: "/api/session"}}}})
	rep = runChecks(t, idle, checks.Selection{Suites: []string{"services"}})
	for _, r := range rep.Results {
		if r.Status != checks.Skipped || !strings.HasSuffix(r.Reason, ` while its launch and actions ran. Its actions: "look" got 200.`) {
			t.Errorf("%s with actions that call nothing: %s: %s", r.ID, r.Status, r.Reason)
		}
	}
}
