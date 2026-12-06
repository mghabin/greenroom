package scenario

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// reservedEmail matches domains reserved for examples and testing (RFC 2606, RFC 6761).
var reservedEmail = regexp.MustCompile(`(?i)@([a-z0-9-]+\.)*(example(\.(com|org|net))?|invalid|test|localhost)$`)

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

type checker struct{ probs []Problem }

func (c *checker) add(path, hint, format string, args ...any) {
	c.probs = append(c.probs, Problem{Path: path, Message: fmt.Sprintf(format, args...), Hint: hint})
}

func (c *checker) url(path, raw string, required bool) {
	if raw == "" {
		if required {
			c.add(path, "Add the full URL, for example http://localhost:3000"+exampleSuffix(path)+".", "is required")
		}
		return
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		c.add(path, "Write the full URL with http:// or https://, for example http://localhost:3000"+exampleSuffix(path)+".",
			"%q is not an absolute http or https URL", raw)
		return
	}
	if u.Fragment != "" {
		c.add(path, "Remove the #fragment.", "%q has a fragment, which OAuth and LTI URLs must not have", raw)
	}
}

func exampleSuffix(path string) string {
	switch {
	case strings.HasSuffix(path, "login_url"):
		return "/login"
	case strings.HasSuffix(path, "jwks_url"):
		return "/.well-known/jwks.json"
	case strings.HasSuffix(path, "deep_linking_url"):
		return "/deep-link"
	case strings.Contains(path, "issuer"):
		return ""
	default:
		return "/launch"
	}
}

func (c *checker) id(path, v, what string) {
	switch {
	case v == "":
		c.add(path, "Give the "+what+" a short ID such as bio-101.", "is required")
	case !validID.MatchString(v):
		c.add(path, "Use letters, digits, dots, dashes, underscores and colons, starting with a letter or digit.",
			"%q is not a valid %s ID", v, what)
	}
}

// actions checks a tool's actions. Each one goes to the tool's own site, so
// its path is a path, never a URL (SAFE-03).
func (c *checker) actions(p string, actions []Action) {
	names := map[string]bool{}
	for j, a := range actions {
		ap := fmt.Sprintf("%s[%d]", p, j)
		switch {
		case strings.TrimSpace(a.Name) == "":
			c.add(ap+".name", "Name the action, such as post a grade: reports and the inspector show it.", "is required")
		case names[a.Name]:
			c.add(ap+".name", "Give each action a different name.", "action %q is defined twice", a.Name)
		}
		names[a.Name] = true
		r := a.Request
		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			c.add(ap+".request.method", "Use GET, POST, PUT, PATCH or DELETE.", "%q is not a method an action can send", r.Method)
		}
		if u, err := url.Parse(r.Path); err != nil || !strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, "//") || u.Fragment != "" {
			c.add(ap+".request.path", "Write a path on the tool's own site, starting with /, such as /api/grade: actions go only to the tool.",
				"%q is not a path on the tool's site", r.Path)
		}
		if r.JSON != nil && len(r.Form) > 0 {
			c.add(ap+".request", "Send the body as json or as form, not both.", "json and form are both set")
		}
		if r.Method == http.MethodGet && (r.JSON != nil || len(r.Form) > 0) {
			c.add(ap+".request", "Use POST, PUT or PATCH to send a body, or put the values in the path's query.", "a GET action has a body")
		}
		for _, h := range keys(r.Headers) {
			switch strings.ToLower(h) {
			case "cookie", "host", "content-length", "content-type":
				c.add(ap+".request.headers", "Leave "+h+" out: Greenroom sets it, and the launch's cookies come with every action.", "header %q cannot be set", h)
			}
		}
		if e := a.Expect; e != nil && (e.Status < 100 || e.Status > 599) {
			c.add(ap+".expect.status", "Use an HTTP status code such as 200.", "%d is not an HTTP status code", e.Status)
		}
	}
}

