package checks

import (
	"errors"
	"strings"
	"testing"
)

func ids(cs []*Check) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return strings.Join(out, " ")
}

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"SEC-05": "SEC-05", "sec-5": "SEC-05", "sec5": "SEC-05", " Core-1 ": "CORE-01", "SEC-005": "SEC-05", "x": "X",
	} {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSelect(t *testing.T) {
	cases := []struct {
		name    string
		sel     Selection
		want    string
		skipped string
		control bool
	}{
		{"everything by default", Selection{}, strings.Join(wantIDs, " "), "", false},
		{"core suite", Selection{Suites: []string{"core"}}, "CORE-01 CORE-02 CORE-03 CORE-04", "", false},
		{"security suite adds the control", Selection{Suites: []string{"Security"}},
			"CORE-01 " + strings.Join(wantIDs[4:], " "), "", true},
		{"one check, loosely typed", Selection{Checks: []string{"sec5"}}, "CORE-01 SEC-05", "", true},
		{"comma-separated, catalogue order", Selection{Checks: []string{"SEC-10,CORE-02", "SEC-01"}}, "CORE-01 CORE-02 SEC-01 SEC-10", "", true},
		{"positive only needs no control", Selection{Checks: []string{"CORE-03"}}, "CORE-03", "", false},
		{"suite and check add up", Selection{Suites: []string{"core"}, Checks: []string{"SEC-02"}},
			"CORE-01 CORE-02 CORE-03 CORE-04 SEC-02", "", false},
		{"skip", Selection{Suites: []string{"core"}, Skip: []string{"core-4", "CORE-02"}}, "CORE-01 CORE-03", "CORE-02 CORE-04", false},
		{"skipping the control keeps it out", Selection{Checks: []string{"SEC-01"}, Skip: []string{"CORE-01"}}, "SEC-01", "CORE-01", false},
		{"services suite is empty for now", Selection{Suites: []string{"services"}}, "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := Select(c.sel)
			if err != nil {
				t.Fatal(err)
			}
			if ids(p.Checks) != c.want || ids(p.Skipped) != c.skipped || p.Control != c.control {
				t.Fatalf("got %q skipped %q control %v\nwant %q skipped %q control %v",
					ids(p.Checks), ids(p.Skipped), p.Control, c.want, c.skipped, c.control)
			}
		})
	}
}

func TestSelectErrors(t *testing.T) {
	cases := []struct {
		sel  Selection
		want string
	}{
		{Selection{Suites: []string{"securty"}}, `no suite "securty"`},
		{Selection{Checks: []string{"SEC-18"}}, "Did you mean SEC-17"},
		{Selection{Checks: []string{"CORE-1O"}}, "Did you mean CORE-01"},
		{Selection{Skip: []string{"nope"}}, `no check "nope"`},
	}
	for _, c := range cases {
		_, err := Select(c.sel)
		var se *SelectionError
		if !errors.As(err, &se) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Select(%+v): %v, want a SelectionError mentioning %q", c.sel, err, c.want)
		}
	}
	if _, err := Find("SEC-99"); err == nil || !strings.Contains(err.Error(), "greenroom explain") {
		t.Errorf("Find: %v", err)
	}
}

func TestDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		d    int
	}{{"", "", 0}, {"SEC-01", "SEC-01", 0}, {"SEC-1", "SEC-01", 1}, {"kitten", "sitting", 3}, {"", "abc", 3}} {
		if got := distance(c.a, c.b); got != c.d {
			t.Errorf("distance(%q, %q) = %d, want %d", c.a, c.b, got, c.d)
		}
	}
}
