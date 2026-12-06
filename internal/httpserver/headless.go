package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/mutate"
)

// headlessBudget bounds one headless launch started through the API.
const headlessBudget = 25 * time.Second

// LaunchRequest picks who launches what. Empty fields default as they do for /launch.
type LaunchRequest struct {
	Tool    string `json:"tool,omitempty"`
	Context string `json:"context,omitempty"`
	User    string `json:"user,omitempty"`
	// Role picks the first member with this context role, such as Learner,
	// when User is empty.
	Role       string `json:"role,omitempty"`
	Link       string `json:"link,omitempty"`
	Deployment string `json:"deployment,omitempty"`
	// MessageType is LtiDeepLinkingRequest for a deep linking request. Empty
	// means a resource link launch.
	MessageType string `json:"message_type,omitempty"`
	// Actions runs the tool's after_launch actions from the scenario once it
	// accepts a resource link launch (CFG-08).
	Actions bool `json:"actions,omitempty"`
	// Claims set top-level claims of the ID token, or remove them with null,
	// before Greenroom signs it (UI-08). The tool gets a token signed by the
	// platform's key, as it would any other.
	Claims map[string]any `json:"claims,omitempty"`

	// replay makes the launch again with the claims as edited in the
	// inspector; set by Replay.
	replay *replayEdit
}

// checkRun is what a check adds to a launch. The zero value is an ordinary launch.
type checkRun struct {
	// id is the check making the launch.
	id string
	// mutation is the one change the check makes to a valid launch (CHK-03).
	mutation *mutate.Mutation
	// expect is the verdict the check wants. Empty means accepted.
	expect launch.Verdict
}

// LaunchResult is the outcome of a headless launch and how the agent got there.
type LaunchResult struct {
	Exchange string `json:"exchange,omitempty"`
	Tool     string `json:"tool"`
	// ReachedTool is true when an ID token was posted to the tool's launch URL.
	ReachedTool bool `json:"reached_tool"`
	launch.Outcome
	Browser []events.Hop `json:"browser"`
	// DeepLinking is what came back from a deep linking request; nil for a
	// resource link launch.
	DeepLinking *DeepLinkingOutcome `json:"deep_linking,omitempty"`
	// Actions are what the tool's after_launch actions got, when the
	// request asked for them and the tool accepted the launch.
	Actions []ActionResult `json:"actions,omitempty"`
}

// BadLaunchError means a LaunchRequest names something the scenario does not have.
type BadLaunchError struct{ events.Check }

func (e *BadLaunchError) Error() string {
	return fmt.Sprintf("%s %q: %s is not true. %s", e.Param, e.Got, e.Rule, e.Fix)
}

// RunLaunch runs a whole launch with Greenroom's headless user agent (LCH-08)
// and classifies the tool's response (LCH-07). Every launch gets a fresh
// browser profile. The agent reaches Greenroom at its issuer URL and sends
// requests nowhere but Greenroom and the scenario's tool URLs (SAFE-03).
//
// A *BadLaunchError means the request was wrong. A *launch.UnreachableError
// means a request got no response (REL-03); the result then holds the steps
// before it.
func (s *Server) RunLaunch(ctx context.Context, req LaunchRequest) (*LaunchResult, error) {
	return s.runLaunch(ctx, req, checkRun{})
}

