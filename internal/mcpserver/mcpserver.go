// Package mcpserver offers Greenroom to AI coding agents over the Model
// Context Protocol (MCP-01 to MCP-05): tools to read the registration, launch
// the tool, read the exchanges, run the checks and explain them; resources
// for the scenario, its schema and the check catalogue; and prompts for the
// usual tasks.
//
// Every tool works through the running platform, so an agent can reach only
// Greenroom and the tools in the scenario (SAFE-03, MCP-06). Results are JSON
// objects that start with a one-line summary and stay small: lists carry IDs,
// and get_exchange gives the details (MCP-04).
package mcpserver

//go:generate go run ../tools/refdocs -page mcp -out ../../docs/reference/mcp.md

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/report"
)

// Instructions tell an agent how to use the tools together.
const Instructions = `Greenroom is a mock LMS that launches an LTI 1.3 tool and checks how it handles valid and forged launches.
Start with get_registration to see what the tool must be configured with, then launch to make a valid launch.
run_checks runs the conformance and security checks; for each failure, explain_check says why it matters and how to fix it,
and get_exchange shows every message of a launch. Fix the tool, then run the failing checks again.
view_gradebook shows the grades the tool posted through grade passback.
rotate_keys makes Greenroom sign with a new key, to test that the tool fetches the key set again for a kid it has not seen.`

// New returns an MCP server for the platform srv.
func New(srv *httpserver.Server, version string) *mcp.Server {
	return build(handlers{srv: srv}, version)
}

// build registers the tools, resources and prompts. Markdown builds a server
// with no platform, only to list them.
func build(h handlers, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "greenroom", Version: version},
		&mcp.ServerOptions{Instructions: Instructions})
	// Every tool is closed-world: it reaches only Greenroom and the scenario's
	// tools. Launches change only Greenroom's event log and the tools' own
	// state, so they are not destructive (MCP-03).
	readOnly := mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	launches := mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}
	// A rotation replaces Greenroom's signing key: once the old key retires,
	// tokens it signed no longer verify. That is destructive, if only to
	// Greenroom's own state (KEY-02).
	rotates := mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)}
	tool := func(name, title string, a mcp.ToolAnnotations, description string) *mcp.Tool {
		a.Title = title // for clients that look for the title among the annotations
		return &mcp.Tool{Name: name, Title: title, Description: description, Annotations: &a}
	}
	mcp.AddTool(s, tool("get_registration", "Get the registration", readOnly,
		"The values the tool must be configured with to trust Greenroom: issuer, client ID, deployment IDs, auth URL and key set URL."),
		h.registration)
	mcp.AddTool(s, tool("launch", "Launch the tool", launches,
		"Launches the tool as a user of the scenario, with Greenroom's headless browser, and says whether the tool accepted. "+
			"Returns the verdict and the exchange ID; get_exchange shows every message. "+
			"With message_type LtiDeepLinkingRequest it asks the tool for content instead, and deep_linking says what came back: "+
			"whether the response passed every check, and the IDs of the resource links it added, which launch takes as link. "+
			"claims changes the ID token before Greenroom signs it, to see how the tool handles a claim it does not expect."),
		h.launch)
	mcp.AddTool(s, tool("list_exchanges", "List exchanges", readOnly,
		"Recent exchanges (launches), newest first, with their ID, title, whether they succeeded and which step failed."),
		h.listExchanges)
	mcp.AddTool(s, tool("get_exchange", "Get an exchange", readOnly,
		"One exchange in full: each step, the HTTP messages, the decoded ID token and every rule Greenroom applied."),
		h.getExchange)
	mcp.AddTool(s, tool("run_checks", "Run the checks", launches,
		"Runs Greenroom's checks against the tool: valid launches it must accept, and broken or forged ones it must reject. "+
			"Returns a summary and every check that did not pass, with why it matters and how to fix it, "+
			"and what the scenario's baseline says of it."),
		h.runChecks)
	mcp.AddTool(s, tool("explain_check", "Explain a check", readOnly,
		"A check's documentation: what it changes in the launch, why it matters, how to fix the tool, and the rule it comes from."),
		h.explainCheck)
	mcp.AddTool(s, tool("view_gradebook", "View the gradebook", readOnly,
		"A course's line items and each member's latest grade in them, as tools posted them through grade passback (AGS), on each line item's scale."),
		h.viewGradebook)
	mcp.AddTool(s, tool("rotate_keys", "Rotate the signing key", rotates,
		"Makes Greenroom sign with a new key from now on, to test that the tool fetches the key set again when it sees a kid it does not know. "+
			"The key set keeps publishing the replaced key for keep, so tokens it signed still verify. Returns the new and the replaced kid."),
		h.rotateKeys)
	addResources(s, h)
	addPrompts(s, h)
	return s
}

