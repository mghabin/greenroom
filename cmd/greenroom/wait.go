package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"time"
)

// waitForTool waits until the tool accepts TCP connections at its login URL's
// host and port, for at most limit, so that CI can start the tool and Greenroom
// at the same time. It connects to nothing else, and sends nothing (SAFE-03).
// cmd names the command in messages; a line on stderr says what it waits for,
// unless the tool is already up.
func waitForTool(ctx context.Context, cmd, loginURL string, limit time.Duration, stderr io.Writer) error {
	u, err := url.Parse(loginURL)
	if err != nil || u.Hostname() == "" {
		return usage(fmt.Sprintf("%s: cannot wait for %q: it is not a URL.", cmd, loginURL))
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	deadline, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var dialer net.Dialer
	for announced := false; ; announced = true {
		conn, err := dialer.DialContext(deadline, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if !announced {
			fmt.Fprintf(stderr, "Waiting up to %s for the tool at %s.\n", limit, addr)
		}
		select {
		case <-deadline.Done():
			if ctx.Err() != nil {
				return &exitError{exitInterrupted, cmd + ": interrupted while waiting for the tool."}
			}
			return environment(fmt.Sprintf("%s: the tool at %s did not accept connections within %s. Start it before the checks run, or wait longer with --wait.", cmd, addr, limit))
		case <-time.After(200 * time.Millisecond):
		}
	}
}