// problems checks a normalized scenario and returns everything wrong with it.
func (s *Scenario) problems() []Problem {
	c := &checker{}
	if s.Platform.Issuer != "" {
		c.url("platform.issuer", s.Platform.Issuer, false)
	}

	if len(s.Tools) == 0 {
		c.add("tools", "Add a tool with name, login_url and target_link_uri. greenroom init writes a starter file.", "at least one tool is required")
	}
	names, clients := map[string]bool{}, map[string]bool{}
	for i, t := range s.Tools {
		p := fmt.Sprintf("tools[%d]", i)
		c.id(p+".name", t.Name, "tool")
		if names[t.Name] && t.Name != "" {
			c.add(p+".name", "Give each tool a different name.", "tool %q is defined twice", t.Name)
		}
		names[t.Name] = true
		if clients[t.ClientID] && t.ClientID != "" {
			c.add(p+".client_id", "Give each tool a different client_id.", "client_id %q is used by two tools", t.ClientID)
		}
		clients[t.ClientID] = true
		c.url(p+".login_url", t.LoginURL, true)
		c.url(p+".target_link_uri", t.TargetLinkURI, true)
		for j, u := range t.RedirectURIs {
			c.url(fmt.Sprintf("%s.redirect_uris[%d]", p, j), u, true)
		}
		c.url(p+".deep_linking_url", t.DeepLinkingURL, false)
		c.url(p+".jwks_url", t.JWKSURL, false)
		if t.PublicKey != "" {
			if t.JWKSURL != "" {
				c.add(p+".public_key", "Keep jwks_url, which lets the tool rotate its keys, or public_key, not both.", "jwks_url and public_key are both set")
			} else if _, err := ParsePublicKey(t.PublicKey); err != nil {
				c.add(p+".public_key", "Paste the tool's RSA public key in PEM, from -----BEGIN PUBLIC KEY----- to -----END PUBLIC KEY-----.", "%s", err.Error())
			}
		}
		if t.LoginMethod != "get" && t.LoginMethod != "post" {
			c.add(p+".login_method", "Use get or post.", "%q is not a login method", t.LoginMethod)
		}
		seen := map[string]bool{}
		for j, d := range t.Deployments {
			dp := fmt.Sprintf("%s.deployments[%d]", p, j)
			if d == "" {
				c.add(dp, "Use a non-empty deployment ID such as dep-1.", "deployment ID is empty")
			} else if seen[d] {
				c.add(dp, "List each deployment once.", "deployment %q is listed twice", d)
			}
			seen[d] = true
		}
		for j, sc := range t.Scopes {
			if _, ok := ScopeURI(sc); !ok {
				c.add(fmt.Sprintf("%s.scopes[%d]", p, j), "Use one of: "+strings.Join(keys(scopes), ", ")+".", "%q is not a known scope", sc)
			}
		}
		for k := range t.Custom {
			if strings.TrimSpace(k) == "" {
				c.add(p+".custom", "Give every custom parameter a name.", "a custom parameter has an empty name")
			}
		}
		if t.Markers != nil {
			c.marker(p+".markers.accepted", t.Markers.Accepted)
			c.marker(p+".markers.rejected", t.Markers.Rejected)
		}
		c.actions(p+".actions.after_launch", t.AfterLaunch())
	}

	if len(s.Contexts) == 0 {
		c.add("contexts", "Add a course: { id: bio-101, title: Introduction to Biology }.", "at least one context is required")
	}
	ctxs := map[string]bool{}
	for i, ctx := range s.Contexts {
		p := fmt.Sprintf("contexts[%d]", i)
		c.id(p+".id", ctx.ID, "context")
		if ctxs[ctx.ID] && ctx.ID != "" {
			c.add(p+".id", "Give each context a different ID.", "context %q is defined twice", ctx.ID)
		}
		ctxs[ctx.ID] = true
		if strings.TrimSpace(ctx.Title) == "" {
			c.add(p+".title", "Add a title such as Introduction to Biology.", "is required")
		}
		links := map[string]bool{}
		for j, l := range ctx.Links {
			lp := fmt.Sprintf("%s.links[%d]", p, j)
			c.id(lp+".id", l.ID, "link")
			if l.ScoreMaximum < 0 {
				c.add(lp+".score_maximum", "Use a number above 0, such as 10, or leave it out for a link with no grade.", "score_maximum must be above 0")
			}
			if links[l.ID] && l.ID != "" {
				c.add(lp+".id", "Give each link in a context a different ID.", "link %q is defined twice", l.ID)
			}
			links[l.ID] = true
			if strings.TrimSpace(l.Title) == "" {
				c.add(lp+".title", "Add a title such as Week 1 quiz.", "is required")
			}
		}
	}

	if len(s.Users) == 0 {
		c.add("users", "Add a user: { id: noor, name: Noor Haddad }.", "at least one user is required")
	}
	users := map[string]bool{}
	for i, u := range s.Users {
		p := fmt.Sprintf("users[%d]", i)
		c.id(p+".id", u.ID, "user")
		if users[u.ID] && u.ID != "" {
			c.add(p+".id", "Give each user a different ID.", "user %q is defined twice", u.ID)
		}
		users[u.ID] = true
		if strings.TrimSpace(u.Name) == "" {
			c.add(p+".name", "Add a made-up name such as Noor Haddad.", "is required")
		}
		if !reservedEmail.MatchString(u.Email) {
			c.add(p+".email", "Use a reserved domain such as example.com, example.org or example.invalid, or leave email out.",
				"%q is not a reserved example address; Greenroom uses synthetic people only", u.Email)
		}
		for j, r := range u.Roles {
			if _, ok := UserRoleURI(r); !ok {
				c.add(fmt.Sprintf("%s.roles[%d]", p, j),
					"Use an institution role ("+strings.Join(institutionRoles, ", ")+"), system:<"+strings.Join(systemRoles, "|")+">, or a full LIS role URI.",
					"%q is not a known institution or system role", r)
			}
		}
	}

	if len(s.Memberships) == 0 {
		c.add("memberships", "Add a membership: { context: bio-101, user: noor, roles: [Learner] }.", "at least one membership is required to launch")
	}
	pairs := map[string]bool{}
	for i, m := range s.Memberships {
		p := fmt.Sprintf("memberships[%d]", i)
		if !ctxs[m.Context] {
			c.add(p+".context", "Use the id of a context defined under contexts.", "unknown context %q", m.Context)
		}
		if !users[m.User] {
			c.add(p+".user", "Use the id of a user defined under users.", "unknown user %q", m.User)
		}
		key := m.Context + "\x00" + m.User
		if pairs[key] {
			c.add(p, "Merge the roles into one membership.", "user %q is in context %q twice", m.User, m.Context)
		}
		pairs[key] = true
		if len(m.Roles) == 0 {
			c.add(p+".roles", "Add at least one role, such as [Learner] or [Instructor].", "is required")
		}
		for j, r := range m.Roles {
			if _, ok := ContextRoleURI(r); !ok {
				c.add(fmt.Sprintf("%s.roles[%d]", p, j), "Use one of: "+strings.Join(keys(contextRoles), ", ")+", or a full LIS role URI.",
					"%q is not a known context role", r)
			}
		}
	}
	c.baseline(s)
	c.options(s.Options)
	return c.probs
}

