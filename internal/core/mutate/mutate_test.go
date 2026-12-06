package mutate

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
)

var (
	keyOnce          sync.Once
	platform, other  *keys.Key
	errKey           error
)

func testKeys(t *testing.T) Keys {
	t.Helper()
	keyOnce.Do(func() {
		if platform, errKey = keys.Generate(); errKey == nil {
			other, errKey = keys.Generate()
		}
	})
	if errKey != nil {
		t.Fatal(errKey)
	}
	return Keys{Platform: platform, Foreign: func() (*keys.Key, error) { return other, nil }}
}

func token(k Keys) Token {
	return Token{
		Header: jws.Header{Alg: "RS256", Typ: "JWT", Kid: k.Platform.ID},
		Claims: map[string]any{"iss": "https://lms.example", "sub": "u1"},
	}
}

var env = Env{Now: time.Unix(1_800_000_000, 0), Issuer: "https://lms.example", ClientID: "c1"}

func parse(t *testing.T, compact string) *jws.Token {
	t.Helper()
	tok, err := jws.Parse(compact)
	if err != nil {
		t.Fatalf("parse %q: %v", compact, err)
	}
	return tok
}

func TestNilMutationSignsAValidToken(t *testing.T) {
	k := testKeys(t)
	var m *Mutation
	compact, err := m.Build(token(k), env, k)
	if err != nil {
		t.Fatal(err)
	}
	tok := parse(t, compact)
	if err := tok.VerifyRS256(&k.Platform.Private.PublicKey); err != nil || tok.Header.Kid != k.Platform.ID {
		t.Fatalf("valid token does not verify: %v %+v", err, tok.Header)
	}
	if m.FlowStep() != "" || m.Describe() != "" {
		t.Fatal("a nil mutation describes a change")
	}
	if _, err := m.Build(token(k), env, Keys{}); err == nil {
		t.Fatal("Build without a platform key succeeded")
	}
}

func TestEditChangesOnlyTheClaim(t *testing.T) {
	k := testKeys(t)
	m := &Mutation{Stage: Claims, Change: "iss set to another platform", Edit: SetClaim("iss", "https://evil.example")}
	tok := parse(t, must(m.Build(token(k), env, k)))
	if tok.Claims["iss"] != "https://evil.example" || tok.Claims["sub"] != "u1" {
		t.Fatalf("claims: %v", tok.Claims)
	}
	if err := tok.VerifyRS256(&k.Platform.Private.PublicKey); err != nil {
		t.Fatalf("a claim edit must keep a valid signature: %v", err)
	}
	m = &Mutation{Edit: DeleteClaims("sub", "missing")}
	if tok := parse(t, must(m.Build(token(k), env, k))); tok.Claims["sub"] != nil || tok.Claims["iss"] == nil {
		t.Fatalf("DeleteClaims: %v", tok.Claims)
	}
}

func TestSigners(t *testing.T) {
	k := testKeys(t)
	pub := &k.Platform.Private.PublicKey

	tok := parse(t, must((&Mutation{Sign: SignForeign}).Build(token(k), env, k)))
	if tok.Header.Kid != other.ID || tok.VerifyRS256(pub) == nil || tok.VerifyRS256(&other.Private.PublicKey) != nil {
		t.Fatalf("SignForeign: kid %q", tok.Header.Kid)
	}
	if _, err := (&Mutation{Sign: SignForeign}).Build(token(k), env, Keys{Platform: k.Platform}); err == nil {
		t.Fatal("SignForeign without a foreign key succeeded")
	}

	compact := must((&Mutation{Sign: Unsigned}).Build(token(k), env, k))
	if tok := parse(t, compact); tok.Header.Alg != "none" || !strings.HasSuffix(compact, ".") || len(tok.Signature) != 0 {
		t.Fatalf("Unsigned: %q", compact)
	}

	tok = parse(t, must((&Mutation{Sign: HS256WithPublicKey}).Build(token(k), env, k)))
	der, _ := x509.MarshalPKIXPublicKey(pub)
	mac := hmac.New(sha256.New, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	mac.Write([]byte(tok.SigningInput))
	if tok.Header.Alg != "HS256" || !hmac.Equal(mac.Sum(nil), tok.Signature) {
		t.Fatalf("HS256WithPublicKey: header %+v, signature does not match the PEM-keyed HMAC", tok.Header)
	}

	m := &Mutation{Sign: EditAfterSigning(func(c map[string]any) { c["sub"] = "admin" })}
	tok = parse(t, must(m.Build(token(k), env, k)))
	if tok.Claims["sub"] != "admin" || tok.Header.Alg != "RS256" || tok.VerifyRS256(pub) == nil {
		t.Fatalf("EditAfterSigning: %v", tok.Claims)
	}
}

func must(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}
