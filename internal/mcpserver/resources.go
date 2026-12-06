package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/schema"
)

// The resources an agent or its user can read (MCP-05).
const (
	ScenarioURI = "greenroom://scenario"
	SchemaURI   = "greenroom://scenario/schema"
	ChecksURI   = "greenroom://checks"
)

func addResources(s *mcp.Server, h handlers) {
	s.AddResource(&mcp.Resource{
		URI: ScenarioURI, Name: "scenario", Title: "Active scenario", MIMEType: "application/yaml",
		Description: "The scenario Greenroom is running, as a scenario file: the platform, its tools, courses, users and memberships.",
	}, h.scenarioResource)
	s.AddResource(&mcp.Resource{
		URI: SchemaURI, Name: "scenario-schema", Title: "Scenario JSON Schema", MIMEType: "application/schema+json",
		Description: "The JSON Schema of scenario files: every field, its type and what it means.",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return contents(req, "application/schema+json", schema.JSON), nil
	})
	s.AddResource(&mcp.Resource{
		URI: ChecksURI, Name: "checks", Title: "Check catalogue", MIMEType: "text/markdown",
		Description: "Every check: what it changes in the launch, why it matters, how to fix the tool and the rule it comes from.",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		var b strings.Builder
		if err := checks.Markdown(&b); err != nil {
			return nil, err
		}
		return contents(req, "text/markdown", b.String()), nil
	})
}

func contents(req *mcp.ReadResourceRequest, mime, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: mime, Text: text}}}
}

// scenarioResource writes the scenario as YAML that Greenroom can load again,
// with the defaults filled in and any command-line overrides applied.
func (h handlers) scenarioResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	sc, source := h.srv.Scenario()
	b, err := yaml.MarshalWithOptions(sc, yaml.IndentSequence(true))
	if err != nil {
		return nil, err
	}
	head := fmt.Sprintf("# The scenario Greenroom is running, from %s, with defaults filled in.\n"+
		"# get_registration gives the values the tool must be configured with.\n", source)
	return contents(req, "application/yaml", head+string(b)), nil
}

func addPrompts(s *mcp.Server, h handlers) {
	tool := &mcp.PromptArgument{Name: "tool", Description: "the tool's name in the scenario; may be left out when the scenario has one tool"}
	s.AddPrompt(&mcp.Prompt{
		Name: "verify_launch", Title: "Verify my LTI launch",
		Description: "Check that the tool trusts Greenroom and accepts a valid launch, then run every check and fix what fails.",
		Arguments:   []*mcp.PromptArgument{tool},
	}, h.verifyPrompt)
	s.AddPrompt(&mcp.Prompt{
		Name: "fix_check", Title: "Fix a failing check",
		Description: "Reproduce one failing check, find its cause in the tool's code, fix it and prove the fix.",
		Arguments: []*mcp.PromptArgument{
			{Name: "check", Description: "the failing check's ID, such as SEC-10", Required: true},
			tool,
		},
	}, h.fixPrompt)
}

// promptTool names the tool for a prompt, and says how to pass it to the
// tools when the scenario has more than one.
func (h handlers) promptTool(args map[string]string) (name, pass string, err error) {
	name, err = h.toolName(args["tool"])
	if err != nil {
		return "", "", err
	}
	if len(h.srv.Registrations()) > 1 {
		pass = fmt.Sprintf(" Pass tool %q to launch and run_checks.", name)
	}
	return name, pass, nil
}

func prompt(description, text string) *mcp.GetPromptResult {
	return &mcp.GetPromptResult{
		Description: description,
		Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}},
	}
}

func (h handlers) verifyPrompt(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	tool, pass, err := h.promptTool(req.Params.Arguments)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf(`Verify that my LTI 1.3 tool %q handles launches from an LMS correctly, using Greenroom's MCP tools. Greenroom is a mock LMS, and everything it sends is synthetic.%s

1. Call get_registration. Compare its issuer, client ID, deployment ID, auth URL and key set URL with the tool's configuration in this workspace, and fix any that differ.
2. Call launch. If the verdict is not "accepted", call get_exchange with the exchange ID, find the step that failed, fix its cause in the tool, and launch again.
3. When a launch is accepted, call run_checks. For each failure, call explain_check with its ID and get_exchange with its exchange, fix the cause in the tool's code, and call run_checks with checks set to that ID until it passes. Never make the tool treat Greenroom or a check as a special case.
4. Finish with run_checks over every suite. Tell me what you changed and why, and which checks still fail.`, tool, pass)
	return prompt("Verify the LTI launch of "+tool, text), nil
}

func (h handlers) fixPrompt(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	id := req.Params.Arguments["check"]
	if id == "" {
		return nil, errors.New("the check argument is required: the failing check's ID, such as SEC-10")
	}
	c, err := checks.Find(id)
	if err != nil {
		return nil, err
	}
	tool, pass, err := h.promptTool(req.Params.Arguments)
	if err != nil {
		return nil, err
	}
	must := "accept"
	if c.Negative() {
		must = "reject"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Greenroom's check %s, %q, fails against my LTI 1.3 tool %q. Help me fix the tool.%s\n\n", c.ID, c.Title, tool, pass)
	fmt.Fprintf(&b, "About the check: the tool must %s every launch it makes.\n", must)
	fmt.Fprintf(&b, "- What it does: %s\n- Why it matters: %s\n- How to fix it: %s\n", c.What, c.Why, c.Fix)
	if len(c.Basis) > 0 {
		var rules []string
		for _, bs := range c.Basis {
			rules = append(rules, bs.Title+" ("+bs.URL+")")
		}
		fmt.Fprintf(&b, "- Based on: %s\n", strings.Join(rules, ", "))
	}
	fmt.Fprintf(&b, `
1. Call run_checks with checks ["%[1]s"] to reproduce the failure. Then call get_exchange with the exchange it names, and read what Greenroom sent and how the tool answered.
2. Find the code in this workspace that handles that part of the launch, and fix the cause. Never make the tool treat Greenroom or the check as a special case.
3. Call run_checks with checks ["%[1]s"] until it passes, then run_checks over every suite to make sure nothing else broke. Tell me what you changed and why.`, c.ID)
	return prompt("Fix "+c.ID+": "+c.Title, b.String()), nil
}
