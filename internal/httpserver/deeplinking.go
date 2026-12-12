package httpserver

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
)

const (
	// deepLinkingPath is where tools post deep linking responses, under the issuer.
	deepLinkingPath = "/deep-linking"
	// stepDeepLinkingResponse names the step that records a tool's response.
	stepDeepLinkingResponse = "Deep linking response"
	// returnTTL is how long a return URL waits for its response: a person
	// may take a while to pick content in the tool.
	returnTTL = time.Hour
	// maxAwaiting bounds the deep linking requests that wait for a response.
	maxAwaiting = 1000
	// maxResponseBody bounds the form a deep linking response comes in.
	maxResponseBody = 1 << 20
)

// awaitedResponse is a deep linking request whose return URL waits for the
// tool's response.
type awaitedResponse struct {
	exchangeID string
	tool       *scenario.Tool
	context    *scenario.Context
	user       *scenario.User
	deployment string
	settings   services.DeepLinkingSettings
	created    time.Time
	// check is set when a check made the request. Its response is judged in
	// full but adds nothing to the course: a run of the checks must leave
	// the scenario as it found it.
	check string
}

// DeepLinkingOutcome is what came back from a deep linking request.
type DeepLinkingOutcome struct {
	// Responded is true when the tool posted a response to the return URL.
	Responded bool `json:"responded"`
	// OK is true when the response passed every check.
	OK bool `json:"ok"`
	// Failed lists the checks the response failed.
	Failed []string `json:"failed,omitempty"`
	// Added is what Greenroom added to the course: launchable resource
	// links, with their IDs, and links.
	Added []services.AddedLink `json:"added,omitempty"`
}

// returnURL is the return URL of one deep linking request.
func (s *Server) returnURL(id string) string {
	return s.cfg.Issuer + deepLinkingPath + "/" + url.PathEscape(id)
}

// deepLinkingSettings is a deep linking request's deep_linking_settings
// claim: its own return URL and opaque data (DL-01).
func (s *Server) deepLinkingSettings(pl pendingLaunch) services.DeepLinkingSettings {
	return services.NewDeepLinkingSettings(s.returnURL(pl.returnID), "", pl.data)
}

// awaitResponse opens a deep linking request's return URL as Greenroom
// sends the request. It takes one response, within returnTTL.
func (s *Server) awaitResponse(pl pendingLaunch, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.awaiting {
		if now.Sub(a.created) > returnTTL || len(s.awaiting) >= maxAwaiting {
			delete(s.awaiting, id)
		}
	}
	s.awaiting[pl.returnID] = awaitedResponse{
		exchangeID: pl.exchangeID, tool: pl.tool, context: pl.context, user: pl.user,
		deployment: pl.deployment, settings: s.deepLinkingSettings(pl), created: now, check: pl.check,
	}
}

