package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
)

// stepKeySet names the step that records the audit of a tool's key set.
const stepKeySet = "Key set"

// CheckLauncher returns the platform as a checks.Launcher: each launch a
// check asks for runs headless, like RunLaunch, with the check's mutation.
// What a deep linking request brings back is judged as the attempt says.
func (s *Server) CheckLauncher() checks.Launcher { return checkLauncher{s} }

// CheckRunner returns a runner for one tool's checks, with the scenario's
// baseline read against the platform's clock (CHK-06). greenroom test, the
// inspector's Tests section and the MCP server all take theirs from here, so
// they agree on what the baseline excuses. The caller sets Strict and
// Observer.
func (s *Server) CheckRunner(tool string) *checks.Runner {
	return &checks.Runner{Launcher: s.CheckLauncher(), Tool: tool, Baseline: checks.BaselineOf(s.sc.Baseline), Now: s.cfg.Now}
}

type checkLauncher struct{ s *Server }

func (l checkLauncher) Launch(ctx context.Context, req checks.LaunchRequest) (checks.Observation, error) {
	t := l.tool(req.Tool)
	if t != nil && req.Actions && len(t.AfterLaunch()) == 0 {
		return checks.Observation{}, &checks.UnavailableError{
			Reason: "the scenario gives " + t.Name + " no actions, so it calls no services during the checks. Add actions.after_launch with the requests that make it post a grade or read the roster.",
		}
	}
	if t != nil && req.Message == lti.MessageDeepLinkingRequest && t.DeepLinkingURL == "" {
		return checks.Observation{}, &checks.UnavailableError{
			Reason: t.Name + " has no deep_linking_url, so it takes no deep linking requests. Set one in the scenario to check deep linking.",
		}
	}
	if t != nil && req.Judge == checks.JudgeKeySet && t.JWKSURL == "" {
		return checks.Observation{}, &checks.UnavailableError{
			Reason: "the scenario gives no jwks_url for " + t.Name + ", so there is no published key set to check. Set jwks_url to where the tool publishes its keys.",
		}
	}
	if t != nil {
		defer l.s.startCheck(t.Name, req.Check, req.Condition)()
	}
	since := l.s.log.Seq()
	res, err := l.s.runLaunch(ctx,
		LaunchRequest{Tool: req.Tool, Role: string(req.As), MessageType: req.Message, Actions: req.Actions},
		checkRun{id: req.Check, mutation: req.Mutation, expect: req.Expect})
	var bad *BadLaunchError
	if errors.As(err, &bad) && bad.Param == "role" {
		return checks.Observation{}, &checks.UnavailableError{
			Reason: "the scenario has no " + string(req.As) + " to launch as. " + bad.Fix,
		}
	}
	if res == nil {
		return checks.Observation{}, err
	}
	obs := checks.Observation{Exchange: res.Exchange, ReachedTool: res.ReachedTool, Outcome: res.Outcome}
	if req.Judge == "" || err != nil || obs.Verdict != launch.Accepted {
		return obs, err
	}
	if req.Actions && t != nil {
		return l.judgeCalls(req.Judge, t.Name, since, res.Actions, obs)
	}
	if dl := res.DeepLinking; dl == nil || !dl.Responded {
		return obs, &checks.UnavailableError{
			Reason: "the tool answered the deep linking request with a page, such as a content picker, instead of a response, and Greenroom's browser does not pick content. " +
				"Pick content in a browser tab with Add content in the inspector, or have the tool answer test requests by itself.",
		}
	}
	step, ok := l.s.lastStep(res.Exchange, stepDeepLinkingResponse)
	if !ok {
		obs.Problems = []string{"the return URL recorded no response"}
		return obs, nil
	}
	switch req.Judge {
	case checks.JudgeResponse:
		obs.Problems = failedChecks(step.Checks)
	case checks.JudgeKeySet:
		obs.Problems = l.judgeKeySet(ctx, req.Check, t, res.Exchange, step)
	}
	return obs, nil
}

// tool finds the tool a check runs against: by name, or the scenario's
// first when the name is empty. It is nil for a name the scenario lacks.
func (l checkLauncher) tool(name string) *scenario.Tool {
	if name == "" {
		return &l.s.sc.Tools[0]
	}
	t, _ := l.s.sc.Tool(name)
	return t
}