// runLaunch is RunLaunch for a launch a check may change. Token mutations
// are applied when Greenroom signs the ID token; flow mutations change the
// steps the agent takes (DESIGN section 4).
func (s *Server) runLaunch(ctx context.Context, req LaunchRequest, chk checkRun) (*LaunchResult, error) {
	pl, bad := s.resolve(req.query())
	if bad != nil {
		return nil, &BadLaunchError{*bad}
	}
	pl.check, pl.mutation = chk.id, chk.mutation
	if req.replay != nil || len(req.Claims) > 0 {
		if chk.mutation != nil {
			return nil, errors.New("a check's launch takes no claim changes")
		}
		m, badClaims := req.claimsMutation()
		if badClaims != nil {
			return nil, &BadLaunchError{*badClaims}
		}
		pl.mutation = m
		if req.replay != nil {
			pl.replayOf = req.replay.of
		}
	}
	expect := chk.expect
	if expect == "" {
		expect = launch.Accepted
	}
	agent := launch.NewAgent(launch.Options{
		Allow:          s.allowOutbound,
		Timeout:        s.cfg.OutboundTimeout,
		AllowLinkLocal: s.cfg.AllowLinkLocal,
		Now:            s.cfg.Now,
	})
	issuer, _ := url.Parse(s.cfg.Issuer)
	site := launch.Site(issuer)
	res := &LaunchResult{Tool: pl.tool.Name}

	var trace *launch.Trace
	var at int // the hop that posted the ID token to the tool, or -1
	if pl.mutation.FlowStep() == mutate.NoLogin {
		form, err := s.unsolicited(pl)
		if err != nil {
			return nil, err
		}
		res.Exchange = pl.exchangeID
		var navErr error
		trace, navErr = agent.Navigate(ctx, http.MethodPost, pl.tool.RedirectURIs[0], form, site)
		res.Browser = browserSteps(trace)
		if navErr != nil {
			return s.unfinished(res, trace, navErr, expect)
		}
		at = 0
	} else {
		li, err := s.begin(pl)
		if err != nil {
			return nil, err
		}
		res.Exchange = pl.exchangeID
		var navErr error
		trace, navErr = agent.Navigate(ctx, li.method, li.url, li.form, site)
		res.Browser = browserSteps(trace)
		if navErr != nil {
			return s.unfinished(res, trace, navErr, expect)
		}
		at = idTokenPost(trace)
	}

	if step := pl.mutation.FlowStep(); at >= 0 && (step == mutate.Replay || step == mutate.ReplayInNewLogin) {
		s.conclude(res, trace, at, pl)
		if res.Verdict != launch.Accepted {
			res.Outcome = launch.Outcome{
				Verdict:  launch.Inconclusive,
				Reason:   "The launch before the replay was not accepted, so the replay proves nothing. " + res.Reason,
				Evidence: res.Evidence,
			}
			s.recordOutcome(res, pl, expect)
			return res, nil
		}
		first := trace.Hops[at]
		var replay *launch.Trace
		var navErr error
		if step == mutate.Replay {
			s.log.Add(res.Exchange, events.Step{
				At: s.cfg.Now(), Name: "Replay", OK: true,
				Detail: fmt.Sprintf("The tool accepted the launch. For check %s, the same browser now posts the same ID token and state to it again.", pl.check),
			})
			replay, navErr = agent.Navigate(ctx, http.MethodPost, first.URL, first.Form, site)
		} else {
			s.log.Add(res.Exchange, events.Step{
				At: s.cfg.Now(), Name: "Replay", OK: true,
				Detail: fmt.Sprintf("The tool accepted the launch. For check %s, the same browser now starts a new login, and Greenroom answers it with the accepted launch's ID token instead of a new one.", pl.check),
			})
			again := *pl
			again.replayToken = first.Form.Get("id_token")
			li, err := s.begin(&again)
			if err != nil {
				return nil, err
			}
			replay, navErr = agent.Navigate(ctx, li.method, li.url, li.form, site)
		}
		res.Browser = append(res.Browser, browserSteps(replay)...)
		if navErr != nil {
			return s.unfinished(res, replay, navErr, expect)
		}
		trace, at = replay, idTokenPost(replay)
		if step == mutate.Replay && len(replay.Hops) > 0 {
			at = 0 // the replayed post is a new navigation, not a form on a page
		}
	}
	s.conclude(res, trace, at, pl)
	s.recordOutcome(res, pl, expect)
	if req.Actions && res.Verdict == launch.Accepted && !pl.deepLinking() {
		res.Actions = s.runActions(ctx, agent, pl.tool, res.Exchange)
	}
	return res, nil
}

// unsolicited builds an ID token for a launch that skips the login: no
// login initiation, no authentication request and no state (check SEC-11).
func (s *Server) unsolicited(pl *pendingLaunch) (url.Values, error) {
	now := s.cfg.Now()
	pl.exchangeID = s.cfg.IDs.New("ex")
	pl.created = now
	s.log.Start(newExchange(pl, now))
	token, err := s.signLaunch(now, s.cfg.IDs.New("nonce"), *pl)
	if err != nil {
		s.log.Add(pl.exchangeID, events.Step{At: now, Name: "ID token", OK: false, Detail: err.Error()})
		return nil, fmt.Errorf("sign the ID token: %w", err)
	}
	out := url.Values{"id_token": {token}}
	s.log.Add(pl.exchangeID, tokenStep(now, *pl, token, pl.tool.RedirectURIs[0], out,
		"A fresh browser posted it to the tool's redirect URI with no login before it, so the tool never issued a state or nonce for it."))
	return out, nil
}