func ptr[T any](v T) *T { return &v }

type handlers struct{ srv *httpserver.Server }

// envelope is the shape of every tool's result (MCP-04, DESIGN section 9): a
// one-line summary, the data, and the calls an agent may want to make next.
type envelope struct {
	Summary string   `json:"summary"`
	Data    any      `json:"data"`
	Next    []string `json:"next,omitempty"`
}

// result returns the envelope as the tool's structured result, and as text
// for clients that read only text.
func result(summary string, data any, next ...string) (*mcp.CallToolResult, any, error) {
	v := envelope{Summary: summary, Data: data, Next: next}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, StructuredContent: v}, nil, nil
}

// toolName is the tool to work with: the one named, or the scenario's only tool.
func (h handlers) toolName(name string) (string, error) {
	var names []string
	for _, r := range h.srv.Registrations() {
		if r.Tool == name {
			return name, nil
		}
		names = append(names, r.Tool)
	}
	switch {
	case name != "":
		return "", fmt.Errorf("the scenario has no tool %q; its tools are %s", name, strings.Join(names, ", "))
	case len(names) == 1:
		return names[0], nil
	default:
		return "", fmt.Errorf("the scenario has %d tools (%s): name one with the tool argument", len(names), strings.Join(names, ", "))
	}
}

type toolInput struct {
	Tool string `json:"tool,omitempty" jsonschema:"the tool's name in the scenario; may be left out when the scenario has one tool"`
}

type registrationOutput struct {
	Registrations []httpserver.Registration `json:"registrations"`
}

func (h handlers) registration(_ context.Context, _ *mcp.CallToolRequest, in toolInput) (*mcp.CallToolResult, any, error) {
	out := registrationOutput{Registrations: []httpserver.Registration{}}
	for _, r := range h.srv.Registrations() {
		if in.Tool == "" || r.Tool == in.Tool {
			out.Registrations = append(out.Registrations, r)
		}
	}
	if len(out.Registrations) == 0 {
		_, err := h.toolName(in.Tool)
		return nil, nil, err
	}
	r := out.Registrations[0]
	summary := fmt.Sprintf("Configure %s with issuer %s, client ID %s, deployment ID %s, auth URL %s and key set URL %s.",
		r.Tool, r.Issuer, r.ClientID, strings.Join(r.DeploymentIDs, " or "), r.AuthURL, r.JWKSURL)
	if len(out.Registrations) > 1 {
		summary = fmt.Sprintf("%d tools; the first: %s", len(out.Registrations), summary)
	}
	return result(summary, out, "launch")
}

