package httpserver

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/mutate"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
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
	// check and mutation are set when a check makes the launch: the check's
	// ID and the one change it makes (CHK-03).
	check    string
	mutation *mutate.Mutation
	// replayToken, when set, is sent instead of a new ID token: an earlier
	// launch's token, replayed in this login by check SEC-10.
	replayToken string
	// replayOf names the exchange this launch makes again, with the claims
	// as edited in the inspector (UI-08).
	replayOf string
	// messageType is LtiResourceLinkRequest or LtiDeepLinkingRequest (LCH-05).
	messageType string
	// added is set when link is a resource link a tool added through deep
	// linking. It carries the link's own launch URL and custom parameters.
	added *services.AddedLink
	// returnID and data belong to a deep linking request: the last segment
	// of its return URL, and the opaque value the tool sends back (DL-01).
	returnID, data string
}

// deepLinking reports whether the launch is a deep linking request.
func (pl *pendingLaunch) deepLinking() bool {
	return pl.messageType == lti.MessageDeepLinkingRequest
}

// targetLinkURI is where the launch takes the user: the tool's deep linking
// URL for a deep linking request, the launch URL a tool gave a resource link
// it added (Deep Linking 2.0, section 3.2), or else the tool's launch URL.
func (pl *pendingLaunch) targetLinkURI() string {
	switch {
	case pl.deepLinking():
		return pl.tool.DeepLinkingURL
	case pl.added != nil && pl.added.URL != "":
		return pl.added.URL
	}
	return pl.tool.TargetLinkURI
}

func check(param, desc, got, want string, ok bool, fix string) events.Check {
	c := events.Check{Param: param, Rule: desc, OK: ok, Got: got, Want: want}
	if !ok {
		c.Fix = fix
	}
	return c
}

// resolve picks the message type, tool, context, user, link and deployment
// for a launch from the query string. Anything left out defaults to the
// first match in the scenario; a link a tool added through deep linking
// defaults to that tool and to the deployment it was added in.
func (s *Server) resolve(q url.Values) (*pendingLaunch, *events.Check) {
	sc := s.sc
	pl := &pendingLaunch{messageType: q.Get("message_type")}
	switch pl.messageType {
	case "":
		pl.messageType = lti.MessageResourceLinkRequest
	case lti.MessageResourceLinkRequest, lti.MessageDeepLinkingRequest:
	default:
		return nil, &events.Check{
			Param: "message_type", Rule: "the message type is one Greenroom sends", Got: pl.messageType,
			Want: lti.MessageResourceLinkRequest + " or " + lti.MessageDeepLinkingRequest,
			Fix:  "Leave message_type out for a resource link launch, or set it to " + lti.MessageDeepLinkingRequest + " for a deep linking request.",
		}
	}

	tool := q.Get("tool")
	if tool == "" {
		pl.tool = &sc.Tools[0]
	} else if t, ok := sc.Tool(tool); ok {
		pl.tool = t
	} else {
		return nil, &events.Check{Param: "tool", Rule: "the tool is defined in the scenario", Got: tool, Fix: "Use a tool name from the scenario."}
	}

	ctxID, userID := q.Get("context"), q.Get("user")
	if userID != "" {
		if _, ok := sc.User(userID); !ok {
			return nil, &events.Check{Param: "user", Rule: "the user is defined in the scenario", Got: userID, Fix: "Use a user id from the scenario."}
		}
	} else if role := q.Get("role"); role != "" {
		m, bad := memberWithRole(sc, ctxID, role)
		if bad != nil {
			return nil, bad
		}
		ctxID, userID = m.Context, m.User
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
		return nil, &events.Check{Param: "context", Rule: "the context is defined in the scenario", Got: ctxID, Fix: "Use a context id from the scenario."}
	}
	pl.context = c
	if userID == "" {
		if members := sc.MembersOf(c.ID); len(members) > 0 {
			userID = members[0].User
		}
	}
	u, ok := sc.User(userID)
	if !ok {
		return nil, &events.Check{Param: "user", Rule: "the user is defined in the scenario", Got: userID, Fix: "Use a user id from the scenario."}
	}
	pl.user = u
	m, ok := sc.Membership(c.ID, u.ID)
	if !ok {
		return nil, &events.Check{
			Param: "user", Rule: "the user is a member of the context", Got: u.ID, Want: "a member of " + c.ID,
			Fix: "Add a membership for this user and context to the scenario, or pick a member of the context.",
		}
	}
	pl.membership = m

	link := q.Get("link")
	switch {
	case pl.deepLinking():
		if pl.tool.DeepLinkingURL == "" {
			return nil, &events.Check{
				Param: "message_type", Rule: "the tool has a deep_linking_url", Got: pl.messageType, Want: "a tool with deep_linking_url set",
				Fix: "Set deep_linking_url for " + pl.tool.Name + " in the scenario: it is where the tool takes deep linking requests.",
			}
		}
		if link != "" {
			return nil, &events.Check{Param: "link", Rule: "a deep linking request launches no resource link", Got: link,
				Fix: "Leave link out: a deep linking request asks the tool for new links instead of launching one."}
		}
	case link == "":
		pl.link = &c.Links[0]
	default:
		if l, ok := c.Link(link); ok {
			pl.link = l
		} else if bad := s.resolveAdded(pl, c, link, tool); bad != nil {
			return nil, bad
		}
	}

	pl.deployment = q.Get("deployment")
	if pl.deployment == "" {
		pl.deployment = pl.tool.Deployments[0]
		if pl.added != nil {
			pl.deployment = pl.added.Deployment
		}
	} else if !slices.Contains(pl.tool.Deployments, pl.deployment) {
		return nil, &events.Check{Param: "deployment", Rule: "the deployment belongs to the tool", Got: pl.deployment,
			Want: strings.Join(pl.tool.Deployments, " or "), Fix: "Use one of the tool's deployments."}
	}
	return pl, nil
}

