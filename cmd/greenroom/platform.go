package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/clock"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/httpserver"
)

// defaultAddr is where Greenroom listens unless told otherwise.
const defaultAddr = "127.0.0.1:7357"

// platformFlags are the flags of the commands that run the platform: the
// scenario, where to listen, and how to sign.
type platformFlags struct {
	scenario string
	login    string
	launch   string
	addr     string
	issuer   string
	hosts    []string
	key      string
	// keyCreated says that the file --key names was not there, so
	// Greenroom made the key and wrote it there. signingKey sets it before
	// it hands over the key.
	keyCreated bool
	clock      string
	seed       string
	verbose    bool
	// tokenLifetime is how long access tokens for the services work (TOK-03).
	tokenLifetime time.Duration
	// tls says whether and how to serve HTTPS (CMP-04).
	tls tlsFlags

	// sc is the scenario prepare loaded, and source where it came from.
	sc     *scenario.Scenario
	source string
}

// register adds the flags to cmd, and has cmd load the scenario before it
// runs, so that the scenario's options apply before anything reads a flag
// (CFG-06). tool says which tool the URL overrides change, such as "the
// first tool's".
func (f *platformFlags) register(cmd *cobra.Command, tool string) {
	cmd.PreRunE = f.prepare
	fs := cmd.Flags()
	fs.StringVar(&f.scenario, "scenario", "", "scenario file (default: the built-in Greenroom Academy demo)")
	fs.StringVar(&f.login, "tool-login-url", "", "override "+tool+" login URL")
	fs.StringVar(&f.launch, "tool-launch-url", "", "override "+tool+" launch URL (target_link_uri)")
	fs.StringVar(&f.addr, "addr", defaultAddr, "address to listen on (loopback by default)")
	fs.StringVar(&f.issuer, "issuer", "", "issuer and base URL (default: the scenario's, else http://localhost:<port>, or https:// with TLS)")
	fs.StringArrayVar(&f.hosts, "allow-host", nil, "an extra Host header value to accept; repeat for more")
	fs.StringVar(&f.key, "key", "", "sign with this RSA private key (PEM) instead of a new in-memory key; made there if the file does not exist")
	fs.StringVar(&f.clock, "clock", "", "freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it")
	fs.StringVar(&f.seed, "seed", "", "make exchange IDs and message hints follow a fixed sequence, for reproducible runs")
	fs.BoolVar(&f.verbose, "verbose", false, "log every request, with tokens in full")
	fs.DurationVar(&f.tokenLifetime, "token-lifetime", services.DefaultTokenLifetime, "how long access tokens for the services work; shorten it, such as to 30s, to test expiry")
	f.tls.register(fs)
}

// signingKey starts loading or generating the signing key and returns a
// function that waits for it. Generating an RSA key is the slowest part of
// start-up, so it runs while the scenario loads and the port opens, and a
// generated key goes on being made while Greenroom serves (see start).
func (f *platformFlags) signingKey() func() (*keys.Key, error) {
	type result struct {
		key *keys.Key
		err error
	}
	c := make(chan result, 1)
	file := f.key
	go func() {
		var r result
		if file != "" {
			r.key, f.keyCreated, r.err = keys.LoadOrCreate(file)
		} else {
			r.key, r.err = keys.Generate()
		}
		c <- r
	}()
	return sync.OnceValues(func() (*keys.Key, error) {
		r := <-c
		return r.key, r.err
	})
}

// prepare loads the scenario, and sets each flag its options name that
// neither a flag nor a GREENROOM_* variable set (CFG-06).
func (f *platformFlags) prepare(cmd *cobra.Command, _ []string) error {
	sc, source, err := f.readScenario()
	if err != nil {
		return err
	}
	if err := applyOptions(cmd, source, sc.Options); err != nil {
		return err
	}
	f.sc, f.source = sc, source
	return nil
}

// loadScenario returns the scenario prepare loaded, with the name to show
// for it.
func (f *platformFlags) loadScenario() (*scenario.Scenario, string, error) {
	if f.sc == nil {
		return f.readScenario()
	}
	return f.sc, f.source, nil
}

// readScenario reads the scenario file, or takes the built-in demo. The
// checks its baseline names must exist (CHK-06).
func (f *platformFlags) readScenario() (*scenario.Scenario, string, error) {
	if f.scenario == "" {
		return scenario.Demo(), scenario.DemoName, nil
	}
	sc, err := scenario.Load(f.scenario, checks.CheckBaseline)
	if err != nil {
		return nil, "", usage(err.Error())
	}
	return sc, f.scenario, nil
}

