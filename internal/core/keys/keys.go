// Package keys holds Greenroom's signing keys and publishes them as a JSON Web Key Set.
//
// Keys live only in memory for the run (KEY-01, SAFE-04).
package keys

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
)

// Key is an RSA signing key and its key ID.
type Key struct {
	ID      string
	Private *rsa.PrivateKey
}

// JWK is the public half of a key, as a JSON Web Key (RFC 7517).
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Set is a JSON Web Key Set.
type Set struct {
	Keys []JWK `json:"keys"`
}

// Generate makes a new RSA 2048 key. Its ID is the RFC 7638 thumbprint.
func Generate() (*Key, error) {
	pk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate RSA key: %w", err)
	}
	return &Key{ID: Thumbprint(&pk.PublicKey), Private: pk}, nil
}

// Public returns the public JWK for the key.
func (k *Key) Public() JWK {
	pub := &k.Private.PublicKey
	return JWK{
		Kty: "RSA",
		Kid: k.ID,
		Use: "sig",
		Alg: "RS256",
		N:   b64(pub.N.Bytes()),
		E:   b64(big.NewInt(int64(pub.E)).Bytes()),
	}
}

// Thumbprint returns the RFC 7638 SHA-256 thumbprint of an RSA public key.
func Thumbprint(pub *rsa.PublicKey) string {
	// Required members only, in lexicographic order, with no whitespace.
	s := fmt.Sprintf(`{"e":"%s","kty":"RSA","n":"%s"}`,
		b64(big.NewInt(int64(pub.E)).Bytes()), b64(pub.N.Bytes()))
	sum := sha256.Sum256([]byte(s))
	return b64(sum[:])
}

// RSA converts an RSA JWK back into a public key.
func (j JWK) RSA() (*rsa.PublicKey, error) {
	if j.Kty != "RSA" {
		return nil, fmt.Errorf("key %q has kty %q, want RSA", j.Kid, j.Kty)
	}
	n, err := base64.RawURLEncoding.DecodeString(j.N)
	if err != nil {
		return nil, fmt.Errorf("key %q: bad n: %w", j.Kid, err)
	}
	e, err := base64.RawURLEncoding.DecodeString(j.E)
	if err != nil {
		return nil, fmt.Errorf("key %q: bad e: %w", j.Kid, err)
	}
	eInt := new(big.Int).SetBytes(e)
	if !eInt.IsInt64() || eInt.Int64() < 3 || eInt.Int64() > 1<<31-1 {
		return nil, fmt.Errorf("key %q: exponent out of range", j.Kid)
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(eInt.Int64())}
	if pub.N.BitLen() < 2048 {
		return nil, errors.New("RSA keys shorter than 2048 bits are not accepted")
	}
	return pub, nil
}

// Find returns the key with the given ID.
func (s Set) Find(kid string) (JWK, bool) {
	for _, k := range s.Keys {
		if k.Kid == kid {
			return k, true
		}
	}
	return JWK{}, false
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
