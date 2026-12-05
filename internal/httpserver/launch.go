package httpserver

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

const claimPrefix = "https://purl.imsglobal.org/spec/lti/claim/"

// exchangeHeader carries the exchange ID on the response that starts a launch.
const exchangeHeader = "Greenroom-Exchange"

// pendingLaunch is a login initiation waiting for the tool's authentication request.
type pendingLaunch struct {
	exchangeID string
	tool       *scenario.Tool
	user       *scenario.User
	context    *scenario.Context
	membership *scenario.Membership
	link       *scenario.Link
	deployment string
	created    time.Time
}

// rule is one check Greenroom applied (LCH-02).
type rule struct {
	Param string `json:"param"`
	Rule  string `json:"rule"`
	OK    bool   `json:"ok"`
	Got   string `json:"got,omitempty"`
	Want  string `json:"want,omitempty"`
	Fix   string `json:"fix,omitempty"`
}

// errPage is the page shown when Greenroom stops a launch.
type errPage struct {
	Heading string
	rule
}

// field is one hidden input in an auto-submitting form.
type field struct{ Name, Value string }

func check(param, desc, got, want string, ok bool, fix string) rule {
	r := rule{Param: param, Rule: desc, OK: ok, Got: got, Want: want}
	if !ok {
		r.Fix = fix
	}
	return r
}

// resolve picks the tool, context, user, link and deployment for a launch from
// the query string. Anything left out defaults to the first match in the scenario.
func (s *Server) resolve(q url.Values) (*pendingLaunch, *rule) {
	sc := s.sc
	pl := &pendingLaunch{}

	tool := q.Get("tool")
	if tool == "" {
		pl.tool = &sc.Tools[0]
	} else if t, ok := sc.Tool(tool); ok {
		pl.tool = t
	} else {
		return nil, &rule{Param: "tool", Rule: "the tool is defined in the scenario", Got: tool, Fix: "Use a tool name from the scenario."}
	}

	ctxID, userID := q.Get("context"), q.Get("user")
	if userID != "" {
		if _, ok := sc.User(userID); !ok {
			return nil, &rule{Param: "user", Rule: "the user is defined in the scenario", Got: userID, Fix: "Use a user id from the scenario."}
		}
	}
	if ctxID == "" {
		for _, m := range sc.Memberships {
			if userID == "" || m.User == userID {
				ctxID = m.Context
				break
			}
		}
	}
	c, ok := sc.Context(ctxID)
	if !ok {
		return nil, &rule{Param: "context", Rule: "the context is defined in the scenario", Got: ctxID, Fix: "Use a context id from the scenario."}
	}
	pl.context = c
	if userID == "" {
		if members := sc.MembersOf(c.ID); len(members) > 0 {
			userID = members[0].User
		}
	}
	u, ok := sc.User(userID)
	if !ok {
		return nil, &rule{Param: "user", Rule: "the user is defined in the scenario", Got: userID, Fix: "Use a user id from the scenario."}
	}
	pl.user = u
	m, ok := sc.Membership(c.ID, u.ID)
	if !ok {
		return nil, &rule{
			Param: "user", Rule: "the user is a member of the context", Got: u.ID, Want: "a member of " + c.ID,
			Fix: "Add a membership for this user and context to the scenario, or pick a member of the context.",
		}
	}
	pl.membership = m

	link := q.Get("link")
	if link == "" {
		pl.link = &c.Links[0]
	} else if l, ok := c.Link(link); ok {
		pl.link = l
	} else {
		return nil, &rule{Param: "link", Rule: "the link is in the context", Got: link, Fix: "Use a link id from the context."}
	}

	pl.deployment = q.Get("deployment")
	if pl.deployment == "" {
		pl.deployment = pl.tool.Deployments[0]
	} else if !slices.Contains(pl.tool.Deployments, pl.deployment) {
		return nil, &rule{Param: "deployment", Rule: "the deployment belongs to the tool", Got: pl.deployment,
			Want: strings.Join(pl.tool.Deployments, " or "), Fix: "Use one of the tool's deployments."}
	}
	return pl, nil
}