// handleDeepLinkingResponse takes a tool's response at a deep linking
// request's return URL (DL-02 to DL-04). It records every check in the
// request's exchange, adds what the tool sent to the course when the
// response passed them all (DL-03), and shows the user the outcome.
func (s *Server) handleDeepLinkingResponse(w http.ResponseWriter, r *http.Request) {
	const heading = "Greenroom did not take this deep linking response"
	now := s.cfg.Now()
	r.Body = http.MaxBytesReader(w, r.Body, maxResponseBody)
	if err := r.ParseForm(); err != nil {
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, events.Check{
			Param: "request", Rule: "the request can be parsed", Got: err.Error(),
			Fix: "Post the response as an HTML form with one field, JWT, under 1 MB.",
		}))
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	a, found := s.awaiting[id]
	delete(s.awaiting, id) // each return URL takes one response
	s.mu.Unlock()
	if !found {
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, events.Check{
			Param: "return URL", Rule: "is the return URL of a deep linking request that has no response yet",
			Got: requestURL(r), Want: "the deep_link_return_url of the request you answer",
			Fix: "Post to the deep_link_return_url of the request's deep_linking_settings, once: each request takes one response. Start a new deep linking request to answer again.",
		}))
		return
	}
	req := &events.Message{Method: r.Method, URL: requestURL(r), Params: shortenToken(r.PostForm)}
	if age := now.Sub(a.created); age > returnTTL {
		c := events.Check{
			Param: "return URL", Rule: "is answered within an hour", Got: age.Round(time.Second).String(), Want: returnTTL.String(),
			Fix: "Start a new deep linking request, and answer it within an hour.",
		}
		s.log.Add(a.exchangeID, events.Step{
			At: now, Name: stepDeepLinkingResponse, OK: false, Detail: "Failed: the response came too late.",
			Request: req, Checks: []events.Check{c},
		})
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, c))
		return
	}

	expect := services.DeepLinkingExpect{
		ClientID: a.tool.ClientID, Issuer: s.cfg.Issuer, Deployment: a.deployment,
		Settings: a.settings, Tool: a.tool.Name, Now: now,
	}
	if c, ok := s.tokens.Client(a.tool.ClientID); ok {
		expect.Keys = c.Keys
	}
	res := services.ValidateDeepLinkingResponse(r.Context(), r.PostForm.Get("JWT"), expect)
	step := events.Step{
		At: now, Name: stepDeepLinkingResponse, OK: res.OK(), Request: req,
		Facts: toolMessages(res, true), Checks: res.Checks, Token: res.Token,
	}
	var added []services.AddedLink
	switch {
	case res.OK() && a.check != "":
		step.Detail = fmt.Sprintf("All %d checks passed. %s", len(res.Checks), checkItemsSummary(a.check, len(res.Items)))
		step.Data = map[string]any{"items": len(res.Items)}
	case res.OK():
		added = s.addContent(a, res.Items, now)
		step.Detail = fmt.Sprintf("All %d checks passed. %s", len(res.Checks), addedSummary(added, contextName(a.context)))
		step.Facts = append(step.Facts, addedFacts(added)...)
	default:
		failed := failedChecks(res.Checks)
		step.Detail = fmt.Sprintf("Failed %d of %d checks, so nothing was added: %s.", len(failed), len(res.Checks), strings.Join(failed, "; "))
	}
	if len(added) > 0 {
		step.Data = map[string]any{"added": added}
	}
	s.log.Add(a.exchangeID, step)
	s.cfg.Logger.Info("deep linking response", "exchange", a.exchangeID, "tool", a.tool.Name, "ok", res.OK(), "added", len(added))

	status := http.StatusOK
	if !res.OK() {
		status = http.StatusBadRequest
	}
	s.render(w, r, status, inspector.DeepLinkingReturnPage(s.returnPage(a, res, added)))
}

// addContent adds the content items of a response that passed every check
// to the request's course (DL-03). Resource links become launchable, with
// the line item they declare; links are listed with them.
func (s *Server) addContent(a awaitedResponse, items []services.ContentItem, now time.Time) []services.AddedLink {
	added := make([]services.AddedLink, 0, len(items))
	for _, it := range items {
		l := services.AddedLink{
			Type: it.Type, Context: a.context.ID, Tool: a.tool.Name, Deployment: a.deployment,
			Title: it.Title, Text: it.Text, URL: it.URL, Exchange: a.exchangeID, Added: now,
		}
		if it.Type == services.ItemResourceLink {
			l.ID, l.Custom = s.cfg.IDs.New("rl"), it.Custom
			if l.Title == "" {
				l.Title = "Untitled resource link"
			}
			if li := it.LineItem; li != nil && li.ScoreMaximum != nil {
				l.LineItem = s.grades.Declare(a.tool.Name, a.context.ID, l.ID, l.Title, *li)
				l.ScoreMaximum = *li.ScoreMaximum
			}
		} else if l.Title == "" {
			l.Title = l.URL
		}
		s.added.Add(l)
		added = append(added, l)
	}
	return added
}

// toolMessages are the messages a tool sent with its deep linking response
// (DL-04): msg and errormsg for the user and, when forLog is set, log and
// errorlog for the platform's log.
func toolMessages(res *services.DeepLinkingResult, forLog bool) []events.Fact {
	all := []events.Fact{
		{Label: "Message (msg)", Value: res.Msg},
		{Label: "Error message (errormsg)", Value: res.ErrorMsg, Problem: true},
	}
	if forLog {
		all = append(all,
			events.Fact{Label: "Log (log)", Value: res.Log},
			events.Fact{Label: "Error log (errorlog)", Value: res.ErrorLog, Problem: true})
	}
	var facts []events.Fact
	for _, f := range all {
		if f.Value != "" {
			facts = append(facts, f)
		}
	}
	return facts
}

// addedFacts lists what a response added, one fact per item.
func addedFacts(added []services.AddedLink) []events.Fact {
	facts := make([]events.Fact, 0, len(added))
	for _, l := range added {
		v := l.Title + ", " + l.URL
		if l.Type == services.ItemResourceLink {
			v = l.Title + ", resource link " + l.ID
			if l.URL != "" {
				v += ", launching at " + l.URL
			}
			if l.LineItem != "" {
				v += ", graded out of " + points(l.ScoreMaximum)
			}
		}
		facts = append(facts, events.Fact{Label: itemKind(l.Type), Value: v})
	}
	return facts
}

