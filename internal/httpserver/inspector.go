package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
)

// timelineLength is how many exchanges the timeline shows (PERF-05 keeps
// the page small; the API returns them all).
const timelineLength = 100

// page answers an inspector GET. A plain request gets the full page; an htmx
// navigation into the detail pane gets only the new content (ADR-002).
func (s *Server) page(w http.ResponseWriter, r *http.Request, status int, section inspector.Section, title string, content templ.Component) {
	w.Header().Add("Vary", "HX-Request, HX-Target")
	sh := s.shell(section, title)
	if isFragment(r) {
		s.render(w, r, status, inspector.Fragment(sh, content))
		return
	}
	sh.Palette = s.palette()
	s.render(w, r, status, inspector.Page(sh, content))
}

// isFragment reports whether an htmx request wants only the detail pane.
// History restores (back button with no cached page) want the whole page.
func isFragment(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" &&
		r.Header.Get("HX-History-Restore-Request") != "true" &&
		r.Header.Get("HX-Target") == "detail"
}

func (s *Server) shell(section inspector.Section, title string) inspector.Shell {
	list := s.log.List()
	if len(list) > timelineLength {
		list = list[:timelineLength]
	}
	return inspector.Shell{
		Title: title, Version: s.cfg.Version, Platform: s.sc.Platform.Name,
		Section: section, Timeline: list,
		Nav: []inspector.NavItem{
			{Section: inspector.SectionLaunches, Label: "Launches", Href: "/", Key: "l"},
			{Section: inspector.SectionServices, Label: "Services", Href: "/services", Key: "s"},
			{Section: inspector.SectionTests, Label: "Tests", Href: "/tests", Key: "t"},
			{Section: inspector.SectionGradebook, Label: "Gradebook", Href: "/gradebook", Key: "g"},
			{Section: inspector.SectionRoster, Label: "Roster", Href: "/roster", Key: "r"},
			{Section: inspector.SectionKeys, Label: "Keys", Href: "/keys", Key: "k"},
			{Section: inspector.SectionScenario, Label: "Scenario", Href: "/scenario", Key: "c"},
		},
	}
}

// toolChoices lists the scenario's tools to pick from, when it has several.
func (s *Server) toolChoices(selected *scenario.Tool, href func(name string) string) []inspector.Choice {
	if len(s.sc.Tools) < 2 {
		return nil
	}
	out := make([]inspector.Choice, 0, len(s.sc.Tools))
	for _, t := range s.sc.Tools {
		out = append(out, inspector.Choice{Name: t.Name, Href: href(t.Name), Selected: t.Name == selected.Name})
	}
	return out
}

// inspectorTool is the tool an inspector request names in ?tool= or its
// form, or the scenario's first. It is nil for a name the scenario lacks.
func (s *Server) inspectorTool(name string) *scenario.Tool {
	if name == "" {
		return &s.sc.Tools[0]
	}
	t, _ := s.sc.Tool(name)
	return t
}

// noSuchTool answers an inspector request for a tool the scenario lacks.
func (s *Server) noSuchTool(w http.ResponseWriter, r *http.Request, section inspector.Section) {
	s.page(w, r, http.StatusNotFound, section, "Not found",
		inspector.NotFound("The scenario has no tool named "+r.URL.Query().Get("tool")+"."))
}

// handleHome is the Launches section: GET /?tool=name (UI-01).
func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		s.noSuchTool(w, r, inspector.SectionLaunches)
		return
	}
	multi := len(s.sc.Tools) > 1
	h := inspector.Home{
		Platform: s.sc.Platform.Name, Tool: tool.Name,
		Tools: s.toolChoices(tool, func(name string) string { return "/?tool=" + url.QueryEscape(name) }),
	}
	for _, c := range s.sc.Contexts {
		h.Courses = append(h.Courses, s.course(c, tool, multi))
	}
	if tool.DeepLinkingURL == "" {
		h.DeepLinkingHint = "To add content to courses through deep linking, give " + tool.Name + " a deep_linking_url in the scenario."
	}
	for _, reg := range s.Registrations() {
		h.Regs = append(h.Regs, inspector.Registration{
			Tool: reg.Tool, Issuer: reg.Issuer, ClientID: reg.ClientID, DeploymentIDs: reg.DeploymentIDs,
			AuthURL: reg.AuthURL, JWKSURL: reg.JWKSURL, TokenURL: reg.TokenURL, LoginURL: reg.ToolLoginURL, LoginMethod: reg.LoginMethod,
			LaunchURL: reg.ToolLaunchURL, RedirectURIs: reg.RedirectURIs,
		})
	}
	if list := s.log.List(); len(list) > 0 {
		h.Last = &list[0]
	}
	h.LastRun = s.lastRun()
	s.page(w, r, http.StatusOK, inspector.SectionLaunches, "Launches", inspector.HomeView(h))
}

