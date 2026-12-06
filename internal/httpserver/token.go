package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
)

// tokenPath is where the token endpoint is, under the issuer.
const tokenPath = "/token"

// kindToken is the kind of a token request's exchange.
const kindToken = "TokenRequest"

// stepTokenRequest names the step that records a token request and its rules.
const stepTokenRequest = "Token request"

// newTokenService builds the token service for the scenario's tools.
func (s *Server) newTokenService() (*services.TokenService, error) {
	clients := make([]*services.Client, 0, len(s.sc.Tools))
	for _, t := range s.sc.Tools {
		c := &services.Client{Tool: t.Name, ClientID: t.ClientID, Scopes: t.ScopeURIs()}
		switch {
		case t.JWKSURL != "":
			c.Keys = services.KeySetURL(t.JWKSURL, s.fetchKeySet, s.cfg.Now)
		case t.PublicKey != "":
			key, err := scenario.ParsePublicKey(t.PublicKey)
			if err != nil {
				return nil, fmt.Errorf("tool %s: public_key %w", t.Name, err)
			}
			c.Keys = services.StaticKey(key)
		}
		clients = append(clients, c)
	}
	return services.NewTokenService(services.TokenConfig{
		Endpoint: s.cfg.Issuer + tokenPath,
		Clients:  clients,
		Lifetime: s.cfg.TokenLifetime,
		Now:      s.cfg.Now,
		NewToken: func() string { return s.cfg.IDs.New("at") },
	}), nil
}

// fetchKeySet fetches a tool's key set with Greenroom's own user agent, so
// the request follows the outbound rules of launches (SAFE-03, KEY-03).
func (s *Server) fetchKeySet(ctx context.Context, rawURL string) ([]byte, error) {
	agent := launch.NewAgent(launch.Options{
		Allow:          s.allowOutbound,
		Timeout:        s.cfg.OutboundTimeout,
		AllowLinkLocal: s.cfg.AllowLinkLocal,
		Now:            s.cfg.Now,
		BodyLimit:      64 << 10,
	})
	trace, err := agent.Navigate(ctx, http.MethodGet, rawURL, nil, "")
	if err != nil {
		return nil, err
	}
	last := trace.Last()
	if last == nil {
		return nil, errors.New(trace.Stopped)
	}
	if last.Status != http.StatusOK {
		return nil, fmt.Errorf("it answered HTTP %d", last.Status)
	}
	return last.Body, nil
}

// handleToken is the token endpoint (TOK-01): a tool trades a JWT client
// assertion for an access token to Greenroom's services. Every request
// becomes an exchange with each rule Greenroom applied (TOK-02).
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	id := s.cfg.IDs.New("ex") // the grant keeps it, so the calls made with the token lead back here
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var res *services.TokenResult
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err := r.ParseForm(); err != nil || media != "application/x-www-form-urlencoded" {
		got := media
		if err != nil {
			got = err.Error()
		}
		res = &services.TokenResult{
			Checks: []events.Check{{
				Param: "Content-Type", Rule: "the request is a form", Got: got, Want: "application/x-www-form-urlencoded",
				Fix: "POST the parameters as an application/x-www-form-urlencoded body, as OAuth 2.0 requires.",
			}},
			Err: &services.OAuthError{Status: http.StatusBadRequest, Code: "invalid_request", Description: "The token request must be an application/x-www-form-urlencoded POST."},
		}
	} else {
		res = s.tokens.Issue(r.Context(), id, r.PostForm)
	}

	status, body := http.StatusOK, any(res.Response)
	if res.Err != nil {
		status, body = res.Err.Status, res.Err
	}
	payload, _ := json.MarshalIndent(body, "", "  ")

	tool, title := "", "Token request from an unknown client"
	if res.Client != nil {
		tool, title = res.Client.Tool, "Token request from "+res.Client.Tool
	}
	s.log.Start(events.Exchange{ID: id, Title: s.duringCheck(tool, title), Tool: tool, Kind: kindToken, Started: now})
	request := events.Step{
		At: now, Name: stepTokenRequest, OK: res.Err == nil, Checks: res.Checks, Token: res.Assertion,
		Request: &events.Message{Method: r.Method, URL: requestURL(r), Params: shortenAssertion(r.PostForm)},
	}
	switch failed := failedChecks(res.Checks); {
	case res.Err != nil:
		request.Detail = "Refused: " + res.Err.Description
	case len(failed) > 0:
		request.Detail = fmt.Sprintf("Granted %s until %s. Failed without refusing the token: %s.",
			plural(len(res.Grant.Scopes), "scope"), res.Grant.Expires.UTC().Format("15:04:05 MST"), strings.Join(failed, "; "))
	default:
		request.Detail = fmt.Sprintf("All %d checks passed. Granted %s until %s.", len(res.Checks),
			plural(len(res.Grant.Scopes), "scope"), res.Grant.Expires.UTC().Format("15:04:05 MST"))
	}
	s.log.Add(id, request)
	s.log.Add(id, events.Step{
		At: now, Name: "Token response", OK: res.Err == nil,
		Response: &events.Message{Status: status, Header: map[string][]string{"Content-Type": {"application/json"}}, Body: string(payload)},
	})

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, body)
}

// shortenAssertion copies form values with the client assertion shortened,
// since the step shows it in full and decoded already.
func shortenAssertion(v url.Values) map[string][]string {
	out := make(map[string][]string, len(v))
	for k, vs := range v {
		if k == "client_assertion" && len(vs) > 0 {
			out[k] = []string{jws.Short(vs[0])}
			continue
		}
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// plural writes a count and a noun, adding an s for more than one.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
