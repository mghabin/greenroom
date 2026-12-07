package scenario

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Python tutorial's edits to the starter scenario give a scenario that
// loads, with the actions and the graded link the services checks need.
// The snippets are read from the tutorial itself, so the page cannot drift
// from what greenroom init writes.
func TestPythonTutorialScenario(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "tutorials", "python-tool.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)\n( *)```yaml\n(.*?)\n *```").FindAllStringSubmatch(string(page), -1)
	if len(blocks) != 2 {
		t.Fatalf("the tutorial has %d YAML snippets, want 2: the actions and the links", len(blocks))
	}
	snippet := func(i int) string {
		indent := blocks[i][1]
		lines := strings.Split(blocks[i][2], "\n")
		for j, l := range lines {
			lines[j] = strings.TrimPrefix(l, indent)
		}
		return strings.Join(lines, "\n") + "\n"
	}
	actions, links := snippet(0), snippet(1)

	starter, err := Starter(StarterOptions{
		ToolName:       "python-tool",
		LoginURL:       "http://localhost:3000/login",
		LaunchURL:      "http://localhost:3000/launch",
		DeepLinkingURL: "http://localhost:3000/launch",
		JWKSURL:        "http://localhost:3000/jwks",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(starter)
	// "Add them under the tool, after scopes."
	scopes := regexp.MustCompile(`(?m)^    scopes: .*\n`).FindStringIndex(text)
	if scopes == nil {
		t.Fatalf("the starter has no scopes line:\n%s", text)
	}
	text = text[:scopes[1]] + actions + text[scopes[1]:]
	// "Replace the course's links."
	oldLinks := regexp.MustCompile(`(?m)^    links:\n(      - .*\n)+`)
	if !oldLinks.MatchString(text) {
		t.Fatalf("the starter has no links:\n%s", text)
	}
	text = oldLinks.ReplaceAllLiteralString(text, links)

	s, err := Parse("python-tool.md", []byte(text))
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	tool := s.Tools[0]
	if got := tool.AfterLaunch(); len(got) != 2 || got[0].Request.Path != "/api/roster" || got[1].Request.Path != "/api/grade" {
		t.Errorf("actions: %+v", got)
	}
	if tool.JWKSURL == "" || tool.DeepLinkingURL == "" {
		t.Errorf("tool: %+v", tool)
	}
	if c := s.Contexts[0]; len(c.Links) != 1 || c.Links[0].ScoreMaximum != 10 {
		t.Errorf("links: %+v", c.Links)
	}
}
