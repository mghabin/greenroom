package keys

import (
	"sync"
	"time"
)

// Ring holds the platform's signing keys (KEY-02): the key it signs with,
// and the keys it replaced, which its key set keeps publishing until they
// retire, so that tokens they signed still verify. A tool's handling of a
// rotation, such as fetching the key set again for a kid it has not seen,
// can then be tested.
type Ring struct {
	// first gives the key the ring starts with, waiting while it is made.
	first func() (*Key, error)

	mu       sync.Mutex
	current  *Key // nil until the first rotation; first stands in until then
	retiring []Retiring
}

// Retiring is a key that no longer signs, published until Until.
type Retiring struct {
	Key   *Key
	Until time.Time
}

// NewRing returns a ring that signs with first's key until the first
// rotation. first may block while the key is made, and must give the same
// answer every time, as a function made with sync.OnceValues does.
func NewRing(first func() (*Key, error)) *Ring {
	return &Ring{first: first}
}

// Current returns the key that signs now.
func (r *Ring) Current() (*Key, error) {
	r.mu.Lock()
	k := r.current
	r.mu.Unlock()
	if k != nil {
		return k, nil
	}
	return r.first()
}

// Published returns the keys the key set holds at now: the current key,
// then each key it replaced whose time is not up, newest first.
func (r *Ring) Published(now time.Time) ([]*Key, error) {
	cur, err := r.Current()
	if err != nil {
		return nil, err
	}
	out := []*Key{cur}
	for _, k := range r.Retiring(now) {
		out = append(out, k.Key)
	}
	return out, nil
}

// Retiring returns the replaced keys still published at now, newest first.
func (r *Ring) Retiring(now time.Time) []Retiring {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prune(now)
	return append([]Retiring(nil), r.retiring...)
}

// Rotate makes next the key that signs, and keeps publishing the key it
// replaces until now plus keep; a keep of zero retires that key at once.
// It returns the replaced key. It waits for the first key if that is still
// being made.
func (r *Ring) Rotate(next *Key, now time.Time, keep time.Duration) (*Key, error) {
	first, err := r.Current()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.current
	if old == nil {
		old = first
	}
	r.prune(now)
	if keep > 0 {
		r.retiring = append([]Retiring{{Key: old, Until: now.Add(keep)}}, r.retiring...)
	}
	r.current = next
	return old, nil
}

// prune drops the keys whose time is up. Call it with r.mu held.
func (r *Ring) prune(now time.Time) {
	live := r.retiring[:0]
	for _, k := range r.retiring {
		if now.Before(k.Until) {
			live = append(live, k)
		}
	}
	clear(r.retiring[len(live):])
	r.retiring = live
}
