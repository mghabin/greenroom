package keys

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// MinBits is the smallest RSA key Greenroom signs with.
const MinBits = 2048

// Load reads an RSA private key from a PEM file (PKCS #1 or PKCS #8), for
// runs that must sign with the same key every time (KEY-01, CFG-05).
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

// LoadOrCreate reads the key in path, or, if there is no file there, makes
// a new key and writes it there, readable only by its owner, as PKCS #8.
// created says which. Greenroom writes a key only to a file it was told to
// sign with (KEY-01): one key from run to run keeps a tool's cached copy of
// the key set valid.
func LoadOrCreate(path string) (k *Key, created bool, err error) {
	if k, err := Load(path); !errors.Is(err, fs.ErrNotExist) {
		return k, false, err
	}
	k, err = Generate()
	if err != nil {
		return nil, false, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k.Private)
	if err != nil {
		return nil, false, fmt.Errorf("encode key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// Another run made it first: sign with that one.
		k, err := Load(path)
		return k, false, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("create key: %w", err)
	}
	if err := pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der}); err != nil {
		f.Close()
		os.Remove(path)
		return nil, false, fmt.Errorf("write key: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, false, fmt.Errorf("write key: %w", err)
	}
	return k, true, nil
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