// judgeKeySet judges whether the tool signed its deep linking response with
// a key it publishes: the response's signature, and the key set at the
// tool's jwks_url, fetched again as a platform would and audited against the
// response's kid (services.AuditKeySet). The audit becomes a step of the
// exchange, so the inspector shows every rule.
func (l checkLauncher) judgeKeySet(ctx context.Context, check string, t *scenario.Tool, exchange string, response events.Step) []string {
	var problems []string
	for _, c := range response.Checks {
		if !c.OK && (c.Param == "JWT" || c.Param == "signature") {
			problems = append(problems, c.Param+" "+c.Rule)
		}
	}
	kid := ""
	if response.Token != nil {
		kid, _ = response.Token.Header["kid"].(string)
	}
	step := events.Step{Name: stepKeySet, Request: &events.Message{Method: http.MethodGet, URL: t.JWKSURL}}
	body, err := l.s.fetchKeySet(ctx, t.JWKSURL)
	if err != nil {
		step.Checks = []events.Check{{
			Param: "jwks_url", Rule: "serves the tool's key set", Got: err.Error(), Want: "a JSON Web Key Set",
			Fix: "Serve your public keys as a JSON Web Key Set at your jwks_url.",
		}}
	} else {
		step.Checks = services.AuditKeySet(body, kid)
	}
	failed := failedChecks(step.Checks)
	step.At, step.OK = l.s.cfg.Now(), len(failed) == 0
	step.Detail = "Fetched the key set at " + t.JWKSURL + " for check " + check + " and checked it against the kid of the deep linking response. "
	if step.OK {
		step.Detail += "It passed every check."
	} else {
		step.Detail += "Failed: " + strings.Join(failed, "; ") + "."
	}
	l.s.log.Add(exchange, step)
	return append(problems, failed...)
}

// running is a check whose launch runs against a tool.
type running struct {
	check     string
	condition checks.Condition
	// query is what Greenroom adds to the service URLs it gives the tool
	// under QueryInServiceURLs, such as greenroom=4f2a9c1e (SVC-06).
	query string
}

// queryParam is the query parameter Greenroom adds to service URLs under
// QueryInServiceURLs: its own name, so a tool's logs show where it came from.
const queryParam = "greenroom"

// startCheck records that a check's launch runs against a tool, until the
// returned function is called. Meanwhile the tool's service calls carry the
// check's ID in their titles and are answered under the condition.
func (s *Server) startCheck(tool, check string, condition checks.Condition) (done func()) {
	r := running{check: check, condition: condition}
	if condition == checks.QueryInServiceURLs {
		r.query = queryParam + "=" + s.cfg.IDs.New("q")
	}
	s.mu.Lock()
	s.checking[tool] = r
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.checking[tool] == r {
			delete(s.checking, tool)
		}
		s.mu.Unlock()
	}
}

// runningFor returns the check whose launch runs against the tool. A call
// whose token names no tool counts as the tool's under test when only one
// tool is being checked: no other tool is launched meanwhile.
func (s *Server) runningFor(tool string) (running, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.checking[tool]
	if !ok && tool == "" && len(s.checking) == 1 {
		for _, only := range s.checking {
			r, ok = only, true
		}
	}
	return r, ok
}

// duringCheck prefixes a service call's title with the check whose launch
// runs against the tool, as in "SVC-01: Token request from my-tool".
func (s *Server) duringCheck(tool, title string) string {
	if r, ok := s.runningFor(tool); ok {
		return r.check + ": " + title
	}
	return title
}

// serviceQuery is the query Greenroom adds to the service URLs it gives the
// tool now: empty, unless a check runs under QueryInServiceURLs (SVC-06).
func (s *Server) serviceQuery(tool string) string {
	r, _ := s.runningFor(tool)
	return r.query
}

// rosterPageSize is the most members a roster page holds for the tool now:
// one while a check runs under PagedRoster (SVC-05), else the default.
func (s *Server) rosterPageSize(tool string) int {
	if r, _ := s.runningFor(tool); r.condition == checks.PagedRoster {
		return 1
	}
	return 0
}

// keepsQuery is the rule that a service call kept the query Greenroom gave
// the tool's service URLs, recorded while a check runs under
// QueryInServiceURLs (SVC-06). It does not refuse the call.
func (s *Server) keepsQuery(tool string, r *http.Request) (events.Check, bool) {
	q := s.serviceQuery(tool)
	if q == "" {
		return events.Check{}, false
	}
	_, want, _ := strings.Cut(q, "=")
	got := r.URL.Query()[queryParam]
	ok := len(got) == 1 && got[0] == want
	c := events.Check{
		Param: "URL", Rule: "keeps the query the platform gave it", OK: ok, Got: r.URL.RawQuery, Want: "a query with " + q,
	}
	if !ok {
		c.Fix = "Call the URL the platform gave you as it is, query and all. To add /scores or /results, add them to the path, before the query; to add limit or role, add them to the query."
	}
	return c, true
}

