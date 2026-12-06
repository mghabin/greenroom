package httpserver

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/services"
)

// caller is who made a service call, as far as its token tells.
type caller struct {
	// tool is the scenario tool the token belongs to; empty for a token
	// Greenroom did not issue.
	tool string
	// tokenRequest is the exchange of the token request that issued the
	// token, so the services checks can judge it even when the tool kept
	// the token from earlier (SVC-01, SVC-02).
	tokenRequest string
}

// stepData is the data of a service call's step: the exchange of the token
// request behind the call, when Greenroom knows it.
func (c caller) stepData() map[string]any {
	if c.tokenRequest == "" {
		return nil
	}
	return map[string]any{dataTokenRequest: c.tokenRequest}
}

// dataTokenRequest is the step data key that names the token request behind
// a service call.
const dataTokenRequest = "token_request"

// authorize checks a service call's token for one of the scopes (TOK-04).
// It returns who called, if the token is one Greenroom issued, and the
// token rule for the event log; on refusal it sets the WWW-Authenticate
// challenge and returns the reply to send.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, scopes []string) (who caller, check events.Check, refused *services.Reply) {
	grant, denied := s.tokens.Authorize(r.Header.Get("Authorization"), scopes...)
	if grant != nil {
		who = caller{tool: grant.Client.Tool, tokenRequest: grant.Request}
	}
	check = authCheck(grant, denied, scopes)
	if denied != nil {
		w.Header().Set("WWW-Authenticate", denied.Challenge())
		refused = &services.Reply{Status: denied.Status, Title: r.Method + " " + r.URL.Path + " refused", Body: map[string]string{"error": denied.Description}, Detail: "Refused: " + denied.Description}
	}
	return who, check, refused
}

// withAuth puts the token rule first in a reply's rules and the tool in its title.
func withAuth(reply services.Reply, auth events.Check, tool string) services.Reply {
	if tool != "" {
		reply.Title += " (" + tool + ")"
	}
	reply.Checks = append([]events.Check{auth}, reply.Checks...)
	return reply
}

// authCheck records the token rule of a service call (TOK-04).
func authCheck(grant *services.Grant, denied *services.AuthError, scopes []string) events.Check {
	c := events.Check{
		Param: "Authorization", Rule: "carries a token that allows this call",
		Want: "a bearer token from the token endpoint with " + strings.Join(scopes, " or "),
	}
	switch {
	case denied == nil:
		c.OK, c.Got = true, "a token for "+grant.Client.Tool+" with "+strings.Join(grant.Scopes, " ")
	case denied.Code == "insufficient_scope":
		c.Got = "a token with " + strings.Join(grant.Scopes, " ")
		c.Fix = "Ask the token endpoint for " + strings.Join(scopes, " or ") + ", and list it in the tool's scopes in the scenario."
	case denied.Code == "invalid_token" && grant != nil:
		c.Got = denied.Description
		c.Fix = "Get a new token when expires_in runs out, and use it for the calls after that."
	default:
		c.Got = denied.Description
		c.Fix = "Get a token from the token endpoint and send it as Authorization: Bearer <token>."
	}
	return c
}

// stepServiceCall names the step that records a service call's request and rules.
const stepServiceCall = "Service call"

// finishCall records a service call in the event log and writes its response.
func (s *Server) finishCall(w http.ResponseWriter, r *http.Request, kind string, body []byte, reply services.Reply, who caller, now time.Time) {
	var payload []byte
	if reply.Body != nil {
		payload, _ = json.MarshalIndent(reply.Body, "", "  ")
	}
	s.recordCall(r, kind, body, reply, who, payload, now)
	if reply.Next != "" {
		w.Header().Set("Link", "<"+reply.Next+`>; rel="next"`)
	}
	if reply.Body == nil {
		w.WriteHeader(reply.Status)
		return
	}
	contentType := reply.ContentType
	if contentType == "" {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(reply.Status)
	_, _ = w.Write(append(payload, '\n'))
}

// recordCall writes a service call to the event log: the request with the
// bearer token shortened, every rule, and the response. The title names the
// check whose launch runs against the tool, if one does.
func (s *Server) recordCall(r *http.Request, kind string, body []byte, reply services.Reply, who caller, payload []byte, now time.Time) {
	id := s.cfg.IDs.New("ex")
	s.log.Start(events.Exchange{ID: id, Title: s.duringCheck(who.tool, reply.Title), Tool: who.tool, Kind: kind, Started: now})
	header := map[string][]string{}
	for _, h := range []string{"Accept", "Content-Type"} {
		if v := r.Header.Get(h); v != "" {
			header[h] = []string{v}
		}
	}
	if a := r.Header.Get("Authorization"); a != "" {
		header["Authorization"] = []string{jws.Short(a)}
	}
	reqURL := requestURL(r)
	if r.URL.RawQuery != "" {
		reqURL += "?" + r.URL.RawQuery
	}
	ok := reply.Status < http.StatusBadRequest && reply.Applied
	s.log.Add(id, events.Step{
		At: now, Name: stepServiceCall, OK: ok, Detail: reply.Detail, Checks: reply.Checks, Data: who.stepData(),
		Request: &events.Message{Method: r.Method, URL: reqURL, Header: header, Body: string(body)},
	})
	resp := &events.Message{Status: reply.Status, Body: string(payload), Header: map[string][]string{}}
	if reply.ContentType != "" {
		resp.Header["Content-Type"] = []string{reply.ContentType}
	}
	if reply.Next != "" {
		resp.Header["Link"] = []string{"<" + reply.Next + `>; rel="next"`}
	}
	s.log.Add(id, events.Step{At: now, Name: "Service response", OK: ok, Response: resp})
}
