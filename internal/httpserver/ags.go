package httpserver

import (
	"io"
	"net/http"
	"slices"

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
	m.HandleFunc(agsPath+"/", s.unknownService(kindAGS))
}

// agsEndpoint is the launch's grade passback claim for a tool, or nil when
// the tool has no grade passback scope. lineitems is there for a tool that
// may read or manage line items; lineitem when the link has exactly one of
// the tool's line items (AGS 2.0, section 3.1). A deep linking request has
// no link, so its claim never has lineitem.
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
	query := s.serviceQuery(t.Name)
	if u := s.lineItemsURL(t, c.ID); u != "" {
		claim["lineitems"] = services.WithQuery(u, query)
	}
	if link == nil {
		return claim
	}
	if u := s.grades.LinkLineItem(t.Name, c.ID, link.ID); u != "" {
		claim["lineitem"] = services.WithQuery(u, query)
	}
	return claim
}

// lineItemsURL is a context's line items URL for a tool that may read or
// manage line items, and empty for any other: launches leave it out.
func (s *Server) lineItemsURL(t *scenario.Tool, contextID string) string {
	scopes := t.ScopeURIs()
	if !slices.Contains(scopes, services.ScopeLineItem) && !slices.Contains(scopes, services.ScopeLineItemReadOnly) {
		return ""
	}
	return s.grades.LineItemsURL(contextID)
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

		who, auth, refused := s.authorize(w, r, call.Scopes())
		var reply services.Reply
		if refused != nil {
			reply = *refused
		} else {
			call.Tool, call.URLQuery = who.tool, s.serviceQuery(who.tool)
			reply = s.grades.Serve(call, now)
		}
		if c, ok := s.keepsQuery(who.tool, r); ok {
			reply.Checks = append(reply.Checks, c)
		}
		s.finishCall(w, r, kindAGS, call.Body, withAuth(reply, auth, who.tool), who, now)
	}
}
