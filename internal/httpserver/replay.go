package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/mutate"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
)

// maxClaimsBody bounds the claims a replay or a launch request may carry.
const maxClaimsBody = 64 << 10

// perLogin are the claims that belong to one login. A replay makes them
// fresh unless they were changed, so that a launch made again is valid
// where it was not edited: a new nonce, the current time, and a deep
// linking request's own return URL and data.
var perLogin = map[string]bool{"nonce": true, "iat": true, "exp": true}

// perRequestSettings are the deep linking settings that belong to one
// request, made fresh the same way (DL-01).
var perRequestSettings = []string{"deep_link_return_url", "data"}

// replayEdit is a launch made again with the ID token's claims as edited in
// the inspector (UI-08): of is the exchange it repeats, original the claims
// its ID token carried, and edited the claims to send instead.
type replayEdit struct {
	of               string
	original, edited map[string]any
}

// claimsMutation is the change a launch request makes to the ID token's
// claims: a replay's edits, or the claims to set and remove.
func (req LaunchRequest) claimsMutation() (*mutate.Mutation, *events.Check) {
	if r := req.replay; r != nil {
		return r.mutation(), nil
	}
	for name := range req.Claims {
		if strings.TrimSpace(name) == "" {
			return nil, &events.Check{
				Param: "claims", Rule: "every claim has a name", Got: `""`,
				Fix: "Name each claim to set, such as {\"email\": \"noor@example.edu\"}, or set it to null to leave it out.",
			}
		}
	}
	claims := maps.Clone(req.Claims)
	var set, removed []string
	for _, name := range slices.Sorted(maps.Keys(claims)) {
		if claims[name] == nil {
			removed = append(removed, shortClaim(name))
		} else {
			set = append(set, shortClaim(name))
		}
	}
	return &mutate.Mutation{
		Stage: mutate.Claims, Change: describeClaims(map[string][]string{"set": set, "removed": removed}),
		Edit: func(t *mutate.Token, _ mutate.Env) {
			for name, v := range claims {
				if v == nil {
					delete(t.Claims, name)
				} else {
					t.Claims[name] = v
				}
			}
		},
	}, nil
}

// mutation makes the ID token carry the edited claims, and only those. A
// claim that belongs to one login, left as it was, is made fresh.
func (r *replayEdit) mutation() *mutate.Mutation {
	var changed, added, removed []string
	for _, name := range slices.Sorted(maps.Keys(r.edited)) {
		o, had := r.original[name]
		switch {
		case !had:
			added = append(added, shortClaim(name))
		case !sameJSON(o, r.edited[name]):
			changed = append(changed, shortClaim(name))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.original)) {
		if _, kept := r.edited[name]; !kept {
			removed = append(removed, shortClaim(name))
		}
	}
	change := describeClaims(map[string][]string{"changed": changed, "added": added, "removed": removed})
	if change == "" {
		change = "none"
	}
	return &mutate.Mutation{
		Stage: mutate.Claims, Change: change,
		Edit: func(t *mutate.Token, _ mutate.Env) {
			fresh := t.Claims
			out := make(map[string]any, len(r.edited))
			for name, v := range r.edited {
				o, had := r.original[name]
				unchanged := had && sameJSON(o, v)
				switch {
				case perLogin[name] && unchanged:
					if f, ok := fresh[name]; ok {
						out[name] = f
					}
				case name == services.ClaimDeepLinkingSettings:
					out[name] = freshSettings(v, o, fresh[name])
				default:
					out[name] = v
				}
			}
			t.Claims = out
		},
	}
}

// freshSettings is an edited deep_linking_settings claim with the return URL
// and data of this request wherever the edit left them as they were.
func freshSettings(edited, original, fresh any) any {
	e, ok := edited.(map[string]any)
	if !ok {
		return edited
	}
	o, _ := original.(map[string]any)
	f, _ := fresh.(map[string]any)
	out := maps.Clone(e)
	for _, k := range perRequestSettings {
		if v, ok := f[k]; ok && sameJSON(e[k], o[k]) {
			out[k] = v
		}
	}
	return out
}

// sameJSON reports whether two claim values are the same JSON.
func sameJSON(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return reflect.DeepEqual(a, b)
	}
	var u, v any
	if json.Unmarshal(x, &u) != nil || json.Unmarshal(y, &v) != nil {
		return false
	}
	return reflect.DeepEqual(u, v)
}

// shortClaim is a claim's name as people say it: roles for
// https://purl.imsglobal.org/spec/lti/claim/roles.
func shortClaim(name string) string {
	if i := strings.LastIndex(name, "/claim/"); i >= 0 {
		return name[i+len("/claim/"):]
	}
	return name
}

