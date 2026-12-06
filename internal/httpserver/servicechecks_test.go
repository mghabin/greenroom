package httpserver_test

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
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
	if outcome(rep) != "SVC-01 passed, SVC-02 passed, SVC-03 passed, SVC-04 passed, SVC-05 passed, SVC-06 passed" {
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
		// The roster one member a page: Kim Teacher's page, then Lou Other's.
		"SVC-05 NRPS GET": 2,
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

// Under SVC-05, Greenroom pages the roster one member at a time: a tool that
// stops after the first page fails, naming the page it never read.
func TestServicesPaging(t *testing.T) {
	e := startHeadless(t, headlessOpts{flaws: []testtool.Flaw{testtool.FirstPageOnly}})
	rep := runChecks(t, e, checks.Selection{Checks: []string{"SVC-05"}})
	if r := rep.Results[0]; r.Status != checks.Failed || r.Reason != "The tool accepted the launch, but what it sent failed: "+
		`GET /nrps/c2/memberships: Link rel="next" pointed to /nrps/c2/memberships?limit=1&page=2, which the tool never requested.` {
		t.Errorf("SVC-05: %s: %s", r.Status, r.Reason)
	}
	// Outside the check, the roster is one page again.
	res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c2", User: "teacher", Actions: true})
	if err != nil || len(res.Actions) != 2 || !res.Actions[0].OK {
		t.Fatalf("launch with actions: %v %+v", err, res)
	}
	for _, ex := range e.srv.Exchanges() {
		if st := ex.Steps[len(ex.Steps)-1]; ex.Kind == "NRPS" && !strings.HasPrefix(ex.Title, "SVC-05: ") && st.Response.Header["Link"] != nil {
			t.Errorf("a roster page after the check has a next page: %+v", st.Response)
		}
	}
}

// Under SVC-06, every service URL Greenroom gives the tool has a query. A
// tool that adds /scores after it posts to the line item instead: Greenroom
// records the call, answers 405, and the check names both rules it broke.
func TestServiceURLs(t *testing.T) {
	e := startHeadless(t, headlessOpts{flaws: []testtool.Flaw{testtool.AppendToURL}})
	rep := runChecks(t, e, checks.Selection{Checks: []string{"SVC-06"}})
	r := rep.Results[0]
	if r.Status != checks.Failed || !regexp.MustCompile(`^The tool accepted the launch, but what it sent failed: `+
		`POST /ags/c2/lineitems/[^:]+: URL is an endpoint Greenroom serves; POST /ags/c2/lineitems/[^:]+: URL keeps the query the platform gave it\.$`).MatchString(r.Reason) {
		t.Fatalf("SVC-06: %s: %s", r.Status, r.Reason)
	}
	var post *events.Exchange
	for _, ex := range e.srv.Exchanges() {
		if ex.Kind == "AGS" && strings.Contains(ex.Title, "(no such endpoint)") {
			post = &ex
		}
	}
	if post == nil || !strings.HasPrefix(post.Title, "SVC-06: POST /ags/c2/lineitems/") || post.Steps[1].Response.Status != http.StatusMethodNotAllowed ||
		!strings.Contains(post.Steps[0].Request.URL, "?greenroom=q_") || !strings.HasSuffix(post.Steps[0].Request.URL, "/scores") {
		t.Fatalf("the misdirected score: %+v", post)
	}

	// The strict tool keeps the query, adding /scores to the path.
	strict := startHeadless(t, headlessOpts{})
	if rep := runChecks(t, strict, checks.Selection{Checks: []string{"SVC-06"}}); outcome(rep) != "SVC-06 passed" {
		t.Fatalf("strict tool: %+v", rep.Results)
	}
	for _, ex := range strict.srv.Exchanges() {
		if call := ex.Steps[0]; (ex.Kind == "AGS" || ex.Kind == "NRPS") && !strings.Contains(call.Request.URL, "?greenroom=q_") {
			t.Errorf("a call without the query: %s", call.Request.URL)
		}
	}
}

// A call to a URL no endpoint serves is recorded with the rule it broke, and
// answered 404, or 405 with Allow when the path takes other methods.
func TestUnknownServiceURL(t *testing.T) {
	srv, platform := startAGS(t)
	token := accessToken(t, platform, "t1", "https://purl.imsglobal.org/spec/lti-ags/scope/score")
	resp, _ := do(t, http.MethodPost, platform+"/ags/c1/lineitems/1", token, "application/vnd.ims.lis.v1.score+json", "{}")
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "GET, PUT, DELETE" {
		t.Errorf("POST to a line item: %d, Allow %q", resp.StatusCode, resp.Header.Get("Allow"))
	}
	if resp, _ := do(t, http.MethodGet, platform+"/nrps/c1/people", token, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET a roster path no endpoint serves: %d", resp.StatusCode)
	}
	ex := srv.Exchanges()
	if len(ex) < 2 || ex[0].Kind != "NRPS" || ex[1].Kind != "AGS" || ex[1].Title != "POST /ags/c1/lineitems/1 (no such endpoint) (t1)" ||
		ex[1].Steps[0].Checks[0].Rule != "is an endpoint Greenroom serves" || ex[1].Steps[0].Data["token_request"] == nil {
		t.Fatalf("exchanges: %+v", ex[:min(2, len(ex))])
	}
}
