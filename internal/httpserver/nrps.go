package httpserver

import (
	"net/http"
	"slices"

	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
)

const (
	// nrpsPath is where the roster endpoints are, under the issuer.
	nrpsPath = "/nrps"
	// kindNRPS is the kind of a roster call's exchange.
	kindNRPS = "NRPS"
	// nrpsClaim is the launch claim that tells the tool where the roster is.
	nrpsClaim = "https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice"
)

// nrpsEndpoint is the launch's roster claim, or nil when the tool may not
// read rosters.
func (s *Server) nrpsEndpoint(t *scenario.Tool, c *scenario.Context) map[string]any {
	u := s.membershipsURL(t, c.ID)
	if u == "" {
		return nil
	}
	return map[string]any{
		"context_memberships_url": services.WithQuery(u, s.serviceQuery(t.Name)),
		"service_versions":        []string{"2.0"},
	}
}

// membershipsURL is a context's roster URL for a tool that may read
// rosters, and empty for any other: launches leave it out.
func (s *Server) membershipsURL(t *scenario.Tool, contextID string) string {
	if !slices.Contains(t.ScopeURIs(), services.ScopeMemberships) {
		return ""
	}
	return s.roster.MembershipsURL(contextID)
}

// handleMemberships is GET /nrps/{context}/memberships: the course's roster
// for a tool with the membership scope (NRPS-01). Every call becomes an
// exchange with each rule Greenroom applied.
func (s *Server) handleMemberships(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	who, auth, refused := s.authorize(w, r, []string{services.ScopeMemberships})
	var reply services.Reply
	if refused != nil {
		reply = *refused
	} else {
		reply = s.roster.Serve(services.RosterCall{
			Context: r.PathValue("context"), Query: r.URL.Query(), Accept: r.Header.Get("Accept"), URL: requestURL(r),
			PageSize: s.rosterPageSize(who.tool), URLQuery: s.serviceQuery(who.tool),
		})
	}
	if c, ok := s.keepsQuery(who.tool, r); ok {
		reply.Checks = append(reply.Checks, c)
	}
	s.finishCall(w, r, kindNRPS, nil, withAuth(reply, auth, who.tool), who, now)
}
