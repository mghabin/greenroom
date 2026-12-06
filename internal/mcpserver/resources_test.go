package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/mcpserver"
)

func TestResources(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	list, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		mcpserver.ScenarioURI: "application/yaml",
		mcpserver.SchemaURI:   "application/schema+json",
		mcpserver.ChecksURI:   "text/markdown",
	}
	if len(list.Resources) != len(want) {
		t.Errorf("want %d resources, got %d", len(want), len(list.Resources))
	}
	for _, r := range list.Resources {
		if want[r.URI] != r.MIMEType || r.Title == "" || r.Description == "" {
			t.Errorf("resource %+v", r)
		}
	}
	read := func(uri string) string {
		t.Helper()
		res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
		if len(res.Contents) != 1 || res.Contents[0].URI != uri || res.Contents[0].MIMEType != want[uri] {
			t.Fatalf("%s: contents %+v", uri, res.Contents)
		}
		return res.Contents[0].Text
	}

	// The scenario is a scenario file that loads again, with the defaults filled in.
	text := read(mcpserver.ScenarioURI)
	sc, err := scenario.Parse("the scenario resource", []byte(text))
	if err != nil {
		t.Fatalf("the scenario resource does not load: %v\n%s", err, text)
	}
	if sc.Platform.Name != "MCP School" || len(sc.Tools) != 1 || sc.Tools[0].ClientID != "client-1" || sc.Tools[0].LoginMethod == "" ||
		len(sc.Users) != 2 || len(sc.Memberships) != 2 {
		t.Errorf("the scenario resource lost something:\n%s", text)
	}
	if !strings.HasPrefix(text, "# The scenario Greenroom is running, from ") {
		t.Errorf("the scenario resource does not say where it came from:\n%s", text)
	}

	var schema struct {
		Title      string         `json:"title"`
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal([]byte(read(mcpserver.SchemaURI)), &schema); err != nil || schema.Title != "Greenroom scenario" || schema.Properties["tools"] == nil {
		t.Errorf("the schema resource: %v %+v", err, schema)
	}

	if text := read(mcpserver.ChecksURI); !strings.Contains(text, "# Check reference") || !strings.Contains(text, "\n### SEC-02\n") {
		t.Errorf("the check catalogue resource:\n%.300s", text)
	}

	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "greenroom://nope"}); err == nil {
		t.Error("an unknown resource was read")
	}
}

func TestPrompts(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	list, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*mcp.Prompt{}
	for _, p := range list.Prompts {
		got[p.Name] = p
	}
	if len(got) != 2 || got["verify_launch"] == nil || got["verify_launch"].Title != "Verify my LTI launch" ||
		got["fix_check"] == nil || got["fix_check"].Title != "Fix a failing check" {
		t.Fatalf("prompts: %+v", list.Prompts)
	}

	get := func(name string, args map[string]string) (string, error) {
		t.Helper()
		res, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: name, Arguments: args})
		if err != nil {
			return "", err
		}
		if len(res.Messages) != 1 || res.Messages[0].Role != "user" || res.Description == "" {
			t.Fatalf("%s: %+v", name, res)
		}
		tc, ok := res.Messages[0].Content.(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s: content is %T", name, res.Messages[0].Content)
		}
		return tc.Text, nil
	}

	text, err := get("verify_launch", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`my LTI 1.3 tool "t1"`, "1. Call get_registration.", "2. Call launch.", "call run_checks", "Never make the tool treat Greenroom"} {
		if !strings.Contains(text, want) {
			t.Errorf("verify_launch does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Pass tool") {
		t.Errorf("verify_launch names the tool to pass, though the scenario has one:\n%s", text)
	}

	c, err := checks.Find("SEC-10")
	if err != nil {
		t.Fatal(err)
	}
	text, err = get("fix_check", map[string]string{"check": "sec10"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`check SEC-10, "rejects a replayed nonce", fails against my LTI 1.3 tool "t1"`, "the tool must reject every launch", c.Fix, `checks ["SEC-10"]`, "- Based on: "} {
		if !strings.Contains(text, want) {
			t.Errorf("fix_check does not contain %q:\n%s", want, text)
		}
	}

	for _, tc := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"fix_check", nil, `missing required argument "check"`},
		{"fix_check", map[string]string{"check": ""}, "the check argument is required"},
		{"fix_check", map[string]string{"check": "SEC-99"}, "Did you mean SEC-09?"},
		{"verify_launch", map[string]string{"tool": "nope"}, `the scenario has no tool "nope"`},
	} {
		if _, err := get(tc.name, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %v: want an error containing %q, got %v", tc.name, tc.args, tc.want, err)
		}
	}
}
