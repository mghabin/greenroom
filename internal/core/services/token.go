package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
)

// AssertionType is the client_assertion_type of a JWT client assertion (RFC 7523).
const AssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

const (
	// DefaultTokenLifetime is how long an access token works (TOK-03).
	DefaultTokenLifetime = time.Hour
	// ClockSkew is how far a tool's clock may differ from Greenroom's for exp and iat.
	ClockSkew = time.Minute
	// MaxAssertionLifetime is the longest a client assertion should last, from
	// iat to exp. The Security Framework calls five minutes typical (section
	// 4.1.1). A longer one still gets a token; SVC-01 reports it.
	MaxAssertionLifetime = time.Hour
	// maxEntries bounds the access tokens, and the assertion IDs, held at once.
	maxEntries = 10000
)

// Client is a tool as the token service knows it.
type Client struct {
	Tool     string
	ClientID string
	// Scopes are the full scope URIs the tool is registered for.
	Scopes []string
	// Keys verify the tool's client assertions. Nil means the scenario gives
	// no key, and every assertion fails.
	Keys *ToolKeys
}

// TokenConfig configures a TokenService.
type TokenConfig struct {
	// Endpoint is the token endpoint's URL; an assertion's aud must name it.
	Endpoint string
	Clients  []*Client
	// Lifetime is how long access tokens work. Zero means DefaultTokenLifetime.
	Lifetime time.Duration
	Now      func() time.Time
	// NewToken makes an opaque access token.
	NewToken func() string
}

// TokenService issues access tokens for the platform's services with the
// OAuth 2.0 client credentials grant and a JWT client assertion (TOK-01 to
// TOK-03), and checks them on every service call (TOK-04). It is safe for
// concurrent use.
type TokenService struct {
	cfg     TokenConfig
	clients map[string]*Client
	limit   int // maxEntries; smaller in tests

	mu     sync.Mutex
	jtis   map[string]time.Time // client ID and jti of each accepted assertion, until it expires
	grants map[string]*Grant    // by access token
}

// NewTokenService returns a token service for the clients.
func NewTokenService(cfg TokenConfig) *TokenService {
	if cfg.Lifetime <= 0 {
		cfg.Lifetime = DefaultTokenLifetime
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &TokenService{cfg: cfg, clients: map[string]*Client{}, limit: maxEntries, jtis: map[string]time.Time{}, grants: map[string]*Grant{}}
	for _, c := range cfg.Clients {
		s.clients[c.ClientID] = c
	}
	return s
}

// Client returns the client registered with a client ID. Deep linking
// responses are verified with its keys, so a tool's key set is fetched and
// cached once for both (DL-02).
func (s *TokenService) Client(clientID string) (*Client, bool) {
	c, ok := s.clients[clientID]
	return c, ok
}

// Endpoint returns the token endpoint's URL.
func (s *TokenService) Endpoint() string { return s.cfg.Endpoint }

// Lifetime returns how long an access token works.
func (s *TokenService) Lifetime() time.Duration { return s.cfg.Lifetime }

// Grants returns copies of the access tokens issued to a tool, the latest
// first. An expired token stays until the service needs its room.
func (s *TokenService) Grants(tool string) []Grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Grant
	for _, g := range s.grants {
		if g.Client.Tool == tool {
			c := *g
			c.Scopes = slices.Clone(g.Scopes)
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Grant) int {
		return cmp.Or(b.Issued.Compare(a.Issued), strings.Compare(b.Request, a.Request))
	})
	return out
}

// Grant is an access token and what it allows.
type Grant struct {
	Token   string
	Client  *Client
	Scopes  []string
	Issued  time.Time
	Expires time.Time
	// Request names the token request that issued the grant, as the caller
	// of Issue did, so that the calls made with the token lead back to it.
	Request string
}

// Allows reports whether the grant includes one of the scopes.
func (g *Grant) Allows(scopes ...string) bool {
	for _, s := range scopes {
		if slices.Contains(g.Scopes, s) {
			return true
		}
	}
	return false
}

// TokenResponse is the body of a successful token response (RFC 6749, section 5.1).
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

// OAuthError is an OAuth 2.0 error response (RFC 6749, section 5.2).
type OAuthError struct {
	Status      int    `json:"-"`
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Description }

