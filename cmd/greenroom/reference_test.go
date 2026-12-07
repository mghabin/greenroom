package main

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateReference = flag.Bool("update-reference", false, "rewrite "+referencePath+" (go generate ./cmd/greenroom does)")

// The committed command reference is what the command tree renders
// (USE-05). go generate ./cmd/greenroom rewrites it.
func TestCommandReference(t *testing.T) {
	// --github defaults to on inside GitHub Actions; the page shows the
	// default everywhere else.
	t.Setenv("GITHUB_ACTIONS", "")
	var b bytes.Buffer
	if err := commandsMarkdown(newRoot(&app{stdout: io.Discard, stderr: io.Discard}), &b); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", filepath.FromSlash(referencePath))
	if *updateReference {
		// go generate only writes the page; the ordinary test run checks
		// it, where CI reports a failure.
		if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	page := b.String()
	for _, want := range []string{
		"\n## greenroom up\n", "\n## greenroom test\n", "\n## greenroom doctor\n", "\n## greenroom mcp\n",
		"| `--addr` | `127.0.0.1:7357` | `GREENROOM_ADDR` |",
		"| `--json` | `false` | `GREENROOM_JSON` |",
		"| `--github` | `false` | `GREENROOM_GITHUB` |",
		"| `--allow-host` | none | `GREENROOM_ALLOW_HOST` |",
		"for up, test, doctor and mcp, the scenario's `options`",
		"\n```sh\n# Every check, against the tool in your scenario\ngreenroom test --scenario greenroom.yaml\n",
		"| 130 | Stopped with Ctrl+C. |",
		"http://localhost:\\<port>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the command reference lacks %q", want)
		}
	}
	// Help, the version flag, and the hidden version and completion
	// commands are not options or one of the six commands (CLI-01), as in
	// --help.
	for _, unwanted := range []string{"| `--help`", "| `--version`", "GREENROOM_HELP", "## greenroom completion", "## greenroom version"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the command reference has %q", unwanted)
		}
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v. Run go generate ./cmd/greenroom to write it.", err)
	}
	if !bytes.Equal(got, b.Bytes()) {
		t.Errorf("%s is out of date. Run go generate ./cmd/greenroom.", referencePath)
	}
}

func TestReferenceText(t *testing.T) {
	if got := paragraphs("one\ntwo\n\nthree  four\n"); got != "one two\n\nthree four" {
		t.Errorf("paragraphs = %q", got)
	}
	if got := dedent("  a\n\n  b\n"); got != "a\n\nb" {
		t.Errorf("dedent = %q", got)
	}
	if got := cell("a|b\nc"); got != `a\|b c` {
		t.Errorf("cell = %q", got)
	}
	if got := sentenceCase("serve it (default: no)"); got != "Serve it (default: no)." {
		t.Errorf("sentenceCase = %q", got)
	}
	if got := prose("a <b> *c* `<d>`"); got != "a \\<b> \\*c\\* `<d>`" {
		t.Errorf("prose = %q", got)
	}
	if got := anchor("greenroom up"); got != "greenroom-up" {
		t.Errorf("anchor = %q", got)
	}
}
