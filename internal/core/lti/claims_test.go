package lti

import (
	"strings"
	"testing"
)

func TestDescribe(t *testing.T) {
	c, ok := DescribeClaim(ClaimPrefix + "roles")
	if !ok || c.Short != "roles" || !strings.HasPrefix(c.Spec, "https://www.imsglobal.org/") || c.Meaning == "" {
		t.Fatalf("roles: %+v", c)
	}
	if c, ok := DescribeClaim("https://example.com/vendor"); ok || c.Short != "https://example.com/vendor" {
		t.Fatalf("unknown claim: %+v %v", c, ok)
	}
	if c, ok := DescribeClaim(DeepLinkingPrefix + "deep_linking_settings"); !ok || c.Short != "deep_linking_settings" || !strings.Contains(c.Spec, "/lti-dl/") {
		t.Fatalf("deep_linking_settings: %+v %v", c, ok)
	}
	if h, ok := DescribeHeader("alg"); !ok || !strings.Contains(h.Meaning, "RS256") {
		t.Fatalf("alg: %+v", h)
	}
	for name, c := range claims {
		if c.Meaning == "" || !strings.HasPrefix(c.Spec, "https://") {
			t.Errorf("%s is not fully described: %+v", name, c)
		}
	}
}
