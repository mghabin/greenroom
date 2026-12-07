package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/checks"
)

func TestWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reference", "checks.md")
	if err := write("checks", path); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := checks.Markdown(&want); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want.Bytes()) {
		t.Errorf("the checks page differs from checks.Markdown: %v", err)
	}

	if err := write("nope", path); err == nil || !strings.Contains(err.Error(), "use checks or mcp or scenario") {
		t.Errorf("an unknown page: %v", err)
	}
	if err := write("mcp", ""); err == nil {
		t.Error("no -out was accepted")
	}
}
