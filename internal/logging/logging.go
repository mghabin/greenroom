// Package logging builds Greenroom's logger. Whatever is logged, private keys
// never appear and tokens are shortened unless verbose is on (SAFE-09).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

	"github.com/mghabin/greenroom/internal/core/jws"
)

var (
	privateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
	jwt        = regexp.MustCompile(`eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*`)
	// secretKeys are attribute names whose values are never logged.
	secretKeys = map[string]bool{
		"authorization": true, "cookie": true, "set-cookie": true, "password": true,
		"secret": true, "client_secret": true, "private_key": true, "key_pem": true,
	}
)

// New returns a text logger. Verbose logs at debug level and keeps tokens whole.
func New(w io.Writer, verbose bool) *slog.Logger {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: Redactor(verbose)}))
}

// Discard returns a logger that drops everything.
func Discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Redactor returns a slog ReplaceAttr function that removes secrets.
func Redactor(verbose bool) func([]string, slog.Attr) slog.Attr {
	return func(_ []string, a slog.Attr) slog.Attr {
		if secretKeys[strings.ToLower(a.Key)] {
			return slog.String(a.Key, "[redacted]")
		}
		v := a.Value.Resolve()
		switch v.Kind() {
		case slog.KindString:
			return slog.String(a.Key, Clean(v.String(), verbose))
		case slog.KindAny:
			if err, ok := v.Any().(error); ok {
				return slog.String(a.Key, Clean(err.Error(), verbose))
			}
			if s, ok := v.Any().(fmt.Stringer); ok {
				return slog.String(a.Key, Clean(s.String(), verbose))
			}
		}
		return a
	}
}

// Line keeps a value that came from a request on one log line, so that a
// path or query cannot forge log entries. The text handler quotes such
// values already; this holds whichever handler writes the log.
func Line(s string) string {
	s = strings.ReplaceAll(s, "\r", `\r`)
	return strings.ReplaceAll(s, "\n", `\n`)
}

// Clean removes private keys from s and, unless verbose, shortens JWTs.
func Clean(s string, verbose bool) string {
	s = privateKey.ReplaceAllString(s, "[private key redacted]")
	if !verbose {
		s = jwt.ReplaceAllStringFunc(s, jws.Short)
	}
	return s
}
