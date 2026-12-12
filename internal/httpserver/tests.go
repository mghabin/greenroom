package httpserver

import (
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/inspector"
	"github.com/mghabin/greenroom/internal/report"
)

// testState is what the inspector's Tests section knows: the run in
// progress or the last one, and each check's latest result for each tool
// (UI-02). One run goes at a time: checks run one after another, and a tool
// keeps state between launches.
type testState struct {
	mu     sync.Mutex
	run    *testRun
	latest map[string]map[string]latestResult // tool, then check ID
}

// testRun is a run of the checks started from the inspector.
type testRun struct {
	tool    string
	started time.Time
	total   int
	planned map[string]bool
	current string
	done    map[string]bool
	report  *checks.Report // set when the run ends
}

type latestResult struct {
	res checks.Result
	at  time.Time
}

// runObserver follows a run for the Tests section, as the command line's
// live output does.
type runObserver struct {
	s   *Server
	run *testRun
}

func (o runObserver) CheckStarted(c *checks.Check) {
	o.s.tests.mu.Lock()
	o.run.current = c.ID
	o.s.tests.mu.Unlock()
}

func (o runObserver) CheckDone(r checks.Result) {
	t := &o.s.tests
	t.mu.Lock()
	defer t.mu.Unlock()
	o.run.current, o.run.done[r.ID] = "", true
	if r.Status == checks.Skipped && r.Reason == checks.SkippedByChoice {
		return
	}
	if t.latest == nil {
		t.latest = map[string]map[string]latestResult{}
	}
	if t.latest[o.run.tool] == nil {
		t.latest[o.run.tool] = map[string]latestResult{}
	}
	t.latest[o.run.tool][r.ID] = latestResult{res: r, at: o.s.cfg.Now()}
}

// startTests starts running a plan against a tool, in the background, and
// returns "". When a run is in progress it starts nothing and returns that
// run's tool.
func (s *Server) startTests(tool string, plan *checks.Plan) (busy string) {
	s.tests.mu.Lock()
	if r := s.tests.run; r != nil && r.report == nil {
		s.tests.mu.Unlock()
		return r.tool
	}
	run := &testRun{tool: tool, started: s.cfg.Now(), planned: map[string]bool{}, done: map[string]bool{}}
	for _, c := range plan.Checks {
		run.planned[c.ID] = true
	}
	run.total = len(plan.Checks) + len(plan.Skipped)
	s.tests.run = run
	s.tests.mu.Unlock()

	go func() {
		runner := s.CheckRunner(tool)
		runner.Observer = runObserver{s, run}
		rep := runner.Run(s.ctx, plan)
		s.tests.mu.Lock()
		run.report = rep
		s.tests.mu.Unlock()
	}()
	return ""
}

// testsView builds the Tests section for a tool.
func (s *Server) testsView(tool *scenario.Tool) inspector.Tests {
	v := inspector.Tests{Tool: tool.Name, Tools: s.toolChoices(tool, func(name string) string { return "/tests?tool=" + url.QueryEscape(name) })}
	s.tests.mu.Lock()
	defer s.tests.mu.Unlock()
	run := s.tests.run
	switch {
	case run != nil && run.tool == tool.Name:
		v.Run = runView(run)
	case run != nil && run.report == nil:
		v.Busy = run.tool
	}
	for _, suite := range checks.Suites {
		ts := inspector.TestSuite{ID: string(suite), Name: suite.Name(), Intro: suite.Intro()}
		for _, c := range checks.All() {
			if c.Suite == suite {
				ts.Checks = append(ts.Checks, s.checkView(c, tool.Name, run))
			}
		}
		v.Suites = append(v.Suites, ts)
	}
	return v
}

// checkView is a check with its latest result against the tool, or where
// the run in progress has got to with it. Call it with s.tests.mu held.
func (s *Server) checkView(c *checks.Check, tool string, run *testRun) inspector.TestCheck {
	v := inspector.TestCheck{ID: c.ID, Title: c.Title, Severity: string(c.Severity)}
	if run != nil && run.tool == tool && run.report == nil && run.planned[c.ID] && !run.done[c.ID] {
		v.Status = "queued"
		if run.current == c.ID {
			v.Status = "running"
		}
		return v
	}
	lr, ok := s.tests.latest[tool][c.ID]
	if !ok {
		return v
	}
	withResult(&v, lr.res, false)
	v.At = lr.at
	return v
}

// withResult fills in a check's view with a result, as a run with or
// without --strict counts it.
func withResult(v *inspector.TestCheck, r checks.Result, strict bool) {
	v.Status, v.Reason = string(r.Status), r.Reason
	v.Blocks, v.Expected, v.Baseline = r.Blocks(strict), r.Expected(), report.BaselineNote(r)
	v.Warning = (r.Status == checks.Failed || r.Status == checks.Inconclusive) && !v.Blocks && !v.Expected
	for _, a := range r.Attempts {
		if a.Exchange != "" {
			v.Exchanges = append(v.Exchanges, a.Exchange)
		}
	}
}

// runView is a run as the inspector shows it. Call it with s.tests.mu held.
func runView(run *testRun) *inspector.TestRun {
	v := &inspector.TestRun{Tool: run.tool, Started: run.started, Total: run.total, Finished: len(run.done)}
	if run.report != nil {
		v.Done, v.OK, v.Finished = true, run.report.OK(), len(run.report.Results)
		v.Summary = report.Count(run.report).Line(run.report.Duration)
	}
	return v
}

