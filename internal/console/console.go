// Package console answers what the command line needs to know about where
// its output goes: whether it is a terminal, how wide it is, and whether to
// use colour (CLI-04).
package console

import (
	"io"
	"os"

	"golang.org/x/term"
)

// IsTerminal reports whether w is a terminal.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Width returns the width of the terminal w writes to, in columns, or 0 when
// w is not a terminal.
func Width(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return 0
	}
	return width
}

// Color reports whether output to w may use colour and other escape
// sequences: only on a terminal, never when off is set, NO_COLOR is set
// (https://no-color.org) or TERM is dumb. On Windows it also turns on the
// console's support for escape sequences, and says no when it cannot.
func Color(w io.Writer, off bool) bool {
	if off || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !IsTerminal(w) {
		return false
	}
	return enableEscapes(w.(*os.File))
}
