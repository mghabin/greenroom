package clock

import (
	"regexp"
	"testing"
	"time"
)

func TestFrozenAndParse(t *testing.T) {
	at, err := Parse("2026-12-01T09:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	now := Frozen(at)
	if !now().Equal(at) || !now().Equal(now()) {
		t.Fatal("a frozen clock must not move")
	}
	if _, err := Parse("yesterday"); err == nil {
		t.Fatal("want an error for a time that is not RFC 3339")
	}
}

func TestIDs(t *testing.T) {
	a, b := Seeded(42), Seeded(42)
	for i := 0; i < 3; i++ {
		if x, y := a.New("ex"), b.New("ex"); x != y {
			t.Fatalf("same seed, different IDs: %s %s", x, y)
		}
	}
	if Seeded(1).New("") == Seeded(2).New("") {
		t.Fatal("different seeds gave the same ID")
	}
	var r IDs
	id := r.New("mh")
	if !regexp.MustCompile(`^mh_[0-9a-f]{24}$`).MatchString(id) || id == r.New("mh") {
		t.Fatalf("random IDs: %s", id)
	}
}
