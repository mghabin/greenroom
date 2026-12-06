package scenario

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
)

// ParsePublicKey reads a tool's public_key: an RSA public key in PEM, as
// "PUBLIC KEY" (PKIX, what openssl writes) or "RSA PUBLIC KEY" (PKCS #1).
func ParsePublicKey(text string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("is not a PEM block")
	}
	switch block.Type {
	case "PUBLIC KEY":
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("is not a public key: %w", err)
		}
		rsaKey, ok := key.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("is a %T, and Greenroom verifies RS256 only, which needs an RSA key", key)
		}
		return rsaKey, nil
	case "RSA PUBLIC KEY":
		key, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("is not an RSA public key: %w", err)
		}
		return key, nil
	}
	return nil, fmt.Errorf("is a PEM %q block, not a public key", block.Type)
}