// TokenResult is what one token request led to: every rule Greenroom applied,
// the decoded assertion, and the grant or the error.
type TokenResult struct {
	Checks []events.Check
	// Assertion is the client assertion, decoded, if it could be.
	Assertion *events.Token
	// Client is the tool the assertion names, if it names a known one.
	Client   *Client
	Grant    *Grant
	Response *TokenResponse
	Err      *OAuthError
}

// rule records one rule; Fix is kept only when the rule failed.
func rule(param, desc, got, want string, ok bool, fix string) events.Check {
	c := events.Check{Param: param, Rule: desc, OK: ok, Got: got, Want: want}
	if !ok {
		c.Fix = fix
	}
	return c
}

// assertionClaims are the claims a client assertion must carry (LTI Security
// Framework, section 4.1.1).
type assertionClaims struct {
	Iss string   `json:"iss"`
	Sub string   `json:"sub"`
	Aud audience `json:"aud"`
	Exp *float64 `json:"exp"`
	Iat *float64 `json:"iat"`
	Jti string   `json:"jti"`
}

// audience is a JWT aud claim: one string or a list.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("aud is neither a string nor a list of strings")
	}
	*a = many
	return nil
}

// Issue handles a token request: the form of a POST to the token endpoint.
// request names the request, such as its exchange in the event log; the
// grant keeps it.
func (s *TokenService) Issue(ctx context.Context, request string, form url.Values) *TokenResult {
	r := &TokenResult{}
	now := s.cfg.Now()
	add := func(c events.Check) bool { r.Checks = append(r.Checks, c); return c.OK }
	fail := func(status int, code, desc string) *TokenResult {
		r.Err = &OAuthError{Status: status, Code: code, Description: desc}
		return r
	}

	if gt := form.Get("grant_type"); !add(rule("grant_type", "is client_credentials", gt, "client_credentials", gt == "client_credentials",
		"Send grant_type=client_credentials: LTI services use the OAuth 2.0 client credentials grant.")) {
		return fail(http.StatusBadRequest, "unsupported_grant_type", "grant_type must be client_credentials.")
	}
	if at := form.Get("client_assertion_type"); !add(rule("client_assertion_type", "is the JWT bearer assertion type", at, AssertionType, at == AssertionType,
		"Send client_assertion_type="+AssertionType+", and authenticate with a JWT signed by your key, not a client secret.")) {
		return fail(http.StatusBadRequest, "invalid_request", "client_assertion_type must be "+AssertionType+".")
	}

	assertion := form.Get("client_assertion")
	if h, c, err := jws.Decode(assertion); err == nil {
		r.Assertion = &events.Token{Compact: assertion, Header: h, Claims: c}
	}
	parsed, err := jose.ParseSignedCompact(assertion, []jose.SignatureAlgorithm{jose.RS256})
	got := "missing"
	switch {
	case assertion == "":
	case r.Assertion == nil:
		got = "not a JWT"
	case err != nil && r.Assertion.Header["alg"] == string(jose.RS256):
		got = "cannot be parsed: " + err.Error()
	default:
		got = fmt.Sprintf("alg %v", r.Assertion.Header["alg"])
	}
	if !add(rule("client_assertion", "is a JWT signed with RS256", got, "alg RS256", err == nil,
		"Send a JWT signed with your private key, with alg RS256 in its header.")) {
		return fail(http.StatusUnauthorized, "invalid_client", "client_assertion must be a JWT signed with RS256.")
	}

	var claims assertionClaims
	if err := json.Unmarshal(parsed.UnsafePayloadWithoutVerification(), &claims); !add(rule("client_assertion", "has a JSON object of claims", errText(err), "", err == nil,
		"Make the JWT's payload a JSON object with iss, sub, aud, iat, exp and jti.")) {
		return fail(http.StatusUnauthorized, "invalid_client", "The client assertion's claims cannot be read.")
	}

	r.Client = s.clients[claims.Iss]
	add(rule("iss", "is a client ID registered with Greenroom", claims.Iss, "your tool's client ID", r.Client != nil,
		"Set iss to the client ID Greenroom gave your tool: "+strings.Join(s.clientIDs(), ", ")+"."))
	add(rule("sub", "equals iss", claims.Sub, claims.Iss, claims.Sub != "" && claims.Sub == claims.Iss,
		"Set sub to your client ID, the same as iss."))
	add(rule("aud", "names the token endpoint", strings.Join(claims.Aud, ", "), s.cfg.Endpoint, slices.Contains(claims.Aud, s.cfg.Endpoint),
		"Set aud to Greenroom's token endpoint, "+s.cfg.Endpoint+"."))
	exp, iat := date(claims.Exp), date(claims.Iat)
	add(rule("exp", "is in the future", stamp(exp), "after "+stamp(&now), exp != nil && now.Before(exp.Add(ClockSkew)),
		"Set exp a few minutes after iat, and check your server's clock."))
	add(rule("iat", "is not in the future", stamp(iat), "at most "+stamp(&now), iat != nil && !iat.After(now.Add(ClockSkew)),
		"Set iat to the time you sign the assertion, and check your server's clock."))
	if exp != nil && iat != nil {
		latest := iat.Add(MaxAssertionLifetime)
		add(rule("exp", ruleLifetime, stamp(exp), "at most "+stamp(&latest)+"; five minutes after iat is typical", !exp.After(latest),
			"Set exp a few minutes after iat: five is typical. Anyone who captures the assertion can use it until exp."))
	}
	replayed := s.usedJTI(claims.Iss, claims.Jti, now)
	add(rule("jti", "is present and not used before", claims.Jti, "a new unique value", claims.Jti != "" && !replayed,
		"Give every assertion a new random jti; Greenroom refuses one it has seen, so a captured assertion cannot be replayed."))
	if r.Client != nil {
		add(verifyWith(ctx, r.Client.Keys, r.Client.Tool, parsed))
	}

	granted := s.scopes(r, form.Get("scope"))
	for _, c := range r.Checks {
		if !c.OK && refuses(c) {
			return fail(http.StatusUnauthorized, "invalid_client", "The client assertion failed: "+c.Param+" "+c.Rule+".")
		}
	}
	if len(granted) == 0 {
		if strings.TrimSpace(form.Get("scope")) == "" {
			return fail(http.StatusBadRequest, "invalid_scope", "The request asks for no scope.")
		}
		return fail(http.StatusBadRequest, "invalid_scope", "None of the requested scopes is registered for this tool.")
	}

	grant := &Grant{Token: s.cfg.NewToken(), Client: r.Client, Scopes: granted, Issued: now, Expires: now.Add(s.cfg.Lifetime), Request: request}
	s.remember(grant, claims.Iss, claims.Jti, exp, now)
	r.Grant = grant
	r.Response = &TokenResponse{
		AccessToken: grant.Token, TokenType: "Bearer",
		ExpiresIn: int(math.Round(s.cfg.Lifetime.Seconds())), Scope: strings.Join(granted, " "),
	}
	return r
}

