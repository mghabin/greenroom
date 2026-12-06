// Command checkdocs writes the check reference page from the catalogue
// (CHK-05). go generate runs it from internal/core/checks; CI's normalize
// step runs go generate and fails on main when the committed page differs.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mghabin/greenroom/internal/core/checks"
)

func main() {
	out := flag.String("out", checks.ReferencePath, "file to write")
	flag.Parse()
	if err := write(*out); err != nil {
		fmt.Fprintln(os.Stderr, "checkdocs:", err)
		os.Exit(1)
	}
}

func write(path string) error {
	var b bytes.Buffer
	if err := checks.Markdown(&b); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}
