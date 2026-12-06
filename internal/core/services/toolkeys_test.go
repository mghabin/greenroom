package services

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// testKeys are made once: RSA key generation is the slowest part of these tests.
var testKeys struct {
	once sync.Once
	a, b *rsa.PrivateKey
	err  error
}

func rsaKeys(t *testing.T) (a, b *rsa.PrivateKey) {
	t.Helper()
	testKeys.once.Do(func() {
		if testKeys.a, testKeys.err = rsa.GenerateKey(rand.Reader, 2048); testKeys.err == nil {
			testKeys.b, testKeys.err = rsa.GenerateKey(rand.Reader, 2048)
		}
	})
	if testKeys.err != nil {
		t.Fatal(testKeys.err)
	}
	return testKeys.a, testKeys.b
}

func keySet(t *testing.T, keys map[string]*rsa.PublicKey) []byte {
	t.Helper()
	var set jose.JSONWebKeySet
	for kid, k := range keys {
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: k, KeyID: kid, Algorithm: "RS256", Use: "sig"})
	}
	b, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeTool serves a key set body and counts fetches.
type fakeTool struct {
	body    []byte
	err     error
	fetches int
}

func (f *fakeTool) fetch(_ context.Context, url string) ([]byte, error) {
	f.fetches++
	if url != "http://tool.test/jwks" {
		return nil, errors.New("wrong URL " + url)
	}
	return f.body, f.err
}

// clockAt returns a clock that starts at a fixed time and a function that moves it.
func clockAt() (now func() time.Time, advance func(time.Duration)) {
	t := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return func() time.Time { return t }, func(d time.Duration) { t = t.Add(d) }
}

func TestToolKeysCacheAndRefetch(t *testing.T) {
	a, b := rsaKeys(t)
	ctx := context.Background()
	tool := &fakeTool{body: keySet(t, map[string]*rsa.PublicKey{"k1": &a.PublicKey})}
	now, advance := clockAt()
	keys := KeySetURL("http://tool.test/jwks", tool.fetch, now)

	key := func(kid string) error {
		t.Helper()
		_, err := keys.Key(ctx, kid)
		return err
	}
	if err := key("k1"); err != nil || tool.fetches != 1 {
		t.Fatalf("first use: %v, %d fetches", err, tool.fetches)
	}
	if err := key("k1"); err != nil || tool.fetches != 1 {
		t.Errorf("a cached key: %v, %d fetches", err, tool.fetches)
	}
	if err := key(""); err != nil {
		t.Errorf("no kid, one key: %v", err)
	}

	// The tool rotates to a new key. An unknown kid moments after a fetch is
	// refused without another fetch; a little later it is fetched.
	tool.body = keySet(t, map[string]*rsa.PublicKey{"k1": &a.PublicKey, "k2": &b.PublicKey})
	advance(time.Second)
	if err := key("k2"); !errors.Is(err, errNoKey) || !strings.Contains(err.Error(), `has no key with kid "k2"`) || tool.fetches != 1 {
		t.Errorf("an unknown kid at once: %v, %d fetches", err, tool.fetches)
	}
	advance(refetchGap)
	if err := key("k2"); err != nil || tool.fetches != 2 {
		t.Errorf("an unknown kid later: %v, %d fetches", err, tool.fetches)
	}
	if err := key(""); err == nil || !strings.Contains(err.Error(), "the JWT has no kid, and the key set at http://tool.test/jwks has 2 keys") {
		t.Errorf("no kid, two keys: %v", err)
	}

	// After keySetMaxAge the set is fetched again, and a failure is reported,
	// not hidden behind the old copy.
	advance(keySetMaxAge)
	tool.err = errors.New("connection refused")
	if err := key("k1"); err == nil || !strings.Contains(err.Error(), "cannot fetch the key set at http://tool.test/jwks: connection refused") || tool.fetches != 3 {
		t.Errorf("a failed refresh: %v, %d fetches", err, tool.fetches)
	}
	if err := key("k1"); err == nil || tool.fetches != 3 {
		t.Errorf("right after a failed fetch: %v, %d fetches", err, tool.fetches)
	}
	tool.err = nil
	advance(refetchGap)
	if err := key("k1"); err != nil || tool.fetches != 4 {
		t.Errorf("after the tool recovers: %v, %d fetches", err, tool.fetches)
	}
}

func TestToolKeysBadSets(t *testing.T) {
	a, _ := rsaKeys(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecSet, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &ec.PublicKey, KeyID: "ec", Use: "sig"}}})
	if err != nil {
		t.Fatal(err)
	}
	encSet, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &a.PublicKey, KeyID: "enc", Use: "enc"}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		body []byte
		want string
	}{
		"too large":      {[]byte(`{"keys":[]}` + strings.Repeat(" ", maxKeySet)), "is over 64 KB"},
		"not JSON":       {[]byte("<html>"), "is not a JSON Web Key Set"},
		"no RSA key":     {ecSet, "has no RSA signing key"},
		"for encrypting": {encSet, "has no RSA signing key"},
	} {
		now, _ := clockAt()
		keys := KeySetURL("http://tool.test/jwks", (&fakeTool{body: c.body}).fetch, now)
		if _, err := keys.Key(context.Background(), "k1"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStaticKey(t *testing.T) {
	a, _ := rsaKeys(t)
	keys := StaticKey(&a.PublicKey)
	for _, kid := range []string{"", "any-kid"} {
		key, err := keys.Key(context.Background(), kid)
		if err != nil || !key.Key.(*rsa.PublicKey).Equal(&a.PublicKey) {
			t.Errorf("kid %q: %v", kid, err)
		}
	}
	if got := keys.Source(); got != "the public_key in the scenario" {
		t.Errorf("source %q", got)
	}
}