// describeClaims says what an edit did to which claims, such as "changed
// roles; removed email", in the order set, changed, added, removed.
func describeClaims(groups map[string][]string) string {
	var parts []string
	for _, what := range []string{"set", "changed", "added", "removed"} {
		if names := groups[what]; len(names) > 0 {
			parts = append(parts, what+" "+strings.Join(names, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

// ReplayLaunch is the launch an exchange made, to make again with the ID
// token's claims replaced by edited, signed by Greenroom (UI-08): the same
// tool, person, course, link, deployment and message type. edited holds
// every claim to send; nonce, iat, exp and a deep linking request's return
// URL and data are made fresh unless they were changed.
func (s *Server) ReplayLaunch(exchange string, edited map[string]any) (LaunchRequest, error) {
	ex, ok := s.log.Get(exchange)
	if !ok {
		return LaunchRequest{}, fmt.Errorf("there is no exchange %s; it may have been dropped from the log", exchange)
	}
	original, summary := launchOf(ex)
	if original == nil || summary == nil {
		return LaunchRequest{}, fmt.Errorf("exchange %s is not a launch with an ID token, so there is nothing to replay", exchange)
	}
	str := func(k string) string { v, _ := summary[k].(string); return v }
	req := LaunchRequest{
		Tool: str("tool"), Context: str("context"), User: str("user"), Link: str("link"),
		Deployment: str("deployment"), MessageType: str("message_type"),
		replay: &replayEdit{of: ex.ID, original: original, edited: edited},
	}
	return req, nil
}

// launchOf finds a launch exchange's ID token claims and what it launched.
func launchOf(ex events.Exchange) (claims, summary map[string]any) {
	if ex.Kind != lti.MessageResourceLinkRequest && ex.Kind != lti.MessageDeepLinkingRequest {
		return nil, nil
	}
	for _, st := range ex.Steps {
		if m, ok := st.Data["launch"].(map[string]any); ok && summary == nil {
			summary = m
		}
		if st.Name == events.StepIDToken && st.Token != nil {
			claims = st.Token.Claims
		}
	}
	return claims, summary
}

// pendingReplay is a replay waiting for the browser tab that will make it.
type pendingReplay struct {
	req     LaunchRequest
	created time.Time
}

// handleReplay is POST /exchanges/{id}/replay: the exchange's launch made
// again with the claims edited in the inspector, headless or in a tab.
func (s *Server) handleReplay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	fail := func(status int, msg string) {
		s.page(w, r, status, inspector.SectionLaunches, "Not replayed", inspector.NotFound(msg))
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxClaimsBody)
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, "Greenroom could not read the form: "+err.Error()+".")
		return
	}
	var edited map[string]any
	if err := json.Unmarshal([]byte(r.PostForm.Get("claims")), &edited); err != nil || edited == nil {
		msg := "the claims are not a JSON object"
		if err != nil {
			msg += ": " + err.Error()
		}
		fail(http.StatusBadRequest, "Greenroom did not replay the launch: "+msg+". Edit them as one JSON object, such as the one the box started with.")
		return
	}
	req, err := s.ReplayLaunch(id, edited)
	if err != nil {
		fail(http.StatusNotFound, "Greenroom did not replay the launch: "+err.Error()+".")
		return
	}

	if r.PostForm.Get("mode") == "tab" {
		// The browser makes the launch, as Open in a tab does from the home
		// page; the edits wait for it under an ID of their own.
		rid := s.cfg.IDs.New("rp")
		now := s.cfg.Now()
		s.mu.Lock()
		s.pruneReplays(now)
		s.replays[rid] = pendingReplay{req: req, created: now}
		s.mu.Unlock()
		// A page that moves on, not a redirect: a redirect would make the
		// launch's hops to the tool part of this form's submission, which
		// form-action 'self' blocks.
		q := url.Values{"replay": {rid}}
		s.render(w, r, http.StatusOK, inspector.GoTo("/launch?"+q.Encode()))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), headlessBudget)
	defer cancel()
	res, err := s.RunLaunch(ctx, req)
	var bad *BadLaunchError
	switch {
	case errors.As(err, &bad):
		fail(http.StatusBadRequest, "Greenroom did not replay the launch: "+bad.Error())
		return
	case res == nil || res.Exchange == "":
		fail(http.StatusBadGateway, "The replay could not start: "+fmt.Sprint(err)+".")
		return
	}
	target := "/exchanges/" + url.PathEscape(res.Exchange)
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	ex, _ := s.log.Get(res.Exchange)
	w.Header().Set("HX-Push-Url", target)
	s.page(w, r, http.StatusOK, "", ex.Title, inspector.ExchangeView(ex))
}

// takeReplay removes and returns a replay waiting for its browser tab.
func (s *Server) takeReplay(rid string) (LaunchRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.replays[rid]
	delete(s.replays, rid)
	if !ok || s.cfg.Now().Sub(p.created) > pendingTTL {
		return LaunchRequest{}, false
	}
	return p.req, true
}

// pruneReplays drops replays no browser came for, and keeps the map
// bounded. Callers hold s.mu.
func (s *Server) pruneReplays(now time.Time) {
	for k, v := range s.replays {
		if now.Sub(v.created) > pendingTTL || len(s.replays) >= maxPending {
			delete(s.replays, k)
		}
	}
}

// query is the launch request as /launch takes it.
func (req LaunchRequest) query() url.Values {
	q := url.Values{}
	for k, v := range map[string]string{
		"tool": req.Tool, "context": req.Context, "user": req.User, "role": req.Role,
		"link": req.Link, "deployment": req.Deployment, "message_type": req.MessageType,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return q
}
