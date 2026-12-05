// Command greenroom runs a mock LMS for testing LTI 1.3 tools.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mghabin/greenroom/internal/core/clock"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/logging"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

const usage = `Greenroom: a mock LMS for testing LTI 1.3 tools.

Usage:
  greenroom up [--scenario FILE] [flags]   start the platform and the inspector
  greenroom init --login-url URL --launch-url URL [flags]
                                           write a starter scenario for your tool
  greenroom version

With no scenario, "greenroom up" starts the built-in demo, Greenroom Academy.
Run "greenroom <command> -h" to see every flag.
`

// Exit codes.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2 // bad flags or an invalid scenario (CFG-01)
)

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "up":
		return up(ctx, args[1:], stdout, stderr)
	case "init":
		return initCmd(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "greenroom", version)
		return exitOK
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "greenroom: unknown command %q\n\n%s", args[0], usage)
		return exitUsage
	}
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func parse(fs *flag.FlagSet, args []string) (done bool, code int) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, exitOK
		}
		return true, exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "%s: unexpected argument %q\n", fs.Name(), fs.Arg(0))
		return true, exitUsage
	}
	return false, 0
}

func up(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("greenroom up", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("scenario", "", "scenario file (default: the built-in Greenroom Academy demo)")
	addr := fs.String("addr", "127.0.0.1:7357", "address to listen on (loopback by default)")
	issuer := fs.String("issuer", "", "issuer and base URL (default: the scenario's, else http://localhost:<port>)")
	login := fs.String("tool-login-url", "", "override the first tool's login URL")
	launch := fs.String("tool-launch-url", "", "override the first tool's launch URL (target_link_uri)")
	var hosts listFlag
	fs.Var(&hosts, "allow-host", "an extra Host header value to accept; repeat for more")
	keyFile := fs.String("key", "", "sign with this RSA private key (PEM) instead of a new in-memory key")
	clockFlag := fs.String("clock", "", "freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it")
	seedFlag := fs.String("seed", "", "make exchange IDs and message hints follow a fixed sequence, for reproducible runs")
	verbose := fs.Bool("verbose", false, "log every request, with tokens in full")
	if done, code := parse(fs, args); done {
		return code
	}
	logger := logging.New(stderr, *verbose)

	// Generating an RSA key is the slowest part of start-up, so it runs while
	// the scenario loads and the port opens.
	type keyResult struct {
		key *keys.Key
		err error
	}
	keyc := make(chan keyResult, 1)
	go func() {
		if *keyFile != "" {
			k, err := keys.Load(*keyFile)
			keyc <- keyResult{k, err}
			return
		}
		k, err := keys.Generate()
		keyc <- keyResult{k, err}
	}()

	cfg := httpserver.Config{AllowedHosts: hosts, Version: version, Logger: logger}
	if *clockFlag != "" {
		at, err := clock.Parse(*clockFlag)
		if err != nil {
			fmt.Fprintln(stderr, "greenroom up: --clock:", err)
			return exitUsage
		}
		cfg.Now = clock.Frozen(at)
	}
	if *seedFlag != "" {
		seed, err := strconv.ParseUint(*seedFlag, 10, 64)
		if err != nil {
			fmt.Fprintf(stderr, "greenroom up: --seed: %q is not a whole number from 0 to %d\n", *seedFlag, uint64(math.MaxUint64))
			return exitUsage
		}
		cfg.IDs = clock.Seeded(seed)
	}

	var sc *scenario.Scenario
	name := scenario.DemoName
	if *file == "" {
		sc = scenario.Demo()
	} else {
		var err error
		if sc, err = scenario.Load(*file); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
		name = *file
	}
	if *login != "" || *launch != "" {
		t := &sc.Tools[0]
		if *login != "" {
			t.LoginURL = *login
		}
		if *launch != "" {
			if len(t.RedirectURIs) == 1 && t.RedirectURIs[0] == t.TargetLinkURI {
				t.RedirectURIs = nil // re-derived from the new launch URL
			}
			t.TargetLinkURI = *launch
		}
		if err := sc.Validate("command-line flags"); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "greenroom up: cannot listen on %s: %v\n", *addr, err)
		return exitFailed
	}
	if *issuer == "" {
		*issuer = sc.Platform.Issuer
	}
	if *issuer == "" {
		*issuer = fmt.Sprintf("http://localhost:%d", ln.Addr().(*net.TCPAddr).Port)
	}
	if host, _, _ := net.SplitHostPort(*addr); host != "127.0.0.1" && host != "localhost" && host != "::1" {
		fmt.Fprintf(stderr, "Warning: listening on %s, which other machines may reach. Use synthetic test tools only.\n", *addr)
	}

	kr := <-keyc
	if kr.err != nil {
		ln.Close()
		fmt.Fprintln(stderr, "greenroom up:", kr.err)
		if *keyFile != "" {
			return exitUsage
		}
		return exitFailed
	}
	cfg.Issuer, cfg.Scenario, cfg.ScenarioSource = *issuer, sc, name
	srv, err := httpserver.New(cfg, kr.key)
	if err != nil {
		ln.Close()
		fmt.Fprintln(stderr, "greenroom up:", err)
		return exitUsage
	}
	defer srv.Close()

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	hs.RegisterOnShutdown(srv.Close) // ends live event streams so shutdown can finish
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutdown)
	}()

	regs := srv.Registrations()
	fmt.Fprintf(stdout, "Greenroom %s is running at %s\n\n", version, *issuer)
	fmt.Fprintf(stdout, "  Scenario         %s\n                   %s\n", name, sc)
	fmt.Fprintf(stdout, "  Inspector        %s/\n\n", *issuer)
	for _, r := range regs {
		fmt.Fprintf(stdout, "Register Greenroom in %s with:\n", r.Tool)
		fmt.Fprintf(stdout, "  Issuer           %s\n", r.Issuer)
		fmt.Fprintf(stdout, "  Client ID        %s\n", r.ClientID)
		fmt.Fprintf(stdout, "  Deployment ID    %s\n", strings.Join(r.DeploymentIDs, ", "))
		fmt.Fprintf(stdout, "  Auth URL         %s\n", r.AuthURL)
		fmt.Fprintf(stdout, "  Key set URL      %s\n", r.JWKSURL)
		fmt.Fprintf(stdout, "  Start a launch   %s\n\n", r.StartURL)
	}
	fmt.Fprintln(stdout, "Press Ctrl+C to stop.")

	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "greenroom up:", err)
		return exitFailed
	}
	return exitOK
}

func initCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("greenroom init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o scenario.StarterOptions
	fs.StringVar(&o.ToolName, "name", "my-tool", "tool name, also the default client ID")
	fs.StringVar(&o.LoginURL, "login-url", "", "your tool's OIDC login initiation URL (required)")
	fs.StringVar(&o.LaunchURL, "launch-url", "", "your tool's launch URL (required)")
	fs.StringVar(&o.DeepLinkingURL, "deep-linking-url", "", "your tool's deep linking URL")
	fs.StringVar(&o.JWKSURL, "jwks-url", "", "your tool's public key set URL")
	fs.StringVar(&o.AcceptedText, "accepted-text", "", "text your tool shows only after a successful launch")
	out := fs.String("out", "greenroom.yaml", "file to write, or - for standard output")
	force := fs.Bool("force", false, "overwrite the file if it exists")
	if done, code := parse(fs, args); done {
		return code
	}
	if o.LoginURL == "" || o.LaunchURL == "" {
		fmt.Fprintln(stderr, "greenroom init: --login-url and --launch-url are required.")
		fmt.Fprintln(stderr, "Example: greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch")
		return exitUsage
	}
	data, err := scenario.Starter(o)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if *out == "-" {
		_, _ = stdout.Write(data)
		return exitOK
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if *force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(*out, flags, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintf(stderr, "greenroom init: %s already exists. Use --force to overwrite it, or --out to pick another file.\n", *out)
			return exitUsage
		}
		fmt.Fprintln(stderr, "greenroom init:", err)
		return exitFailed
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		fmt.Fprintln(stderr, "greenroom init:", err)
		return exitFailed
	}
	if err := f.Close(); err != nil {
		fmt.Fprintln(stderr, "greenroom init:", err)
		return exitFailed
	}
	fmt.Fprintf(stdout, "Wrote %s. Start Greenroom with:\n\n  greenroom up --scenario %s\n", *out, *out)
	return exitOK
}
