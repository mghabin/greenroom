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
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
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

// Tool is one tool's registration with the platform.
type Tool struct {
	ClientID      string
	DeploymentID  string
	LoginURL      string
	TargetLinkURI string
	RedirectURIs  []string
}

// Config configures a Server.
type Config struct {
	// Issuer is the platform's issuer and the base URL of its endpoints.
	Issuer string
	Tool   Tool
	// AllowedHosts are extra Host header values to accept besides loopback names.
	AllowedHosts []string
	Version      string
	Now          func() time.Time
}

// Registration is what a tool needs to know about the platform, and what the platform knows about the tool.
type Registration struct {
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	DeploymentID  string   `json:"deployment_id"`
	AuthURL       string   `json:"auth_url"`
	JWKSURL       string   `json:"jwks_url"`
	StartURL      string   `json:"start_launch_url"`
	ToolLoginURL  string   `json:"tool_login_url"`
	ToolLaunchURL string   `json:"tool_launch_url"`
	RedirectURIs  []string `json:"redirect_uris"`
}

// Server is the platform: it starts launches, answers the tool's authentication
// requests with signed ID tokens, publishes its keys and records every exchange.
type Server struct {
	cfg   Config
	key   *keys.Key
	log   *events.Log
	pages *template.Template
	mux   *http.ServeMux

	mu      sync.Mutex
	pending map[string]pendingLaunch
}

type pendingLaunch struct {
	exchangeID string
	loginHint  string
	created    time.Time
}

// New checks the configuration and builds a Server.
func New(cfg Config, key *keys.Key) (*Server, error) {
	if key == nil {
		return nil, errors.New("a signing key is required")
	}
	if err := absURL("issuer", cfg.Issuer); err != nil {
		return nil, err
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	t := &cfg.Tool
	if err := absURL("tool login URL", t.LoginURL); err != nil {
		return nil, err
	}
	if err := absURL("tool launch URL", t.TargetLinkURI); err != nil {
		return nil, err
	}
	if t.ClientID == "" {
		t.ClientID = "greenroom-tool"
	}
	if t.DeploymentID == "" {
		t.DeploymentID = "1"
	}
	if len(t.RedirectURIs) == 0 {
		t.RedirectURIs = []string{t.TargetLinkURI}
	}
	for _, u := range t.RedirectURIs {
		if err := absURL("redirect URI", u); err != nil {
			return nil, err
		}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	pages, err := template.New("").Funcs(template.FuncMap{
		"json":  prettyJSON,
		"clock": func(t time.Time) string { return t.Format("15:04:05.000") },
	}).ParseFS(webFS, "web/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s := &Server{
		cfg:     cfg,
		key:     key,
		log:     events.NewLog(maxExchanges),
		pages:   pages,
		pending: make(map[string]pendingLaunch),
	}
	s.routes()
	return s, nil
}

// Handler returns the HTTP handler with the Host check and security headers applied.
func (s *Server) Handler() http.Handler {
	return s.hostGuard(securityHeaders(s.mux))
}

// Registration returns the values a tool needs to register with this platform.
func (s *Server) Registration() Registration {
	t := s.cfg.Tool
	return Registration{
		Issuer:        s.cfg.Issuer,
		ClientID:      t.ClientID,
		DeploymentID:  t.DeploymentID,
		AuthURL:       s.cfg.Issuer + "/auth",
		JWKSURL:       s.cfg.Issuer + "/.well-known/jwks.json",
		StartURL:      s.cfg.Issuer + "/launch",
		ToolLoginURL:  t.LoginURL,
		ToolLaunchURL: t.TargetLinkURI,
		RedirectURIs:  append([]string(nil), t.RedirectURIs...),
	}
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
	writeJSON(w, http.StatusOK, s.Registration())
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

func (s *Server) handleInspector(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "inspector.html", struct {
		Version   string
		Reg       Registration
		Exchanges []events.Exchange
	}{s.cfg.Version, s.Registration(), s.log.List()})
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages.ExecuteTemplate(w, name, data); err != nil {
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

// newID returns a random identifier with an optional prefix.
func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail on supported platforms
	if prefix == "" {
		return hex.EncodeToString(b)
	}
	return prefix + "_" + hex.EncodeToString(b)
}
