package jws

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
)

// FuzzVerifyRS256: no token verifies without the key that signed it,
// however it is built. The seeds are the classic attacks on JWT
// verification: alg none, an HS256 token keyed with the RSA public key
// (algorithm confusion), a payload changed after signing, and a signature
// from another key. go test runs the seeds; the nightly workflow fuzzes.
func FuzzVerifyRS256(f *testing.F) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		f.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		f.Fatal(err)
	}
	claims := map[string]any{"iss": "https://lms.example", "aud": "tool", "sub": "learner"}
	valid, err := SignRS256("k1", claims, key)
	if err != nil {
		f.Fatal(err)
	}
	if tok, err := Parse(valid); err != nil || tok.VerifyRS256(&key.PublicKey) != nil {
		f.Fatalf("a correctly signed token does not verify: %v", err)
	}
	enc := base64.RawURLEncoding.EncodeToString

	none, _ := SigningInput(Header{Alg: "none", Typ: "JWT"}, claims)
	f.Add(FinishUnsigned(none))

	pubDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	hs, _ := SigningInput(Header{Alg: "HS256", Typ: "JWT"}, claims)
	f.Add(FinishHS256(hs, pubPEM))
	mac := hmac.New(sha256.New, pubDER)
	mac.Write([]byte(hs))
	f.Add(hs + "." + enc(mac.Sum(nil)))

	parts := strings.Split(valid, ".")
	f.Add(parts[0] + "." + enc([]byte(`{"iss":"https://lms.example","aud":"tool","sub":"admin"}`)) + "." + parts[2])
	f.Add(parts[0] + "." + parts[1] + ".")
	f.Add(parts[0] + "." + parts[1])
	fromOther, _ := SignRS256("k1", claims, other)
	f.Add(fromOther)
	f.Add("")
	f.Add("..")

	f.Fuzz(func(t *testing.T, compact string) {
		if compact == valid {
			return // the one input that is signed by the key
		}
		tok, err := Parse(compact)
		if err != nil {
			return
		}
		if tok.VerifyRS256(&key.PublicKey) == nil && tok.SigningInput != parts[0]+"."+parts[1] {
			t.Fatalf("a token not signed by the key verifies: %q", compact)
		}
		_ = Short(compact)
	})
}
