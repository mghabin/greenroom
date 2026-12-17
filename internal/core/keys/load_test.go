package keys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePEM(t *testing.T, typ string, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	k, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(k.Private)
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"PKCS #1": writePEM(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k.Private)),
		"PKCS #8": writePEM(t, "PRIVATE KEY", pkcs8),
	} {
		got, err := Load(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.ID != k.ID {
			t.Fatalf("%s: kid %s, want %s", name, got.ID, k.ID)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	notPEM := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(notPEM, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ path, want string }{
		"missing file": {filepath.Join(t.TempDir(), "nope.pem"), "read key"},
		"not PEM":      {notPEM, "no PEM block"},
		"too small":    {writePEM(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(small)), "1024 bits"},
		"not RSA":      {writePEM(t, "PRIVATE KEY", ecDER), "RSA key"},
		"certificate":  {writePEM(t, "CERTIFICATE", []byte{1}), `"CERTIFICATE"`},
	}
	for name, c := range cases {
		if _, err := Load(c.path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error mentioning %s", name, err, c.want)
		}
	}
}

func TestLoadOrCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "greenroom-key.pem")
	made, created, err := LoadOrCreate(path)
	if err != nil || !created {
		t.Fatalf("first run: created %v, %v", created, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the key file: %v %v, want mode 0600", info, err)
	}
	again, created, err := LoadOrCreate(path)
	if err != nil || created || again.ID != made.ID {
		t.Fatalf("second run: created %v, kid %s, want %s, %v", created, again.ID, made.ID, err)
	}
	// A file that is there but is not a key is the user's to fix, not to replace.
	bad := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(bad, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreate(bad); err == nil || !strings.Contains(err.Error(), "no PEM block") {
		t.Fatalf("a file that is not a key: %v", err)
	}
	if _, _, err := LoadOrCreate(filepath.Join(t.TempDir(), "no-such-dir", "key.pem")); err == nil || !strings.Contains(err.Error(), "create key") {
		t.Fatalf("a folder that is not there: %v", err)
	}
}
