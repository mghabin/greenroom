package httpserver

import (
	"context"
	"errors"
	"net/http"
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
	res, err := l.s.runLaunch(ctx,
		LaunchRequest{Tool: req.Tool, Role: string(req.As), MessageType: req.Message},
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
