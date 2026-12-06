// Package scenario describes the LMS that Greenroom pretends to be: the
// platform, the tools registered with it, and the courses, users and
// memberships it launches with (CFG-04).
//
// Scenarios hold synthetic data only (CFG-07): there is no way to connect to a
// real LMS, and email addresses must use reserved example domains.
package scenario

import (
	"fmt"
	"net/http"
	"strings"
)

// Scenario is one loaded and validated scenario file.
type Scenario struct {
	Platform    Platform     `yaml:"platform" json:"platform"`
	Tools       []Tool       `yaml:"tools" json:"tools"`
	Contexts    []Context    `yaml:"contexts" json:"contexts"`
	Users       []User       `yaml:"users" json:"users"`
	Memberships []Membership `yaml:"memberships" json:"memberships"`
	// Baseline lists the checks the project expects to fail for now, so it
	// can adopt Greenroom one fix at a time (CHK-06).
	Baseline []BaselineEntry `yaml:"baseline,omitempty" json:"baseline,omitempty"`
	// Options set the options of the commands that load the scenario, by
	// flag name, such as token-lifetime: 30s. A flag or a GREENROOM_*
	// environment variable beats them (CFG-06).
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty"`
}

// Platform describes the LMS itself.
type Platform struct {
	// Issuer is the platform's issuer URL. Empty means http://localhost:<port>.
	Issuer string `yaml:"issuer,omitempty" json:"issuer,omitempty"`
	Name   string `yaml:"name,omitempty" json:"name,omitempty"`
}

// Tool is one LTI tool registered with the platform.
type Tool struct {
	Name     string `yaml:"name" json:"name"`
	ClientID string `yaml:"client_id,omitempty" json:"client_id"`
	LoginURL string `yaml:"login_url" json:"login_url"`
	// LoginMethod is how login initiation reaches the tool: "get" (a redirect) or "post" (an auto-submitting form).
	LoginMethod    string   `yaml:"login_method,omitempty" json:"login_method"`
	TargetLinkURI  string   `yaml:"target_link_uri" json:"target_link_uri"`
	RedirectURIs   []string `yaml:"redirect_uris,omitempty" json:"redirect_uris"`
	DeepLinkingURL string   `yaml:"deep_linking_url,omitempty" json:"deep_linking_url,omitempty"`
	JWKSURL        string   `yaml:"jwks_url,omitempty" json:"jwks_url,omitempty"`
	// PublicKey is the tool's RSA public key in PEM, for a tool with no key set URL (KEY-03).
	PublicKey   string            `yaml:"public_key,omitempty" json:"public_key,omitempty"`
	Deployments []string          `yaml:"deployments,omitempty" json:"deployments"`
	Scopes      []string          `yaml:"scopes,omitempty" json:"scopes,omitempty"`
	Custom      map[string]string `yaml:"custom,omitempty" json:"custom,omitempty"`
	Markers     *Markers          `yaml:"markers,omitempty" json:"markers,omitempty"`
	// Actions are requests Greenroom sends to the tool after a launch, in the
	// launch's browser session, to make it call the platform's services (CFG-08).
	Actions *Actions `yaml:"actions,omitempty" json:"actions,omitempty"`
}

// Markers tell Greenroom how to recognise the tool's response to a launch (LCH-07).
type Markers struct {
	Accepted *Marker `yaml:"accepted,omitempty" json:"accepted,omitempty"`
	Rejected *Marker `yaml:"rejected,omitempty" json:"rejected,omitempty"`
}

// Marker is a set of conditions on an HTTP response. Every condition that is set must hold.
type Marker struct {
	Status       int    `yaml:"status,omitempty" json:"status,omitempty"`
	BodyContains string `yaml:"body_contains,omitempty" json:"body_contains,omitempty"`
	BodyRegex    string `yaml:"body_regex,omitempty" json:"body_regex,omitempty"`
	// Header is "Name: value"; the value is matched as a substring.
	Header     string `yaml:"header,omitempty" json:"header,omitempty"`
	RedirectTo string `yaml:"redirect_to,omitempty" json:"redirect_to,omitempty"`
}

