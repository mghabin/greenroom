package httpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
)

const (
	// agsPath is where the grade passback endpoints are, under the issuer.
	agsPath = "/ags"
	// kindAGS is the kind of a grade passback call's exchange.
	kindAGS = "AGS"
	// agsClaim is the launch claim that tells the tool where to post grades.
	agsClaim = "https://purl.imsglobal.org/spec/lti-ags/claim/endpoint"
)

func (s *Server) agsRoutes(m *http.ServeMux) {
	items, item := agsPath+"/{context}/lineitems", agsPath+"/{context}/lineitems/{item}"
	m.HandleFunc("GET "+items, s.agsHandler(""))
	m.HandleFunc("POST "+items, s.agsHandler(""))
	m.HandleFunc("GET "+item, s.agsHandler(""))
	m.HandleFunc("PUT "+item, s.agsHandler(""))
	m.HandleFunc("DELETE "+item, s.agsHandler(""))
	m.HandleFunc("POST "+item+"/scores", s.agsHandler("scores"))
	m.HandleFunc("GET "+item+"/results", s.agsHandler("results"))
}

// agsEndpoint is the launch's grade passback claim for a tool, or nil when
// the tool has no grade passback scope. lineitems is there for a tool that
// may read or manage line items; lineitem when the link has exactly one of
// the tool's line items (AGS 2.0, section 3.1).
func (s *Server) agsEndpoint(t *scenario.Tool, c *scenario.Context, link *scenario.Link) map[string]any {
	var scopes []string
	for _, sc := range t.ScopeURIs() {
		if slices.Contains(services.AGSScopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		return nil
	}
	claim := map[string]any{"scope": scopes}
	if slices.Contains(scopes, services.ScopeLineItem) || slices.Contains(scopes, services.ScopeLineItemReadOnly) {
		claim["lineitems"] = s.grades.LineItemsURL(c.ID)
	}
	if u := s.grades.LinkLineItem(t.Name, c.ID, link.ID); u != "" {
		claim["lineitem"] = u
	}
	return claim
}

// agsHandler serves one grade passback endpoint. op is "", "scores" or
// "results". Every call, refused or not, becomes an exchange with each rule
// Greenroom applied.
func (s *Server) agsHandler(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := s.cfg.Now()
		call := services.AGSCall{
			Context: r.PathValue("context"), Item: r.PathValue("item"), Op: op, Method: r.Method,
			Query: r.URL.Query(), Accept: r.Header.Get("Accept"), ContentType: r.Header.Get("Content-Type"), URL: requestURL(r),
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err != nil {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "The body is over 64 KB."})
				return
			}
			call.Body = body
		}

		scopes := call.Scopes()
		grant, denied := s.tokens.Authorize(r.Header.Get("Authorization"), scopes...)
		auth := authCheck(grant, denied, scopes)
		var reply services.AGSReply
		tool := ""
		if grant != nil {
			tool = grant.Client.Tool
		}
		if denied != nil {
			w.Header().Set("WWW-Authenticate", denied.Challenge())
			reply = services.AGSReply{Status: denied.Status, Title: r.Method + " " + r.URL.Path + " refused", Body: map[string]string{"error": denied.Description}}
			reply.Detail = "Refused: " + denied.Description
		} else {
			call.Tool = tool
			reply = s.grades.Serve(call, now)
		}
		if tool != "" {
			reply.Title += " (" + tool + ")"
		}
		reply.Checks = append([]events.Check{auth}, reply.Checks...)

		var payload []byte
		if reply.Body != nil {
			payload, _ = json.MarshalIndent(reply.Body, "", "  ")
		}
		s.recordAGS(r, call, reply, tool, payload, now)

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

// recordAGS writes a grade passback call to the event log.
func (s *Server) recordAGS(r *http.Request, call services.AGSCall, reply services.AGSReply, tool string, payload []byte, now time.Time) {
	id := s.cfg.IDs.New("ex")
	s.log.Start(events.Exchange{ID: id, Title: reply.Title, Tool: tool, Kind: kindAGS, Started: now})
	header := map[string][]string{}
	for _, h := range []string{"Accept", "Content-Type"} {
		if v := r.Header.Get(h); v != "" {
			header[h] = []string{v}
		}
	}
	if a := r.Header.Get("Authorization"); a != "" {
		header["Authorization"] = []string{jws.Short(a)}
	}
	reqURL := call.URL
	if r.URL.RawQuery != "" {
		reqURL += "?" + r.URL.RawQuery
	}
	ok := reply.Status < http.StatusBadRequest && reply.Applied
	s.log.Add(id, events.Step{
		At: now, Name: "Service call", OK: ok, Detail: reply.Detail, Checks: reply.Checks,
		Request: &events.Message{Method: r.Method, URL: reqURL, Header: header, Body: string(call.Body)},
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
