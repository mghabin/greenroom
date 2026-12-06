package httpserver

import (
	"net/http"
	"net/url"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
)

// servicesListLength is how many tokens, and how many calls, the Services
// section lists.
const servicesListLength = 20

// handleServices is the Services section: GET /services?tool=name (UI-02).
func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		s.noSuchTool(w, r, inspector.SectionServices)
		return
	}
	s.page(w, r, http.StatusOK, inspector.SectionServices, "Services", inspector.ServicesView(s.servicesView(tool)))
}

// handleServicesActivity is GET /fragments/services?tool=name: the tokens
// and calls of the Services section, which it refetches on every change.
func (s *Server) handleServicesActivity(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		http.Error(w, "no such tool", http.StatusNotFound)
		return
	}
	s.render(w, r, http.StatusOK, inspector.ServicesActivity(s.servicesView(tool)))
}

// servicesURL is the Services section for a tool.
func servicesURL(tool string) string { return "/services?tool=" + url.QueryEscape(tool) }

// servicesView is what the Services section shows for a tool: how it gets
// an access token, the scopes it may ask for, where each course's services
// are, and the tokens and calls in the event log.
func (s *Server) servicesView(t *scenario.Tool) inspector.Services {
	v := inspector.Services{
		Tool: t.Name, Tools: s.toolChoices(t, servicesURL),
		TokenURL: s.tokens.Endpoint(), AssertionType: services.AssertionType, ClientID: t.ClientID,
		Lifetime: s.tokens.Lifetime(),
	}
	if c, ok := s.tokens.Client(t.ClientID); ok && c.Keys != nil {
		v.Key = c.Keys.Source()
	}
	for _, name := range t.Scopes {
		uri, ok := scenario.ScopeURI(name)
		if !ok {
			continue
		}
		sc := inspector.ServiceScope{URI: uri, Allows: services.ScopeMeaning(uri)}
		if name != uri {
			sc.Alias = name
		}
		v.Scopes = append(v.Scopes, sc)
	}
	for _, c := range s.sc.Contexts {
		v.Courses = append(v.Courses, inspector.ServiceCourse{
			Title: c.Title, LineItems: s.lineItemsURL(t, c.ID), Memberships: s.membershipsURL(t, c.ID),
		})
	}

	// The latest calls, and the calls made with each token while the log
	// holds them; the count copies nothing.
	isCall := func(ex *events.Exchange) bool { return isServiceCall(*ex, t.Name) }
	v.Calls = s.log.Latest(servicesListLength, isCall)
	used := map[string]int{}
	s.log.Scan(func(ex *events.Exchange) bool {
		if isCall(ex) {
			if step, ok := firstStep(*ex, stepServiceCall); ok {
				if id, _ := step.Data[dataTokenRequest].(string); id != "" {
					used[id]++
				}
			}
		}
		return true
	})
	now := s.cfg.Now()
	grants := s.tokens.Grants(t.Name)
	if len(grants) > servicesListLength {
		v.MoreTokens = len(grants) - servicesListLength
		grants = grants[:servicesListLength]
	}
	for _, g := range grants {
		tok := inspector.ServiceToken{
			Issued: g.Issued, Expires: g.Expires, Expired: !now.Before(g.Expires), Scopes: g.Scopes, Calls: used[g.Request],
		}
		if _, ok := s.log.Get(g.Request); ok {
			tok.Request = g.Request
		}
		v.Tokens = append(v.Tokens, tok)
	}
	return v
}
