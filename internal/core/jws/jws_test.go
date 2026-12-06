package jws

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSignParseVerify(t *testing.T) {
	k := newKey(t)
	s, err := SignRS256("kid-1", map[string]any{"sub": "u1", "n": 3}, k)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Header.Kid != "kid-1" || tok.Header.Typ != "JWT" || tok.Claims["sub"] != "u1" {
		t.Fatalf("unexpected token: %+v", tok)
	}
	if err := tok.VerifyRS256(&k.PublicKey); err != nil {
		t.Fatal(err)
	}
}

func TestTamperedPayloadFails(t *testing.T) {
	k := newKey(t)
	s, _ := SignRS256("k", map[string]any{"sub": "u1"}, k)
	parts := strings.Split(s, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"admin"}`))
	tok, err := Parse(strings.Join(parts, "."))
	if err != nil {
		t.Fatal(err)
	}
	if err := tok.VerifyRS256(&k.PublicKey); err == nil {
		t.Fatal("a tampered payload verified")
	}
}

func TestWrongKeyFails(t *testing.T) {
	s, _ := SignRS256("k", map[string]any{"sub": "u1"}, newKey(t))
	tok, _ := Parse(s)
	if err := tok.VerifyRS256(&newKey(t).PublicKey); err == nil {
		t.Fatal("a token verified with the wrong key")
	}
}

func TestAlgNoneRejected(t *testing.T) {
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"u1"}`))
	tok, err := Parse(h + "." + p + ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := tok.VerifyRS256(&newKey(t).PublicKey); !errors.Is(err, ErrAlg) {
		t.Fatalf("alg none: got %v, want ErrAlg", err)
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{"", "a.b", "a.b.c.d", "!.e30.", "e30.!.", "e30.e30.!"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) succeeded, want an error", in)
		}
	}
}

func TestShort(t *testing.T) {
	long := strings.Repeat("a", 100)
	if got := Short(long); len(got) >= len(long) {
		t.Fatalf("Short did not shorten: %q", got)
	}
	if Short("abc") != "abc" {
		t.Fatal("Short changed a short string")
	}
}

func TestDecode(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := SignRS256("k1", map[string]any{"sub": "noor", "n": 1}, key)
	if err != nil {
		t.Fatal(err)
	}
	h, c, err := Decode(tok)
	if err != nil || h["kid"] != "k1" || h["alg"] != "RS256" || c["sub"] != "noor" || c["n"] != float64(1) {
		t.Fatalf("Decode: %v %v %v", h, c, err)
	}
	for _, bad := range []string{"a.b", "!!.e30.x", "e30.bm90LWpzb24.x"} {
		if _, _, err := Decode(bad); err == nil {
			t.Errorf("Decode(%q) did not fail", bad)
		}
	}
}

func TestWriterBuildsBrokenTokens(t *testing.T) {
	k := newKey(t)
	claims := map[string]any{"sub": "u1"}

	in, err := SigningInput(Header{Alg: "none"}, claims)
	if err != nil {
		t.Fatal(err)
	}
	unsigned := FinishUnsigned(in)
	tok, err := Parse(unsigned)
	if err != nil || tok.Header.Alg != "none" || len(tok.Signature) != 0 {
		t.Fatalf("unsigned: %+v %v", tok, err)
	}

	in, _ = SigningInput(Header{Alg: "HS256", Typ: "JWT", Kid: "k"}, claims)
	hs := FinishHS256(in, []byte("secret"))
	tok, err = Parse(hs)
	if err != nil || tok.Header.Alg != "HS256" || len(tok.Signature) != sha256.Size {
		t.Fatalf("HS256: %+v %v", tok, err)
	}
	if FinishHS256(in, []byte("secret")) != hs {
		t.Fatal("HS256 is not deterministic")
	}
	if err := tok.VerifyRS256(&k.PublicKey); !errors.Is(err, ErrAlg) {
		t.Fatalf("HS256 token passed RS256 verification: %v", err)
	}

	good, _ := SignRS256("k", claims, k)
	edited, err := ReplacePayload(good, map[string]any{"sub": "admin"})
	if err != nil {
		t.Fatal(err)
	}
	tok, _ = Parse(edited)
	if tok.Claims["sub"] != "admin" || strings.Split(edited, ".")[2] != strings.Split(good, ".")[2] {
		t.Fatalf("ReplacePayload: %+v", tok)
	}
	if err := tok.VerifyRS256(&k.PublicKey); err == nil {
		t.Fatal("an edited payload verified")
	}
	if _, err := ReplacePayload("a.b", claims); err == nil {
		t.Fatal("ReplacePayload accepted a malformed token")
	}
}
