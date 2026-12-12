// Package httpserver serves Greenroom's platform endpoints and the inspector.
package httpserver

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"

	"github.com/mghabin/greenroom/internal/core/clock"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
	"github.com/mghabin/greenroom/internal/logging"
)

const (
	// pendingTTL is how long a login initiation stays valid.
	pendingTTL = 5 * time.Minute
	// maxPending bounds the number of open login initiations.
	maxPending = 1000
	// maxExchanges is how many exchanges the event log keeps, the oldest
	// going first. Views copy only what they show (events.Log.Latest), so a
	// full log costs them no more than an empty one; PERF-07 and PERF-08
	// measure search and memory at this size.
	maxExchanges = 10000
)

// Config configures a Server.
type Config struct {
	// Issuer is the platform's issuer and the base URL of its endpoints.
	Issuer string
	// Scenario is the platform, tools, contexts and people to launch with.
	Scenario *scenario.Scenario
	// ScenarioSource names where the scenario came from, such as a file
	// name, for the inspector.
	ScenarioSource string
	// AllowedHosts are extra Host header values to accept besides loopback names.
	AllowedHosts []string
	Version      string
	Now          func() time.Time
	// OutboundTimeout bounds each request of a headless launch. Zero means 10 seconds (REL-03).
	OutboundTimeout time.Duration
	// AllowLinkLocal lets headless launches connect to link-local and cloud
	// metadata addresses (SAFE-03). Off by default.
	AllowLinkLocal bool
	// TokenLifetime is how long access tokens for the services work. Zero
	// means an hour (TOK-03).
	TokenLifetime time.Duration
	// IDs makes exchange IDs and message hints. Nil means random; use
	// clock.Seeded for reproducible runs (CFG-05).
	IDs *clock.IDs
	// Logger receives request and launch logs. Nil discards them.
	Logger *slog.Logger
	// RootCAs are the certificate authorities Greenroom's headless browser
	// trusts for HTTPS: the system's, plus the one that signed Greenroom's
	// own certificate when it serves HTTPS (CMP-04). Nil means the system's.
	RootCAs *x509.CertPool
}

