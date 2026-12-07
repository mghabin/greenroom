// Command refdocs writes a generated reference page (USE-05): the check
// reference from the catalogue (CHK-05), the MCP reference from the MCP
// server, or the scenario reference from its JSON Schema. The command
// reference comes from cmd/greenroom's own test, since a command cannot
// import package main. go generate runs it from the package that owns each page; CI's
// normalize step runs go generate and fails on main when a committed page
// differs.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/mcpserver"
	"github.com/mghabin/greenroom/schema"
)

// pages maps each page's name to its writer.
var pages = map[string]func(io.Writer) error{
	"checks":   checks.Markdown,
	"mcp":      mcpserver.Markdown,
	"scenario": schema.Markdown,
}

func main() {
	page := flag.String("page", "", "the page to write: "+strings.Join(names(), " or "))
	out := flag.String("out", "", "file to write")
	flag.Parse()
	if err := write(*page, *out); err != nil {
		fmt.Fprintln(os.Stderr, "refdocs:", err)
		os.Exit(1)
	}
}

func names() []string {
	var out []string
	for name := range pages {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func write(page, path string) error {
	render, ok := pages[page]
	if !ok {
		return fmt.Errorf("-page is %q; use %s", page, strings.Join(names(), " or "))
	}
	if path == "" {
		return errors.New("-out is required")
	}
	var b bytes.Buffer
	if err := render(&b); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}
