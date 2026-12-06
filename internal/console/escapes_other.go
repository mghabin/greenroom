//go:build !windows

package console

import "os"

// enableEscapes reports that the terminal understands escape sequences,
// which every terminal outside Windows does.
func enableEscapes(*os.File) bool { return true }