// idTokenPost finds the hop that posted an ID token to the tool, or -1.
func idTokenPost(t *launch.Trace) int {
	for i, h := range t.Hops {
		if h.Via == "form" && h.Method == http.MethodPost && h.Form.Get("id_token") != "" {
			return i
		}
	}
	return -1
}

// unfinished records a launch the agent could not finish (REL-03).
func (s *Server) unfinished(res *LaunchResult, trace *launch.Trace, navErr error, expect launch.Verdict) (*LaunchResult, error) {
	res.Outcome = launch.Outcome{
		Verdict: launch.Inconclusive,
		Reason:  "The launch could not finish: " + navErr.Error() + ". This is an environment problem, not a verdict on the tool.",
	}
	if last := trace.Last(); last != nil {
		res.Evidence = launch.Evidence{URL: last.URL, Status: last.Status}
	}
	s.recordOutcome(res, nil, expect)
	return res, navErr
}

// conclude classifies the tool's answer to the ID token posted at hop at,
// or explains why no ID token reached the tool when at is -1.
func (s *Server) conclude(res *LaunchResult, trace *launch.Trace, at int, pl *pendingLaunch) {
	last := trace.Last()
	if at < 0 || at >= len(trace.Hops) {
		res.ReachedTool = false
		res.Outcome = launch.Outcome{Verdict: launch.Inconclusive, Reason: s.whyNotReached(res.Exchange, trace, pl)}
		if last != nil {
			res.Evidence = launch.Classify(nil, launch.Response{URL: last.URL, Status: last.Status, Header: last.Header, Body: last.Body}).Evidence
		}
		return
	}
	res.ReachedTool = true
	if pl.deepLinking() && s.concludeDeepLinking(res, trace, at, pl) {
		return
	}
	r := launch.Response{URL: last.URL, Status: last.Status, Header: last.Header, Body: last.Body}
	for _, h := range trace.Hops[at+1:] {
		r.Redirects = append(r.Redirects, h.URL)
	}
	if trace.Stopped != "" && last.Location != "" {
		if u, err := url.Parse(last.URL); err == nil {
			if next, err := u.Parse(last.Location); err == nil {
				r.Redirects = append(r.Redirects, next.String())
			}
		}
	}
	res.Outcome = launch.Classify(pl.tool.Markers, r)
	if trace.Stopped != "" && res.Verdict == launch.Inconclusive {
		res.Reason += " The browser " + trace.Stopped + "."
	}
	if pl.deepLinking() {
		res.Reason += " No deep linking response came back: Greenroom's browser does not pick content. " +
			"Open the request in a browser tab to pick some, or have the tool answer by itself."
	}
}

// whyNotReached explains a launch that never posted an ID token to the tool.
func (s *Server) whyNotReached(exchange string, trace *launch.Trace, pl *pendingLaunch) string {
	prefix := "The launch never reached the tool's launch URL. "
	if pl.deepLinking() {
		prefix = "The deep linking request never reached the tool. "
	}
	if trace.Stopped != "" {
		return prefix + "The browser " + trace.Stopped + "."
	}
	last := trace.Last()
	if last == nil {
		return prefix + "The browser sent no request."
	}
	if strings.HasPrefix(last.URL, s.cfg.Issuer+"/auth") {
		if ex, ok := s.log.Get(exchange); ok {
			for _, st := range ex.Steps {
				if !st.OK {
					return prefix + "Greenroom stopped it at the authentication request. " + st.Detail +
						" The exchange shows the value it got and how to fix it."
				}
			}
		}
		return prefix + fmt.Sprintf("Greenroom answered the authentication request with %d.", last.Status)
	}
	if lu, err := url.Parse(pl.tool.LoginURL); err == nil && strings.HasPrefix(last.URL, lu.Scheme+"://"+lu.Host+lu.Path) {
		return prefix + fmt.Sprintf("The tool's login URL answered %d instead of redirecting to Greenroom's authentication endpoint.", last.Status)
	}
	return prefix + fmt.Sprintf("The browser ended at %s with status %d.", last.URL, last.Status)
}