type launchInput struct {
	Tool        string         `json:"tool,omitempty" jsonschema:"the tool to launch; may be left out when the scenario has one tool"`
	User        string         `json:"user,omitempty" jsonschema:"the user's ID in the scenario, such as noor; default: the first member of the context"`
	Context     string         `json:"context,omitempty" jsonschema:"the course's ID in the scenario, such as bio-101"`
	Role        string         `json:"role,omitempty" jsonschema:"launch as the first member with this context role, such as Learner or Instructor"`
	Link        string         `json:"link,omitempty" jsonschema:"the resource link's ID in the context, or the ID of one a tool added through deep linking"`
	Deployment  string         `json:"deployment,omitempty" jsonschema:"the deployment ID; default: the tool's first"`
	MessageType string         `json:"message_type,omitempty" jsonschema:"LtiDeepLinkingRequest to ask the tool for content to add to the course; default: a resource link launch"`
	Actions     bool           `json:"actions,omitempty" jsonschema:"also run the tool's after_launch actions from the scenario once it accepts the launch, to make it call grade passback or the roster"`
	Claims      map[string]any `json:"claims,omitempty" jsonschema:"ID token claims to set, by full name, such as email or https://purl.imsglobal.org/spec/lti/claim/roles, or to leave out with null; Greenroom signs the token with them"`
}

type stepSummary struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type launchOutput struct {
	Verdict     string        `json:"verdict"`
	Reason      string        `json:"reason"`
	Warning     string        `json:"warning,omitempty"`
	ReachedTool bool          `json:"reached_tool"`
	Exchange    string        `json:"exchange"`
	Steps       []stepSummary `json:"steps"`
	// DeepLinking is what came back from a deep linking request.
	DeepLinking *httpserver.DeepLinkingOutcome `json:"deep_linking,omitempty"`
	// Actions are what the tool's after_launch actions got.
	Actions []httpserver.ActionResult `json:"actions,omitempty"`
}

func (h handlers) launch(ctx context.Context, _ *mcp.CallToolRequest, in launchInput) (*mcp.CallToolResult, any, error) {
	tool, err := h.toolName(in.Tool)
	if err != nil {
		return nil, nil, err
	}
	res, err := h.srv.RunLaunch(ctx, httpserver.LaunchRequest{
		Tool: tool, User: in.User, Context: in.Context, Role: in.Role, Link: in.Link, Deployment: in.Deployment,
		MessageType: in.MessageType, Actions: in.Actions, Claims: in.Claims,
	})
	var bad *httpserver.BadLaunchError
	if errors.As(err, &bad) || res == nil {
		return nil, nil, err
	}
	out := launchOutput{
		Verdict: string(res.Verdict), Reason: res.Reason, Warning: res.Warning,
		ReachedTool: res.ReachedTool, Exchange: res.Exchange, Steps: []stepSummary{}, DeepLinking: res.DeepLinking, Actions: res.Actions,
	}
	if err != nil {
		out.Verdict, out.Reason = "error", "The launch could not finish: "+err.Error()+". This is an environment problem, not a verdict on the tool."
	}
	title := res.Exchange
	if ex, ok := h.srv.Exchange(res.Exchange); ok {
		title = ex.Title
		for _, st := range ex.Steps {
			out.Steps = append(out.Steps, stepSummary{Name: st.Name, OK: st.OK, Detail: st.Detail})
		}
	}
	summary := fmt.Sprintf("%s: %s %s Exchange %s.", out.Verdict, title+".", out.Reason, res.Exchange)
	if out.Verdict == "accepted" {
		return result(summary, out, "run_checks")
	}
	return result(summary, out, "get_exchange id="+res.Exchange)
}

type listInput struct {
	FailuresOnly bool `json:"failures_only,omitempty" jsonschema:"list only exchanges with a failed step"`
	Limit        int  `json:"limit,omitempty" jsonschema:"the most exchanges to list; default 20, at most 200"`
}

type exchangeSummary struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Kind        string    `json:"kind"`
	Tool        string    `json:"tool,omitempty"`
	Started     time.Time `json:"started"`
	OK          bool      `json:"ok"`
	FailedSteps []string  `json:"failed_steps,omitempty"`
}

type listOutput struct {
	Exchanges []exchangeSummary `json:"exchanges"`
}

