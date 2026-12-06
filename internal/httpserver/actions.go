package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

// actionBodyLimit is how much of an action's response the event log keeps.
const actionBodyLimit = 2048

// ActionResult is what one of the tool's after_launch actions got (CFG-08).
type ActionResult struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	// Status is the tool's HTTP status; zero when the action got no response.
	Status int `json:"status,omitempty"`
	// Detail says what the action got, or why it failed.
	Detail string `json:"detail"`
}

// runActions sends the tool's after_launch actions in the launch's browser
// session, with its cookies, as the user's next clicks would (CFG-08). Each
// one is a step of the launch's exchange. They run in order, and stop at the
// first that fails: the ones after it usually depend on it.
func (s *Server) runActions(ctx context.Context, agent *launch.Agent, t *scenario.Tool, exchange string) []ActionResult {
	actions := t.AfterLaunch()
	out := make([]ActionResult, 0, len(actions))
	base, err := url.Parse(t.TargetLinkURI)
	if err != nil {
		return out // the scenario's validation makes this unreachable
	}
	for i, a := range actions {
		res, step := s.runAction(ctx, agent, base, a)
		if !res.OK && i < len(actions)-1 {
			step.Detail += " Greenroom stopped there, before " + plural(len(actions)-1-i, "more action") + "."
		}
		s.log.Add(exchange, step)
		out = append(out, res)
		if !res.OK {
			break
		}
	}
	return out
}

func (s *Server) runAction(ctx context.Context, agent *launch.Agent, base *url.URL, a scenario.Action) (ActionResult, events.Step) {
	res := ActionResult{Name: a.Name}
	step := events.Step{At: s.cfg.Now(), Name: "Action: " + a.Name}
	target, err := base.Parse(a.Request.Path)
	if err != nil {
		res.Detail = fmt.Sprintf("The path %q is not a path on the tool's site: %v.", a.Request.Path, err)
		step.Detail = res.Detail
		return res, step
	}
	f := launch.FetchRequest{Method: a.Request.Method, URL: target.String(), Header: http.Header{}}
	for k, v := range a.Request.Headers {
		f.Header.Set(k, v)
	}
	req := &events.Message{Method: f.Method, URL: f.URL}
	switch {
	case a.Request.JSON != nil:
		body, err := json.Marshal(a.Request.JSON)
		if err != nil {
			res.Detail = "The action's json cannot be sent as JSON: " + err.Error() + "."
			step.Detail = res.Detail
			return res, step
		}
		f.Body, f.ContentType, req.Body = body, "application/json", string(body)
	case len(a.Request.Form) > 0:
		form := url.Values{}
		for k, v := range a.Request.Form {
			form.Set(k, v)
		}
		f.Body, f.ContentType, req.Params = []byte(form.Encode()), "application/x-www-form-urlencoded", form
	}
	step.Request = req

	hop, err := agent.Fetch(ctx, f)
	if err != nil {
		var unreachable *launch.UnreachableError
		if errors.As(err, &unreachable) {
			res.Detail = "The tool did not answer: " + err.Error() + "."
		} else {
			res.Detail = "Greenroom did not send it: " + err.Error() + "."
		}
		step.Detail = res.Detail
		return res, step
	}
	body, cut := hop.Body, ""
	if len(body) > actionBodyLimit {
		body, cut = body[:actionBodyLimit], " (the first 2 KB)"
	}
	step.Response = &events.Message{Status: hop.Status, Header: hop.Header, Body: string(body)}
	res.Status = hop.Status
	want, ok := "a 2xx status", hop.Status >= 200 && hop.Status < 300
	if a.Expect != nil {
		want, ok = fmt.Sprintf("status %d", a.Expect.Status), hop.Status == a.Expect.Status
	}
	res.OK, step.OK = ok, ok
	if ok {
		res.Detail = fmt.Sprintf("%s %s answered %d.", f.Method, a.Request.Path, hop.Status)
	} else {
		res.Detail = fmt.Sprintf("%s %s answered %d, not %s. The response%s is in the exchange.", f.Method, a.Request.Path, hop.Status, want, cut)
	}
	step.Detail = res.Detail
	return res, step
}
