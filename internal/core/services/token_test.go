package services

import (
	"context"
	"crypto/rsa"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
)

const (
	endpoint      = "http://localhost:7357/token"
	scopeScore    = "https://purl.imsglobal.org/spec/lti-ags/scope/score"
	scopeLineItem = "https://purl.imsglobal.org/spec/lti-ags/scope/lineitem"
	scopeReadOnly = "https://purl.imsglobal.org/spec/lti-ags/scope/lineitem.readonly"
	scopeRoster   = "https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly"
)

// start is the time the tests' clocks start at; clockAt uses the same.
var start = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type harness struct {
	s       *TokenService
	key     *rsa.PrivateKey // the tool's key
	other   *rsa.PrivateKey // a key the tool does not publish
	advance func(time.Duration)
	jti     int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	a, b := rsaKeys(t)
	now, advance := clockAt()
	n := 0
	s := NewTokenService(TokenConfig{
		Endpoint: endpoint,
		Clients: []*Client{
			{Tool: "my-tool", ClientID: "client-1", Scopes: []string{scopeScore, scopeLineItem}, Keys: StaticKey(&a.PublicKey)},
			{Tool: "keyless", ClientID: "client-2", Scopes: []string{scopeScore}},
		},
		Now:      now,
		NewToken: func() string { n++; return fmt.Sprintf("token-%d", n) },
	})
	return &harness{s: s, key: a, other: b, advance: advance}
}

// claims are a valid assertion's claims, each time with a new jti.
func (h *harness) claims() map[string]any {
	h.jti++
	return map[string]any{
		"iss": "client-1", "sub": "client-1", "aud": endpoint,
		"iat": start.Unix(), "exp": start.Add(5 * time.Minute).Unix(), "jti": fmt.Sprintf("jti-%d", h.jti),
	}
}

