// Package clock provides Greenroom's time and identifiers, so runs can be
// made reproducible (REL-02, CFG-05): --clock freezes time and --seed makes
// every identifier Greenroom puts in a message come from a fixed sequence.
package clock

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	mrand "math/rand/v2"
	"sync"
	"time"
)

// Frozen returns a clock that always says t.
func Frozen(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

// Parse reads a --clock value: an RFC 3339 time such as 2026-12-01T09:00:00Z.
func Parse(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not an RFC 3339 time; write it like 2026-12-01T09:00:00Z", s)
	}
	return t, nil
}

// IDs makes the identifiers Greenroom puts in messages, such as exchange IDs
// and lti_message_hint values. The zero value is ready to use and random.
type IDs struct {
	mu  sync.Mutex
	rng *mrand.ChaCha8 // nil means crypto/rand
}

// Seeded returns IDs that follow a fixed sequence for the seed.
// They are predictable by design: use them for reproducible test runs only.
func Seeded(seed uint64) *IDs {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], seed)
	return &IDs{rng: mrand.NewChaCha8(sha256.Sum256(b[:]))}
}

// New returns 12 random bytes in hex, after prefix and an underscore if prefix is set.
func (g *IDs) New(prefix string) string {
	b := make([]byte, 12)
	g.mu.Lock()
	if g.rng != nil {
		_, _ = g.rng.Read(b) // ChaCha8.Read never fails
	} else {
		_, _ = rand.Read(b) // crypto/rand.Read does not fail on supported platforms
	}
	g.mu.Unlock()
	if prefix == "" {
		return hex.EncodeToString(b)
	}
	return prefix + "_" + hex.EncodeToString(b)
}