// recordOutcome adds the verdict and the browser's steps to the exchange.
// The step is OK when the verdict is the one expected: accepted for an
// ordinary launch, rejected for a negative check's.
func (s *Server) recordOutcome(res *LaunchResult, pl *pendingLaunch, expect launch.Verdict) {
	if res.Exchange == "" {
		return
	}
	detail := strings.ToUpper(string(res.Verdict[:1])) + string(res.Verdict[1:]) + ". " + res.Reason
	if pl != nil && pl.check != "" {
		if res.Verdict == expect {
			detail += fmt.Sprintf(" Check %s expects %s.", pl.check, expect)
		} else {
			detail += fmt.Sprintf(" Check %s expects %s, so this is not a pass.", pl.check, expect)
		}
	}
	if res.Warning != "" {
		detail += " " + res.Warning
	}
	s.cfg.Logger.Info("launch", "exchange", res.Exchange, "tool", res.Tool, "verdict", string(res.Verdict), "reason", res.Reason)
	ev := res.Evidence
	resp := &events.Message{URL: ev.URL, Status: ev.Status, Body: ev.Body}
	if len(ev.Header) > 0 {
		resp.Header = make(map[string][]string, len(ev.Header))
		for k, v := range ev.Header {
			resp.Header[k] = []string{v}
		}
	}
	data := map[string]any{"verdict": res.Verdict}
	if ev.Truncated {
		data["body_truncated"] = true
	}
	if len(ev.Redirects) > 0 {
		data["redirects_after_launch"] = ev.Redirects
	}
	s.log.Add(res.Exchange, events.Step{
		At: s.cfg.Now(), Name: "Tool response", OK: res.Verdict == expect, Detail: detail,
		Response: resp, Browser: res.Browser, Data: data,
	})
}

func browserSteps(t *launch.Trace) []events.Hop {
	out := make([]events.Hop, 0, len(t.Hops))
	for _, h := range t.Hops {
		st := events.Hop{
			Method: h.Method, URL: h.URL, Via: h.Via, CrossSite: h.CrossSite,
			Sent: h.Sent, Status: h.Status, Location: h.Location,
			Millis: float64(h.Duration.Microseconds()) / 1000,
		}
		for _, n := range h.Notes {
			st.Notes = append(st.Notes, events.CookieNote{Cookie: n.Cookie, Message: n.Message})
		}
		for k := range h.Form {
			st.Fields = append(st.Fields, k) // names only: values include the ID token
		}
		sort.Strings(st.Fields)
		out = append(out, st)
	}
	return out
}

// allowOutbound lets the agent reach Greenroom and the scenario's tools, and nothing else (SAFE-03).
func (s *Server) allowOutbound(u *url.URL) error {
	if s.origins[origin(u)] {
		return nil
	}
	return fmt.Errorf("%s is neither Greenroom nor a tool URL in the scenario, and Greenroom sends requests only there", origin(u))
}

// origin is scheme://host:port with the default port spelled out.
func origin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host + ":" + port
}

func (s *Server) outboundOrigins() map[string]bool {
	set := map[string]bool{}
	add := func(raw string) {
		if raw == "" {
			return
		}
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			set[origin(u)] = true
		}
	}
	add(s.cfg.Issuer)
	for _, t := range s.sc.Tools {
		add(t.LoginURL)
		add(t.TargetLinkURI)
		add(t.DeepLinkingURL)
		add(t.JWKSURL)
		for _, r := range t.RedirectURIs {
			add(r)
		}
	}
	return set
}

// handleRunLaunch is POST /api/launches: run one headless launch and return the result.
func (s *Server) handleRunLaunch(w http.ResponseWriter, r *http.Request) {
	// Requiring JSON keeps other web pages from starting launches: a browser
	// cannot send this content type cross-origin without a CORS preflight,
	// which Greenroom does not answer.
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{
			"error": "Send a JSON body with Content-Type: application/json, for example {\"user\": \"noor\"}.",
		})
		return
	}
	var req LaunchRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxClaimsBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "The body is not a launch request: " + err.Error() +
				". Fields: tool, context, user, role, link, deployment, message_type, actions and claims (all optional).",
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), headlessBudget)
	defer cancel()
	res, err := s.RunLaunch(ctx, req)
	var bad *BadLaunchError
	var unreachable *launch.UnreachableError
	switch {
	case errors.As(err, &bad):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": bad.Error(), "param": bad.Param, "got": bad.Got, "fix": bad.Fix,
		})
	case errors.As(err, &unreachable):
		writeJSON(w, http.StatusBadGateway, res)
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
