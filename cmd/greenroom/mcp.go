package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/logging"
	"github.com/mghabin/greenroom/internal/mcpserver"
)

type mcpFlags struct {
	platform  platformFlags
	transport string
	mcpAddr   string
}

func newMCPCmd(a *app) *cobra.Command {
	var f mcpFlags
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve Greenroom to AI coding agents over MCP",
		Long: `Start the platform, and serve the Model Context Protocol so that an AI coding
agent can read the registration, launch your tool, read every exchange, run the
checks and read how to fix them. The inspector runs too, so you can watch.

By default MCP runs over standard input and output, the way agents start a
server: standard output carries only the protocol, and logs go to standard
error. With --transport http, it serves on a loopback address instead.

An agent can reach only Greenroom and the tools in the scenario.`,
		Example: `  # In your agent's MCP configuration: the command and its arguments
  greenroom mcp --scenario greenroom.yaml

  # Over HTTP, for agents that connect to a URL
  greenroom mcp --scenario greenroom.yaml --transport http --mcp-addr 127.0.0.1:7358`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runMCP(cmd.Context(), a, &f) },
	}
	fs := cmd.Flags()
	fs.SortFlags = false
	fs.StringVar(&f.transport, "transport", "stdio", "stdio, or http for streamable HTTP on --mcp-addr")
	fs.StringVar(&f.mcpAddr, "mcp-addr", "127.0.0.1:7358", "loopback address for --transport http")
	f.platform.register(cmd, "the first tool's")
	return cmd
}

func runMCP(ctx context.Context, a *app, f *mcpFlags) error {
	if f.transport != "stdio" && f.transport != "http" {
		return usage(fmt.Sprintf("greenroom mcp: --transport is %q; use stdio or http.", f.transport))
	}
	if f.transport == "http" && !loopback(f.mcpAddr) {
		return usage(fmt.Sprintf("greenroom mcp: --mcp-addr %s is not a loopback address. MCP serves only this machine: use 127.0.0.1 or localhost (MCP-06).", f.mcpAddr))
	}
	key := f.platform.signingKey()
	sc, source, err := f.platform.loadScenario()
	if err != nil {
		return err
	}
	if err := f.platform.override(sc, &sc.Tools[0]); err != nil {
		return err
	}
	// Standard output belongs to the protocol, so logs always go to standard error.
	p, err := f.platform.start("greenroom mcp", sc, source, key, logging.New(a.stderr, f.platform.verbose), a.stderr)
	if err != nil {
		return err
	}
	stop := p.background()
	defer stop()
	server := mcpserver.New(p.srv, version)
	fmt.Fprintf(a.stderr, "Greenroom %s: MCP over %s; platform and inspector at %s\n", version, f.transport, p.issuer)

	if f.transport == "stdio" {
		if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
			return environment("greenroom mcp: " + err.Error())
		}
		return nil
	}
	return serveMCPHTTP(ctx, server, f.mcpAddr, a)
}

// serveMCPHTTP serves streamable HTTP, statelessly, on a loopback address,
// and answers only requests whose Host is a loopback name, against DNS
// rebinding (MCP-06).
func serveMCPHTTP(ctx context.Context, server *mcp.Server, addr string, a *app) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return environment(fmt.Sprintf("greenroom mcp: cannot listen on %s: %v", addr, err))
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	hs := &http.Server{
		Handler:           loopbackHosts(handler),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logging.New(a.stderr, false).Handler(), slog.LevelWarn),
	}
	fmt.Fprintf(a.stderr, "MCP endpoint: http://%s/\n", ln.Addr())
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		return environment("greenroom mcp: " + err.Error())
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(shutdown)
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return environment("greenroom mcp: " + err.Error())
	}
	return nil
}

// loopback reports whether addr is a loopback host and a port.
func loopback(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if _, err := strconv.Atoi(port); err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackHosts refuses requests whose Host header is not a loopback name,
// so that a web page cannot reach the server through DNS rebinding.
func loopbackHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "Greenroom's MCP server answers only requests to localhost.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
