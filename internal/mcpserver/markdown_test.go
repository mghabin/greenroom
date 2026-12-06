package mcpserver_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/mcpserver"
)

func TestMarkdown(t *testing.T) {
	var b bytes.Buffer
	if err := mcpserver.Markdown(&b); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	for _, want := range []string{
		"# MCP reference\n",
		"\n> Greenroom is a mock LMS that launches an LTI 1.3 tool",
		"| [`get_registration`](#get_registration) | Get the registration | read-only, closed-world |\n",
		"| [`launch`](#launch) | Launch the tool | not destructive, closed-world |\n",
		"| [`run_checks`](#run_checks) | Run the checks | not destructive, closed-world |\n",
		"\n### get_exchange\n\nOne exchange in full",
		"| `id` | string | yes | the exchange's ID, from launch, run_checks or list_exchanges |\n",
		"| `checks` | array of string | no | check IDs to run, such as SEC-10 |\n",
		"| `limit` | integer | no | the most exchanges to list; default 20, at most 200 |\n",
		"| `strict` | boolean | no | count warnings as failures |\n",
		"| `greenroom://checks` | Check catalogue | `text/markdown` |",
		"| `greenroom://scenario` | Active scenario | `application/yaml` |",
		"\n### fix_check\n\n**Fix a failing check.**",
		"| `check` | yes | the failing check's ID, such as SEC-10 |\n",
		"\n### verify_launch\n\n**Verify my LTI launch.**",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not contain %q", want)
		}
	}
	// Required arguments come first.
	if i, j := strings.Index(page, "| `check` | yes"), strings.Index(page, "| `tool` | no | the tool's name in the scenario"); i < 0 || j < i {
		t.Error("fix_check's required argument is not listed first")
	}
}

// The committed reference page must be what Markdown writes (USE-05). CI's
// normalize step regenerates it; locally, run go generate ./internal/mcpserver.
func TestReferenceIsCurrent(t *testing.T) {
	var b bytes.Buffer
	if err := mcpserver.Markdown(&b); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(mcpserver.ReferencePath)))
	if err != nil {
		t.Fatalf("%v. Run go generate ./internal/mcpserver to write it.", err)
	}
	if !bytes.Equal(got, b.Bytes()) {
		t.Errorf("%s is out of date. Run go generate ./internal/mcpserver.", mcpserver.ReferencePath)
	}
}