// checkID is what a check's ID looks like, such as SEC-10.
var checkID = regexp.MustCompile(`^[A-Z]+-[0-9]+$`)

// baseline checks each entry's shape. Whether its check exists is for the
// catalogue to say, when a command loads the scenario (CHK-06).
func (c *checker) baseline(s *Scenario) {
	seen := map[[2]string]string{}
	for i, e := range s.Baseline {
		p := fmt.Sprintf("baseline[%d]", i)
		switch {
		case e.Check == "":
			c.add(p+".check", "Give the ID of the check expected to fail, such as SEC-10.", "is required")
		case !checkID.MatchString(e.Check):
			c.add(p+".check", "Write the ID as greenroom explain lists it, such as SEC-10.", "%q is not a check ID", e.Check)
		}
		if _, ok := s.Tool(e.Tool); e.Tool != "" && !ok {
			c.add(p+".tool", "Use the name of a tool defined under tools, or leave tool out to cover every tool.", "unknown tool %q", e.Tool)
		}
		if strings.TrimSpace(e.Reason) == "" {
			c.add(p+".reason", "Say why the check fails and what will fix it, so whoever renews or removes the entry knows.", "is required")
		}
		if e.Until == "" {
			c.add(p+".until", "Give the last day the failure is expected, such as 2027-03-31.", "is required")
		} else if _, err := time.Parse(time.DateOnly, e.Until); err != nil {
			c.add(p+".until", "Write the date as YYYY-MM-DD, such as 2027-03-31.", "%q is not a date", e.Until)
		}
		key := [2]string{e.Check, e.Tool}
		if first, ok := seen[key]; ok && e.Check != "" {
			c.add(p, "Keep one entry for each check and tool.", "repeats %s", first)
		} else if !ok {
			seen[key] = p
		}
	}
}

// optionName is what a flag's name can be: lower case words joined by
// hyphens or underscores, such as token-lifetime or token_lifetime.
var optionName = regexp.MustCompile(`^[a-z][a-z0-9]*([-_][a-z0-9]+)*$`)

// options checks the shape of each option; the command that reads the
// scenario checks that it names one of its flags (CFG-06).
func (c *checker) options(options map[string]any) {
	names := make([]string, 0, len(options))
	for name := range options {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		p := "options." + name
		if !optionName.MatchString(name) {
			c.add(p, "Name an option after its flag, without the dashes in front, such as token-lifetime.", "%q is not a flag's name", name)
			continue
		}
		if !optionValue(options[name], true) {
			c.add(p, "Give a string, a number, true or false, or a list of strings and numbers.", "is %v", options[name])
		}
	}
}

// optionValue reports whether v can be a flag's value: a string, number or
// boolean, or, when list is true, a list of strings and numbers.
func optionValue(v any, list bool) bool {
	switch v := v.(type) {
	case string, bool, int, int64, uint64, float64:
		return true
	case []any:
		if !list {
			return false
		}
		for _, item := range v {
			if _, ok := item.(bool); ok || !optionValue(item, false) {
				return false
			}
		}
		return true
	}
	return false
}

func (c *checker) marker(path string, m *Marker) {
	if m == nil {
		return
	}
	if m.Status != 0 && (m.Status < 100 || m.Status > 599) {
		c.add(path+".status", "Use an HTTP status code such as 200.", "%d is not an HTTP status code", m.Status)
	}
	if m.BodyRegex != "" {
		if _, err := regexp.Compile(m.BodyRegex); err != nil {
			c.add(path+".body_regex", "Use Go regular expression syntax (RE2).", "does not compile: %v", err)
		}
	}
	if m.Header != "" && !strings.Contains(m.Header, ":") {
		c.add(path+".header", `Write it as "Name: value".`, "%q has no colon", m.Header)
	}
	if m.RedirectTo != "" {
		c.url(path+".redirect_to", m.RedirectTo, false)
	}
	if *m == (Marker{}) {
		c.add(path, "Set at least one of status, body_contains, body_regex, header or redirect_to.", "marker has no conditions")
	}
}