// resolveAdded picks a resource link a tool added to the context through
// deep linking. The tool that added it launches it; naming another tool is
// refused, as an LMS would never send one tool's link to another.
func (s *Server) resolveAdded(pl *pendingLaunch, c *scenario.Context, link, tool string) *events.Check {
	a, ok := s.added.ResourceLink(c.ID, link)
	if !ok {
		return &events.Check{Param: "link", Rule: "the link is in the context", Got: link, Fix: "Use a link id from the context."}
	}
	if tool != "" && tool != a.Tool {
		return &events.Check{Param: "tool", Rule: "the link belongs to the tool", Got: tool, Want: a.Tool,
			Fix: "Launch a link added through deep linking with the tool that added it, or leave tool out."}
	}
	if t, ok := s.sc.Tool(a.Tool); ok {
		pl.tool = t
	}
	pl.link, pl.added = &scenario.Link{ID: a.ID, Title: a.Title}, &a
	return nil
}

// memberWithRole finds the first membership, in file order, with a context
// role. With a context ID, it looks only in that context.
func memberWithRole(sc *scenario.Scenario, ctxID, role string) (*scenario.Membership, *events.Check) {
	uri, ok := scenario.ContextRoleURI(role)
	if !ok {
		return nil, &events.Check{Param: "role", Rule: "the role is a context role", Got: role,
			Fix: "Use a context role such as Instructor or Learner."}
	}
	for i := range sc.Memberships {
		m := &sc.Memberships[i]
		if (ctxID == "" || m.Context == ctxID) && slices.Contains(m.RoleURIs(), uri) {
			return m, nil
		}
	}
	where := "the scenario"
	if ctxID != "" {
		where = "context " + ctxID
	}
	return nil, &events.Check{Param: "role", Rule: "a member of " + where + " has the role", Got: role,
		Fix: "Add a membership with roles: [" + role + "] to the scenario."}
}

// loginInitiation is the first message of a launch, sent to the tool's login URL.
type loginInitiation struct {
	method string
	// url is the login URL; for GET it carries the parameters in its query.
	url string
	// form holds the parameters for POST.
	form url.Values
}

// begin makes a launch pending and builds its login initiation (LCH-01).
// A launch without an exchange gets a new one in the event log; a launch
// with one, such as the second login of a replay, adds to it.
func (s *Server) begin(pl *pendingLaunch) (loginInitiation, error) {
	now := s.cfg.Now()
	t := pl.tool
	fresh := pl.exchangeID == ""
	if fresh {
		pl.exchangeID = s.cfg.IDs.New("ex")
	}
	if pl.deepLinking() && pl.returnID == "" {
		pl.returnID, pl.data = s.cfg.IDs.New("dl"), s.cfg.IDs.New("data")
	}
	pl.created = now
	hint := s.cfg.IDs.New("mh")
	q := url.Values{}
	q.Set("iss", s.cfg.Issuer)
	q.Set("login_hint", pl.user.ID)
	q.Set("target_link_uri", pl.targetLinkURI())
	q.Set("lti_message_hint", hint)
	q.Set("client_id", t.ClientID)
	q.Set("lti_deployment_id", pl.deployment)

	li := loginInitiation{method: http.MethodPost, url: t.LoginURL, form: q}
	detail := "Posted the login initiation to the tool's login URL."
	if t.LoginMethod != "post" {
		target, err := withQuery(t.LoginURL, q)
		if err != nil {
			return li, fmt.Errorf("the tool's login URL is not valid: %w", err)
		}
		li = loginInitiation{method: http.MethodGet, url: target}
		detail = "Sent the browser to the tool's login URL."
	}

	if fresh {
		s.log.Start(newExchange(pl, now))
	}
	s.mu.Lock()
	s.prune(now)
	s.pending[hint] = *pl
	s.mu.Unlock()

	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "Login initiation", OK: true, Detail: detail,
		Request: &events.Message{Method: li.method, URL: li.url, Params: q},
		Data:    map[string]any{"launch": launchSummary(pl)},
	})
	return li, nil
}

