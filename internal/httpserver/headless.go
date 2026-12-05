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
)

// headlessBudget bounds one headless launch started through the API.
const headlessBudget = 25 * time.Second

// LaunchRequest picks who launches what. Empty fields default as they do for /launch.
type LaunchRequest struct {
	Tool       string `json:"tool,omitempty"`
	Context    string `json:"context,omitempty"`
	User       string `json:"user,omitempty"`
	Link       string `json:"link,omitempty"`
	Deployment string `json:"deployment,omitempty"`
}

// LaunchResult is the outcome of a headless launch and how the agent got there.
type LaunchResult struct {
	Exchange string `json:"exchange,omitempty"`
	Tool     string `json:"tool"`
	// ReachedTool is true when an ID token was posted to the tool's launch URL.
	ReachedTool bool `json:"reached_tool"`
	launch.Outcome
	Browser []BrowserStep `json:"browser"`
}

// BrowserStep is one request of a headless launch, as shown to people.
type BrowserStep struct {
	Method    string        `json:"method"`
	URL       string        `json:"url"`
	Via       string        `json:"via"`
	CrossSite bool          `json:"cross_site"`
	Fields    []string      `json:"form_fields,omitempty"`
	Sent      []string      `json:"cookies_sent,omitempty"`
	Notes     []launch.Note `json:"cookie_notes,omitempty"`
	Status    int           `json:"status"`
	Location  string        `json:"location,omitempty"`
	Millis    float64       `json:"ms"`
}

// BadLaunchError means a LaunchRequest names something the scenario does not have.
type BadLaunchError struct{ rule }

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
	q := url.Values{}
	for k, v := range map[string]string{
		"tool": req.Tool, "context": req.Context, "user": req.User, "link": req.Link, "deployment": req.Deployment,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	pl, bad := s.resolve(q)
	if bad != nil {
		return nil, &BadLaunchError{*bad}
	}
	agent := launch.NewAgent(launch.Options{
		Allow:          s.allowOutbound,
		Timeout:        s.cfg.OutboundTimeout,
		AllowLinkLocal: s.cfg.AllowLinkLocal,
		Now:            s.cfg.Now,
	})
	start := s.cfg.Issuer + "/launch"
	if len(q) > 0 {
		start += "?" + q.Encode()
	}
	issuer, _ := url.Parse(s.cfg.Issuer)
	trace, navErr := agent.Navigate(ctx, http.MethodGet, start, nil, launch.Site(issuer))

	res := &LaunchResult{Tool: pl.tool.Name, Browser: browserSteps(trace)}
	if len(trace.Hops) > 0 {
		res.Exchange = trace.Hops[0].Header.Get(exchangeHeader)
	}
	if navErr != nil {
		res.Outcome = launch.Outcome{
			Verdict: launch.Inconclusive,
			Reason:  "The launch could not finish: " + navErr.Error() + ". This is an environment problem, not a verdict on the tool.",
		}
		if last := trace.Last(); last != nil {
			res.Evidence = launch.Evidence{URL: last.URL, Status: last.Status}
		}
		s.recordOutcome(res)
		return res, navErr
	}

	at := -1
	for i, h := range trace.Hops {
		if h.Via == "form" && h.Method == http.MethodPost && h.Form.Get("id_token") != "" {
			at = i
			break
		}
	}
	last := trace.Last()
	if at >= 0 {
		res.ReachedTool = true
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
	} else {
		res.Outcome = launch.Outcome{Verdict: launch.Inconclusive, Reason: s.whyNotReached(res.Exchange, trace, pl)}
		if last != nil {
			res.Evidence = launch.Classify(nil, launch.Response{URL: last.URL, Status: last.Status, Header: last.Header, Body: last.Body}).Evidence
		}
	}
	s.recordOutcome(res)
	return res, nil
}

// whyNotReached explains a launch that never posted an ID token to the tool.
func (s *Server) whyNotReached(exchange string, trace *launch.Trace, pl *pendingLaunch) string {
	const prefix = "The launch never reached the tool's launch URL. "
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
func (s *Server) recordOutcome(res *LaunchResult) {
	if res.Exchange == "" {
		return
	}
	detail := strings.ToUpper(string(res.Verdict[:1])) + string(res.Verdict[1:]) + ". " + res.Reason
	if res.Warning != "" {
		detail += " " + res.Warning
	}
	s.cfg.Logger.Info("launch", "exchange", res.Exchange, "tool", res.Tool, "verdict", string(res.Verdict), "reason", res.Reason)
	s.log.Add(res.Exchange, events.Step{
		At: s.cfg.Now(), Name: "Tool response", OK: res.Verdict == launch.Accepted, Detail: detail,
		Data: map[string]any{"verdict": res.Verdict, "evidence": res.Evidence, "browser": res.Browser},
	})
}

func browserSteps(t *launch.Trace) []BrowserStep {
	out := make([]BrowserStep, 0, len(t.Hops))
	for _, h := range t.Hops {
		st := BrowserStep{
			Method: h.Method, URL: h.URL, Via: h.Via, CrossSite: h.CrossSite,
			Sent: h.Sent, Notes: h.Notes, Status: h.Status, Location: h.Location,
			Millis: float64(h.Duration.Microseconds()) / 1000,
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
	dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "The body is not a launch request: " + err.Error() +
				". Fields: tool, context, user, link, deployment (all optional).",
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