func (h handlers) listExchanges(_ context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 200)
	out := listOutput{Exchanges: []exchangeSummary{}}
	list, total, failed := h.srv.LatestExchanges(limit, in.FailuresOnly)
	for _, ex := range list {
		out.Exchanges = append(out.Exchanges, summarize(ex))
	}
	summary := fmt.Sprintf("%d exchanges, %d with a failed step; showing %d, newest first.", total, failed, len(out.Exchanges))
	for _, ex := range out.Exchanges {
		if !ex.OK {
			return result(summary, out, "get_exchange id="+ex.ID)
		}
	}
	return result(summary, out)
}

func summarize(ex events.Exchange) exchangeSummary {
	s := exchangeSummary{ID: ex.ID, Title: ex.Title, Kind: ex.Kind, Tool: ex.Tool, Started: ex.Started, OK: ex.OK()}
	for _, st := range ex.Steps {
		if !st.OK {
			s.FailedSteps = append(s.FailedSteps, st.Name+": "+st.Detail)
		}
	}
	return s
}

type exchangeInput struct {
	ID string `json:"id" jsonschema:"the exchange's ID, from launch, run_checks or list_exchanges"`
}

type exchangeOutput struct {
	Exchange events.Exchange `json:"exchange"`
}

func (h handlers) getExchange(_ context.Context, _ *mcp.CallToolRequest, in exchangeInput) (*mcp.CallToolResult, any, error) {
	ex, ok := h.srv.Exchange(in.ID)
	if !ok {
		return nil, nil, fmt.Errorf("there is no exchange %q; list_exchanges lists them", in.ID)
	}
	s := summarize(ex)
	summary := fmt.Sprintf("%s: %d steps, all succeeded.", ex.Title, len(ex.Steps))
	if !s.OK {
		summary = fmt.Sprintf("%s: %d steps; failed: %s", ex.Title, len(ex.Steps), strings.Join(s.FailedSteps, "; "))
	}
	return result(summary, exchangeOutput{Exchange: ex})
}

type checksInput struct {
	Tool   string   `json:"tool,omitempty" jsonschema:"the tool to check; may be left out when the scenario has one tool"`
	Suites []string `json:"suites,omitempty" jsonschema:"suites to run: core, security or services; default: all"`
	Checks []string `json:"checks,omitempty" jsonschema:"check IDs to run, such as SEC-10"`
	Skip   []string `json:"skip,omitempty" jsonschema:"check IDs to leave out"`
	Strict bool     `json:"strict,omitempty" jsonschema:"count warnings as failures"`
}

type finding struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Blocking bool   `json:"blocking"`
	Reason   string `json:"reason"`
	// Baseline is what the scenario's baseline says of the result, such as
	// that it expects the failure until a date (CHK-06).
	Baseline  string   `json:"baseline,omitempty"`
	Why       string   `json:"why,omitempty"`
	Fix       string   `json:"fix,omitempty"`
	Exchanges []string `json:"exchanges,omitempty"`
}

type checksOutput struct {
	OK       bool         `json:"ok"`
	Counts   report.Tally `json:"counts"`
	Failures []finding    `json:"failures"`
	// Skipped lists the checks that did not run, grouped by why, such as a
	// tool with no deep linking URL or a scenario with no actions.
	Skipped []skippedChecks `json:"skipped,omitempty"`
	// RemoveFromBaseline lists the checks that pass although the scenario's
	// baseline expects them to fail, so their entries can go (CHK-06).
	RemoveFromBaseline []string `json:"remove_from_baseline,omitempty"`
}

// skippedChecks are checks that did not run for the same reason.
type skippedChecks struct {
	IDs    []string `json:"ids"`
	Reason string   `json:"reason"`
}

// addSkipped adds a skipped check to the group with its reason, in the
// order the reasons first came.
func addSkipped(groups []skippedChecks, id, reason string) []skippedChecks {
	for i := range groups {
		if groups[i].Reason == reason {
			groups[i].IDs = append(groups[i].IDs, id)
			return groups
		}
	}
	return append(groups, skippedChecks{IDs: []string{id}, Reason: reason})
}