// addedSummary says in a sentence what a response added to a course.
func addedSummary(added []services.AddedLink, course string) string {
	if len(added) == 0 {
		return "The tool sent no content items, so nothing was added."
	}
	titles := make([]string, 0, len(added))
	for _, l := range added {
		titles = append(titles, l.Title)
	}
	return fmt.Sprintf("Added %s to %s: %s.", plural(len(added), "item"), course, strings.Join(titles, ", "))
}

// checkItemsSummary says in a sentence what came of a check's response:
// nothing joins the course.
func checkItemsSummary(check string, items int) string {
	return fmt.Sprintf("The tool sent %s. Check %s made the request, so nothing was added to the course.", plural(items, "content item"), check)
}

// returnPage is what the user sees after a deep linking response.
func (s *Server) returnPage(a awaitedResponse, res *services.DeepLinkingResult, added []services.AddedLink) inspector.DeepLinkingReturn {
	v := inspector.DeepLinkingReturn{
		OK: res.OK(), Tool: a.tool.Name, Course: contextName(a.context),
		ExchangeHref: "/exchanges/" + url.PathEscape(a.exchangeID), Messages: toolMessages(res, false),
	}
	for _, c := range res.Checks {
		if !c.OK {
			v.Failed = append(v.Failed, c)
		}
	}
	for _, l := range added {
		it := inspector.AddedItem{Kind: itemKind(l.Type), Title: l.Title, URL: l.URL}
		if l.Type == services.ItemResourceLink {
			q := url.Values{"tool": {l.Tool}, "context": {l.Context}, "user": {a.user.ID}, "link": {l.ID}}
			it.LaunchHref = "/launch?" + q.Encode()
			if l.LineItem != "" {
				it.Graded = "graded out of " + points(l.ScoreMaximum)
			}
		}
		v.Added = append(v.Added, it)
	}
	return v
}

// concludeDeepLinking judges a deep linking request whose response the
// browser posted to the return URL, from the step that recorded it. It
// reports false when no response came back: the tool's last page, such as
// its content picker, is then judged as for any launch.
func (s *Server) concludeDeepLinking(res *LaunchResult, trace *launch.Trace, at int, pl *pendingLaunch) bool {
	res.DeepLinking = &DeepLinkingOutcome{}
	back := s.returnURL(pl.returnID)
	for i := at + 1; i < len(trace.Hops); i++ {
		h := trace.Hops[i]
		if h.Method != http.MethodPost || h.URL != back {
			continue
		}
		out := res.DeepLinking
		out.Responded = true
		page := trace.Hops[i-1] // the tool's page that posted the response
		res.Outcome = launch.Outcome{Verdict: launch.Accepted, Evidence: launch.Evidence{URL: page.URL, Status: page.Status}}
		step, ok := s.lastStep(res.Exchange, stepDeepLinkingResponse)
		if !ok {
			res.Verdict = launch.Inconclusive
			res.Reason = fmt.Sprintf("The tool posted to the return URL, but Greenroom answered %d without reading a response.", h.Status)
			return true
		}
		out.OK, out.Failed = step.OK, failedChecks(step.Checks)
		out.Added, _ = step.Data["added"].([]services.AddedLink)
		switch {
		case step.OK && pl.check != "":
			items, _ := step.Data["items"].(int)
			res.Reason = "The tool answered with a deep linking response that passed every check. " + checkItemsSummary(pl.check, items)
		case step.OK:
			res.Reason = "The tool answered with a deep linking response that passed every check. " + addedSummary(out.Added, contextName(pl.context))
		default:
			res.Reason = "The tool answered with a deep linking response, but it failed: " + strings.Join(out.Failed, "; ") + "."
		}
		return true
	}
	return false
}

// lastStep finds the last step with a name in an exchange.
func (s *Server) lastStep(exchange, name string) (events.Step, bool) {
	ex, ok := s.log.Get(exchange)
	if !ok {
		return events.Step{}, false
	}
	for i := len(ex.Steps) - 1; i >= 0; i-- {
		if ex.Steps[i].Name == name {
			return ex.Steps[i], true
		}
	}
	return events.Step{}, false
}

// failedChecks names the checks that failed, as "param rule".
func failedChecks(checks []events.Check) []string {
	var out []string
	for _, c := range checks {
		if !c.OK {
			out = append(out, c.Param+" "+c.Rule)
		}
	}
	return out
}

func itemKind(t string) string {
	if t == services.ItemResourceLink {
		return "Resource link"
	}
	return "Link"
}
