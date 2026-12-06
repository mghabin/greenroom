package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func exitCode(err error) int {
	var e *exitError
	if errors.As(err, &e) {
		return e.code
	}
	return -1
}

func TestWaitForTool(t *testing.T) {
	ctx := context.Background()

	// Up already: no message.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var out bytes.Buffer
	if err := waitForTool(ctx, "greenroom test", "http://"+ln.Addr().String()+"/login", time.Second, &out); err != nil || out.Len() != 0 {
		t.Errorf("a listening tool: %v, %q", err, out.String())
	}

	// Starts while Greenroom waits.
	addr := freeAddr(t)
	started := make(chan net.Listener, 1)
	go func() {
		time.Sleep(400 * time.Millisecond)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			started <- nil
			return
		}
		started <- l
	}()
	var waited syncBuffer
	err = waitForTool(ctx, "greenroom test", "http://"+addr+"/login", 10*time.Second, &waited)
	if l := <-started; l != nil {
		_ = l.Close()
	} else {
		t.Skip("the port was taken before the tool could start")
	}
	if err != nil || waited.String() != "Waiting up to 10s for the tool at "+addr+".\n" {
		t.Errorf("a tool that starts late: %v, %q", err, waited.String())
	}

	// Never starts.
	down := freeAddr(t)
	err = waitForTool(ctx, "greenroom test", "http://"+down+"/login", 300*time.Millisecond, &bytes.Buffer{})
	if exitCode(err) != exitEnvironment || !strings.Contains(err.Error(), "the tool at "+down+" did not accept connections within 300ms") {
		t.Errorf("a tool that never starts: %v", err)
	}

	// Interrupted.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := waitForTool(cancelled, "greenroom test", "http://"+down+"/login", time.Minute, &bytes.Buffer{}); exitCode(err) != exitInterrupted {
		t.Errorf("an interrupted wait: %v", err)
	}

	// The default port of the scheme.
	var https bytes.Buffer
	if err := waitForTool(cancelled, "greenroom test", "https://localhost/login", time.Minute, &https); exitCode(err) != exitInterrupted ||
		https.String() != "Waiting up to 1m0s for the tool at localhost:443.\n" {
		t.Errorf("a URL with no port: %v, %q", err, https.String())
	}
	if err := waitForTool(ctx, "greenroom test", "nope", time.Second, &bytes.Buffer{}); exitCode(err) != exitUsage {
		t.Errorf("not a URL: %v", err)
	}
}

func TestTestWaits(t *testing.T) {
	e := startTool(t)
	code, out, errb := e.test("--check", "CORE-01", "--wait", "5s")
	if code != exitOK || strings.Contains(errb, "Waiting") {
		t.Errorf("a running tool: code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}

	key, _ := keyFile(t)
	down := "http://localhost:" + strings.Split(freeAddr(t), ":")[1] // nothing listens there
	code, out, errb = runCmd("test", "--scenario", writeScenario(t, down), "--addr", freeAddr(t), "--key", key, "--wait", "300ms")
	if code != exitEnvironment || !strings.Contains(errb, "did not accept connections within 300ms. Start it before the checks run, or wait longer with --wait.") || out != "" {
		t.Errorf("a tool that never starts: code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
}
