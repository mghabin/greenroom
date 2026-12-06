package keys

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func kids(ks []*Key) []string {
	var out []string
	for _, k := range ks {
		out = append(out, k.ID)
	}
	return out
}

// A rotation signs with the new key at once and keeps publishing the old
// one for as long as asked; a keep of zero retires it at once (KEY-02).
func TestRing(t *testing.T) {
	k1, k2, k3 := &Key{ID: "k1"}, &Key{ID: "k2"}, &Key{ID: "k3"}
	r := NewRing(func() (*Key, error) { return k1, nil })
	t0 := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

	if got, _ := r.Published(t0); !slices.Equal(kids(got), []string{"k1"}) {
		t.Fatalf("before any rotation: %v", kids(got))
	}
	old, err := r.Rotate(k2, t0, 5*time.Minute)
	if err != nil || old != k1 {
		t.Fatalf("rotate: %v, %v", old, err)
	}
	if cur, _ := r.Current(); cur != k2 {
		t.Errorf("signs with %s, want k2", cur.ID)
	}
	if got, _ := r.Published(t0.Add(4 * time.Minute)); !slices.Equal(kids(got), []string{"k2", "k1"}) {
		t.Errorf("within the keep: %v", kids(got))
	}
	if ret := r.Retiring(t0); len(ret) != 1 || !ret[0].Until.Equal(t0.Add(5*time.Minute)) {
		t.Errorf("retiring: %+v", ret)
	}

	// Rotating again keeps both replaced keys, newest first, each until its own time.
	if _, err := r.Rotate(k3, t0.Add(time.Minute), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Published(t0.Add(2 * time.Minute)); !slices.Equal(kids(got), []string{"k3", "k2", "k1"}) {
		t.Errorf("two rotations: %v", kids(got))
	}
	if got, _ := r.Published(t0.Add(5 * time.Minute)); !slices.Equal(kids(got), []string{"k3", "k2"}) {
		t.Errorf("k1's time is up: %v", kids(got))
	}

	// A keep of zero retires the replaced key at once.
	k4 := &Key{ID: "k4"}
	if _, err := r.Rotate(k4, t0.Add(10*time.Minute), 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Published(t0.Add(10 * time.Minute)); !slices.Equal(kids(got), []string{"k4", "k2"}) {
		t.Errorf("keep zero: %v", kids(got))
	}
}

// A ring waits for its first key, and passes on the error when it could not
// be made.
func TestRingFirstKeyFails(t *testing.T) {
	broken := errors.New("no entropy")
	r := NewRing(func() (*Key, error) { return nil, broken })
	if _, err := r.Current(); !errors.Is(err, broken) {
		t.Errorf("current: %v", err)
	}
	if _, err := r.Published(time.Now()); !errors.Is(err, broken) {
		t.Errorf("published: %v", err)
	}
	if _, err := r.Rotate(&Key{ID: "k2"}, time.Now(), time.Minute); !errors.Is(err, broken) {
		t.Errorf("rotate: %v", err)
	}
}