func (h handlers) runChecks(ctx context.Context, _ *mcp.CallToolRequest, in checksInput) (*mcp.CallToolResult, any, error) {
	tool, err := h.toolName(in.Tool)
	if err != nil {
		return nil, nil, err
	}
	plan, err := checks.Select(checks.Selection{Suites: in.Suites, Checks: in.Checks, Skip: in.Skip})
	if err != nil {
		return nil, nil, err
	}
	if len(plan.Checks) == 0 {
		return nil, nil, errors.New("nothing to run: the selection has no checks, or skip leaves none")
	}
	runner := h.srv.CheckRunner(tool)
	runner.Strict = in.Strict
	rep := runner.Run(ctx, plan)
	t := report.Count(rep)
	out := checksOutput{OK: rep.OK(), Counts: t, Failures: []finding{}}
	summary := t.Line(rep.Duration)
	if rep.Environment() {
		summary += ". The tool could not be reached; the checks after that did not run."
	}
	for _, r := range rep.Results {
		if r.Unneeded() {
			out.RemoveFromBaseline = append(out.RemoveFromBaseline, r.ID)
			continue
		}
		if r.Status == checks.Skipped {
			out.Skipped = addSkipped(out.Skipped, r.ID, r.Reason)
			continue
		}
		// A pass is a finding only when its baseline entry ran out, which fails the run.
		if r.Status == checks.Passed && !r.Lapsed() {
			continue
		}
		f := finding{ID: r.ID, Status: string(r.Status), Blocking: r.Blocks(in.Strict), Reason: r.Reason, Baseline: report.BaselineNote(r)}
		if r.Check != nil {
			f.Title, f.Why, f.Fix = r.Check.Title, r.Check.Why, r.Check.Fix
		}
		for _, a := range r.Attempts {
			if a.Exchange != "" {
				f.Exchanges = append(f.Exchanges, a.Exchange)
			}
		}
		out.Failures = append(out.Failures, f)
	}
	if len(out.RemoveFromBaseline) > 0 {
		summary += ". These pass now, so their baseline entries can go: " + strings.Join(out.RemoveFromBaseline, ", ")
	}
	if len(out.Failures) == 0 {
		return result(summary, out)
	}
	first := out.Failures[0]
	next := []string{"explain_check id=" + first.ID}
	if len(first.Exchanges) > 0 {
		next = append(next, "get_exchange id="+first.Exchanges[len(first.Exchanges)-1])
	}
	return result(summary, out, next...)
}

type explainInput struct {
	ID string `json:"id" jsonschema:"the check's ID, such as SEC-10; loose forms such as sec10 work"`
}

type explainOutput struct {
	Check *checks.Check `json:"check"`
}

func (h handlers) explainCheck(_ context.Context, _ *mcp.CallToolRequest, in explainInput) (*mcp.CallToolResult, any, error) {
	c, err := checks.Find(in.ID)
	if err != nil {
		return nil, nil, err
	}
	must := "accept"
	if c.Negative() {
		must = "reject"
	}
	summary := fmt.Sprintf("%s %s (%s suite, %s): the tool must %s every launch it makes. %s", c.ID, c.Title, c.Suite, c.Severity, must, c.Why)
	return result(summary, explainOutput{Check: c}, "run_checks checks="+c.ID)
}

type gradebookInput struct {
	Context string `json:"context,omitempty" jsonschema:"the course's ID in the scenario, such as bio-101; default: the first course"`
}

type gradeColumn struct {
	ID             string  `json:"id"`
	Label          string  `json:"label"`
	Tool           string  `json:"tool"`
	ScoreMaximum   float64 `json:"score_maximum"`
	ResourceLinkID string  `json:"resource_link_id,omitempty"`
}

