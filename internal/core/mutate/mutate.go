// Package mutate builds the deliberately broken launches behind Greenroom's
// negative checks (CHK-03, DESIGN section 4).
//
// A Mutation changes exactly one thing in an otherwise valid launch: the
// ID token's header, its claims, its signature, or one step of the OpenID
// Connect flow. The platform builds every ID token through Build, so a
// mutated token differs from a valid one only where the mutation says.
package mutate

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
)

// Stage is the part of a launch a mutation changes.
type Stage string

// The four stages, in the order a launch passes through them.
const (
	Header    Stage = "header"
	Claims    Stage = "claims"
	Signature Stage = "signature"
	Flow      Stage = "flow"
)

// Step is a change to the OpenID Connect flow rather than to the token.
type Step string

// Flow steps. The zero Step leaves the flow alone.
const (
	// Replay posts the ID token and state of an accepted launch to the tool a
	// second time, from the same browser.
	Replay Step = "replay"
	// ReplayInNewLogin starts a new login from the same browser after an
	// accepted launch, and answers it with the accepted launch's ID token,
	// whose nonce belongs to the old login, and the new login's state.
	ReplayInNewLogin Step = "replay-in-new-login"
	// WrongState answers the authentication request with a state value the
	// tool did not send.
	WrongState Step = "wrong-state"
	// NoLogin posts a signed ID token to the tool's redirect URI from a fresh
	// browser, with no login initiation and no state before it.
	NoLogin Step = "no-login"
)

// Token is an ID token before it is signed.
type Token struct {
	Header jws.Header
	Claims map[string]any
}

// Env is what a mutation may read about the launch it changes.
type Env struct {
	// Now is the platform's current time, the token's iat.
	Now time.Time
	// Issuer is the platform's issuer.
	Issuer string
	// ClientID is the tool's client ID.
	ClientID string
}

// Keys are the keys a mutation may sign with.
type Keys struct {
	// Platform is the key published in the platform's JWKS.
	Platform *keys.Key
	// Foreign returns a key that is not in the platform's JWKS.
	Foreign func() (*keys.Key, error)
}

// Mutation is one deliberate change to a launch. The zero value, and a nil
// *Mutation, change nothing.
type Mutation struct {
	// Stage is the part of the launch that changes.
	Stage Stage `json:"stage"`
	// Change says what changes, in a few words, such as "alg set to none".
	Change string `json:"change"`
	// Edit changes the header or claims before the token is signed. It may
	// set and delete top-level claims; nested values can be shared with the
	// scenario, so it replaces them rather than changing them in place.
	Edit func(t *Token, env Env) `json:"-"`
	// Sign replaces RS256 signing with the platform key.
	Sign func(t *Token, k Keys) (string, error) `json:"-"`
	// Step changes the flow around the token.
	Step Step `json:"step,omitempty"`
}

// Build turns a valid token into the compact JWS the platform sends,
// applying the mutation if there is one. t must be a fresh token: Edit
// changes its maps in place.
func (m *Mutation) Build(t Token, env Env, k Keys) (string, error) {
	if k.Platform == nil {
		return "", errors.New("mutate: the platform key is required")
	}
	if m != nil && m.Edit != nil {
		m.Edit(&t, env)
	}
	if m != nil && m.Sign != nil {
		return m.Sign(&t, k)
	}
	return SignPlatform(&t, k)
}

// FlowStep returns the mutation's flow step, or the zero Step for nil.
func (m *Mutation) FlowStep() Step {
	if m == nil {
		return ""
	}
	return m.Step
}

// Describe returns the change for display, or "" for nil.
func (m *Mutation) Describe() string {
	if m == nil {
		return ""
	}
	return m.Change
}

// SignPlatform signs the token with RS256 and the platform key, keeping the
// header exactly as it is.
func SignPlatform(t *Token, k Keys) (string, error) {
	in, err := jws.SigningInput(t.Header, t.Claims)
	if err != nil {
		return "", err
	}
	return jws.FinishRS256(in, k.Platform.Private)
}

// SignForeign signs with RS256 and a key that is not in the platform's
// JWKS, naming that key in kid.
func SignForeign(t *Token, k Keys) (string, error) {
	if k.Foreign == nil {
		return "", errors.New("mutate: no foreign key available")
	}
	fk, err := k.Foreign()
	if err != nil {
		return "", fmt.Errorf("foreign key: %w", err)
	}
	t.Header.Kid = fk.ID
	in, err := jws.SigningInput(t.Header, t.Claims)
	if err != nil {
		return "", err
	}
	return jws.FinishRS256(in, fk.Private)
}

// Unsigned writes an unsecured token: alg "none" and an empty signature.
func Unsigned(t *Token, _ Keys) (string, error) {
	t.Header.Alg = "none"
	in, err := jws.SigningInput(t.Header, t.Claims)
	if err != nil {
		return "", err
	}
	return jws.FinishUnsigned(in), nil
}

// HS256WithPublicKey signs with HMAC-SHA256, using the platform's public key
// in PEM form as the secret: the algorithm-confusion attack (RFC 8725
// section 2.1). A verifier that takes alg from the token and passes the key
// it has to the HMAC check accepts it.
func HS256WithPublicKey(t *Token, k Keys) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(&k.Platform.Private.PublicKey)
	if err != nil {
		return "", fmt.Errorf("encode public key: %w", err)
	}
	secret := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	t.Header.Alg = "HS256"
	in, err := jws.SigningInput(t.Header, t.Claims)
	if err != nil {
		return "", err
	}
	return jws.FinishHS256(in, secret), nil
}

// EditAfterSigning signs the token as usual, then changes its claims with
// edit and swaps in the new payload, keeping the original signature.
func EditAfterSigning(edit func(claims map[string]any)) func(*Token, Keys) (string, error) {
	return func(t *Token, k Keys) (string, error) {
		signed, err := SignPlatform(t, k)
		if err != nil {
			return "", err
		}
		edit(t.Claims)
		return jws.ReplacePayload(signed, t.Claims)
	}
}

// SetClaim returns an Edit that sets one claim.
func SetClaim(name string, value any) func(*Token, Env) {
	return func(t *Token, _ Env) { t.Claims[name] = value }
}

// DeleteClaims returns an Edit that removes claims.
func DeleteClaims(names ...string) func(*Token, Env) {
	return func(t *Token, _ Env) {
		for _, n := range names {
			delete(t.Claims, n)
		}
	}
}
