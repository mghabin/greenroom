package scenario

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

// withPublicKey is the minimal scenario with extra lines for its tool.
func withPublicKey(lines ...string) string {
	return strings.Replace(minimal, "    target_link_uri: http://localhost:3000/launch\n",
		"    target_link_uri: http://localhost:3000/launch\n"+strings.Join(lines, "\n")+"\n", 1)
}

// block indents a PEM block as a YAML literal under public_key.
func block(p []byte) string {
	return "    public_key: |\n      " + strings.ReplaceAll(strings.TrimSpace(string(p)), "\n", "\n      ")
}

func TestPublicKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pkix := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&key.PublicKey)})

	for name, p := range map[string][]byte{"PKIX": pkix, "PKCS #1": pkcs1} {
		s, err := Parse("s.yaml", []byte(withPublicKey(block(p))))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := ParsePublicKey(s.Tools[0].PublicKey)
		if err != nil || !got.Equal(&key.PublicKey) {
			t.Errorf("%s: %v", name, err)
		}
	}

	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ec.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"both":    {[]string{"    jwks_url: http://localhost:3000/jwks", block(pkix)}, "jwks_url and public_key are both set"},
		"not PEM": {[]string{"    public_key: not a key"}, "is not a PEM block"},
		"EC":      {[]string{block(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER}))}, "Greenroom verifies RS256 only"},
		"private": {[]string{block(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}, `is a PEM "RSA PRIVATE KEY" block`},
	} {
		p := problems(t, withPublicKey(c.lines...))
		if len(p) != 1 || p[0].Path != "tools[0].public_key" || !strings.Contains(p[0].Message, c.want) || p[0].Line == 0 {
			t.Errorf("%s: %+v", name, p)
		}
	}
}
