// Package jws writes and reads compact JSON Web Signatures (RFC 7515).
//
// Greenroom writes its own outbound tokens so that negative checks can build
// deliberately broken ones (ADR-003). Verify exists for the reference test tool;
// Greenroom's own validation of inbound tokens will use go-jose.
package jws

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Header is the protected JOSE header.
type Header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ,omitempty"`
	Kid string `json:"kid,omitempty"`
}

// Token is a parsed compact JWS. Parsing does not verify it.
type Token struct {
	Header       Header
	Claims       map[string]any
	SigningInput string
	Signature    []byte
}

// SignRS256 serialises the claims and signs them with RS256.
func SignRS256(kid string, claims any, key *rsa.PrivateKey) (string, error) {
	input, err := SigningInput(Header{Alg: "RS256", Typ: "JWT", Kid: kid}, claims)
	if err != nil {
		return "", err
	}
	return FinishRS256(input, key)
}

// SigningInput serialises a header and claims as the JWS signing input,
// BASE64URL(header) "." BASE64URL(claims). The header is used exactly as
// given, so a caller can write any alg and kid, including wrong ones.
func SigningInput(header Header, claims any) (string, error) {
	hb, err := json.Marshal(header)
	if err != nil {
		return "", fmt.Errorf("encode header: %w", err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encode claims: %w", err)
	}
	return enc(hb) + "." + enc(cb), nil
}

// FinishRS256 signs a signing input with RS256 and returns the compact JWS.
func FinishRS256(input string, key *rsa.PrivateKey) (string, error) {
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}
	return input + "." + enc(sig), nil
}

// FinishHS256 signs a signing input with HMAC-SHA256 and returns the compact JWS.
func FinishHS256(input string, secret []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(input))
	return input + "." + enc(m.Sum(nil))
}

// FinishUnsigned returns the compact form of an unsecured JWS: the signing
// input followed by an empty signature (RFC 7515 appendix A.5).
func FinishUnsigned(input string) string { return input + "." }

// ReplacePayload swaps the claims of a compact JWS and keeps its header and
// signature, which then no longer match.
func ReplacePayload(compact string, claims any) (string, error) {
	parts := strings.Split(compact, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("a compact JWS has 3 parts, this one has %d", len(parts))
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encode claims: %w", err)
	}
	return parts[0] + "." + enc(cb) + "." + parts[2], nil
}

// Parse splits and decodes a compact JWS without checking its signature.
func Parse(compact string) (*Token, error) {
	parts := strings.Split(compact, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("a compact JWS has 3 parts, this one has %d", len(parts))
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("header is not base64url: %w", err)
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("payload is not base64url: %w", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("signature is not base64url: %w", err)
	}
	t := &Token{SigningInput: parts[0] + "." + parts[1], Signature: sig}
	if err := json.Unmarshal(hb, &t.Header); err != nil {
		return nil, fmt.Errorf("header is not JSON: %w", err)
	}
	if err := json.Unmarshal(cb, &t.Claims); err != nil {
		return nil, fmt.Errorf("payload is not a JSON object: %w", err)
	}
	return t, nil
}

// Decode returns the header and claims of a compact JWS as generic JSON
// objects, exactly as sent, without checking the signature.
func Decode(compact string) (header, claims map[string]any, err error) {
	parts := strings.Split(compact, ".")
	if len(parts) != 3 {
		return nil, nil, fmt.Errorf("a compact JWS has 3 parts, this one has %d", len(parts))
	}
	for i, out := range []*map[string]any{&header, &claims} {
		b, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			return nil, nil, fmt.Errorf("part %d is not base64url: %w", i+1, err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			return nil, nil, fmt.Errorf("part %d is not a JSON object: %w", i+1, err)
		}
	}
	return header, claims, nil
}

// ErrAlg is returned when the token's algorithm is not the one expected.
var ErrAlg = errors.New("unexpected signing algorithm")

// VerifyRS256 checks an RS256 signature. Any other alg, including "none", fails.
func (t *Token) VerifyRS256(pub *rsa.PublicKey) error {
	if t.Header.Alg != "RS256" {
		return fmt.Errorf("%w: got %q, want RS256", ErrAlg, t.Header.Alg)
	}
	sum := sha256.Sum256([]byte(t.SigningInput))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], t.Signature); err != nil {
		return fmt.Errorf("signature does not verify: %w", err)
	}
	return nil
}

// Short returns a token shortened for logs (SAFE-09).
func Short(compact string) string {
	if len(compact) <= 24 {
		return compact
	}
	return compact[:12] + "…" + compact[len(compact)-8:]
}

func enc(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
