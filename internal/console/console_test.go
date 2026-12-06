package console

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestNotATerminal(t *testing.T) {
	var buf bytes.Buffer
	if IsTerminal(&buf) || Width(&buf) != 0 || Color(&buf, false) {
		t.Error("a buffer is not a terminal")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) || Width(f) != 0 || Color(f, false) {
		t.Error("a file is not a terminal")
	}
}

func TestColorOff(t *testing.T) {
	// Whatever stdout is in this test, these switch colour off.
	t.Setenv("NO_COLOR", "1")
	if Color(os.Stdout, false) {
		t.Error("NO_COLOR is set, yet Color is true")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if Color(os.Stdout, false) {
		t.Error("TERM=dumb, yet Color is true")
	}
	t.Setenv("TERM", "xterm-256color")
	if Color(os.Stdout, true) {
		t.Error("--no-color is set, yet Color is true")
	}
}
