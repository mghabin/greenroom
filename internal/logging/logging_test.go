package logging

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

const token = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJub29yIiwibmFtZSI6Ik5vb3IifQ.c2lnbmF0dXJlLXRoYXQtaXMtcXVpdGUtbG9uZw"

const pemKey = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----"

func TestRedaction(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		var b bytes.Buffer
		log := New(&b, verbose)
		log.Info("launch", "id_token", token, "url", "http://localhost:3000/launch?id_token="+token)
		log.Error("bad key", "err", errors.New("cannot use "+pemKey), "cookie", "session=abc", "private_key", "x")
		out := b.String()
		if strings.Contains(out, "MIIEvQIBADAN") || strings.Contains(out, "session=abc") {
			t.Fatalf("verbose=%v: secret logged:\n%s", verbose, out)
		}
		if !strings.Contains(out, "[private key redacted]") || !strings.Contains(out, "cookie=[redacted]") {
			t.Fatalf("verbose=%v: no redaction marks:\n%s", verbose, out)
		}
		if full := strings.Contains(out, token); full != verbose {
			t.Fatalf("verbose=%v: full token logged = %v:\n%s", verbose, full, out)
		}
	}
}

func TestLine(t *testing.T) {
	if got := Line("/a\r\nlevel=ERROR msg=forged"); got != `/a\r\nlevel=ERROR msg=forged` {
		t.Errorf("Line = %q", got)
	}
	if got := Line("/plain?x=1"); got != "/plain?x=1" {
		t.Errorf("Line changed a clean value: %q", got)
	}
}

func TestLevels(t *testing.T) {
	var b bytes.Buffer
	New(&b, false).Debug("hidden")
	if b.Len() != 0 {
		t.Fatalf("debug logged without verbose: %s", b.String())
	}
	New(&b, true).Debug("shown")
	if !strings.Contains(b.String(), "shown") {
		t.Fatal("debug not logged with verbose")
	}
	Discard().Error("nothing", slog.String("k", "v"))
}