// Registration is what a tool needs to know about the platform, and what the platform knows about the tool.
type Registration struct {
	Tool          string   `json:"tool"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	DeploymentIDs []string `json:"deployment_ids"`
	AuthURL       string   `json:"auth_url"`
	JWKSURL       string   `json:"jwks_url"`
	TokenURL      string   `json:"token_url"`
	StartURL      string   `json:"start_launch_url"`
	ToolLoginURL  string   `json:"tool_login_url"`
	LoginMethod   string   `json:"tool_login_method"`
	ToolLaunchURL string   `json:"tool_launch_url"`
	RedirectURIs  []string `json:"redirect_uris"`
}

// Server is the platform: it starts launches, answers the tool's authentication
// requests with signed ID tokens, publishes its keys and records every exchange.
type Server struct {
	cfg Config
	sc  *scenario.Scenario
	// ring holds the signing keys: the one that signs, and those a rotation
	// replaced, published until they retire (KEY-02). Its first key may still
	// be in the making (NewKeyPending).
	ring   *keys.Ring
	log    *events.Log
	mux    *http.ServeMux
	tokens *services.TokenService
	grades *services.Gradebook
	roster *services.Roster
	// added holds what tools added to contexts through deep linking (DL-03).
	added *services.AddedLinks

	// origins are the only places headless launches may send requests (SAFE-03).
	origins map[string]bool

	mu      sync.Mutex
	pending map[string]pendingLaunch
	// replays hold the inspector's replays that wait for a browser tab to
	// make them, by replay ID (UI-08).
	replays map[string]pendingReplay
	// awaiting holds the deep linking requests whose return URLs wait for
	// the tool's response, by return ID (DL-02).
	awaiting map[string]awaitedResponse
	// checking holds the check whose launch runs against each tool, by tool
	// name: the service calls the tool makes meanwhile carry the check's ID
	// in their titles, and are answered under its condition.
	checking map[string]running
	// tests is what the inspector's Tests section runs and shows (UI-02).
	tests testState

	// ctx ends with Close, and with it any run of the checks started from the inspector.
	ctx    context.Context
	cancel context.CancelFunc
}

// New checks the configuration and builds a Server that signs with key.
func New(cfg Config, key *keys.Key) (*Server, error) {
	if key == nil {
		return nil, errors.New("a signing key is required")
	}
	return newServer(cfg, func() (*keys.Key, error) { return key, nil })
}

// NewKeyPending builds a Server whose signing key is still being made, as a
// new RSA key is for up to a few hundred milliseconds. It serves at once,
// and whatever signs with the key or publishes it waits for it (PERF-01).
// key must give the same answer every time, as one made with
// sync.OnceValues does.
func NewKeyPending(cfg Config, key func() (*keys.Key, error)) (*Server, error) {
	if key == nil {
		return nil, errors.New("a signing key is required")
	}
	return newServer(cfg, key)
}

func newServer(cfg Config, key func() (*keys.Key, error)) (*Server, error) {
	if cfg.Scenario == nil {
		return nil, errors.New("a scenario is required")
	}
	if err := cfg.Scenario.Validate("scenario"); err != nil {
		return nil, err
	}
	if err := absURL("issuer", cfg.Issuer); err != nil {
		return nil, err
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.IDs == nil {
		cfg.IDs = &clock.IDs{}
	}
	if cfg.Logger == nil {
		cfg.Logger = logging.Discard()
	}
	if cfg.ScenarioSource == "" {
		cfg.ScenarioSource = "(set in code)"
	}
	s := &Server{
		cfg:      cfg,
		sc:       cfg.Scenario,
		ring:     keys.NewRing(key),
		log:      events.NewLog(maxExchanges),
		pending:  make(map[string]pendingLaunch),
		replays:  make(map[string]pendingReplay),
		awaiting: make(map[string]awaitedResponse),
		checking: make(map[string]running),
		added:    services.NewAddedLinks(),
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.origins = s.outboundOrigins()
	tokens, err := s.newTokenService()
	if err != nil {
		return nil, err
	}
	s.tokens = tokens
	s.grades = services.NewGradebook(s.sc, s.cfg.Issuer+agsPath, s.added)
	s.roster = services.NewRoster(s.sc, s.cfg.Issuer+nrpsPath)
	s.routes()
	return s, nil
}

// Handler returns the HTTP handler with the Host check and security headers applied.
func (s *Server) Handler() http.Handler {
	return s.logRequests(s.hostGuard(securityHeaders(s.mux)))
}

// Close ends the live event streams so an HTTP server shutdown can finish (REL-04).
// Register it with http.Server.RegisterOnShutdown.
func (s *Server) Close() {
	s.cancel()
	s.log.Close()
}

// Registrations returns, for each tool, the values it needs to register with this platform.
func (s *Server) Registrations() []Registration {
	out := make([]Registration, 0, len(s.sc.Tools))
	for _, t := range s.sc.Tools {
		out = append(out, Registration{
			Tool:          t.Name,
			Issuer:        s.cfg.Issuer,
			ClientID:      t.ClientID,
			DeploymentIDs: append([]string(nil), t.Deployments...),
			AuthURL:       s.cfg.Issuer + "/auth",
			JWKSURL:       s.cfg.Issuer + "/.well-known/jwks.json",
			TokenURL:      s.cfg.Issuer + tokenPath,
			StartURL:      s.cfg.Issuer + "/launch?tool=" + url.QueryEscape(t.Name),
			ToolLoginURL:  t.LoginURL,
			LoginMethod:   t.LoginMethod,
			ToolLaunchURL: t.TargetLinkURI,
			RedirectURIs:  append([]string(nil), t.RedirectURIs...),
		})
	}
	return out
}

// Exchanges returns the recorded exchanges, newest first.
func (s *Server) Exchanges() []events.Exchange { return s.log.List() }

// LatestExchanges returns up to n recorded exchanges, newest first, only
// those with a failed step if failuresOnly, with how many exchanges the log
// holds and how many of them failed. It copies only what it returns.
func (s *Server) LatestExchanges(n int, failuresOnly bool) (list []events.Exchange, total, failed int) {
	s.log.Scan(func(e *events.Exchange) bool {
		total++
		if !e.OK() {
			failed++
		}
		return true
	})
	var match func(*events.Exchange) bool
	if failuresOnly {
		match = func(e *events.Exchange) bool { return !e.OK() }
	}
	return s.log.Latest(n, match), total, failed
}

// Exchange returns one recorded exchange by its ID.
func (s *Server) Exchange(id string) (events.Exchange, bool) { return s.log.Get(id) }

// Scenario returns the scenario the platform runs and where it came from: a
// file path, or a description such as the built-in demo's. Callers must not
// change it.
func (s *Server) Scenario() (sc *scenario.Scenario, source string) { return s.sc, s.cfg.ScenarioSource }

func (s *Server) routes() {
	m := http.NewServeMux()
	// Platform endpoints.
	m.HandleFunc("GET /healthz", handleHealth)
	m.HandleFunc("GET /.well-known/jwks.json", s.handleJWKS)
	m.HandleFunc("GET /launch", s.handleLaunch)
	m.HandleFunc("GET /auth", s.handleAuth)
	m.HandleFunc("POST /auth", s.handleAuth) // the tool's form post: cross-site by design
	m.HandleFunc("POST "+tokenPath, s.handleToken)
	m.HandleFunc("POST "+deepLinkingPath+"/{id}", s.handleDeepLinkingResponse) // the tool's form post: cross-site by design
	s.agsRoutes(m)
	m.HandleFunc("GET "+nrpsPath+"/{context}/memberships", s.handleMemberships)
	m.HandleFunc(nrpsPath+"/", s.unknownService(kindNRPS))
	// JSON API.
	m.HandleFunc("GET /api/registration", s.handleRegistration)
	m.HandleFunc("GET /api/exchanges", s.handleExchanges)
	m.HandleFunc("GET /api/exchanges/{id}", s.handleExchange)
	m.HandleFunc("GET /api/events", s.handleEvents)
	m.HandleFunc("POST /api/launches", s.handleRunLaunch)
	m.HandleFunc("POST /api/keys/rotate", s.handleRotateAPI)
	// Inspector (UI-06: every view has a stable URL).
	m.HandleFunc("GET /{$}", s.handleHome)
	m.HandleFunc("GET /exchanges/{id}", s.handleExchangePage)
	m.HandleFunc("GET /services", s.handleServices)
	m.HandleFunc("GET /fragments/services", s.handleServicesActivity)
	m.HandleFunc("GET /roster", s.handleRosterIndex)
	m.HandleFunc("GET /roster/{context}", s.handleRoster)
	m.HandleFunc("GET /gradebook", s.handleGradebookIndex)
	m.HandleFunc("GET /gradebook/{context}", s.handleGradebook)
	m.HandleFunc("GET /keys", s.handleKeys)
	m.HandleFunc("GET /scenario", s.handleScenario)
	m.HandleFunc("GET /fragments/timeline", s.handleTimeline)
	m.HandleFunc("GET /fragments/last-exchange", s.handleLastExchange)
	// State-changing inspector actions accept only same-origin requests.
	m.Handle("POST /launches/run", http.NewCrossOriginProtection().Handler(http.HandlerFunc(s.handleRunFromInspector)))
	m.Handle("POST /exchanges/{id}/replay", http.NewCrossOriginProtection().Handler(http.HandlerFunc(s.handleReplay)))
	m.HandleFunc("GET /tests", s.handleTests)
	m.HandleFunc("GET /tests/report", s.handleTestsReport)
	m.HandleFunc("GET /tests/{id}", s.handleTestCheck)
	m.HandleFunc("GET /fragments/tests", s.handleTestsFragment)
	m.HandleFunc("GET /fragments/tests/{id}", s.handleTestCheckFragment)
	m.Handle("POST /tests/run", http.NewCrossOriginProtection().Handler(http.HandlerFunc(s.handleRunTests)))
	m.Handle("POST /keys/rotate", http.NewCrossOriginProtection().Handler(http.HandlerFunc(s.handleRotateFromInspector)))
	m.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(inspector.Assets())))
	s.mux = m
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// handleJWKS publishes the key that signs and those retiring after a
// rotation (KEY-01, KEY-02).
func (s *Server) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	set, err := s.keySet()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Greenroom could not make its signing key: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) handleRegistration(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Registrations())
}

func (s *Server) handleExchanges(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.log.List())
}

func (s *Server) handleExchange(w http.ResponseWriter, r *http.Request) {
	e, ok := s.log.Get(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no exchange with that ID"})
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// newAgent is a headless browser for one launch, check or fetch, with the
// outbound rules every one of them follows (SAFE-03). bodyLimit is the most
// of each response it reads; zero means the agent's default.
func (s *Server) newAgent(bodyLimit int64) *launch.Agent {
	return launch.NewAgent(launch.Options{
		Allow:          s.allowOutbound,
		Timeout:        s.cfg.OutboundTimeout,
		AllowLinkLocal: s.cfg.AllowLinkLocal,
		Now:            s.cfg.Now,
		BodyLimit:      bodyLimit,
		RootCAs:        s.cfg.RootCAs,
	})
}

// render writes a templ component as an HTML response.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil && !errors.Is(err, context.Canceled) {
		// Headers are already sent; the page is cut short and the log says why.
		s.cfg.Logger.Error("render page", "path", logging.Line(r.URL.Path), "err", err)
	}
}

// hostGuard rejects requests whose Host header is not a loopback name, the
// issuer's host or an explicitly allowed host (SAFE-02, DNS rebinding).
func (s *Server) hostGuard(next http.Handler) http.Handler {
	allowed := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	for _, h := range s.cfg.AllowedHosts {
		allowed[strings.ToLower(hostOnly(h))] = true
	}
	if u, err := url.Parse(s.cfg.Issuer); err == nil {
		allowed[strings.ToLower(u.Hostname())] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[strings.ToLower(hostOnly(r.Host))] {
			http.Error(w, "Greenroom refused this request: Host "+strconv.Quote(r.Host)+
				" is not allowed. Use localhost, or start Greenroom with --allow-host.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy",
			"default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

func absURL(what, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s %q must be an absolute http or https URL", what, raw)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// cspNonce returns a fresh nonce for a Content-Security-Policy. It is always
// random, even with a seed: it protects the page, it is not part of a message.
func cspNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail on supported platforms
	return hex.EncodeToString(b)
}

// statusWriter records the status code for the request log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer (flushing, deadlines).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs every request at debug level. Query strings can carry
// tokens; the logger's redaction shortens them (SAFE-09).
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		s.cfg.Logger.Debug("request", "method", logging.Line(r.Method), "path", logging.Line(r.URL.Path), "query", logging.Line(r.URL.RawQuery),
			"status", sw.status, "ms", float64(time.Since(start).Microseconds())/1000)
	})
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("(cannot show: %v)", err)
	}
	return string(b)
}