// Actions are what Greenroom does in the tool after a launch (CFG-08).
type Actions struct {
	// AfterLaunch run in order after a launch the tool accepted, with the
	// launch's cookies, as the user's next clicks would.
	AfterLaunch []Action `yaml:"after_launch" json:"after_launch"`
}

// Action is one request to the tool, such as the click that posts a grade.
type Action struct {
	Name    string        `yaml:"name" json:"name"`
	Request ActionRequest `yaml:"request" json:"request"`
	// Expect is the response the action needs; without it, any 2xx will do.
	Expect *ActionExpect `yaml:"expect,omitempty" json:"expect,omitempty"`
}

// ActionRequest is the request an action sends.
type ActionRequest struct {
	// Method is GET, POST, PUT, PATCH or DELETE; GET when left out.
	Method string `yaml:"method,omitempty" json:"method,omitempty"`
	// Path is a path on the tool's own origin, the scheme, host and port of
	// its target_link_uri, such as /api/grade, with an optional query.
	Path string `yaml:"path" json:"path"`
	// JSON or Form is the body: JSON is sent as application/json, Form as
	// application/x-www-form-urlencoded.
	JSON    any               `yaml:"json,omitempty" json:"json,omitempty"`
	Form    map[string]string `yaml:"form,omitempty" json:"form,omitempty"`
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
}

// ActionExpect is the response an action needs.
type ActionExpect struct {
	Status int `yaml:"status" json:"status"`
}

// AfterLaunch returns the actions to run after the tool accepts a launch.
func (t *Tool) AfterLaunch() []Action {
	if t.Actions == nil {
		return nil
	}
	return t.Actions.AfterLaunch
}

// Context is a course or other group that tools are launched from.
type Context struct {
	ID    string `yaml:"id" json:"id"`
	Label string `yaml:"label,omitempty" json:"label,omitempty"`
	Title string `yaml:"title" json:"title"`
	Links []Link `yaml:"links,omitempty" json:"links"`
}

// Link is a resource link: a placement of a tool inside a context.
type Link struct {
	ID    string `yaml:"id" json:"id"`
	Title string `yaml:"title" json:"title"`
	// ScoreMaximum makes the link graded: each tool with a grade passback
	// scope starts with a line item for it, as when an LMS creates a grade
	// column with an assignment (AGS).
	ScoreMaximum float64 `yaml:"score_maximum,omitempty" json:"score_maximum,omitempty"`
}

// User is a synthetic person.
type User struct {
	ID         string `yaml:"id" json:"id"`
	Name       string `yaml:"name" json:"name"`
	GivenName  string `yaml:"given_name,omitempty" json:"given_name,omitempty"`
	FamilyName string `yaml:"family_name,omitempty" json:"family_name,omitempty"`
	Email      string `yaml:"email,omitempty" json:"email,omitempty"`
	// Roles are institution roles (Student, Faculty, ...) or system roles written as "system:Administrator".
	Roles []string `yaml:"roles,omitempty" json:"roles,omitempty"`
	// Private keeps the user's name and email from tools, as an LMS privacy
	// setting does: launches and the roster leave them out (NRPS-02).
	Private bool `yaml:"private,omitempty" json:"private,omitempty"`
}

// Membership puts a user in a context with context roles (Learner, Instructor, ...).
type Membership struct {
	Context string   `yaml:"context" json:"context"`
	User    string   `yaml:"user" json:"user"`
	Roles   []string `yaml:"roles" json:"roles"`
}

// BaselineEntry is a check the project expects to fail for now: why, and
// until when (CHK-06). Past that day the failure fails the run again.
type BaselineEntry struct {
	// Check is the check's ID, such as SEC-10.
	Check string `yaml:"check" json:"check"`
	// Tool limits the entry to one of the scenario's tools; empty means
	// every tool.
	Tool string `yaml:"tool,omitempty" json:"tool,omitempty"`
	// Reason says why the check fails and what will fix it.
	Reason string `yaml:"reason" json:"reason"`
	// Until is the last day the failure is expected, as YYYY-MM-DD. The
	// entry expires when that day ends, in UTC.
	Until string `yaml:"until" json:"until"`
}

