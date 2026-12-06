package services

import "testing"

func TestScopeMeaning(t *testing.T) {
	for _, scope := range append([]string{ScopeMemberships}, AGSScopes...) {
		if ScopeMeaning(scope) == "" {
			t.Errorf("%s has no meaning", scope)
		}
	}
	if m := ScopeMeaning("https://example.com/scope/unknown"); m != "" {
		t.Errorf("an unknown scope means %q", m)
	}
}
