package testtool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
)

// The platform's services, as the tool calls them after a launch: POST
// /api/grade posts a score for the session's user, and GET /api/roster reads
// the course's roster page by page, as scenario actions ask (CFG-08). Both
// get access tokens with a JWT client assertion signed by the tool's key,
// and keep each token until shortly before it expires, as a tool should.

const (
	agsClaim  = "https://purl.imsglobal.org/spec/lti-ags/claim/endpoint"
	nrpsClaim = "https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice"

	scopeScore       = "https://purl.imsglobal.org/spec/lti-ags/scope/score"
	scopeMemberships = "https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly"
	// scopeNotices is a scope Greenroom never registers, for the ExtraScope flaw.
	scopeNotices = "https://purl.imsglobal.org/spec/lti/scope/noticehandlers"

	mediaScore    = "application/vnd.ims.lis.v1.score+json"
	mediaRoster   = "application/vnd.ims.lti-nrps.v2.membershipcontainer+json"
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// maxRosterPages bounds how many roster pages one action reads.
	maxRosterPages = 100
)

// keptToken is an access token the tool keeps for a scope.
type keptToken struct {
	value string
	until time.Time
}

// reply is a platform's answer to a service call.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// postGrade posts a score of 7 out of 10 for the session's user to the
// launch's line item, as a tool does when a learner submits (AGS 2.0,
// section 3.4).
func (t *Tool) postGrade(w http.ResponseWriter, r *http.Request) {
	claims, ok := t.launchOf(r)
	if !ok {
		http.Error(w, "no session: launch first", http.StatusUnauthorized)
		return
	}
	endpoint, _ := claims[agsClaim].(map[string]any)
	lineItem, _ := endpoint["lineitem"].(string)
	if lineItem == "" {
		http.Error(w, "the launch has no line item to post a score to", http.StatusConflict)
		return
	}
	target, err := scoresURL(lineItem)
	if err != nil {
		relay(w, nil, err)
		return
	}
	if t.flaws[AppendToURL] {
		target = lineItem + "/scores"
	}
	now := time.Now().UTC()
	stamp := now.Format("2006-01-02T15:04:05.000Z07:00")
	if t.flaws[WholeSecondTimestamps] {
		stamp = now.Format(time.RFC3339)
	}
	body, err := json.Marshal(map[string]any{
		"userId": claims["sub"], "timestamp": stamp, "scoreGiven": 7, "scoreMaximum": 10,
		"activityProgress": "Completed", "gradingProgress": "FullyGraded",
	})
	if err != nil {
		relay(w, nil, err)
		return
	}
	media := mediaScore
	if t.flaws[PlainJSON] {
		media = "application/json"
	}
	res, err := t.callService(r.Context(), http.MethodPost, target, scopeScore, media, "", body)
	relay(w, res, err)
}

// readRoster reads the launch's roster, following Link: rel="next" from page
// to page (NRPS 2.0, section 2.4.2), and answers how many members it has.
func (t *Tool) readRoster(w http.ResponseWriter, r *http.Request) {
	claims, ok := t.launchOf(r)
	if !ok {
		http.Error(w, "no session: launch first", http.StatusUnauthorized)
		return
	}
	service, _ := claims[nrpsClaim].(map[string]any)
	next, _ := service["context_memberships_url"].(string)
	if next == "" {
		http.Error(w, "the launch has no roster service", http.StatusConflict)
		return
	}
	accept := mediaRoster
	if t.flaws[PlainJSON] {
		accept = "application/json"
	}
	members, pages := 0, 0
	for next != "" && pages < maxRosterPages {
		res, err := t.callService(r.Context(), http.MethodGet, next, scopeMemberships, "", accept, nil)
		if err != nil || res.status/100 != 2 {
			relay(w, res, err)
			return
		}
		var page struct {
			Members []json.RawMessage `json:"members"`
		}
		if err := json.Unmarshal(res.body, &page); err != nil {
			relay(w, nil, fmt.Errorf("the roster is not JSON: %w", err))
			return
		}
		members, pages = members+len(page.Members), pages+1
		next = nextLink(res.header.Values("Link"))
		if t.flaws[FirstPageOnly] {
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"members": members, "pages": pages})
}

