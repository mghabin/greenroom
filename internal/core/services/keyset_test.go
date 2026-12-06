package services

import (
	"strings"
	"testing"
)

func TestAuditKeySet(t *testing.T) {
	const pub = `{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB"}`
	cases := []struct {
		name, body, kid, failed string
	}{
		{"one named key", `{"keys":[` + pub + `]}`, "k1", ""},
		{"a rotation", `{"keys":[` + pub + `,{"kty":"RSA","kid":"k0","n":"AQAB","e":"AQAB"}]}`, "k1", ""},
		{"no kid in the JWT", `{"keys":[` + pub + `]}`, "", "kid names the key that signed it"},
		{"kid not published", `{"keys":[` + pub + `]}`, "k2", "kid names exactly one key in the key set"},
		{"two keys with the kid", `{"keys":[` + pub + `,` + pub + `]}`, "k1", "kid names exactly one key in the key set"},
		{"private parts", `{"keys":[{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB","d":"AQAB","p":"AQAB"}]}`, "k1", "key set publishes no private key parts"},
		{"not a key set", `[]`, "k1", "key set is a JSON Web Key Set with keys"},
		{"no keys", `{"keys":[]}`, "k1", "key set is a JSON Web Key Set with keys"},
	}
	for _, c := range cases {
		checks := AuditKeySet([]byte(c.body), c.kid)
		if got := strings.Join(failed(checks), "; "); got != c.failed {
			t.Errorf("%s: failed %q, want %q", c.name, got, c.failed)
		}
	}
	exposed := AuditKeySet([]byte(`{"keys":[{"kty":"RSA","n":"AQAB","e":"AQAB","d":"AQAB","qi":"AQAB"}]}`), "")
	if c := exposed[2]; c.OK || c.Got != "key #1 has d, qi" || c.Fix == "" {
		t.Errorf("private parts: %+v", c)
	}
}
