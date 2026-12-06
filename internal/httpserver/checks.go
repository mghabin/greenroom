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
		defer l.s.startCheck(t.Name, req.Check)()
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

// startCheck records that a check's launch runs against a tool, until the
// returned function is called. Meanwhile the tool's service calls carry the
// check's ID in their titles.
func (s *Server) startCheck(tool, check string) (done func()) {
	s.mu.Lock()
	s.checking[tool] = check
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.checking[tool] == check {
			delete(s.checking, tool)
		}
		s.mu.Unlock()
	}
}

// duringCheck prefixes a service call's title with the check whose launch
// runs against the tool, as in "SVC-01: Token request from my-tool". A call
// whose token names no tool counts as the tool's under test when only one
// tool is being checked: no other tool is launched meanwhile.
func (s *Server) duringCheck(tool, title string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	check, ok := s.checking[tool]
	if !ok && tool == "" && len(s.checking) == 1 {
		for _, c := range s.checking {
			check, ok = c, true
		}
	}
	if !ok {
		return title
	}
	return check + ": " + title
}

// serviceCalls returns the token requests and service calls recorded since
// seq that came from the tool, or with no token Greenroom knows, which only
// the tool under test can have sent while its check runs; oldest first.
func (s *Server) serviceCalls(tool string, since uint64) []events.Exchange {
	var out []events.Exchange
	for _, ex := range s.log.Since(since) {
		switch ex.Kind {
		case kindToken, kindAGS, kindNRPS:
			if ex.Tool == tool || ex.Tool == "" {
				out = append(out, ex)
			}
		}
	}
	return out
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
// some kinds of exchange.
type serviceJudge struct {
	kinds []string
	step  string
	// covers picks the rules the check judges.
	covers func(step events.Step, c events.Check) bool
	// label names the call in a problem.
	label func(step events.Step) string
	// nothing says why the check is skipped when no call had such rules.
	nothing string
}

// noToken is why a check of token requests is skipped.
const noToken = "the tool asked for no token, and used none, while its launch and actions ran."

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
		nothing: "the tool made no grade or roster call while its launch and actions ran.",
	},
	checks.JudgeScores: {
		kinds: []string{kindAGS}, step: stepServiceCall,
		covers: func(step events.Step, c events.Check) bool {
			return isScorePost(step) && slices.Contains(scoreParams, c.Param) && c.Rule != services.RuleNewerScore
		},
		label:   callName,
		nothing: "the tool posted no score while its launch and actions ran.",
	},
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
