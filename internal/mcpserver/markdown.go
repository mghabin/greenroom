package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ReferencePath is where the MCP reference page lives in the repository,
// relative to its root.
const ReferencePath = "docs/reference/mcp.md"

// Markdown writes the MCP reference page (USE-05): the instructions, tools,
// resources and prompts exactly as an MCP client lists them, so the page
// cannot drift from the server. go generate writes it, and CI fails when the
// committed page differs.
func Markdown(w io.Writer) error {
	ctx := context.Background()
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := build(handlers{}, "").Connect(ctx, serverT, nil)
	if err != nil {
		return err
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "refdocs", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		return err
	}
	defer func() { _ = cs.Close() }()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	resources, err := cs.ListResources(ctx, nil)
	if err != nil {
		return err
	}
	prompts, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		return err
	}
	slices.SortFunc(tools.Tools, func(a, b *mcp.Tool) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(resources.Resources, func(a, b *mcp.Resource) int { return cmp.Compare(a.URI, b.URI) })
	slices.SortFunc(prompts.Prompts, func(a, b *mcp.Prompt) int { return cmp.Compare(a.Name, b.Name) })

	var b strings.Builder
	b.WriteString("<!-- Generated from internal/mcpserver by go generate. Edit the server, not this page. -->\n\n")
	b.WriteString("# MCP reference\n\n")
	b.WriteString("`greenroom mcp` serves the [Model Context Protocol](https://modelcontextprotocol.io) to AI coding agents. " +
		"To set it up, see [Use Greenroom from an AI coding agent](../how-to/use-with-ai-agents.md).\n\n")
	b.WriteString("Every tool, resource and prompt works through the running platform: an agent can reach only Greenroom and the tools in the scenario, " +
		"and everything Greenroom sends is synthetic.\n\n")
	b.WriteString("## Instructions\n\nThe server gives the agent these instructions when it connects:\n\n")
	for _, line := range strings.Split(cs.InitializeResult().Instructions, "\n") {
		fmt.Fprintf(&b, "> %s\n", line)
	}

	b.WriteString("\n## Tools\n\n")
	b.WriteString("Every tool returns one JSON object, as text and as structured content:\n\n" +
		"- `summary`: one line that says what happened.\n" +
		"- `data`: the result. Lists hold IDs and verdicts; `get_exchange` gives the details.\n" +
		"- `next`: the calls worth making next, such as `explain_check id=SEC-02` after a failed check. Left out when there are none.\n\n" +
		"A tool that cannot do what it was asked returns an error result whose text says why and what to do instead.\n\n")
	b.WriteString("| Tool | Title | Annotations |\n|---|---|---|\n")
	for _, t := range tools.Tools {
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s | %s |\n", t.Name, t.Name, title(t), annotations(t.Annotations))
	}
	for _, t := range tools.Tools {
		fmt.Fprintf(&b, "\n### %s\n\n%s\n\n", t.Name, t.Description)
		if err := writeArguments(&b, t.InputSchema); err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
	}

	b.WriteString("\n## Resources\n\n| URI | Title | Type | Contents |\n|---|---|---|---|\n")
	for _, r := range resources.Resources {
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s |\n", r.URI, r.Title, r.MIMEType, r.Description)
	}

	b.WriteString("\n## Prompts\n")
	for _, p := range prompts.Prompts {
		fmt.Fprintf(&b, "\n### %s\n\n**%s.** %s\n\n", p.Name, p.Title, p.Description)
		b.WriteString("| Argument | Required | Description |\n|---|---|---|\n")
		for _, a := range p.Arguments {
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", a.Name, yesNo(a.Required), a.Description)
		}
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// title is the tool's display title, as the MCP specification orders them.
func title(t *mcp.Tool) string {
	switch {
	case t.Title != "":
		return t.Title
	case t.Annotations != nil && t.Annotations.Title != "":
		return t.Annotations.Title
	}
	return t.Name
}

func annotations(a *mcp.ToolAnnotations) string {
	if a == nil {
		return ""
	}
	var out []string
	if a.ReadOnlyHint {
		out = append(out, "read-only")
	} else if a.DestructiveHint != nil && !*a.DestructiveHint {
		out = append(out, "not destructive")
	}
	if a.OpenWorldHint != nil && !*a.OpenWorldHint {
		out = append(out, "closed-world")
	}
	return strings.Join(out, ", ")
}

// property is the part of a JSON Schema property the page shows.
type property struct {
	Type        any       `json:"type"`
	Description string    `json:"description"`
	Items       *property `json:"items"`
}

type objectSchema struct {
	Properties map[string]property `json:"properties"`
	Required   []string            `json:"required"`
}

// writeArguments writes a tool's input schema as a table: required arguments
// first, then the rest, each in name order.
func writeArguments(b *strings.Builder, schema any) error {
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	var s objectSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if len(s.Properties) == 0 {
		b.WriteString("No arguments.\n")
		return nil
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	slices.SortFunc(names, func(x, y string) int {
		if rx, ry := slices.Contains(s.Required, x), slices.Contains(s.Required, y); rx != ry {
			if rx {
				return -1
			}
			return 1
		}
		return cmp.Compare(x, y)
	})
	b.WriteString("| Argument | Type | Required | Description |\n|---|---|---|---|\n")
	for _, name := range names {
		p := s.Properties[name]
		fmt.Fprintf(b, "| `%s` | %s | %s | %s |\n", name, typeName(p), yesNo(slices.Contains(s.Required, name)), p.Description)
	}
	return nil
}

// typeName names a property's type, leaving out null: a list that may be
// absent is still a list to the agent.
func typeName(p property) string {
	var types []string
	switch t := p.Type.(type) {
	case string:
		types = []string{t}
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				types = append(types, s)
			}
		}
	}
	name := strings.Join(types, " or ")
	if name == "array" && p.Items != nil {
		name = "array of " + typeName(*p.Items)
	}
	return name
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
