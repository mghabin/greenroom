package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP-07: CI drives the server with the MCP SDK's own client, over the
// streamable HTTP transport an agent connects to.
func TestMCPOverHTTP(t *testing.T) {
	keyPath, _ := keyFile(t)
	mcpAddr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errb syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"mcp", "--transport", "http", "--mcp-addr", mcpAddr, "--addr", "127.0.0.1:0", "--key", keyPath}, &out, &errb)
	}()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(errb.String(), "MCP endpoint: "); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no endpoint line; stderr:\n%s", errb.String())
		}
	}

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://" + mcpAddr + "/"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 8 {
		t.Fatalf("tools: %v %+v", err, tools)
	}
	_ = cs.Close()

	// A page that rebinds its own name to 127.0.0.1 still sends its own Host.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+mcpAddr+"/", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "attacker.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("Host attacker.example: status %d, want 403", resp.StatusCode)
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 || out.String() != "" {
			t.Fatalf("exit code %d, stdout %q; stdout must hold only the protocol", code, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("greenroom mcp did not stop")
	}
}

func TestMCPFlags(t *testing.T) {
	if code, _, errb := runCmd("mcp", "--transport", "http", "--mcp-addr", "0.0.0.0:7358"); code != exitUsage || !strings.Contains(errb, "not a loopback address") {
		t.Errorf("0.0.0.0: code %d, stderr %q", code, errb)
	}
	if code, _, errb := runCmd("mcp", "--transport", "websocket"); code != exitUsage || !strings.Contains(errb, "use stdio or http") {
		t.Errorf("websocket: code %d, stderr %q", code, errb)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1:7358": true, "localhost:1": true, "[::1]:7358": true,
		"0.0.0.0:7358": false, "192.168.1.2:7358": false, "example.com:80": false, "127.0.0.1": false, "localhost:x": false,
	} {
		if got := loopback(addr); got != want {
			t.Errorf("loopback(%q) = %v", addr, got)
		}
	}
}
