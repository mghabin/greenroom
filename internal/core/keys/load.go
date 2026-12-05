package keys

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// MinBits is the smallest RSA key Greenroom signs with.
const MinBits = 2048

// Load reads an RSA private key from a PEM file (PKCS #1 or PKCS #8), for
// runs that must sign with the same key every time (KEY-01, CFG-05).
// Greenroom never writes keys to disk.
func Load(path string) (*Key, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}
	k, err := ParsePEM(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return k, nil
}

// ParsePEM reads an RSA private key from PEM data.
func ParsePEM(data []byte) (*Key, error) {
	const hint = "Make one with: openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out greenroom-key.pem"
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block found. " + hint)
	}
	var pk *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKCS #1 key: %w", err)
		}
		pk = k
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKCS #8 key: %w", err)
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("the key is a %T; LTI 1.3 needs an RSA key for RS256. %s", k, hint)
		}
		pk = rk
	default:
		return nil, fmt.Errorf("the PEM block is %q; want an RSA private key. %s", block.Type, hint)
	}
	if bits := pk.N.BitLen(); bits < MinBits {
		return nil, fmt.Errorf("the key has %d bits; use at least %d. %s", bits, MinBits, hint)
	}
	return &Key{ID: Thumbprint(&pk.PublicKey), Private: pk}, nil
}
