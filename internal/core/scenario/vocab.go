package scenario

import (
	"sort"
	"strings"
)

const (
	lis           = "http://purl.imsglobal.org/vocab/lis/v2/"
	membershipNS  = lis + "membership#"
	institutionNS = lis + "institution/person#"
	systemNS      = lis + "system/person#"
	agsScope      = "https://purl.imsglobal.org/spec/lti-ags/scope/"
	nrpsScope     = "https://purl.imsglobal.org/spec/lti-nrps/scope/"
)

// contextRoles maps short context role names to LIS v2 membership role URIs (LCH-06).
var contextRoles = map[string]string{
	"Administrator":     membershipNS + "Administrator",
	"ContentDeveloper":  membershipNS + "ContentDeveloper",
	"Instructor":        membershipNS + "Instructor",
	"Learner":           membershipNS + "Learner",
	"Manager":           membershipNS + "Manager",
	"Member":            membershipNS + "Member",
	"Mentor":            membershipNS + "Mentor",
	"Officer":           membershipNS + "Officer",
	"TeachingAssistant": lis + "membership/Instructor#TeachingAssistant",
}

// institutionRoles are the short institution role names.
var institutionRoles = []string{
	"Administrator", "Alumni", "Faculty", "Guest", "Instructor", "Learner",
	"Member", "Mentor", "None", "Observer", "Other", "ProspectiveStudent", "Staff", "Student",
}

// systemRoles are the short system role names, written as "system:<name>".
var systemRoles = []string{
	"Administrator", "Creator", "SysAdmin", "SysSupport", "User", "AccountAdmin", "None",
}

// scopes maps scope aliases to full scope URIs.
var scopes = map[string]string{
	"ags.lineitem":             agsScope + "lineitem",
	"ags.lineitem.readonly":    agsScope + "lineitem.readonly",
	"ags.result.readonly":      agsScope + "result.readonly",
	"ags.score":                agsScope + "score",
	"nrps.membership.readonly": nrpsScope + "contextmembership.readonly",
}

// ContextRoleURI expands a context role to its full URI. Full LIS URIs pass through.
func ContextRoleURI(role string) (string, bool) {
	if strings.HasPrefix(role, lis) {
		return role, true
	}
	u, ok := contextRoles[role]
	return u, ok
}

// UserRoleURI expands an institution role, or a system role written "system:<name>".
func UserRoleURI(role string) (string, bool) {
	if strings.HasPrefix(role, lis) {
		return role, true
	}
	if name, ok := strings.CutPrefix(role, "system:"); ok {
		if contains(systemRoles, name) {
			return systemNS + name, true
		}
		return "", false
	}
	if contains(institutionRoles, role) {
		return institutionNS + role, true
	}
	return "", false
}

// ScopeURI expands a scope alias. Known full scope URIs pass through.
func ScopeURI(scope string) (string, bool) {
	if u, ok := scopes[scope]; ok {
		return u, true
	}
	for _, u := range scopes {
		if u == scope {
			return u, true
		}
	}
	return "", false
}

// RoleURIs returns the membership's context roles as full URIs.
func (m Membership) RoleURIs() []string {
	out := make([]string, 0, len(m.Roles))
	for _, r := range m.Roles {
		if u, ok := ContextRoleURI(r); ok {
			out = append(out, u)
		}
	}
	return out
}

// RoleURIs returns the user's institution and system roles as full URIs.
func (u User) RoleURIs() []string {
	out := make([]string, 0, len(u.Roles))
	for _, r := range u.Roles {
		if uri, ok := UserRoleURI(r); ok {
			out = append(out, uri)
		}
	}
	return out
}

// ScopeURIs returns the tool's scopes as full URIs.
func (t Tool) ScopeURIs() []string {
	out := make([]string, 0, len(t.Scopes))
	for _, s := range t.Scopes {
		if u, ok := ScopeURI(s); ok {
			out = append(out, u)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