// override applies --tool-login-url and --tool-launch-url to t, a tool of
// sc, and checks the scenario again.
func (f *platformFlags) override(sc *scenario.Scenario, t *scenario.Tool) error {
	if f.login == "" && f.launch == "" {
		return nil
	}
	if f.login != "" {
		t.LoginURL = f.login
	}
	if f.launch != "" {
		if slices.Equal(t.RedirectURIs, t.DefaultRedirectURIs()) {
			t.RedirectURIs = nil // re-derived from the new launch URL
		}
		t.TargetLinkURI = f.launch
	}
	if err := sc.Validate("command-line flags"); err != nil {
		return usage(err.Error())
	}
	return nil
}

// platform is a Greenroom whose port is open, ready to serve.
type platform struct {
	srv    *httpserver.Server
	hs     *http.Server
	ln     net.Listener
	issuer string
	sc     *scenario.Scenario
	source string
}

// start opens the port and builds the platform for sc. cmd names the
// command in messages, such as "greenroom up".
func (f *platformFlags) start(cmd string, sc *scenario.Scenario, source string, key func() (*keys.Key, error), logger *slog.Logger, stderr io.Writer) (*platform, error) {
	if f.tokenLifetime <= 0 {
		return nil, usage(fmt.Sprintf("%s: --token-lifetime is %s; give a positive duration, such as 1h or 30s.", cmd, f.tokenLifetime))
	}
	cfg := httpserver.Config{Scenario: sc, ScenarioSource: source, AllowedHosts: f.hosts, Version: version, Logger: logger, TokenLifetime: f.tokenLifetime}
	if f.clock != "" {
		at, err := clock.Parse(f.clock)
		if err != nil {
			return nil, usage(fmt.Sprintf("%s: --clock: %v", cmd, err))
		}
		cfg.Now = clock.Frozen(at)
	}
	if f.seed != "" {
		seed, err := strconv.ParseUint(f.seed, 10, 64)
		if err != nil {
			return nil, usage(fmt.Sprintf("%s: --seed: %q is not a whole number from 0 to %d", cmd, f.seed, uint64(math.MaxUint64)))
		}
		cfg.IDs = clock.Seeded(seed)
	}

	ln, err := net.Listen("tcp", f.addr)
	if err != nil {
		hint := "If another Greenroom is running there, stop it, or choose another address with --addr."
		if cmd == "greenroom test" {
			// The address is the one the tool trusts: another one changes
			// the issuer, and the tool rejects every launch.
			hint = "greenroom test starts its own Greenroom at this address, the one your tool trusts. If greenroom up is running there, stop it (Ctrl+C) and run the checks again.\n" +
				"Another --addr also changes the issuer, unless the scenario or --issuer sets it, so your tool would have to trust that issuer too."
		}
		return nil, environment(fmt.Sprintf("%s: cannot listen on %s: %v\n%s", cmd, f.addr, err, hint))
	}
	scheme := "http"
	if f.tls.enabled() {
		scheme = "https"
	}
	cfg.Issuer = f.issuer
	if cfg.Issuer == "" {
		cfg.Issuer = sc.Platform.Issuer
	}
	if cfg.Issuer == "" {
		cfg.Issuer = fmt.Sprintf("%s://localhost:%d", scheme, ln.Addr().(*net.TCPAddr).Port)
	}
	if scheme == "https" && strings.HasPrefix(strings.ToLower(cfg.Issuer), "http://") {
		ln.Close()
		return nil, usage(fmt.Sprintf("%s: the issuer %s starts with http://, but Greenroom serves HTTPS. Make it https://, in --issuer or the scenario's platform.issuer.", cmd, cfg.Issuer))
	}
	if host, _, _ := net.SplitHostPort(f.addr); host != "127.0.0.1" && host != "localhost" && host != "::1" {
		fmt.Fprintf(stderr, "Warning: listening on %s, which other machines may reach. Use synthetic test tools only.\n", f.addr)
	}
	// Certificates are checked against the real time, whatever --clock says.
	f.tls.stderr = stderr
	tlsConfig, roots, err := f.tls.setup(cmd, certHosts(cfg.Issuer, f.hosts), time.Now())
	if err != nil {
		ln.Close()
		return nil, err
	}
	if tlsConfig != nil {
		ln = tls.NewListener(ln, tlsConfig)
	}
	cfg.RootCAs = roots

	var srv *httpserver.Server
	if f.key != "" {
		// A key file is the user's to fix, so a bad one stops Greenroom
		// before it serves.
		k, kerr := key()
		if kerr != nil {
			ln.Close()
			return nil, usage(fmt.Sprintf("%s: %v", cmd, kerr))
		}
		if f.keyCreated {
			fmt.Fprintf(stderr, "Made a signing key and wrote it to %s. Greenroom signs with it on every run that names it, so your tool's cached copy of the key set stays valid. It is a test key: keep it out of version control.\n", f.key)
		}
		srv, err = httpserver.New(cfg, k)
	} else {
		// A new key is made while Greenroom serves; what signs waits for it
		// (PERF-01). Making one fails only if the system's randomness does.
		srv, err = httpserver.NewKeyPending(cfg, key)
		go func() {
			if _, kerr := key(); kerr != nil {
				logger.Error("greenroom cannot make its signing key", "err", kerr)
			}
		}()
	}
	if err != nil {
		ln.Close()
		return nil, usage(fmt.Sprintf("%s: %v", cmd, err))
	}
	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	hs.RegisterOnShutdown(srv.Close) // ends live event streams so shutdown can finish
	return &platform{srv: srv, hs: hs, ln: ln, issuer: strings.TrimRight(cfg.Issuer, "/"), sc: sc, source: source}, nil
}

