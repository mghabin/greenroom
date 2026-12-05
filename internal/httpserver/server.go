// Package httpserver serves Greenroom's platform endpoints and the inspector.
package httpserver

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/clock"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/logging"
)

//go:embed web
var webFS embed.FS

const (
	// pendingTTL is how long a login initiation stays valid.
	pendingTTL = 5 * time.Minute
	// maxPending bounds the number of open login initiations.
	maxPending = 1000
	// maxExchanges is how many exchanges the inspector keeps.
	maxExchanges = 200
)

// Config configures a Server.
type Config struct {
	// Issuer is the platform's issuer and the base URL of its endpoints.
	Issuer string
	// Scenario is the platform, tools, contexts and people to launch with.
	Scenario *scenario.Scenario
	// AllowedHosts are extra Host header values to accept besides loopback names.
	AllowedHosts []string
	Version      string
	Now          func() time.Time
	// OutboundTimeout bounds each request of a headless launch. Zero means 10 seconds (REL-03).
	OutboundTimeout time.Duration
	// AllowLinkLocal lets headless launches connect to link-local and cloud
	// metadata addresses (SAFE-03). Off by default.
	AllowLinkLocal bool
	// IDs makes exchange IDs and message hints. Nil means random; use
	// clock.Seeded for reproducible runs (CFG-05).
	IDs *clock.IDs
	// Logger receives request and launch logs. Nil discards them.
	Logger *slog.Logger
}

// Registration is what a tool needs to know about the platform, and what the platform knows about the tool.
type Registration struct {
	Tool          string   `json:"tool"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	DeploymentIDs []string `json:"deployment_ids"`
	AuthURL       string   `json:"auth_url"`
	JWKSURL       string   `json:"jwks_url"`
	StartURL      string   `json:"start_launch_url"`
	ToolLoginURL  string   `json:"tool_login_url"`
	LoginMethod   string   `json:"tool_login_method"`
	ToolLaunchURL string   `json:"tool_launch_url"`
	RedirectURIs  []string `json:"redirect_uris"`
}

// Server is the platform: it starts launches, answers the tool's authentication
// requests with signed ID tokens, publishes its keys and records every exchange.
type Server struct {
	cfg   Config
	sc    *scenario.Scenario
	key   *keys.Key
	log   *events.Log
	pages *template.Template
	mux   *http.ServeMux

	// origins are the only places headless launches may send requests (SAFE-03).
	origins map[string]bool

	mu      sync.Mutex
	pending map[string]pendingLaunch
}

// New checks the configuration and builds a Server.
func New(cfg Config, key *keys.Key) (*Server, error) {
	if key == nil {
		return nil, errors.New("a signing key is required")
	}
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
	pages, err := template.New("").Funcs(template.FuncMap{
		"json":  prettyJSON,
		"clock": func(t time.Time) string { return t.Format("15:04:05.000") },
		"join":  strings.Join,
	}).ParseFS(webFS, "web/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s := &Server{
		cfg:     cfg,
		sc:      cfg.Scenario,
		key:     key,
		log:     events.NewLog(maxExchanges),
		pages:   pages,
		pending: make(map[string]pendingLaunch),
	}
	s.origins = s.outboundOrigins()
	s.routes()
	return s, nil
}

// Handler returns the HTTP handler with the Host check and security headers applied.
func (s *Server) Handler() http.Handler {
	return s.logRequests(s.hostGuard(securityHeaders(s.mux)))
}

// Close ends the live event streams so an HTTP server shutdown can finish (REL-04).
// Register it with http.Server.RegisterOnShutdown.
func (s *Server) Close() { s.log.Close() }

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

func (s *Server) routes() {
	assets, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err) // the embedded directory always exists
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", s.handleInspector)
	m.HandleFunc("GET /healthz", handleHealth)
	m.HandleFunc("GET /.well-known/jwks.json", s.handleJWKS)
	m.HandleFunc("GET /launch", s.handleLaunch)
	m.HandleFunc("GET /auth", s.handleAuth)
	m.HandleFunc("POST /auth", s.handleAuth)
	m.HandleFunc("GET /api/registration", s.handleRegistration)
	m.HandleFunc("GET /api/exchanges", s.handleExchanges)
	m.HandleFunc("GET /api/exchanges/{id}", s.handleExchange)
	m.HandleFunc("GET /api/events", s.handleEvents)
	m.HandleFunc("POST /api/launches", s.handleRunLaunch)
	m.Handle("GET /assets/", http.FileServerFS(assets))
	s.mux = m
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, keys.Set{Keys: []keys.JWK{s.key.Public()}})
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

// launchButton is one "launch as this person" entry in the inspector.
type launchButton struct {
	Name  string
	Roles []string
	URL   string
}

type launchGroup struct {
	Context scenario.Context
	Members []launchButton
}

func (s *Server) handleInspector(w http.ResponseWriter, _ *http.Request) {
	var groups []launchGroup
	for _, c := range s.sc.Contexts {
		g := launchGroup{Context: c}
		for _, m := range s.sc.MembersOf(c.ID) {
			u, _ := s.sc.User(m.User)
			q := url.Values{"context": {c.ID}, "user": {u.ID}}
			g.Members = append(g.Members, launchButton{Name: u.Name, Roles: m.Roles, URL: "/launch?" + q.Encode()})
		}
		groups = append(groups, g)
	}
	s.render(w, http.StatusOK, "inspector.html", struct {
		Version   string
		Platform  string
		Regs      []Registration
		Launches  []launchGroup
		Exchanges []events.Exchange
	}{s.cfg.Version, s.sc.Platform.Name, s.Registrations(), groups, s.log.List()})
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages.ExecuteTemplate(w, name, data); err != nil {
		s.cfg.Logger.Error("render page", "page", name, "err", err)
		// Headers are already sent; the error is visible as a truncated page.
		_, _ = fmt.Fprintf(w, "\n<!-- template error: %s -->", template.HTMLEscapeString(err.Error()))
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

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("(cannot show: %v)", err)
	}
	return string(b)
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
		s.cfg.Logger.Debug("request", "method", r.Method, "path", r.URL.Path, "query", r.URL.RawQuery,
			"status", sw.status, "ms", float64(time.Since(start).Microseconds())/1000)
	})
}
