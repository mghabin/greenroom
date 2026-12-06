package checks

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/mutate"
)

// The IDs in the catalogue. Changing this list means renumbering, which
// ADR-008 forbids: add new checks with new IDs instead.
var wantIDs = []string{
	"CORE-01", "CORE-02", "CORE-03", "CORE-04", "CORE-05", "CORE-06",
	"SEC-01", "SEC-02", "SEC-03", "SEC-04", "SEC-05", "SEC-06", "SEC-07", "SEC-08", "SEC-09",
	"SEC-10", "SEC-11", "SEC-12", "SEC-13", "SEC-14", "SEC-15", "SEC-16", "SEC-17",
	"SVC-01", "SVC-02", "SVC-03", "SVC-04", "SVC-05", "SVC-06",
}

func TestCatalogueMetadata(t *testing.T) {
	all := All()
	if len(all) != len(wantIDs) {
		t.Fatalf("catalogue has %d checks, want %d", len(all), len(wantIDs))
	}
	idForm := regexp.MustCompile(`^(CORE|SEC|SVC)-[0-9]{2}$`)
	for i, c := range all {
		if c.ID != wantIDs[i] || !idForm.MatchString(c.ID) {
			t.Errorf("check %d has ID %q, want %q", i, c.ID, wantIDs[i])
		}
		if c.Title == "" || c.What == "" || c.Why == "" || c.Fix == "" {
			t.Errorf("%s: title, what, why and fix are all required (CHK-01)", c.ID)
		}
		for _, text := range []string{c.What, c.Why, c.Fix} {
			if !strings.HasSuffix(text, ".") {
				t.Errorf("%s: %q should be a sentence ending in a full stop", c.ID, text)
			}
		}
		if c.Severity != Error && c.Severity != Warning {
			t.Errorf("%s: severity %q", c.ID, c.Severity)
		}
		if len(c.Basis) == 0 {
			t.Errorf("%s: no basis", c.ID)
		}
		for _, b := range c.Basis {
			if b.Name == "" || b.Title == "" || !strings.HasPrefix(b.URL, "https://") {
				t.Errorf("%s: incomplete basis %+v", c.ID, b)
			}
		}
		wantSuite := map[string]Suite{"CORE": Core, "SEC": Security, "SVC": Services}[strings.Split(c.ID, "-")[0]]
		if c.Suite != wantSuite {
			t.Errorf("%s: suite %q, want %q", c.ID, c.Suite, wantSuite)
		}
		if len(c.Attempts) == 0 {
			t.Errorf("%s: no attempts", c.ID)
		}
		// The core suite checks that the tool works, the security suite that it rejects (REQUIREMENTS section 7).
		if (c.Suite == Security) != c.Negative() || (c.Expect != launch.Accepted && c.Expect != launch.Rejected) {
			t.Errorf("%s: suite %s expects %s", c.ID, c.Suite, c.Expect)
		}
		for j, a := range c.Attempts {
			if a.As != Instructor && a.As != Learner {
				t.Errorf("%s attempt %d: role %q", c.ID, j, a.As)
			}
			// Only a deep linking request, or the scenario's actions, make the
			// tool send something to judge; the actions follow a valid
			// resource link launch, and run only in the services suite.
			if (a.Judge != "") != (a.Message == lti.MessageDeepLinkingRequest || a.Actions) || (a.Message != "" && a.Message != lti.MessageDeepLinkingRequest) {
				t.Errorf("%s attempt %d: message %q with judge %q", c.ID, j, a.Message, a.Judge)
			}
			if a.Actions && (a.Message != "" || a.Mutation != nil || c.Suite != Services) || (c.Suite == Services) != a.Actions {
				t.Errorf("%s attempt %d: actions in the %s suite, with message %q", c.ID, j, c.Suite, a.Message)
			}
			if a.Condition != "" && (!a.Actions || under[a.Condition] == "") {
				t.Errorf("%s attempt %d: condition %q without actions, or undescribed", c.ID, j, a.Condition)
			}
			if a.Judge != "" && !strings.Contains(a.Describe(), "; ") {
				t.Errorf("%s attempt %d: %q does not say what is judged", c.ID, j, a.Describe())
			}
			// A negative check changes exactly one thing (CHK-03).
			if c.Negative() && (a.Mutation == nil || a.Mutation.Change == "" || a.Mutation.Stage == "") {
				t.Errorf("%s attempt %d: a negative attempt needs a described mutation", c.ID, j)
			}
			if m := a.Mutation; m != nil {
				hooks := 0
				for _, set := range []bool{m.Edit != nil, m.Sign != nil, m.Step != ""} {
					if set {
						hooks++
					}
				}
				if hooks != 1 {
					t.Errorf("%s attempt %d: a mutation changes one stage, this one sets %d hooks", c.ID, j, hooks)
				}
				if (m.Step != "") != (m.Stage == mutate.Flow) {
					t.Errorf("%s attempt %d: flow steps belong to the flow stage", c.ID, j)
				}
			}
		}
	}
	if c, ok := Lookup("sec-05"); !ok || c.ID != "SEC-05" {
		t.Fatal("Lookup should ignore case")
	}
	if _, ok := Lookup("SEC-99"); ok {
		t.Fatal("Lookup found a check that does not exist")
	}
	if all[0].ID != ControlID || all[0].Negative() {
		t.Fatal("the positive control must come first, so it runs before every negative check")
	}
}