// handleLaunch starts a third-party-initiated login at the tool (LCH-01).
func (s *Server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	pl, bad := s.resolve(r.URL.Query())
	if bad != nil {
		s.render(w, http.StatusBadRequest, "autherror.html", errPage{Heading: "Greenroom could not start this launch", rule: *bad})
		return
	}
	t := pl.tool
	pl.exchangeID = s.cfg.IDs.New("ex")
	pl.created = now
	hint := s.cfg.IDs.New("mh")
	s.log.Start(pl.exchangeID, "LtiResourceLinkRequest", now)
	w.Header().Set(exchangeHeader, pl.exchangeID)

	s.mu.Lock()
	s.prune(now)
	s.pending[hint] = *pl
	s.mu.Unlock()

	q := url.Values{}
	q.Set("iss", s.cfg.Issuer)
	q.Set("login_hint", pl.user.ID)
	q.Set("target_link_uri", t.TargetLinkURI)
	q.Set("lti_message_hint", hint)
	q.Set("client_id", t.ClientID)
	q.Set("lti_deployment_id", pl.deployment)

	who := map[string]any{
		"tool": t.Name, "user": pl.user.ID, "context": pl.context.ID,
		"roles": pl.membership.Roles, "link": pl.link.ID, "deployment": pl.deployment,
	}
	if t.LoginMethod == "post" {
		s.log.Add(pl.exchangeID, events.Step{
			At: now, Name: "Login initiation", OK: true,
			Detail: "Posted the login initiation to the tool's login URL.",
			Data:   map[string]any{"url": t.LoginURL, "method": http.MethodPost, "params": flat(q), "launch": who},
		})
		s.autopost(w, t.LoginURL, q)
		return
	}
	target, err := withQuery(t.LoginURL, q)
	if err != nil {
		http.Error(w, "the tool login URL is not valid", http.StatusInternalServerError)
		return
	}
	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "Login initiation", OK: true,
		Detail: "Sent the browser to the tool's login URL.",
		Data:   map[string]any{"url": target, "method": http.MethodGet, "params": flat(q), "launch": who},
	})
	http.Redirect(w, r, target, http.StatusFound)
}

// autopost renders a form that submits itself, allowed by a per-response CSP nonce.
func (s *Server) autopost(w http.ResponseWriter, action string, values url.Values) {
	fields := make([]field, 0, len(values))
	for _, k := range sortedKeys(values) {
		fields = append(fields, field{Name: k, Value: values.Get(k)})
	}
	nonce := cspNonce()
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'")
	s.render(w, http.StatusOK, "autopost.html", struct {
		Action string
		Fields []field
		Nonce  string
	}{action, fields, nonce})
}

// handleAuth is the OIDC authorization endpoint. It checks the tool's
// authentication request and answers with a signed ID token (LCH-02..04).
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	const heading = "The launch stopped at the authentication request"
	now := s.cfg.Now()
	if err := r.ParseForm(); err != nil {
		s.render(w, http.StatusBadRequest, "autherror.html", errPage{heading, rule{
			Param: "request", Rule: "the request can be parsed", Got: err.Error(),
			Fix: "Send the parameters as a query string or a form body.",
		}})
		return
	}
	p := r.Form
	hint := p.Get("lti_message_hint")

	s.mu.Lock()
	pl, found := s.pending[hint]
	delete(s.pending, hint) // each hint works once
	s.mu.Unlock()

	if !found {
		s.render(w, http.StatusBadRequest, "autherror.html", errPage{heading, rule{
			Param: "lti_message_hint", Rule: "lti_message_hint is one Greenroom issued and has not been used",
			Got: hint, Want: "the value from the login initiation",
			Fix: "Pass lti_message_hint back unchanged, and start a new launch for every attempt: each hint works once.",
		}})
		return
	}
	if age := now.Sub(pl.created); age > pendingTTL {
		f := rule{
			Param: "lti_message_hint", Rule: "the login completes within 5 minutes",
			Got: age.Round(time.Second).String(), Want: pendingTTL.String(),
			Fix: "Start a new launch.",
		}
		s.log.Add(pl.exchangeID, events.Step{At: now, Name: "Authentication request", OK: false, Detail: f.Rule})
		s.render(w, http.StatusBadRequest, "autherror.html", errPage{heading, f})
		return
	}

	rules := authRules(p, pl)
	data := map[string]any{"params": flat(p), "rules": rules}
	for _, rl := range rules {
		if !rl.OK {
			s.log.Add(pl.exchangeID, events.Step{
				At: now, Name: "Authentication request", OK: false,
				Detail: "Failed: " + rl.Rule + ".", Data: data,
			})
			s.render(w, http.StatusBadRequest, "autherror.html", errPage{heading, rl})
			return
		}
	}
	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "Authentication request", OK: true,
		Detail: fmt.Sprintf("All %d checks passed.", len(rules)), Data: data,
	})

	claims := s.launchClaims(now, p.Get("nonce"), pl)
	token, err := jws.SignRS256(s.key.ID, claims, s.key.Private)
	if err != nil {
		s.log.Add(pl.exchangeID, events.Step{At: now, Name: "ID token", OK: false, Detail: err.Error()})
		http.Error(w, "could not sign the ID token", http.StatusInternalServerError)
		return
	}
	redirect := p.Get("redirect_uri")
	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "ID token", OK: true,
		Detail: "Signed with RS256 and posted to the tool's redirect URI.",
		Data: map[string]any{
			"kid": s.key.ID, "redirect_uri": redirect,
			"id_token": jws.Short(token), "claims": claims,
		},
	})
	out := url.Values{"id_token": {token}}
	if st := p.Get("state"); st != "" {
		out.Set("state", st)
	}
	s.autopost(w, redirect, out)
}