// course builds a context's launch buttons for a tool: every member for
// every link, the scenario's and those the tool added through deep linking,
// and a deep linking request for every member when the tool takes them.
func (s *Server) course(c scenario.Context, tool *scenario.Tool, withTool bool) inspector.Course {
	out := inspector.Course{ID: c.ID, Label: c.Label, Title: c.Title, RosterHref: "/roster/" + url.PathEscape(c.ID)}
	members := s.sc.MembersOf(c.ID)
	launches := func(link, messageType string) []inspector.Launch {
		list := make([]inspector.Launch, 0, len(members))
		for _, m := range members {
			u, _ := s.sc.User(m.User)
			q := url.Values{"context": {c.ID}, "user": {u.ID}}
			if link != "" {
				q.Set("link", link)
			}
			if messageType != "" {
				q.Set("message_type", messageType)
			}
			if withTool {
				q.Set("tool", tool.Name)
			}
			list = append(list, inspector.Launch{
				Name: u.Name, Roles: strings.Join(m.Roles, ", "), BrowserHref: "/launch?" + q.Encode(),
				Tool: tool.Name, Context: c.ID, User: u.ID, Link: link, MessageType: messageType,
				WithActions: messageType == "" && len(tool.AfterLaunch()) > 0,
			})
		}
		return list
	}
	for _, l := range c.Links {
		out.Links = append(out.Links, inspector.CourseLink{ID: l.ID, Title: l.Title, Launches: launches(l.ID, "")})
	}
	for _, a := range s.added.In(c.ID) {
		if a.Tool != tool.Name {
			continue
		}
		cl := inspector.CourseLink{ID: a.ID, Title: a.Title, Added: "added through deep linking"}
		if a.Type == services.ItemResourceLink {
			cl.Launches = launches(a.ID, "")
			if a.LineItem != "" {
				cl.Graded = "graded out of " + points(a.ScoreMaximum)
			}
		} else {
			cl.URL = a.URL
		}
		out.Links = append(out.Links, cl)
	}
	if tool.DeepLinkingURL != "" {
		out.DeepLinking = launches("", lti.MessageDeepLinkingRequest)
	}
	return out
}

// handleExchangePage is GET /exchanges/{id}: one exchange in full (UI-03, UI-06).
func (s *Server) handleExchangePage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	e, ok := s.log.Get(id)
	if !ok {
		s.page(w, r, http.StatusNotFound, "", "Not found",
			inspector.NotFound("No exchange "+id+". Greenroom keeps the most recent exchanges of this run only."))
		return
	}
	s.page(w, r, http.StatusOK, "", e.Title, inspector.ExchangeView(e))
}

