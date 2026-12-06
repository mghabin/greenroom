// Package services holds the platform's LTI Advantage services: the token
// service now, and grade passback (AGS), the roster (NRPS) and deep linking
// as they arrive. Each one validates what a tool sends and records every rule
// it applied, so the inspector can show why a call failed (TOK-02).
package services

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// Fetch gets the body of a tool's key set URL. The platform supplies it, so
// that the request follows its outbound rules (SAFE-03).
type Fetch func(ctx context.Context, url string) ([]byte, error)

const (
	// keySetMaxAge is how long a fetched key set is used before it is fetched again.
	keySetMaxAge = 5 * time.Minute
	// refetchGap is the least time between two fetches of one key set, so a
	// stream of unknown kids cannot turn Greenroom against the tool.
	refetchGap = 2 * time.Second
)

// ToolKeys holds the public keys that verify one tool's JWTs: its client
// assertions and deep-linking responses (KEY-03). They come from the tool's
// key set URL, fetched on first use, after keySetMaxAge, and again for a kid
// the cached set does not have; or from the public key in the scenario.
type ToolKeys struct {
	url   string
	fetch Fetch
	now   func() time.Time

	mu      sync.Mutex
	set     *jose.JSONWebKeySet
	fetched time.Time // when set was fetched
	tried   time.Time // when a fetch was last attempted
	err     error     // why the last fetch failed
}

// KeySetURL returns keys fetched from a tool's key set URL.
func KeySetURL(url string, fetch Fetch, now func() time.Time) *ToolKeys {
	if now == nil {
		now = time.Now
	}
	return &ToolKeys{url: url, fetch: fetch, now: now}
}

// StaticKey returns a tool's one key from the scenario.
func StaticKey(key *rsa.PublicKey) *ToolKeys {
	return &ToolKeys{set: &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key, Algorithm: string(jose.RS256), Use: "sig"}}}}
}

// Source says where the keys come from, for messages.
func (k *ToolKeys) Source() string {
	if k.url == "" {
		return "the public_key in the scenario"
	}
	return "the key set at " + k.url
}

// Key returns the key that verifies a JWT with the given kid. A JWT without a
// kid can be verified only when the tool has exactly one key. A key set that
// cannot be fetched is an error, even if an older copy is cached: Greenroom
// reports the tool's problems rather than hiding them.
func (k *ToolKeys) Key(ctx context.Context, kid string) (*jose.JSONWebKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.url == "" {
		return pick(k.set, kid, k.Source())
	}
	now := k.now()
	recent := !k.tried.IsZero() && now.Sub(k.tried) < refetchGap
	if k.set != nil && now.Sub(k.fetched) < keySetMaxAge {
		key, err := pick(k.set, kid, k.Source())
		if err == nil || recent {
			return key, err // found, or an unknown kid moments after a fetch
		}
	} else if recent && k.err != nil {
		return nil, k.err // the fetch moments ago failed
	}
	k.tried = now
	set, err := k.load(ctx)
	if err != nil {
		k.set, k.err = nil, err
		return nil, err
	}
	k.set, k.fetched, k.err = set, now, nil
	return pick(k.set, kid, k.Source())
}

// maxKeySet is the largest key set Greenroom reads.
const maxKeySet = 64 << 10

func (k *ToolKeys) load(ctx context.Context) (*jose.JSONWebKeySet, error) {
	body, err := k.fetch(ctx, k.url)
	if err != nil {
		return nil, fmt.Errorf("cannot fetch %s: %w", k.Source(), err)
	}
	if len(body) > maxKeySet {
		return nil, fmt.Errorf("%s is over %d KB", k.Source(), maxKeySet>>10)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("%s is not a JSON Web Key Set: %w", k.Source(), err)
	}
	usable := set.Keys[:0]
	for _, key := range set.Keys {
		if _, ok := key.Key.(*rsa.PublicKey); ok && (key.Use == "" || key.Use == "sig") {
			usable = append(usable, key)
		}
	}
	if len(usable) == 0 {
		return nil, fmt.Errorf("%s has no RSA signing key", k.Source())
	}
	set.Keys = usable
	return &set, nil
}

// errNoKey means the tool has no key for a JWT's kid.
var errNoKey = errors.New("no key")

func pick(set *jose.JSONWebKeySet, kid, source string) (*jose.JSONWebKey, error) {
	if kid == "" {
		if len(set.Keys) == 1 {
			return &set.Keys[0], nil
		}
		return nil, fmt.Errorf("%w: the JWT has no kid, and %s has %d keys", errNoKey, source, len(set.Keys))
	}
	for i := range set.Keys {
		if set.Keys[i].KeyID == kid || (set.Keys[i].KeyID == "" && len(set.Keys) == 1) {
			return &set.Keys[i], nil
		}
	}
	return nil, fmt.Errorf("%w: %s has no key with kid %q", errNoKey, source, kid)
}
