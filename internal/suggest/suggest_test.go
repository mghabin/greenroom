package suggest

import "testing"

func TestDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		d    int
	}{
		{"", "", 0}, {"SEC-01", "SEC-01", 0}, {"SEC-1", "SEC-01", 1}, {"kitten", "sitting", 3},
		{"", "abc", 3}, {"abc", "", 3}, {"scenaro", "scenario", 1}, {"tset", "test", 2},
	} {
		if got := Distance(c.a, c.b); got != c.d {
			t.Errorf("Distance(%q, %q) = %d, want %d", c.a, c.b, got, c.d)
		}
	}
}

func TestClosest(t *testing.T) {
	options := []string{"up", "test", "init", "explain", "doctor", "tool-login-url", "tool-launch-url"}
	for _, c := range []struct {
		word, want string
		ok         bool
	}{
		{"tset", "test", true},                 // two letters swapped
		{"TEST", "test", true},                 // case does not matter
		{"inti", "init", true},                 // two letters swapped
		{"explian", "explain", true},           // two letters swapped
		{"upp", "up", true},                    // one extra letter
		{"tool-login", "tool-login-url", true}, // too far, but a prefix
		{"tool-la", "tool-launch-url", true},   // a prefix
		{"zz", "", false},                      // two edits from "up", but too short for two
		{"to", "", false},                      // likewise; and prefixes need three letters
		{"deploy", "", false},
		{"xyz", "", false},
	} {
		got, ok := Closest(c.word, options)
		if got != c.want || ok != c.ok {
			t.Errorf("Closest(%q) = %q, %v; want %q, %v", c.word, got, ok, c.want, c.ok)
		}
	}
	if _, ok := Closest("anything", nil); ok {
		t.Error("Closest with no options found one")
	}
}