// newExchange starts the event log entry for a launch.
func newExchange(pl *pendingLaunch, now time.Time) events.Exchange {
	title := fmt.Sprintf("%s in %s (%s)", pl.user.Name, contextName(pl.context), pl.tool.Name)
	if pl.deepLinking() {
		title = fmt.Sprintf("%s adds content in %s (%s)", pl.user.Name, contextName(pl.context), pl.tool.Name)
	}
	switch {
	case pl.check != "":
		title = pl.check + ": " + title
	case pl.replayOf != "":
		title = "Replay of " + pl.replayOf + ": " + title
	}
	return events.Exchange{ID: pl.exchangeID, Kind: pl.messageType, Tool: pl.tool.Name, Started: now, Title: title}
}

// launchSummary describes a launch for the event log.
func launchSummary(pl *pendingLaunch) map[string]any {
	w := map[string]any{
		"tool": pl.tool.Name, "user": pl.user.ID, "context": pl.context.ID,
		"roles": pl.membership.Roles, "deployment": pl.deployment,
	}
	if pl.link != nil {
		w["link"] = pl.link.ID
	}
	if pl.deepLinking() {
		w["message_type"] = pl.messageType
	}
	if pl.check != "" {
		w["check"] = pl.check
	}
	if pl.replayOf != "" {
		w["replay_of"] = pl.replayOf
	}
	if m := pl.mutation; m != nil {
		w["change"] = map[string]any{"stage": m.Stage, "change": m.Change}
	}
	return w
}

// handleLaunch starts a third-party-initiated login at the tool (LCH-01).
func (s *Server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var req *LaunchRequest
	if rid := q.Get("replay"); rid != "" {
		// A replay from the inspector, made in this browser (UI-08).
		waiting, ok := s.takeReplay(rid)
		if !ok {
			s.render(w, r, http.StatusNotFound, inspector.LaunchError("Greenroom could not start this replay", events.Check{
				Param: "replay", Rule: "the replay is waiting for this browser, once, for five minutes", Got: rid,
				Fix: "Open the exchange in the inspector and replay it again.",
			}))
			return
		}
		req, q = &waiting, waiting.query()
	}
	pl, bad := s.resolve(q)
	if bad == nil && req != nil {
		var m *mutate.Mutation
		if m, bad = req.claimsMutation(); bad == nil {
			pl.mutation, pl.replayOf = m, req.replay.of
		}
	}
	if bad != nil {
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError("Greenroom could not start this launch", *bad))
		return
	}
	li, err := s.begin(pl)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set(exchangeHeader, pl.exchangeID)
	if li.method == http.MethodPost {
		s.autopost(w, r, li.url, li.form)
		return
	}
	http.Redirect(w, r, li.url, http.StatusFound)
}

// autopost renders a form that submits itself, allowed by a per-response CSP nonce.
func (s *Server) autopost(w http.ResponseWriter, r *http.Request, action string, values url.Values) {
	fields := make([]inspector.Field, 0, len(values))
	for _, k := range sortedKeys(values) {
		fields = append(fields, inspector.Field{Name: k, Value: values.Get(k)})
	}
	nonce := cspNonce()
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'")
	s.render(w, r, http.StatusOK, inspector.AutoPost(action, fields, nonce))
}