type grade struct {
	LineItem string `json:"line_item"`
	// Score is on the line item's scale; absent when the latest update holds no score.
	Score            *float64 `json:"score,omitempty"`
	ActivityProgress string   `json:"activity_progress"`
	GradingProgress  string   `json:"grading_progress"`
	Comment          string   `json:"comment,omitempty"`
	Timestamp        string   `json:"timestamp"`
	// Updates is how many scores the tool posted for this member and line item.
	Updates int `json:"updates"`
}

type memberGrades struct {
	UserID string  `json:"user_id"`
	Name   string  `json:"name"`
	Grades []grade `json:"grades"`
}

type gradebookOutput struct {
	Context   string         `json:"context"`
	LineItems []gradeColumn  `json:"line_items"`
	Members   []memberGrades `json:"members"`
}

func (h handlers) viewGradebook(_ context.Context, _ *mcp.CallToolRequest, in gradebookInput) (*mcp.CallToolResult, any, error) {
	sc, _ := h.srv.Scenario()
	id := in.Context
	if id == "" {
		id = sc.Contexts[0].ID
	}
	items, ok := h.srv.Gradebook(id)
	c, _ := sc.Context(id)
	if !ok || c == nil {
		ids := make([]string, 0, len(sc.Contexts))
		for _, x := range sc.Contexts {
			ids = append(ids, x.ID)
		}
		return nil, nil, fmt.Errorf("the scenario has no course %q; its courses are %s", id, strings.Join(ids, ", "))
	}
	out := gradebookOutput{Context: id, LineItems: []gradeColumn{}, Members: []memberGrades{}}
	for _, li := range items {
		out.LineItems = append(out.LineItems, gradeColumn{ID: li.URL, Label: li.Label, Tool: li.Tool, ScoreMaximum: li.ScoreMaximum, ResourceLinkID: li.ResourceLinkID})
	}
	graded := 0
	for _, m := range sc.MembersOf(id) {
		u, _ := sc.User(m.User)
		mg := memberGrades{UserID: u.ID, Name: u.Name, Grades: []grade{}}
		for i := range items {
			li := &items[i]
			last, ok := li.Latest(u.ID)
			if !ok {
				continue
			}
			g := grade{LineItem: li.URL, ActivityProgress: last.ActivityProgress, GradingProgress: last.GradingProgress,
				Comment: last.Comment, Timestamp: last.Timestamp, Updates: len(li.Scores[u.ID])}
			if v, ok := li.Scaled(last); ok {
				g.Score = &v
			}
			mg.Grades = append(mg.Grades, g)
		}
		if len(mg.Grades) > 0 {
			graded++
		}
		out.Members = append(out.Members, mg)
	}
	if len(items) == 0 {
		return result(fmt.Sprintf("%s has no line items yet. A link with score_maximum in the scenario starts with one for each tool with a grade passback scope.", c.Title), out)
	}
	noun := "line items"
	if len(items) == 1 {
		noun = "line item"
	}
	return result(fmt.Sprintf("%s: %d %s; %d of %d members have a grade.", c.Title, len(items), noun, graded, len(out.Members)), out)
}

type rotateInput struct {
	Keep string `json:"keep,omitempty" jsonschema:"how long the key set keeps publishing the replaced key, such as 0s to retire it at once, 1m or 1h; default 5m, as long as an ID token lasts"`
}

func (h handlers) rotateKeys(_ context.Context, _ *mcp.CallToolRequest, in rotateInput) (*mcp.CallToolResult, any, error) {
	keep, err := httpserver.ParseKeyKeep(in.Keep)
	if err != nil {
		return nil, nil, err
	}
	rot, err := h.srv.RotateKey(keep)
	if err != nil {
		return nil, nil, err
	}
	summary := fmt.Sprintf("Greenroom now signs with kid %s. The replaced key, %s, ", rot.Kid, rot.Replaced)
	if keep == 0 {
		summary += "left the key set at once."
	} else {
		summary += fmt.Sprintf("stays in the key set for %s.", keep)
	}
	return result(summary, rot, "launch", "get_exchange id="+rot.Exchange)
}