// Each token mutation, applied to a valid launch, changes what its check says.
func TestCatalogueMutations(t *testing.T) {
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	k := mutate.Keys{Platform: key, Foreign: func() (*keys.Key, error) { return foreign, nil }}
	now := time.Unix(1_800_000_000, 0)
	env := mutate.Env{Now: now, Issuer: "https://lms.example", ClientID: "client-1"}
	fresh := func() mutate.Token {
		return mutate.Token{
			Header: jws.Header{Alg: "RS256", Typ: "JWT", Kid: key.ID},
			Claims: map[string]any{
				"iss": env.Issuer, "aud": env.ClientID, "azp": env.ClientID, "sub": "u1",
				"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": "n1",
				"name": "Kim", "email": "kim@example.com",
				lti.ClaimPrefix + "message_type":    "LtiResourceLinkRequest",
				lti.ClaimPrefix + "version":         "1.3.0",
				lti.ClaimPrefix + "deployment_id":   "dep-1",
				lti.ClaimPrefix + "target_link_uri": "http://localhost:5000/launch",
				lti.ClaimPrefix + "resource_link":   map[string]any{"id": "rl-1", "title": "Quiz"},
				lti.ClaimPrefix + "roles":           []string{"http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor"},
				lti.ClaimPrefix + "context":         map[string]any{"id": "c1"},
			},
		}
	}
	build := func(id string, attempt int) *jws.Token {
		t.Helper()
		c, _ := Lookup(id)
		compact, err := c.Attempts[attempt].Mutation.Build(fresh(), env, k)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		tok, err := jws.Parse(compact)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return tok
	}
	verifies := func(tok *jws.Token) bool { return tok.VerifyRS256(&key.Private.PublicKey) == nil }
	claim := func(tok *jws.Token, name string) any { return tok.Claims[lti.ClaimPrefix+name] }

	tok := build("CORE-03", 0)
	if len(tok.Claims) != len(required) || tok.Claims["name"] != nil || tok.Claims["azp"] != nil || !verifies(tok) {
		t.Errorf("CORE-03: %v", tok.Claims)
	}
	if rl := claim(tok, "resource_link").(map[string]any); len(rl) != 1 || rl["id"] != "rl-1" {
		t.Errorf("CORE-03 resource link: %v", rl)
	}
	if tok := build("CORE-04", 0); tok.Claims[vendorObjectClaim] == nil || tok.Claims[vendorListClaim] == nil || !verifies(tok) {
		t.Errorf("CORE-04: %v", tok.Claims)
	}
	if tok := build("SEC-01", 0); tok.Header.Kid != foreign.ID || verifies(tok) {
		t.Errorf("SEC-01: kid %q", tok.Header.Kid)
	}
	if tok := build("SEC-02", 0); tok.Header.Alg != "none" || len(tok.Signature) != 0 {
		t.Errorf("SEC-02: %+v", tok.Header)
	}
	if tok := build("SEC-03", 0); tok.Header.Alg != "HS256" || tok.Header.Kid != key.ID {
		t.Errorf("SEC-03: %+v", tok.Header)
	}
	if tok := build("SEC-04", 0); verifies(tok) || !strings.Contains(fmtAny(claim(tok, "roles")), "Administrator") {
		t.Errorf("SEC-04: %v", claim(tok, "roles"))
	}
	checks := map[string]func(*jws.Token) bool{
		"SEC-05": func(tok *jws.Token) bool { return tok.Claims["iss"] == "https://attacker.example" },
		"SEC-06": func(tok *jws.Token) bool { return tok.Claims["aud"] == otherClient },
		"SEC-07": func(tok *jws.Token) bool {
			aud, _ := tok.Claims["aud"].([]any)
			return len(aud) == 2 && aud[0] == env.ClientID && tok.Claims["azp"] == otherClient
		},
		"SEC-08": func(tok *jws.Token) bool { return tok.Claims["exp"].(float64) < float64(now.Unix()) },
		"SEC-09": func(tok *jws.Token) bool {
			return tok.Claims["iat"].(float64) > float64(now.Add(5*time.Minute).Unix()) &&
				tok.Claims["exp"].(float64) > tok.Claims["iat"].(float64)
		},
		"SEC-12": func(tok *jws.Token) bool { return claim(tok, "deployment_id") == "unknown-deployment" },
		"SEC-15": func(tok *jws.Token) bool {
			rl, _ := claim(tok, "resource_link").(map[string]any)
			return rl != nil && rl["id"] == nil && rl["title"] == "Quiz"
		},
		"SEC-16": func(tok *jws.Token) bool { _, ok := tok.Claims[lti.ClaimPrefix+"roles"]; return !ok },
		"SEC-17": func(tok *jws.Token) bool { return claim(tok, "target_link_uri") == "https://attacker.example/launch" },
	}
	for id, ok := range checks {
		if tok := build(id, 0); !ok(tok) || !verifies(tok) {
			t.Errorf("%s: unexpected token %v", id, tok.Claims)
		}
	}
	if tok := build("SEC-13", 0); claim(tok, "version") != nil {
		t.Errorf("SEC-13 first attempt keeps version")
	}
	if tok := build("SEC-13", 1); claim(tok, "version") != "1.1.0" {
		t.Errorf("SEC-13 second attempt: %v", claim(tok, "version"))
	}
	if tok := build("SEC-14", 0); claim(tok, "message_type") != nil {
		t.Errorf("SEC-14 first attempt keeps message_type")
	}
	if tok := build("SEC-14", 1); claim(tok, "message_type") != "LtiUnknownRequest" {
		t.Errorf("SEC-14 second attempt: %v", claim(tok, "message_type"))
	}
	// Each changed token differs from a valid one in nothing else.
	for _, id := range []string{"SEC-05", "SEC-06", "SEC-12", "SEC-16", "SEC-17"} {
		tok, base := build(id, 0), fresh().Claims
		diff := 0
		for name := range base {
			if fmtAny(tok.Claims[name]) != fmtAny(jsonRoundTrip(base[name])) {
				diff++
			}
		}
		if diff != 1 {
			t.Errorf("%s changes %d claims, want exactly 1", id, diff)
		}
	}
}

func fmtAny(v any) string { b, _ := json.Marshal(v); return string(b) }

func jsonRoundTrip(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}
