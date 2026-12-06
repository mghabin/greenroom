package httpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

func TestLaunchActions(t *testing.T) {
	withActions := func(sc *scenario.Scenario) {
		sc.Tools[0].Actions = &scenario.Actions{AfterLaunch: []scenario.Action{
			{Name: "read the session", Request: scenario.ActionRequest{Path: "/api/session"}},
			{Name: "post a note", Request: scenario.ActionRequest{Method: "post", Path: "/api/notes?draft=1", JSON: map[string]any{"text": "hi"}},
				Expect: &scenario.ActionExpect{Status: 201}},
			{Name: "never sent", Request: scenario.ActionRequest{Path: "/api/session"}},
		}}
	}
	e := startEnv(t, envOpts{loginMethod: "post", scenario: withActions})
	ctx := context.Background()

	// Actions run in the launch's session, in order, and stop at the first that fails.
	res, err := e.srv.RunLaunch(ctx, httpserver.LaunchRequest{Context: "c2", User: "teacher", Actions: true})
	if err != nil {
		t.Fatal(err)
	}
	a := res.Actions
	if res.Verdict != launch.Accepted || len(a) != 2 || !a[0].OK || a[0].Status != 200 || a[1].OK || a[1].Status != 404 ||
		a[1].Detail != "POST /api/notes?draft=1 answered 404, not status 201. The response is in the exchange." {
		t.Fatalf("actions: %+v", a)
	}
	ex, _ := e.srv.Exchange(res.Exchange)
	var session, note string
	for _, st := range ex.Steps {
		switch st.Name {
		case "Action: read the session":
			if st.OK && st.Response != nil {
				session = st.Response.Body
			}
		case "Action: post a note":
			if !st.OK && st.Request != nil && st.Request.Body == `{"text":"hi"}` {
				note = st.Detail
			}
		}
	}
	if !strings.Contains(session, `"sub":"teacher"`) || !strings.HasSuffix(note, "Greenroom stopped there, before 1 more action.") || ex.OK() {
		t.Errorf("action steps: session %q, note %q, steps %+v", session, note, ex.Steps)
	}

	// The inspector offers headless launches with the actions.
	if _, page := get(t, e.platform+"/", nil); !strings.Contains(page, "Run with actions") {
		t.Error("the inspector offers no headless launch with actions")
	}

	// Without asking, or after a launch the tool rejected, no action runs.
	if res, err := e.srv.RunLaunch(ctx, httpserver.LaunchRequest{Context: "c2", User: "teacher"}); err != nil || res.Actions != nil {
		t.Errorf("actions without asking: %v %+v", err, res)
	}
	strict := startEnv(t, envOpts{loginMethod: "post", scenario: withActions, tool: func(c *testtool.Config) {
		c.Flaws = []testtool.Flaw{testtool.InstructorsOnly}
	}})
	if res, err := strict.srv.RunLaunch(ctx, httpserver.LaunchRequest{Context: "c1", User: "learner", Actions: true}); err != nil ||
		res.Verdict != launch.Rejected || res.Actions != nil {
		t.Errorf("actions after a rejected launch: %v %+v", err, res)
	}
}