func authRules(p url.Values, pl pendingLaunch) []rule {
	t := pl.tool
	scope, rt, rm, prompt := p.Get("scope"), p.Get("response_type"), p.Get("response_mode"), p.Get("prompt")
	cid, ru, lh := p.Get("client_id"), p.Get("redirect_uri"), p.Get("login_hint")
	return []rule{
		check("scope", "scope includes openid", scope, "openid",
			slices.Contains(strings.Fields(scope), "openid"), "Send scope=openid."),
		check("response_type", "response_type is id_token", rt, "id_token",
			rt == "id_token", "Send response_type=id_token."),
		check("response_mode", "response_mode is form_post", rm, "form_post",
			rm == "form_post", "Send response_mode=form_post."),
		check("prompt", "prompt is none", prompt, "none",
			prompt == "none", "Send prompt=none: the user is already signed in to the LMS."),
		check("client_id", "client_id is the tool's registered client ID", cid, t.ClientID,
			cid == t.ClientID, "Use the client ID from the inspector's registration panel."),
		check("redirect_uri", "redirect_uri exactly matches a registered redirect URI", ru,
			strings.Join(t.RedirectURIs, " or "), slices.Contains(t.RedirectURIs, ru),
			"Send a registered redirect URI, or add this one to redirect_uris in the scenario. Matching is exact."),
		check("login_hint", "login_hint matches the login initiation", lh, pl.user.ID,
			lh == pl.user.ID, "Pass login_hint back unchanged."),
		check("nonce", "nonce is present", p.Get("nonce"), "a fresh random value",
			p.Get("nonce") != "", "Generate a random nonce for every launch, then check it in the ID token."),
	}
}

// launchClaims builds the ID token for a resource link launch (LCH-03, LCH-06).
func (s *Server) launchClaims(now time.Time, nonce string, pl pendingLaunch) map[string]any {
	t, u, c := pl.tool, pl.user, pl.context
	roles := append(pl.membership.RoleURIs(), u.RoleURIs()...)
	claims := map[string]any{
		"iss":         s.cfg.Issuer,
		"aud":         t.ClientID,
		"azp":         t.ClientID,
		"sub":         u.ID,
		"iat":         now.Unix(),
		"exp":         now.Add(5 * time.Minute).Unix(),
		"nonce":       nonce,
		"name":        u.Name,
		"given_name":  u.GivenName,
		"family_name": u.FamilyName,
		"email":       u.Email,

		claimPrefix + "message_type":    "LtiResourceLinkRequest",
		claimPrefix + "version":         "1.3.0",
		claimPrefix + "deployment_id":   pl.deployment,
		claimPrefix + "target_link_uri": t.TargetLinkURI,
		claimPrefix + "roles":           roles,
		claimPrefix + "resource_link":   map[string]any{"id": pl.link.ID, "title": pl.link.Title},
		claimPrefix + "context": map[string]any{
			"id": c.ID, "label": c.Label, "title": c.Title,
			"type": []string{"http://purl.imsglobal.org/vocab/lis/v2/course#CourseOffering"},
		},
		claimPrefix + "tool_platform": map[string]any{
			"guid": "greenroom-local", "name": s.sc.Platform.Name,
			"product_family_code": "greenroom", "version": s.cfg.Version,
		},
		claimPrefix + "launch_presentation": map[string]any{
			"document_target": "window", "return_url": s.cfg.Issuer + "/",
		},
	}
	if len(t.Custom) > 0 {
		claims[claimPrefix+"custom"] = t.Custom
	}
	return claims
}

// prune drops expired login initiations and keeps the map bounded. Callers hold s.mu.
func (s *Server) prune(now time.Time) {
	for k, v := range s.pending {
		if now.Sub(v.created) > pendingTTL || len(s.pending) >= maxPending {
			delete(s.pending, k)
		}
	}
}

func withQuery(raw string, q url.Values) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	merged := u.Query()
	for k, vs := range q {
		merged[k] = vs
	}
	u.RawQuery = merged.Encode()
	return u.String(), nil
}

func flat(v url.Values) map[string]any {
	out := make(map[string]any, len(v))
	for k, vs := range v {
		if len(vs) == 1 {
			out[k] = vs[0]
		} else {
			out[k] = vs
		}
	}
	return out
}

func sortedKeys(v url.Values) []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
