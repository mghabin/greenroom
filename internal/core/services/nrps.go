package services

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

// The roster scope and media type (Names and Role Provisioning Services 2.0).
const (
	ScopeMemberships         = "https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly"
	MediaMembershipContainer = "application/vnd.ims.lti-nrps.v2.membershipcontainer+json"
)

// Roster answers the context membership service (NRPS-01, NRPS-02) from the
// scenario's memberships.
type Roster struct {
	sc   *scenario.Scenario
	base string // where the endpoints are: base + "/{context}/memberships"
}

// NewRoster returns the roster service for a scenario, under base.
func NewRoster(sc *scenario.Scenario, base string) *Roster {
	return &Roster{sc: sc, base: strings.TrimRight(base, "/")}
}

// MembershipsURL is a context's membership URL, for the launch's claim.
func (r *Roster) MembershipsURL(context string) string {
	return r.base + "/" + url.PathEscape(context) + "/memberships"
}

// RosterCall is one call to the membership endpoint, after its token passed.
type RosterCall struct {
	Context string
	Query   url.Values
	Accept  string
	// URL is the URL called, without its query, for paging links.
	URL string
	// PageSize is the most members a page holds, whatever limit asks for;
	// zero means 100 (SVC-05).
	PageSize int
	// URLQuery, when set, is a query added to every service URL the reply
	// gives the tool (SVC-06).
	URLQuery string
}

type membershipContainer struct {
	ID      string         `json:"id"`
	Context rosterContext  `json:"context"`
	Members []rosterMember `json:"members"`
}

type rosterContext struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Title string `json:"title,omitempty"`
}

type rosterMember struct {
	Status     string   `json:"status"`
	UserID     string   `json:"user_id"`
	Roles      []string `json:"roles"`
	Name       string   `json:"name,omitempty"`
	GivenName  string   `json:"given_name,omitempty"`
	FamilyName string   `json:"family_name,omitempty"`
	Email      string   `json:"email,omitempty"`
}

// Serve answers GET on a context's memberships: every member with status,
// user ID and context roles, and name and email unless the user is private;
// filtered by role and paged.
func (r *Roster) Serve(call RosterCall) Reply {
	ctx, ok := r.sc.Context(call.Context)
	if !ok {
		return Reply{Status: http.StatusNotFound, Title: "GET the roster of an unknown context", Body: problem("There is no context " + call.Context + "."),
			Checks: []events.Check{unknownContext(call.Context)}}
	}
	checks := []events.Check{accepts(call.Accept, MediaMembershipContainer)}
	role := call.Query.Get("role")
	var roleURI string
	if role != "" {
		u, known := scenario.ContextRoleURI(role)
		checks = append(checks, rule("role", "is a context role", role, "a role such as Learner, or its full URI", known,
			"Filter by a context role such as Learner or Instructor, or by its full URI."))
		if !known {
			return Reply{Status: http.StatusBadRequest, Title: "GET the roster of " + ctx.ID, Checks: checks,
				Body: problem("There is no context role " + role + "."), Detail: "Refused: unknown role " + role + "."}
		}
		roleURI = u
	}
	var members []rosterMember
	private := 0
	for _, m := range r.sc.MembersOf(ctx.ID) {
		roles := m.RoleURIs()
		if roleURI != "" && !slices.Contains(roles, roleURI) {
			continue
		}
		u, _ := r.sc.User(m.User)
		rm := rosterMember{Status: "Active", UserID: u.ID, Roles: roles}
		if u.Private {
			private++
		} else {
			rm.Name, rm.GivenName, rm.FamilyName, rm.Email = u.Name, u.GivenName, u.FamilyName, u.Email
		}
		members = append(members, rm)
	}
	page, next, more := paginate(members, call.Query, call.URL, call.PageSize)
	detail := fmt.Sprintf("Answered %d of %d members.", len(page), len(members))
	if private > 0 {
		detail += fmt.Sprintf(" %d private: their name and email were left out.", private)
	}
	return Reply{
		Status: http.StatusOK, ContentType: MediaMembershipContainer, Next: next, Applied: true,
		Body: membershipContainer{
			ID: WithQuery(r.MembershipsURL(ctx.ID), call.URLQuery), Context: rosterContext{ID: ctx.ID, Label: ctx.Label, Title: ctx.Title}, Members: page,
		},
		Title: "GET the roster of " + ctx.ID, Detail: detail, Checks: append(checks, more...),
	}
}