// DefaultRedirectURIs are the redirect URIs a tool gets when the scenario
// lists none: its launch URL, and its deep linking URL when it has one.
func (t *Tool) DefaultRedirectURIs() []string {
	var out []string
	for _, u := range []string{t.TargetLinkURI, t.DeepLinkingURL} {
		if u != "" && !contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// Tool returns the tool with the given name.
func (s *Scenario) Tool(name string) (*Tool, bool) {
	for i := range s.Tools {
		if s.Tools[i].Name == name {
			return &s.Tools[i], true
		}
	}
	return nil, false
}

// Context returns the context with the given ID.
func (s *Scenario) Context(id string) (*Context, bool) {
	for i := range s.Contexts {
		if s.Contexts[i].ID == id {
			return &s.Contexts[i], true
		}
	}
	return nil, false
}

// User returns the user with the given ID.
func (s *Scenario) User(id string) (*User, bool) {
	for i := range s.Users {
		if s.Users[i].ID == id {
			return &s.Users[i], true
		}
	}
	return nil, false
}

// Membership returns the user's membership in the context.
func (s *Scenario) Membership(contextID, userID string) (*Membership, bool) {
	for i := range s.Memberships {
		m := &s.Memberships[i]
		if m.Context == contextID && m.User == userID {
			return m, true
		}
	}
	return nil, false
}

// MembersOf returns the memberships of one context, in file order.
func (s *Scenario) MembersOf(contextID string) []Membership {
	var out []Membership
	for _, m := range s.Memberships {
		if m.Context == contextID {
			out = append(out, m)
		}
	}
	return out
}

// Link returns the resource link with the given ID.
func (c *Context) Link(id string) (*Link, bool) {
	for i := range c.Links {
		if c.Links[i].ID == id {
			return &c.Links[i], true
		}
	}
	return nil, false
}

// normalize fills in defaults. It runs before validation and never fails.
func (s *Scenario) normalize() {
	if s.Platform.Name == "" {
		s.Platform.Name = "Greenroom"
	}
	s.Platform.Issuer = strings.TrimRight(s.Platform.Issuer, "/")
	for i := range s.Tools {
		t := &s.Tools[i]
		if t.ClientID == "" {
			t.ClientID = t.Name
		}
		t.LoginMethod = strings.ToLower(t.LoginMethod)
		if t.LoginMethod == "" {
			t.LoginMethod = "get"
		}
		if len(t.RedirectURIs) == 0 {
			t.RedirectURIs = t.DefaultRedirectURIs()
		}
		if len(t.Deployments) == 0 {
			t.Deployments = []string{"1"}
		}
		for j := range t.AfterLaunch() {
			r := &t.Actions.AfterLaunch[j].Request
			r.Method = strings.ToUpper(r.Method)
			if r.Method == "" {
				r.Method = http.MethodGet
			}
		}
	}
	for i := range s.Contexts {
		c := &s.Contexts[i]
		if len(c.Links) == 0 && c.ID != "" {
			c.Links = []Link{{ID: c.ID + "-link-1", Title: "Week 1: Getting started"}}
		}
	}
	for i := range s.Users {
		u := &s.Users[i]
		if u.GivenName == "" && u.FamilyName == "" {
			if given, family, ok := strings.Cut(strings.TrimSpace(u.Name), " "); ok {
				u.GivenName, u.FamilyName = given, strings.TrimSpace(family)
			} else {
				u.GivenName = u.Name
			}
		}
		if u.Email == "" && u.ID != "" {
			u.Email = u.ID + "@example.invalid"
		}
	}
}

// String gives a one-line summary, for start-up banners.
func (s *Scenario) String() string {
	return fmt.Sprintf("%s: %d tool(s), %d context(s), %d user(s)", s.Platform.Name, len(s.Tools), len(s.Contexts), len(s.Users))
}
