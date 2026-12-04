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
)

const claimPrefix = "https://purl.imsglobal.org/spec/lti/claim/"

// person is a synthetic user. Greenroom never handles real people's data (SAFE-05).
type person struct {
	ID     string
	Given  string
	Family string
	Email  string
	Roles  []string
}

var learner = person{
	ID:     "gr-learner-1",
	Given:  "Sam",
	Family: "Student",
	Email:  "sam.student@example.invalid",
	Roles: []string{
		"http://purl.imsglobal.org/vocab/lis/v2/membership#Learner",
		"http://purl.imsglobal.org/vocab/lis/v2/institution/person#Student",
	},
}

// rule is one check the authorization endpoint applied to the tool's request (LCH-02).
type rule struct {
	Param string `json:"param"`
	Rule  string `json:"rule"`
	OK    bool   `json:"ok"`
	Got   string `json:"got,omitempty"`
	Want  string `json:"want,omitempty"`
	Fix   string `json:"fix,omitempty"`
}

func check(param, desc, got, want string, ok bool, fix string) rule {
	r := rule{Param: param, Rule: desc, OK: ok, Got: got, Want: want}
	if !ok {
		r.Fix = fix
	}
	return r
}

// handleLaunch starts a third-party-initiated login at the tool (LCH-01).
func (s *Server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	t := s.cfg.Tool
	exID := newID("ex")
	hint := newID("mh")
	s.log.Start(exID, "LtiResourceLinkRequest", now)

	s.mu.Lock()
	s.prune(now)
	s.pending[hint] = pendingLaunch{exchangeID: exID, loginHint: learner.ID, created: now}
	s.mu.Unlock()

	q := url.Values{}
	q.Set("iss", s.cfg.Issuer)
	q.Set("login_hint", learner.ID)
	q.Set("target_link_uri", t.TargetLinkURI)
	q.Set("lti_message_hint", hint)
	q.Set("client_id", t.ClientID)
	q.Set("lti_deployment_id", t.DeploymentID)
	target, err := withQuery(t.LoginURL, q)
	if err != nil {
		http.Error(w, "the tool login URL is not valid", http.StatusInternalServerError)
		return
	}
	s.log.Add(exID, events.Step{
		At:     now,
		Name:   "Login initiation",
		OK:     true,
		Detail: "Sent the browser to the tool's login URL.",
		Data:   map[string]any{"url": target, "params": flat(q)},
	})
	http.Redirect(w, r, target, http.StatusFound)
}

// handleAuth is the OIDC authorization endpoint. It checks the tool's
// authentication request and answers with a signed ID token (LCH-02..04).
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	if err := r.ParseForm(); err != nil {
		s.render(w, http.StatusBadRequest, "autherror.html", rule{
			Param: "request", Rule: "the request can be parsed", Got: err.Error(),
			Fix: "Send the parameters as a query string or a form body.",
		})
		return
	}
	p := r.Form
	hint := p.Get("lti_message_hint")

	s.mu.Lock()
	pl, found := s.pending[hint]
	delete(s.pending, hint) // each hint works once
	s.mu.Unlock()

	if !found {
		s.render(w, http.StatusBadRequest, "autherror.html", rule{
			Param: "lti_message_hint", Rule: "lti_message_hint is one Greenroom issued and has not been used",
			Got: hint, Want: "the value from the login initiation",
			Fix: "Pass lti_message_hint back unchanged, and start a new launch for every attempt: each hint works once.",
		})
		return
	}
	if age := now.Sub(pl.created); age > pendingTTL {
		f := rule{
			Param: "lti_message_hint", Rule: "the login completes within 5 minutes",
			Got: age.Round(time.Second).String(), Want: pendingTTL.String(),
			Fix: "Start a new launch.",
		}
		s.log.Add(pl.exchangeID, events.Step{At: now, Name: "Authentication request", OK: false, Detail: f.Rule})
		s.render(w, http.StatusBadRequest, "autherror.html", f)
		return
	}

	rules := s.authRules(p, pl)
	data := map[string]any{"params": flat(p), "rules": rules}
	for _, rl := range rules {
		if !rl.OK {
			s.log.Add(pl.exchangeID, events.Step{
				At: now, Name: "Authentication request", OK: false,
				Detail: "Failed: " + rl.Rule + ".", Data: data,
			})
			s.render(w, http.StatusBadRequest, "autherror.html", rl)
			return
		}
	}
	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "Authentication request", OK: true,
		Detail: fmt.Sprintf("All %d checks passed.", len(rules)), Data: data,
	})

	claims := s.launchClaims(now, p.Get("nonce"))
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

	cspNonce := newID("")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src 'nonce-"+cspNonce+"'; base-uri 'none'; frame-ancestors 'none'")
	s.render(w, http.StatusOK, "autopost.html", map[string]string{
		"Action": redirect, "IDToken": token, "State": p.Get("state"), "Nonce": cspNonce,
	})
}

func (s *Server) authRules(p url.Values, pl pendingLaunch) []rule {
	t := s.cfg.Tool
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
		check("client_id", "client_id is the registered client ID", cid, t.ClientID,
			cid == t.ClientID, "Use the client ID Greenroom printed at start-up."),
		check("redirect_uri", "redirect_uri exactly matches a registered redirect URI", ru,
			strings.Join(t.RedirectURIs, " or "), slices.Contains(t.RedirectURIs, ru),
			"Send a registered redirect URI, or register this one with --redirect-uri. Matching is exact."),
		check("login_hint", "login_hint matches the login initiation", lh, pl.loginHint,
			lh == pl.loginHint, "Pass login_hint back unchanged."),
		check("nonce", "nonce is present", p.Get("nonce"), "a fresh random value",
			p.Get("nonce") != "", "Generate a random nonce for every launch, then check it in the ID token."),
	}
}

// launchClaims builds the ID token for a resource link launch (LCH-03, LCH-06).
func (s *Server) launchClaims(now time.Time, nonce string) map[string]any {
	t := s.cfg.Tool
	return map[string]any{
		"iss":         s.cfg.Issuer,
		"aud":         t.ClientID,
		"azp":         t.ClientID,
		"sub":         learner.ID,
		"iat":         now.Unix(),
		"exp":         now.Add(5 * time.Minute).Unix(),
		"nonce":       nonce,
		"name":        learner.Given + " " + learner.Family,
		"given_name":  learner.Given,
		"family_name": learner.Family,
		"email":       learner.Email,

		claimPrefix + "message_type":    "LtiResourceLinkRequest",
		claimPrefix + "version":         "1.3.0",
		claimPrefix + "deployment_id":   t.DeploymentID,
		claimPrefix + "target_link_uri": t.TargetLinkURI,
		claimPrefix + "roles":           learner.Roles,
		claimPrefix + "resource_link": map[string]any{
			"id": "gr-rl-1", "title": "Week 1: Getting started",
		},
		claimPrefix + "context": map[string]any{
			"id": "gr-course-101", "label": "GR101", "title": "Greenroom Test Course",
			"type": []string{"http://purl.imsglobal.org/vocab/lis/v2/course#CourseOffering"},
		},
		claimPrefix + "tool_platform": map[string]any{
			"guid": "greenroom-local", "name": "Greenroom",
			"product_family_code": "greenroom", "version": s.cfg.Version,
		},
		claimPrefix + "launch_presentation": map[string]any{
			"document_target": "window", "return_url": s.cfg.Issuer + "/",
		},
	}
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
