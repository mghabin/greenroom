// Command greenroom runs a mock LMS for testing LTI 1.3 tools.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/httpserver"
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
  greenroom up --tool-login-url URL --tool-launch-url URL [flags]
  greenroom version

Run "greenroom up -h" to see every flag.
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "up":
		return up(ctx, args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "greenroom", version)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "greenroom: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func up(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("greenroom up", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "127.0.0.1:7357", "address to listen on (loopback by default)")
	issuer := fs.String("issuer", "", "issuer and base URL (default http://localhost:<port>)")
	login := fs.String("tool-login-url", "", "the tool's OIDC login initiation URL (required)")
	launch := fs.String("tool-launch-url", "", "the tool's launch URL, sent as target_link_uri (required)")
	clientID := fs.String("client-id", "greenroom-tool", "client ID registered for the tool")
	deployment := fs.String("deployment-id", "1", "deployment ID registered for the tool")
	var redirects, hosts listFlag
	fs.Var(&redirects, "redirect-uri", "a redirect URI the tool may use; repeat for more (default: the launch URL)")
	fs.Var(&hosts, "allow-host", "an extra Host header value to accept; repeat for more")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *login == "" || *launch == "" {
		fmt.Fprintln(stderr, "greenroom up: --tool-login-url and --tool-launch-url are required.")
		fmt.Fprintln(stderr, "Example: greenroom up --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch")
		return 2
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "greenroom up: cannot listen on %s: %v\n", *addr, err)
		return 1
	}
	if *issuer == "" {
		*issuer = fmt.Sprintf("http://localhost:%d", ln.Addr().(*net.TCPAddr).Port)
	}
	if host, _, _ := net.SplitHostPort(*addr); host != "127.0.0.1" && host != "localhost" && host != "::1" {
		fmt.Fprintf(stderr, "Warning: listening on %s, which other machines may reach. Use synthetic test tools only.\n", *addr)
	}

	key, err := keys.Generate()
	if err != nil {
		fmt.Fprintln(stderr, "greenroom up:", err)
		return 1
	}
	srv, err := httpserver.New(httpserver.Config{
		Issuer: *issuer,
		Tool: httpserver.Tool{
			ClientID:      *clientID,
			DeploymentID:  *deployment,
			LoginURL:      *login,
			TargetLinkURI: *launch,
			RedirectURIs:  redirects,
		},
		AllowedHosts: hosts,
		Version:      version,
	}, key)
	if err != nil {
		ln.Close()
		fmt.Fprintln(stderr, "greenroom up:", err)
		return 2
	}

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutdown)
	}()

	r := srv.Registration()
	fmt.Fprintf(stdout, `Greenroom %s is running at %s

  Inspector        %s/
  Start a launch   %s

Register Greenroom in your tool with:
  Issuer           %s
  Client ID        %s
  Deployment ID    %s
  Auth URL         %s
  Key set URL      %s

Press Ctrl+C to stop.
`, version, r.Issuer, r.Issuer, r.StartURL, r.Issuer, r.ClientID, r.DeploymentID, r.AuthURL, r.JWKSURL)

	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "greenroom up:", err)
		return 1
	}
	return 0
}