// serviceCalls returns the token requests and service calls recorded since
// seq that came from the tool, or with no token Greenroom knows, which only
// the tool under test can have sent while its check runs; oldest first.
func (s *Server) serviceCalls(tool string, since uint64) []events.Exchange {
	var out []events.Exchange
	for _, ex := range s.log.Since(since) {
		if isServiceCall(ex, tool) {
			out = append(out, ex)
		}
	}
	return out
}

// isServiceCall reports whether an exchange is a token request or service
// call from the tool, or from a caller Greenroom could not tell.
func isServiceCall(ex events.Exchange, tool string) bool {
	switch ex.Kind {
	case kindToken, kindAGS, kindNRPS:
		return ex.Tool == tool || ex.Tool == ""
	}
	return false
}

// tokenRequests returns the token requests among the calls, then those that
// issued the tokens the other calls used, which a tool may have kept from
// before the check began, while the event log still holds them.
func (s *Server) tokenRequests(calls []events.Exchange) []events.Exchange {
	var out []events.Exchange
	seen := map[string]bool{}
	for _, ex := range calls {
		if ex.Kind == kindToken && !seen[ex.ID] {
			seen[ex.ID] = true
			out = append(out, ex)
		}
	}
	for _, ex := range calls {
		step, ok := firstStep(ex, stepServiceCall)
		id, _ := step.Data[dataTokenRequest].(string)
		if !ok || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if req, ok := s.log.Get(id); ok {
			out = append(out, req)
		}
	}
	return out
}

// judgeCalls judges the token requests and service calls the tool made
// while the attempt's launch and its actions ran (CFG-08), by the rules the
// judge covers. A call with none of those rules, such as one refused for
// its token, is not judged; with nothing to judge the check is skipped.
func (l checkLauncher) judgeCalls(j checks.Judge, tool string, since uint64, actions []ActionResult, obs checks.Observation) (checks.Observation, error) {
	judge, ok := serviceJudges[j]
	if !ok {
		return obs, fmt.Errorf("checks with actions have no judge %q", j)
	}
	calls := l.s.serviceCalls(tool, since)
	if j == checks.JudgeAssertions || j == checks.JudgeScopes {
		calls = l.s.tokenRequests(calls)
	}
	if judge.custom != nil {
		problems, skip := judge.custom(calls)
		if skip != "" {
			return obs, &checks.UnavailableError{Reason: skip + actionsGot(actions)}
		}
		obs.Problems = problems
		return obs, nil
	}
	var problems []string
	judged := 0
	for _, ex := range calls {
		step, ok := firstStep(ex, judge.step)
		if !ok || !slices.Contains(judge.kinds, ex.Kind) {
			continue
		}
		covered := false
		for _, c := range step.Checks {
			if !judge.covers(step, c) {
				continue
			}
			covered = true
			if p := judge.label(step) + ": " + c.Param + " " + c.Rule; !c.OK && !slices.Contains(problems, p) {
				problems = append(problems, p)
			}
		}
		if covered {
			judged++
		}
	}
	if judged == 0 {
		return obs, &checks.UnavailableError{Reason: judge.nothing + actionsGot(actions)}
	}
	obs.Problems = problems
	return obs, nil
}

// serviceJudge is what a services check judges: the rules of one step of
// some kinds of exchange, or what custom finds in the calls.
type serviceJudge struct {
	// custom judges calls by more than their rules. It returns the problems,
	// or why there was nothing to judge.
	custom func(calls []events.Exchange) (problems []string, skip string)
	kinds  []string
	step   string
	// covers picks the rules the check judges.
	covers func(step events.Step, c events.Check) bool
	// label names the call in a problem.
	label func(step events.Step) string
	// nothing says why the check is skipped when no call had such rules.
	nothing string
}

// Why a services check is skipped.
const (
	noToken = "the tool asked for no token, and used none, while its launch and actions ran."
	noCall  = "the tool made no grade or roster call while its launch and actions ran."
)

// scoreParams are the parts of a score that SVC-04 judges.
var scoreParams = []string{"body", "userId", "timestamp", "activityProgress", "gradingProgress", "scoreGiven", "scoreMaximum"}