// handleAuth is the OIDC authorization endpoint. It checks the tool's
// authentication request and answers with a signed ID token (LCH-02..04).
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	const heading = "The launch stopped at the authentication request"
	now := s.cfg.Now()
	if err := r.ParseForm(); err != nil {
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, events.Check{
			Param: "request", Rule: "the request can be parsed", Got: err.Error(),
			Fix: "Send the parameters as a query string or a form body.",
		}))
		return
	}
	p := r.Form
	hint := p.Get("lti_message_hint")

	s.mu.Lock()
	pl, found := s.pending[hint]
	delete(s.pending, hint) // each hint works once
	s.mu.Unlock()

	if !found {
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, events.Check{
			Param: "lti_message_hint", Rule: "lti_message_hint is one Greenroom issued and has not been used",
			Got: hint, Want: "the value from the login initiation",
			Fix: "Pass lti_message_hint back unchanged, and start a new launch for every attempt: each hint works once.",
		}))
		return
	}
	if age := now.Sub(pl.created); age > pendingTTL {
		f := events.Check{
			Param: "lti_message_hint", Rule: "the login completes within 5 minutes",
			Got: age.Round(time.Second).String(), Want: pendingTTL.String(),
			Fix: "Start a new launch.",
		}
		s.log.Add(pl.exchangeID, events.Step{
			At: now, Name: "Authentication request", OK: false, Detail: "Failed: " + f.Rule + ".",
			Request: authRequest(r), Checks: []events.Check{f},
		})
		s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, f))
		return
	}

	rules := authRules(p, pl)
	for _, rl := range rules {
		if !rl.OK {
			s.log.Add(pl.exchangeID, events.Step{
				At: now, Name: "Authentication request", OK: false,
				Detail: "Failed: " + rl.Rule + ".", Request: authRequest(r), Checks: rules,
			})
			s.render(w, r, http.StatusBadRequest, inspector.LaunchError(heading, rl))
			return
		}
	}
	s.log.Add(pl.exchangeID, events.Step{
		At: now, Name: "Authentication request", OK: true,
		Detail: fmt.Sprintf("All %d checks passed.", len(rules)), Request: authRequest(r), Checks: rules,
	})

	token := pl.replayToken
	if token == "" {
		var err error
		if token, err = s.signLaunch(now, p.Get("nonce"), pl); err != nil {
			s.log.Add(pl.exchangeID, events.Step{At: now, Name: events.StepIDToken, OK: false, Detail: err.Error()})
			http.Error(w, "could not sign the ID token", http.StatusInternalServerError)
			return
		}
	}
	redirect := p.Get("redirect_uri")
	out := url.Values{"id_token": {token}}
	if st := p.Get("state"); st != "" {
		out.Set("state", st)
	}
	if pl.mutation.FlowStep() == mutate.WrongState {
		out.Set("state", s.cfg.IDs.New("wrong-state"))
	}
	if pl.deepLinking() {
		s.awaitResponse(pl, now)
	}
	s.log.Add(pl.exchangeID, tokenStep(now, pl, token, redirect, out, "Posted to the tool's redirect URI."))
	s.autopost(w, r, redirect, out)
}

// signLaunch builds and signs the ID token for a launch, with the launch's
// mutation applied if a check set one (CHK-03).
func (s *Server) signLaunch(now time.Time, nonce string, pl pendingLaunch) (string, error) {
	key, err := s.key()
	if err != nil {
		return "", err
	}
	t := mutate.Token{
		Header: jws.Header{Alg: "RS256", Typ: "JWT", Kid: key.ID},
		Claims: s.launchClaims(now, nonce, pl),
	}
	env := mutate.Env{Now: now, Issuer: s.cfg.Issuer, ClientID: pl.tool.ClientID}
	return pl.mutation.Build(t, env, mutate.Keys{Platform: key, Foreign: foreignKey})
}

// tokenStep records the ID token Greenroom sent, saying what a check changed.
func tokenStep(now time.Time, pl pendingLaunch, token, redirect string, out url.Values, sent string) events.Step {
	detail := "Signed with RS256. " + sent
	var data map[string]any
	if m := pl.mutation; m != nil {
		detail = fmt.Sprintf("Built for check %s with one change: %s. %s", pl.check, m.Change, sent)
		if pl.check == "" {
			detail = fmt.Sprintf("Signed by Greenroom with the claims changed: %s. %s", m.Change, sent)
		}
		if pl.replayToken != "" {
			detail = fmt.Sprintf("For check %s, this is the ID token from the launch the tool accepted, not a new one: its nonce belongs to that login. %s", pl.check, sent)
		}
		data = map[string]any{"stage": m.Stage, "change": m.Change}
		if pl.check != "" {
			data["check"] = pl.check
		}
	}
	step := events.Step{
		At: now, Name: events.StepIDToken, OK: true, Detail: detail, Data: data,
		Response: &events.Message{Method: http.MethodPost, URL: redirect, Params: shortenToken(out)},
	}
	if h, c, err := jws.Decode(token); err == nil {
		step.Token = &events.Token{Compact: token, Header: h, Claims: c}
	}
	return step
}