// serve answers requests until ctx is done, then shuts down; requests in
// flight get five seconds to finish.
func (p *platform) serve(ctx context.Context) error {
	errc := make(chan error, 1)
	go func() { errc <- p.hs.Serve(p.ln) }()
	select {
	case err := <-errc: // Serve stops on its own only when it fails
		p.srv.Close()
		return environment(fmt.Sprintf("greenroom: the server stopped: %v", err))
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.hs.Shutdown(shutdown) // on a timeout, the connections left close with the process
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return environment(fmt.Sprintf("greenroom: the server stopped: %v", err))
	}
	return nil
}

// background serves until the returned function is called, which shuts the
// platform down.
func (p *platform) background() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = p.serve(ctx) // a server that fails on its own shows up as an unreachable platform
		close(done)
	}()
	return func() {
		cancel()
		<-done
	}
}

// printBanner says where Greenroom runs and how to register it in each tool.
func (p *platform) printBanner(w io.Writer) {
	fmt.Fprintf(w, "Greenroom %s is running at %s\n\n", version, p.issuer)
	fmt.Fprintf(w, "  Scenario         %s\n                   %s\n", p.source, p.sc)
	fmt.Fprintf(w, "  Inspector        %s/\n\n", p.issuer)
	for _, r := range p.srv.Registrations() {
		fmt.Fprintf(w, "Register Greenroom in %s with:\n", r.Tool)
		fmt.Fprintf(w, "  Issuer           %s\n", r.Issuer)
		fmt.Fprintf(w, "  Client ID        %s\n", r.ClientID)
		fmt.Fprintf(w, "  Deployment ID    %s\n", strings.Join(r.DeploymentIDs, ", "))
		fmt.Fprintf(w, "  Auth URL         %s\n", r.AuthURL)
		fmt.Fprintf(w, "  Key set URL      %s\n", r.JWKSURL)
		fmt.Fprintf(w, "  Token URL        %s\n", r.TokenURL)
		fmt.Fprintf(w, "  Start a launch   %s\n\n", r.StartURL)
	}
	fmt.Fprintln(w, "Press Ctrl+C to stop.")
}

// readyLine is what "greenroom up --json" prints, on one line, once it serves.
type readyLine struct {
	Version       string                    `json:"version"`
	URL           string                    `json:"url"`
	Inspector     string                    `json:"inspector"`
	Scenario      string                    `json:"scenario"`
	Registrations []httpserver.Registration `json:"registrations"`
}

// printReady prints the ready line.
func (p *platform) printReady(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	err := enc.Encode(readyLine{
		Version:       version,
		URL:           p.issuer,
		Inspector:     p.issuer + "/",
		Scenario:      p.source,
		Registrations: p.srv.Registrations(),
	})
	if err != nil {
		return environment(fmt.Sprintf("greenroom up: cannot write the output: %v", err))
	}
	return nil
}