// handleRosterIndex sends /roster to the first context's roster.
func (s *Server) handleRosterIndex(w http.ResponseWriter, r *http.Request) {
	target := "/roster/" + url.PathEscape(s.sc.Contexts[0].ID)
	if isFragment(r) {
		r.URL.Path = target
		r.SetPathValue("context", s.sc.Contexts[0].ID)
		s.handleRoster(w, r)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// handleRoster is GET /roster/{context}.
func (s *Server) handleRoster(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("context")
	c, ok := s.sc.Context(id)
	if !ok {
		s.page(w, r, http.StatusNotFound, inspector.SectionRoster, "Not found",
			inspector.NotFound("The scenario has no context "+id+"."))
		return
	}
	v := inspector.Roster{Course: inspector.Course{ID: c.ID, Label: c.Label, Title: c.Title}}
	for _, x := range s.sc.Contexts {
		v.Courses = append(v.Courses, inspector.Choice{Name: x.Title, Href: "/roster/" + url.PathEscape(x.ID), Selected: x.ID == c.ID})
	}
	for _, m := range s.sc.MembersOf(c.ID) {
		u, _ := s.sc.User(m.User)
		v.Members = append(v.Members, inspector.Member{
			ID: u.ID, Name: u.Name, Email: u.Email,
			Roles:    append(append([]string(nil), m.Roles...), u.Roles...),
			RoleURIs: append(m.RoleURIs(), u.RoleURIs()...),
		})
	}
	s.page(w, r, http.StatusOK, inspector.SectionRoster, "Roster: "+c.Title, inspector.RosterView(v))
}

// handleKeys is GET /keys.
func (s *Server) handleKeys(w http.ResponseWriter, r *http.Request) {
	jwk := s.key.Public()
	s.page(w, r, http.StatusOK, inspector.SectionKeys, "Keys", inspector.KeysView(inspector.Keys{
		Kid: jwk.Kid, Alg: jwk.Alg, JWKSURL: s.cfg.Issuer + "/.well-known/jwks.json",
		JWK: prettyJSON(keys.Set{Keys: []keys.JWK{jwk}}),
	}))
}

// handleScenario is GET /scenario.
func (s *Server) handleScenario(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, inspector.SectionScenario, "Scenario", inspector.ScenarioPage(inspector.ScenarioView{
		Source: s.cfg.ScenarioSource, Issuer: s.cfg.Issuer, Scenario: s.sc,
	}))
}

// handleTimeline is GET /fragments/timeline, which the timeline refetches on every change.
func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	list := s.log.List()
	if len(list) > timelineLength {
		list = list[:timelineLength]
	}
	s.render(w, r, http.StatusOK, inspector.Timeline(list))
}

// handleRunFromInspector is POST /launches/run: a headless launch started from
// the inspector, with the same engine as the API (LCH-08). htmx gets the
// exchange in the detail pane; a plain form post is redirected to it.
func (s *Server) handleRunFromInspector(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.page(w, r, http.StatusBadRequest, inspector.SectionLaunches, "Launch not started",
			inspector.LaunchErrorFragment("Greenroom could not start this launch", events.Check{
				Param: "form", Rule: "the form can be read", Got: err.Error(), Fix: "Start the launch from the inspector's buttons.",
			}))
		return
	}
	req := LaunchRequest{
		Tool: r.PostForm.Get("tool"), Context: r.PostForm.Get("context"), User: r.PostForm.Get("user"),
		Link: r.PostForm.Get("link"), Deployment: r.PostForm.Get("deployment"), MessageType: r.PostForm.Get("message_type"),
		Actions: r.PostForm.Get("actions") == "true",
	}
	ctx, cancel := context.WithTimeout(r.Context(), headlessBudget)
	defer cancel()
	res, err := s.RunLaunch(ctx, req)
	var bad *BadLaunchError
	if errors.As(err, &bad) {
		s.page(w, r, http.StatusBadRequest, inspector.SectionLaunches, "Launch not started",
			inspector.LaunchErrorFragment("Greenroom could not start this launch", bad.Check))
		return
	}
	var unreachable *launch.UnreachableError
	if err != nil && !errors.As(err, &unreachable) {
		s.cfg.Logger.Error("headless launch", "err", err)
		http.Error(w, "the headless launch failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if res == nil || res.Exchange == "" {
		http.Error(w, "the headless launch recorded no exchange", http.StatusInternalServerError)
		return
	}
	target := "/exchanges/" + url.PathEscape(res.Exchange)
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	e, _ := s.log.Get(res.Exchange)
	w.Header().Set("HX-Push-Url", target)
	status := http.StatusOK
	if unreachable != nil {
		status = http.StatusBadGateway
	}
	s.render(w, r, status, inspector.Fragment(s.shell("", e.Title), inspector.ExchangeView(e)))
}