// lastRun is the run in progress or the last one, for the home page.
func (s *Server) lastRun() *inspector.TestRun {
	s.tests.mu.Lock()
	defer s.tests.mu.Unlock()
	if s.tests.run == nil {
		return nil
	}
	return runView(s.tests.run)
}

// handleTests is the Tests section: GET /tests?tool=name (UI-02).
func (s *Server) handleTests(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		s.noSuchTool(w, r, inspector.SectionTests)
		return
	}
	s.page(w, r, http.StatusOK, inspector.SectionTests, "Tests", inspector.TestsView(s.testsView(tool)))
}

// handleTestsFragment is GET /fragments/tests?tool=name: the Tests section
// alone, which polls it while a run is in progress.
func (s *Server) handleTestsFragment(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		http.Error(w, "no such tool", http.StatusNotFound)
		return
	}
	s.render(w, r, http.StatusOK, inspector.TestsView(s.testsView(tool)))
}

// handleTestCheck is GET /tests/{id}?tool=name: one check, with what it does,
// why, how to pass it, and its latest result.
func (s *Server) handleTestCheck(w http.ResponseWriter, r *http.Request) {
	c, ok := checks.Lookup(r.PathValue("id"))
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if !ok || tool == nil {
		s.page(w, r, http.StatusNotFound, inspector.SectionTests, "Not found",
			inspector.NotFound("There is no check "+r.PathValue("id")+", or no tool "+r.URL.Query().Get("tool")+", in this Greenroom."))
		return
	}
	s.page(w, r, http.StatusOK, inspector.SectionTests, c.ID+" "+c.Title, inspector.TestDetailView(s.testDetail(c, tool)))
}

// handleTestCheckFragment is GET /fragments/tests/{id}?tool=name: one
// check's page alone, which the page polls while a run is in progress.
func (s *Server) handleTestCheckFragment(w http.ResponseWriter, r *http.Request) {
	c, ok := checks.Lookup(r.PathValue("id"))
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if !ok || tool == nil {
		http.Error(w, "no such check or tool", http.StatusNotFound)
		return
	}
	s.render(w, r, http.StatusOK, inspector.TestDetailView(s.testDetail(c, tool)))
}

// testDetail is one check's page for a tool.
func (s *Server) testDetail(c *checks.Check, tool *scenario.Tool) inspector.TestDetail {
	d := inspector.TestDetail{
		Tool: tool.Name, Suite: c.Suite.Name(), What: c.What, Why: c.Why, Fix: c.Fix,
		Tools: s.toolChoices(tool, func(name string) string { return "/tests/" + url.PathEscape(c.ID) + "?tool=" + url.QueryEscape(name) }),
	}
	for _, b := range c.Basis {
		d.Basis = append(d.Basis, inspector.BasisLink{Name: b.Name, Title: b.Title, URL: b.URL})
	}
	for _, a := range c.Attempts {
		d.Launches = append(d.Launches, "As "+string(a.As)+": "+a.Describe()+".")
	}
	s.tests.mu.Lock()
	d.Check = s.checkView(c, tool.Name, s.tests.run)
	d.Running = s.tests.run != nil && s.tests.run.report == nil
	s.tests.mu.Unlock()
	return d
}

// handleRunTests is POST /tests/run: start every check, one suite or one
// check against a tool, then show the Tests section, which follows the run
// as it goes. htmx gets the section; a plain form post is redirected to it.
func (s *Server) handleRunTests(w http.ResponseWriter, r *http.Request) {
	bad := func(status int, msg string) {
		s.page(w, r, status, inspector.SectionTests, "Run not started", inspector.NotFound(msg))
	}
	if err := r.ParseForm(); err != nil {
		bad(http.StatusBadRequest, "Greenroom could not read the form: "+err.Error()+".")
		return
	}
	tool := s.inspectorTool(r.PostForm.Get("tool"))
	if tool == nil {
		bad(http.StatusBadRequest, "The scenario has no tool named "+r.PostForm.Get("tool")+".")
		return
	}
	var sel checks.Selection
	if v := r.PostForm.Get("suite"); v != "" {
		sel.Suites = []string{v}
	}
	if v := r.PostForm.Get("check"); v != "" {
		sel.Checks = []string{v}
	}
	plan, err := checks.Select(sel)
	if err != nil {
		bad(http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusOK
	if busy := s.startTests(tool.Name, plan); busy != "" {
		status = http.StatusConflict
	}
	// Run from a check's own page, the run stays on that page.
	check, _ := checks.Lookup(r.PostForm.Get("check"))
	onCheck := r.PostForm.Get("view") == "check" && check != nil
	target := "/tests?tool=" + url.QueryEscape(tool.Name)
	if onCheck {
		target = "/tests/" + url.PathEscape(check.ID) + "?tool=" + url.QueryEscape(tool.Name)
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	w.Header().Set("HX-Push-Url", target)
	if onCheck {
		s.page(w, r, status, inspector.SectionTests, check.ID+" "+check.Title, inspector.TestDetailView(s.testDetail(check, tool)))
		return
	}
	s.page(w, r, status, inspector.SectionTests, "Tests", inspector.TestsView(s.testsView(tool)))
}