// callService calls one of the platform's services with a bearer token for
// the scope.
func (t *Tool) callService(ctx context.Context, method, target, scope, contentType, accept string, body []byte) (*reply, error) {
	token, err := t.accessToken(ctx, scope)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return t.do(req)
}

// accessToken returns a token for the scope: one the tool keeps, until a
// minute before it expires, else a new one from the token endpoint, asked
// for with a client assertion signed by the tool's key (Security
// Framework, section 4.1.1).
func (t *Tool) accessToken(ctx context.Context, scope string) (string, error) {
	now := time.Now()
	t.mu.Lock()
	kept, ok := t.tokens[scope]
	t.mu.Unlock()
	if ok && now.Before(kept.until) {
		return kept.value, nil
	}
	if t.cfg.Key == nil {
		return "", errors.New("the tool has no key to sign a client assertion with")
	}
	lifetime := 5 * time.Minute
	if t.flaws[LongAssertion] {
		lifetime = 24 * time.Hour
	}
	assertion, err := jws.SignRS256(t.keyID(), map[string]any{
		"iss": t.cfg.ClientID, "sub": t.cfg.ClientID, "aud": t.tokenURL(),
		"iat": now.Unix(), "exp": now.Add(lifetime).Unix(), "jti": random(),
	}, t.cfg.Key.Private)
	if err != nil {
		return "", err
	}
	scopes := scope
	if t.flaws[ExtraScope] {
		scopes += " " + scopeNotices
	}
	form := url.Values{
		"grant_type": {"client_credentials"}, "client_assertion_type": {assertionType},
		"client_assertion": {assertion}, "scope": {scopes},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := t.do(req)
	if err != nil {
		return "", err
	}
	if res.status != http.StatusOK {
		return "", fmt.Errorf("the token endpoint answered %d: %s", res.status, res.body)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(res.body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("the token response has no access token: %s", res.body)
	}
	t.mu.Lock()
	t.tokens[scope] = keptToken{value: out.AccessToken, until: now.Add(time.Duration(out.ExpiresIn)*time.Second - time.Minute)}
	t.mu.Unlock()
	return out.AccessToken, nil
}

// tokenURL is the platform's token endpoint.
func (t *Tool) tokenURL() string {
	if t.cfg.TokenURL != "" {
		return t.cfg.TokenURL
	}
	return strings.TrimRight(t.cfg.Issuer, "/") + "/token"
}

// do sends a request and reads the response, up to 1 MB.
func (t *Tool) do(req *http.Request) (*reply, error) {
	resp, err := t.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return &reply{status: resp.StatusCode, header: resp.Header, body: b}, nil
}

// relay answers an action with what the platform said: 200 for a 2xx, else
// 502 Bad Gateway with the platform's status and answer, or the error.
func relay(w http.ResponseWriter, res *reply, err error) {
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{}
	switch {
	case err != nil:
		w.WriteHeader(http.StatusBadGateway)
		out["error"] = err.Error()
	case res.status/100 != 2:
		w.WriteHeader(http.StatusBadGateway)
		out["platform_status"], out["platform_answer"] = res.status, string(res.body)
	default:
		out["platform_status"] = res.status
	}
	_ = json.NewEncoder(w).Encode(out)
}

// scoresURL is a line item's scores endpoint: /scores added to the URL's
// path, keeping its query (AGS 2.0, section 3.4).
func scoresURL(lineItem string) (string, error) {
	u, err := url.Parse(lineItem)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/scores"
	if u.RawPath != "" {
		u.RawPath = strings.TrimSuffix(u.RawPath, "/") + "/scores"
	}
	return u.String(), nil
}

var relNext = regexp.MustCompile(`(?i);\s*rel="?next"?\s*(;|$)`)

// nextLink returns the URL a Link header marks rel="next", if any.
func nextLink(values []string) string {
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			end := strings.Index(part, ">")
			if !strings.HasPrefix(part, "<") || end < 0 || !relNext.MatchString(part[end+1:]) {
				continue
			}
			return part[1:end]
		}
	}
	return ""
}
