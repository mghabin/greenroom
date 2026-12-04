package keys

import "testing"

func TestGenerateAndRoundTrip(t *testing.T) {
	k, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if k.ID == "" || k.ID != Thumbprint(&k.Private.PublicKey) {
		t.Fatalf("key ID %q is not the key's thumbprint", k.ID)
	}
	j := k.Public()
	if j.Alg != "RS256" || j.Use != "sig" || j.Kid != k.ID {
		t.Fatalf("unexpected JWK metadata: %+v", j)
	}
	pub, err := j.RSA()
	if err != nil {
		t.Fatal(err)
	}
	if !pub.Equal(&k.Private.PublicKey) {
		t.Fatal("public key changed in the JWK round trip")
	}
}

func TestFind(t *testing.T) {
	s := Set{Keys: []JWK{{Kid: "a"}, {Kid: "b"}}}
	if _, ok := s.Find("b"); !ok {
		t.Fatal("kid b not found")
	}
	if _, ok := s.Find("c"); ok {
		t.Fatal("kid c should not be found")
	}
}

func TestRSARejectsWrongType(t *testing.T) {
	if _, err := (JWK{Kty: "EC", Kid: "x"}).RSA(); err == nil {
		t.Fatal("an EC key should be rejected")
	}
}