// ruleLifetime is the rule that a client assertion is short-lived.
const ruleLifetime = "is at most an hour after iat"

// refuses reports whether a failed rule refuses the token. The scope rules
// do not: Greenroom grants the registered scopes and leaves out the rest
// (SVC-02 reports them). Nor does a long-lived assertion (SVC-01).
func refuses(c events.Check) bool {
	return c.Param != "scope" && c.Rule != ruleLifetime
}

// scopes records the scope rules and returns the scopes to grant: those both
// requested and registered for the tool (TOK-03).
func (s *TokenService) scopes(r *TokenResult, raw string) []string {
	requested := strings.Fields(raw)
	if len(requested) == 0 {
		r.Checks = append(r.Checks, rule("scope", "asks for at least one scope", "", "space-separated scope URIs", false,
			"Send scope with the service scopes the call needs, such as https://purl.imsglobal.org/spec/lti-ags/scope/score."))
		return nil
	}
	var registered []string
	if r.Client != nil {
		registered = r.Client.Scopes
	}
	var granted, refused []string
	for _, sc := range requested {
		switch {
		case slices.Contains(granted, sc) || slices.Contains(refused, sc):
		case slices.Contains(registered, sc):
			granted = append(granted, sc)
		default:
			refused = append(refused, sc)
		}
	}
	r.Checks = append(r.Checks, rule("scope", "asks only for scopes the tool is registered for", strings.Join(refused, " "), "scopes from the tool's registration", len(refused) == 0,
		"Ask only for the scopes in the tool's scopes list in the scenario; Greenroom grants those and leaves out the rest."))
	return granted
}