var serviceJudges = map[checks.Judge]serviceJudge{
	checks.JudgeAssertions: {
		kinds: []string{kindToken}, step: stepTokenRequest,
		covers:  func(_ events.Step, c events.Check) bool { return c.Param != "scope" },
		label:   func(events.Step) string { return "token request" },
		nothing: noToken,
	},
	checks.JudgeScopes: {
		kinds: []string{kindToken}, step: stepTokenRequest,
		covers:  func(_ events.Step, c events.Check) bool { return c.Param == "scope" },
		label:   func(events.Step) string { return "token request" },
		nothing: noToken,
	},
	checks.JudgeMediaTypes: {
		kinds: []string{kindAGS, kindNRPS}, step: stepServiceCall,
		covers:  func(_ events.Step, c events.Check) bool { return c.Param == "Accept" || c.Param == "Content-Type" },
		label:   callName,
		nothing: noCall,
	},
	checks.JudgeScores: {
		kinds: []string{kindAGS}, step: stepServiceCall,
		covers: func(step events.Step, c events.Check) bool {
			return isScorePost(step) && slices.Contains(scoreParams, c.Param) && c.Rule != services.RuleNewerScore
		},
		label:   callName,
		nothing: "the tool posted no score while its launch and actions ran.",
	},
	checks.JudgePaging: {custom: judgePaging},
	checks.JudgeServiceURLs: {
		kinds: []string{kindAGS, kindNRPS}, step: stepServiceCall,
		covers: func(_ events.Step, c events.Check) bool {
			return c.Param == "URL" || c.Param == "context" || c.Param == "line item"
		},
		label:   callName,
		nothing: noCall,
	},
}

// judgePaging judges whether the tool requested every roster page that a
// Link: rel="next" header pointed it to (SVC-05).
func judgePaging(calls []events.Exchange) (problems []string, skip string) {
	type pointer struct{ from, to string }
	var nexts []pointer
	requested := map[string]bool{}
	read := false
	for _, ex := range calls {
		call, ok := firstStep(ex, stepServiceCall)
		if ex.Kind != kindNRPS || !ok || call.Request == nil {
			continue
		}
		read = true
		requested[samePage(call.Request.URL)] = true
		if resp, ok := firstStep(ex, stepServiceResponse); ok && resp.Response != nil {
			for _, link := range resp.Response.Header["Link"] {
				if to := linkNext(link); to != "" {
					nexts = append(nexts, pointer{callName(call), to})
				}
			}
		}
	}
	switch {
	case !read:
		return nil, "the tool read no roster while its launch and actions ran."
	case len(nexts) == 0:
		return nil, "every roster page the tool read was the last, even at one member a page. Give the launch's context more members to check paging."
	}
	for _, p := range nexts {
		if !requested[samePage(p.to)] {
			problems = append(problems, fmt.Sprintf(`%s: Link rel="next" pointed to %s, which the tool never requested`, p.from, pathAndQuery(p.to)))
		}
	}
	return problems, ""
}

// samePage is a URL's path and query, the query in a fixed order, so that
// two URLs for the same page compare equal.
func samePage(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Path + "?" + u.Query().Encode()
}

// pathAndQuery is a URL without its scheme and host, for people.
func pathAndQuery(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.RequestURI()
	}
	return raw
}

// linkNext returns the URL a Link header value marks rel="next", if any.
func linkNext(value string) string {
	for _, part := range strings.Split(value, ",") {
		target, params, ok := strings.Cut(strings.TrimSpace(part), ";")
		target = strings.TrimSpace(target)
		if ok && strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") &&
			strings.Contains(strings.ReplaceAll(params, " ", ""), `rel="next"`) {
			return target[1 : len(target)-1]
		}
	}
	return ""
}

// isScorePost reports whether a service call posts a score (AGS 2.0, section 3.4).
func isScorePost(step events.Step) bool {
	if step.Request == nil || step.Request.Method != http.MethodPost {
		return false
	}
	u, err := url.Parse(step.Request.URL)
	return err == nil && strings.HasSuffix(u.Path, "/scores")
}

// callName names a service call by its method and path, as in
// "POST /ags/bio-101/lineitems/li-1/scores".
func callName(step events.Step) string {
	if step.Request == nil {
		return "a service call"
	}
	path := step.Request.URL
	if u, err := url.Parse(path); err == nil {
		path = u.Path
	}
	return step.Request.Method + " " + path
}

// firstStep returns an exchange's first step with the name.
func firstStep(ex events.Exchange, name string) (events.Step, bool) {
	for _, st := range ex.Steps {
		if st.Name == name {
			return st, true
		}
	}
	return events.Step{}, false
}

// actionsGot says what each action that ran got, for a check that found
// nothing to judge.
func actionsGot(actions []ActionResult) string {
	if len(actions) == 0 {
		return ""
	}
	parts := make([]string, len(actions))
	for i, a := range actions {
		got := "no response"
		if a.Status != 0 {
			got = strconv.Itoa(a.Status)
		}
		parts[i] = fmt.Sprintf("%q got %s", a.Name, got)
	}
	return " Its actions: " + strings.Join(parts, ", ") + "."
}