// foreign is a key outside every JWKS, for check SEC-01. It is never
// published and signs nothing else, so one per process is enough; making it
// once keeps check runs fast.
var foreign struct {
	once sync.Once
	key  *keys.Key
	err  error
}

// foreignKey returns the foreign key, making it the first time a check needs it.
func foreignKey() (*keys.Key, error) {
	foreign.once.Do(func() { foreign.key, foreign.err = keys.Generate() })
	return foreign.key, foreign.err
}

// authRequest records the tool's authentication request as received.
func authRequest(r *http.Request) *events.Message {
	return &events.Message{Method: r.Method, URL: requestURL(r), Params: r.Form}
}

// requestURL is the URL a request was sent to, without its query.
func requestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + r.URL.Path
}

// shortenToken copies form values with the ID token, or the JWT of a deep
// linking response, shortened, since the step shows the token in full and
// decoded already.
func shortenToken(v url.Values) map[string][]string {
	out := make(map[string][]string, len(v))
	for k, vs := range v {
		if (k == "id_token" || k == "JWT") && len(vs) > 0 {
			out[k] = []string{jws.Short(vs[0])}
			continue
		}
		out[k] = vs
	}
	return out
}

// contextName is the short name of a context for titles.
func contextName(c *scenario.Context) string {
	if c.Label != "" {
		return c.Label
	}
	return c.Title
}

func authRules(p url.Values, pl pendingLaunch) []events.Check {
	t := pl.tool
	scope, rt, rm, prompt := p.Get("scope"), p.Get("response_type"), p.Get("response_mode"), p.Get("prompt")
	cid, ru, lh := p.Get("client_id"), p.Get("redirect_uri"), p.Get("login_hint")
	return []events.Check{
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

// launchClaims builds the ID token for a resource link launch or a deep
// linking request (LCH-03, LCH-05, LCH-06, DL-01).
func (s *Server) launchClaims(now time.Time, nonce string, pl pendingLaunch) map[string]any {
	t, u, c := pl.tool, pl.user, pl.context
	// The roles claim is required and is an array even when empty, never null.
	roles := append(append([]string{}, pl.membership.RoleURIs()...), u.RoleURIs()...)
	claims := map[string]any{
		"iss":   s.cfg.Issuer,
		"aud":   t.ClientID,
		"azp":   t.ClientID,
		"sub":   u.ID,
		"iat":   now.Unix(),
		"exp":   now.Add(idTokenLifetime).Unix(),
		"nonce": nonce,

		claimPrefix + "message_type":    pl.messageType,
		claimPrefix + "version":         "1.3.0",
		claimPrefix + "deployment_id":   pl.deployment,
		claimPrefix + "target_link_uri": pl.targetLinkURI(),
		claimPrefix + "roles":           roles,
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
	if pl.deepLinking() {
		claims[services.ClaimDeepLinkingSettings] = s.deepLinkingSettings(pl)
	} else {
		claims[claimPrefix+"resource_link"] = resourceLink(pl)
	}
	if !u.Private { // a private user's name and email stay with the LMS (NRPS-02)
		claims["name"], claims["given_name"], claims["family_name"], claims["email"] = u.Name, u.GivenName, u.FamilyName, u.Email
	}
	if custom := launchCustom(t, pl.added); len(custom) > 0 {
		claims[claimPrefix+"custom"] = custom
	}
	if ep := s.nrpsEndpoint(t, c); ep != nil {
		claims[nrpsClaim] = ep
	}
	if ep := s.agsEndpoint(t, c, pl.link); ep != nil {
		claims[agsClaim] = ep
	}
	return claims
}

// resourceLink is a launch's resource_link claim: the link's ID and title,
// and the text a tool gave a link it added through deep linking.
func resourceLink(pl pendingLaunch) map[string]any {
	rl := map[string]any{"id": pl.link.ID, "title": pl.link.Title}
	if pl.added != nil && pl.added.Text != "" {
		rl["description"] = pl.added.Text
	}
	return rl
}

// launchCustom is a launch's custom claim: the tool's custom parameters and,
// for a link the tool added through deep linking, the link's own, which win
// (Deep Linking 2.0, section 3.2).
func launchCustom(t *scenario.Tool, added *services.AddedLink) map[string]string {
	custom := maps.Clone(t.Custom)
	if added != nil && len(added.Custom) > 0 {
		if custom == nil {
			custom = make(map[string]string, len(added.Custom))
		}
		maps.Copy(custom, added.Custom)
	}
	return custom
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

func sortedKeys(v url.Values) []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