func (h *harness) sign(t *testing.T, claims map[string]any, key *rsa.PrivateKey) string {
	t.Helper()
	token, err := jws.SignRS256("k1", claims, key)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func form(assertion string, scopes ...string) url.Values {
	return url.Values{
		"grant_type":            {"client_credentials"},
		"client_assertion_type": {AssertionType},
		"client_assertion":      {assertion},
		"scope":                 {strings.Join(scopes, " ")},
	}
}

// failed returns the rules that failed.
func failed(checks []events.Check) []string {
	var out []string
	for _, c := range checks {
		if !c.OK {
			out = append(out, c.Param+" "+c.Rule)
		}
	}
	return out
}

func TestIssue(t *testing.T) {
	h := newHarness(t)
	assertion := h.sign(t, h.claims(), h.key)
	r := h.s.Issue(context.Background(), "ex-1", form(assertion, scopeScore, scopeRoster, scopeLineItem, scopeScore))
	if r.Err != nil || r.Grant == nil || r.Client == nil || r.Client.Tool != "my-tool" || r.Assertion == nil || r.Grant.Request != "ex-1" {
		t.Fatalf("a valid request: %+v", r)
	}
	want := TokenResponse{AccessToken: "token-1", TokenType: "Bearer", ExpiresIn: 3600, Scope: scopeScore + " " + scopeLineItem}
	if *r.Response != want {
		t.Errorf("response %+v, want %+v", *r.Response, want)
	}
	// Every rule is recorded; asking for a scope the tool is not registered for is the only failure, and is not fatal.
	if f := failed(r.Checks); len(r.Checks) != 13 || len(f) != 1 || f[0] != "scope asks only for scopes the tool is registered for" {
		t.Errorf("checks: %d, failed %v", len(r.Checks), f)
	}
	for _, c := range r.Checks {
		if c.Param == "signature" && c.Got != `verified with the key "k1" from the public_key in the scenario` {
			t.Errorf("signature: %+v", c)
		}
		if c.Param == "scope" && (c.Got != scopeRoster || c.Fix == "") {
			t.Errorf("scope: %+v", c)
		}
	}

	// The same assertion again is a replay.
	again := h.s.Issue(context.Background(), "ex-2", form(assertion, scopeScore))
	if again.Err == nil || again.Err.Status != http.StatusUnauthorized || again.Err.Code != "invalid_client" ||
		strings.Join(failed(again.Checks), "; ") != "jti is present and not used before" {
		t.Errorf("a replayed assertion: %+v, failed %v", again.Err, failed(again.Checks))
	}
}

func TestIssueRefuses(t *testing.T) {
	h := newHarness(t)
	signed := func(edit func(map[string]any)) string {
		c := h.claims()
		edit(c)
		return h.sign(t, c, h.key)
	}
	unsigned := func(alg string) string {
		input, err := jws.SigningInput(jws.Header{Alg: alg, Typ: "JWT"}, h.claims())
		if err != nil {
			t.Fatal(err)
		}
		if alg == "HS256" {
			return jws.FinishHS256(input, []byte("secret"))
		}
		return jws.FinishUnsigned(input)
	}
	cases := []struct {
		name   string
		form   url.Values
		status int
		code   string
		failed string // the failed rules, joined by "; "
	}{
		{"password grant", func() url.Values {
			f := form(signed(func(map[string]any) {}), scopeScore)
			f.Set("grant_type", "password")
			return f
		}(),
			400, "unsupported_grant_type", "grant_type is client_credentials"},
		{"client secret", func() url.Values {
			f := form(signed(func(map[string]any) {}), scopeScore)
			f.Del("client_assertion_type")
			return f
		}(), 400, "invalid_request", "client_assertion_type is the JWT bearer assertion type"},
		{"not a JWT", form("nope", scopeScore), 401, "invalid_client", "client_assertion is a JWT signed with RS256"},
		{"alg none", form(unsigned("none"), scopeScore), 401, "invalid_client", "client_assertion is a JWT signed with RS256"},
		{"HS256", form(unsigned("HS256"), scopeScore), 401, "invalid_client", "client_assertion is a JWT signed with RS256"},
		{"unknown client", form(signed(func(c map[string]any) { c["iss"], c["sub"] = "client-9", "client-9" }), scopeScore),
			401, "invalid_client", "iss is a client ID registered with Greenroom; scope asks only for scopes the tool is registered for"},
		{"sub differs", form(signed(func(c map[string]any) { c["sub"] = "someone" }), scopeScore), 401, "invalid_client", "sub equals iss"},
		{"wrong audience", form(signed(func(c map[string]any) { c["aud"] = "http://localhost:7357/auth" }), scopeScore),
			401, "invalid_client", "aud names the token endpoint"},
		{"expired", form(signed(func(c map[string]any) { c["exp"] = start.Add(-2 * time.Minute).Unix() }), scopeScore),
			401, "invalid_client", "exp is in the future"},
		{"no exp", form(signed(func(c map[string]any) { delete(c, "exp") }), scopeScore), 401, "invalid_client", "exp is in the future"},
		{"issued in the future", form(signed(func(c map[string]any) { c["iat"] = start.Add(2 * time.Minute).Unix() }), scopeScore),
			401, "invalid_client", "iat is not in the future"},
		{"no jti", form(signed(func(c map[string]any) { delete(c, "jti") }), scopeScore), 401, "invalid_client", "jti is present and not used before"},
		{"aud a number", form(signed(func(c map[string]any) { c["aud"] = 7 }), scopeScore), 401, "invalid_client", "client_assertion has a JSON object of claims"},
		{"another key", form(h.sign(t, h.claims(), h.other), scopeScore), 401, "invalid_client", "signature is signed by the tool's key"},
		{"no key in the scenario", form(signed(func(c map[string]any) { c["iss"], c["sub"] = "client-2", "client-2" }), scopeScore),
			401, "invalid_client", "signature is signed by the tool's key"},
		{"no scope", form(signed(func(map[string]any) {})), 400, "invalid_scope", "scope asks for at least one scope"},
		{"only unregistered scopes", form(signed(func(map[string]any) {}), scopeRoster), 400, "invalid_scope", "scope asks only for scopes the tool is registered for"},
	}
	for _, c := range cases {
		r := h.s.Issue(context.Background(), c.name, c.form)
		if r.Err == nil || r.Err.Status != c.status || r.Err.Code != c.code || strings.Join(failed(r.Checks), "; ") != c.failed || r.Grant != nil {
			t.Errorf("%s: %+v; failed %q, want %q", c.name, r.Err, failed(r.Checks), c.failed)
		}
		for _, chk := range r.Checks {
			if !chk.OK && chk.Fix == "" {
				t.Errorf("%s: %s %s failed with no fix", c.name, chk.Param, chk.Rule)
			}
		}
	}

	// Within the clock skew, and with aud as a list, an assertion passes.
	r := h.s.Issue(context.Background(), "skew", form(signed(func(c map[string]any) {
		c["exp"] = start.Add(-30 * time.Second).Unix()
		c["iat"] = start.Add(30 * time.Second).Unix()
		c["aud"] = []string{"http://another.test", endpoint}
	}), scopeScore))
	if r.Err != nil {
		t.Errorf("within the skew: %+v, failed %v", r.Err, failed(r.Checks))
	}
}

// A client assertion that lasts more than an hour still gets a token, but
// the rule fails, for SVC-01 to report.
func TestIssueLongAssertion(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct {
		lifetime time.Duration
		failed   string
	}{
		{time.Hour, ""},
		{time.Hour + time.Second, "exp is at most an hour after iat"},
		{24 * time.Hour, "exp is at most an hour after iat"},
	} {
		claims := h.claims()
		claims["exp"] = start.Add(c.lifetime).Unix()
		r := h.s.Issue(context.Background(), "long", form(h.sign(t, claims, h.key), scopeScore))
		if r.Err != nil || r.Grant == nil || strings.Join(failed(r.Checks), "; ") != c.failed {
			t.Errorf("lifetime %s: %+v, failed %q, want %q", c.lifetime, r.Err, failed(r.Checks), c.failed)
		}
		for _, chk := range r.Checks {
			if !chk.OK && (chk.Fix == "" || chk.Want != "at most 2026-12-01T10:00:00Z; five minutes after iat is typical") {
				t.Errorf("lifetime %s: %+v", c.lifetime, chk)
			}
		}
	}
}

func TestAuthorize(t *testing.T) {
	h := newHarness(t)
	r := h.s.Issue(context.Background(), "ex-1", form(h.sign(t, h.claims(), h.key), scopeScore, scopeLineItem))
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	bearer := "Bearer " + r.Grant.Token

	if g, err := h.s.Authorize(bearer, scopeScore); err != nil || g.Client.Tool != "my-tool" {
		t.Errorf("a granted scope: %v", err)
	}
	// Reading line items needs lineitem.readonly or lineitem.
	if _, err := h.s.Authorize("bearer "+r.Grant.Token, scopeReadOnly, scopeLineItem); err != nil {
		t.Errorf("one of two scopes, lower-case scheme: %v", err)
	}
	for _, c := range []struct {
		name, header string
		scopes       []string
		status       int
		challenge    string
	}{
		{"no header", "", nil, 401, `Bearer realm="greenroom"`},
		{"basic", "Basic Y2xpZW50OnNlY3JldA==", nil, 401, `Bearer realm="greenroom"`},
		{"unknown", "Bearer nope", nil, 401, `Bearer realm="greenroom", error="invalid_token", error_description="Greenroom did not issue this token, or no longer knows it."`},
		{"scope", bearer, []string{scopeRoster}, 403, `Bearer realm="greenroom", error="insufficient_scope", error_description="The token does not allow this call.", scope="` + scopeRoster + `"`},
	} {
		if _, err := h.s.Authorize(c.header, c.scopes...); err == nil || err.Status != c.status || err.Challenge() != c.challenge {
			t.Errorf("%s: %+v", c.name, err)
		}
	}

	h.advance(time.Hour)
	if g, err := h.s.Authorize(bearer, scopeScore); err == nil || err.Status != 401 || err.Code != "invalid_token" || g == nil ||
		!strings.Contains(err.Description, "expired at 2026-12-01T10:00:00Z") {
		t.Errorf("an expired token: %+v", err)
	}
}

func TestMakeRoom(t *testing.T) {
	now := start
	m := map[string]time.Time{"old": now.Add(-time.Second), "soon": now.Add(time.Minute), "late": now.Add(time.Hour)}
	makeRoom(m, func(t time.Time) time.Time { return t }, now, 3)
	if len(m) != 2 || m["old"] != (time.Time{}) {
		t.Errorf("expired entries go first: %v", m)
	}
	m["later"] = now.Add(2 * time.Hour)
	makeRoom(m, func(t time.Time) time.Time { return t }, now, 3)
	if _, ok := m["soon"]; ok || len(m) != 2 {
		t.Errorf("then the one that expires first: %v", m)
	}
	makeRoom(m, func(t time.Time) time.Time { return t }, now, 3)
	if len(m) != 2 {
		t.Errorf("below the limit, nothing goes: %v", m)
	}
}

func TestGrants(t *testing.T) {
	h := newHarness(t)
	issue := func(request string) {
		t.Helper()
		if r := h.s.Issue(context.Background(), request, form(h.sign(t, h.claims(), h.key), scopeScore)); r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	if got := h.s.Grants("my-tool"); len(got) != 0 {
		t.Errorf("before any token request: %+v", got)
	}
	issue("ex-1")
	h.advance(time.Minute)
	issue("ex-2")
	got := h.s.Grants("my-tool")
	if len(got) != 2 || got[0].Request != "ex-2" || got[1].Request != "ex-1" ||
		!got[0].Issued.Equal(start.Add(time.Minute)) || !got[0].Expires.Equal(start.Add(time.Minute+time.Hour)) {
		t.Errorf("the latest first, with when each was issued and expires: %+v", got)
	}
	got[0].Scopes[0] = "changed"
	if again := h.s.Grants("my-tool"); again[0].Scopes[0] != scopeScore {
		t.Errorf("a caller changed a grant through its copy: %+v", again[0])
	}
	if other := h.s.Grants("keyless"); len(other) != 0 {
		t.Errorf("another tool's tokens: %+v", other)
	}
	if h.s.Lifetime() != time.Hour {
		t.Errorf("lifetime %v, want an hour", h.s.Lifetime())
	}
}