// usedJTI reports whether the client's assertion jti was accepted before and
// has not expired since.
func (s *TokenService) usedJTI(clientID, jti string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.jtis[clientID+"\x00"+jti]
	return ok && now.Before(until)
}

// remember stores a grant and its assertion's jti, until the assertion
// would have expired anyway.
func (s *TokenService) remember(g *Grant, clientID, jti string, exp *time.Time, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	until := now.Add(ClockSkew)
	if exp != nil {
		until = exp.Add(ClockSkew)
	}
	makeRoom(s.jtis, func(t time.Time) time.Time { return t }, now, s.limit)
	s.jtis[clientID+"\x00"+jti] = until
	makeRoom(s.grants, func(g *Grant) time.Time { return g.Expires }, now, s.limit)
	s.grants[g.Token] = g
}

// makeRoom keeps m under limit entries: when it is full, it drops what has
// expired, and if that is not enough, the entry that expires first.
func makeRoom[V any](m map[string]V, expires func(V) time.Time, now time.Time, limit int) {
	if len(m) < limit {
		return
	}
	for k, v := range m {
		if !now.Before(expires(v)) {
			delete(m, k)
		}
	}
	if len(m) < limit {
		return
	}
	var first string
	var at time.Time
	for k, v := range m {
		if e := expires(v); first == "" || e.Before(at) {
			first, at = k, e
		}
	}
	delete(m, first)
}

func (s *TokenService) clientIDs() []string {
	ids := make([]string, 0, len(s.clients))
	for id := range s.clients {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// AuthError is why a service call's token was refused (TOK-04, RFC 6750).
type AuthError struct {
	Status int
	// Code is invalid_token or insufficient_scope, or empty when the call
	// carries no bearer token at all.
	Code        string
	Description string
	// Scopes are the scopes the call needs, for insufficient_scope.
	Scopes []string
}

func (e *AuthError) Error() string { return e.Description }

// Challenge is the WWW-Authenticate header for the error.
func (e *AuthError) Challenge() string {
	c := `Bearer realm="greenroom"`
	if e.Code != "" {
		c += `, error="` + e.Code + `", error_description="` + strings.ReplaceAll(e.Description, `"`, `'`) + `"`
	}
	if len(e.Scopes) > 0 {
		c += `, scope="` + strings.Join(e.Scopes, " ") + `"`
	}
	return c
}

// Authorize checks the Authorization header of a service call: a bearer
// token that Greenroom issued, that has not expired, and that allows one of
// the scopes (TOK-04).
func (s *TokenService) Authorize(header string, scopes ...string) (*Grant, *AuthError) {
	scheme, token, _ := strings.Cut(header, " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return nil, &AuthError{Status: http.StatusUnauthorized, Description: "The call has no bearer token. Get one from the token endpoint and send it as Authorization: Bearer <token>."}
	}
	s.mu.Lock()
	g, ok := s.grants[token]
	s.mu.Unlock()
	now := s.cfg.Now()
	switch {
	case !ok:
		return nil, &AuthError{Status: http.StatusUnauthorized, Code: "invalid_token", Description: "Greenroom did not issue this token, or no longer knows it."}
	case !now.Before(g.Expires):
		return g, &AuthError{Status: http.StatusUnauthorized, Code: "invalid_token", Description: "The token expired at " + stamp(&g.Expires) + ". Get a new one."}
	case len(scopes) > 0 && !g.Allows(scopes...):
		return g, &AuthError{Status: http.StatusForbidden, Code: "insufficient_scope", Description: "The token does not allow this call.", Scopes: scopes}
	}
	return g, nil
}

// date converts a NumericDate to a time.
func date(v *float64) *time.Time {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || math.Abs(*v) > 1<<40 {
		return nil
	}
	sec, frac := math.Modf(*v)
	t := time.Unix(int64(sec), int64(frac*1e9)).UTC()
	return &t
}

func stamp(t *time.Time) string {
	if t == nil {
		return "missing"
	}
	return t.UTC().Format(time.RFC3339)
}

func keyName(kid string) string {
	if kid == "" {
		return "(no kid)"
	}
	return fmt.Sprintf("%q", kid)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
