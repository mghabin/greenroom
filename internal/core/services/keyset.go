package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mghabin/greenroom/internal/core/events"
)

// privateParts are the members of an RSA JWK that only a private key has
// (RFC 7518, section 6.3.2).
var privateParts = []string{"d", "p", "q", "dp", "dq", "qi"}

// AuditKeySet checks the key set a tool publishes against the kid of a JWT
// the tool signed (CORE-06): the JWT names its key, the set has exactly one
// key with that name, and no key in the set gives away private parts. body
// is the key set as fetched from the tool's jwks_url. Every rule is
// returned, pass or fail.
func AuditKeySet(body []byte, kid string) []events.Check {
	checks := []events.Check{rule("kid", "names the key that signed it", kid, "the kid of a key in the key set", kid != "",
		"Put your signing key's kid in the JWT header, so platforms pick the right key and you can rotate keys.")}
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	err := json.Unmarshal(body, &set)
	if err == nil && len(set.Keys) == 0 {
		err = errors.New("it has no keys")
	}
	checks = append(checks, rule("key set", "is a JSON Web Key Set with keys", errText(err), `{"keys": [...]}`, err == nil,
		`Serve {"keys": [...]} at your jwks_url, with your public key in it.`))
	if err != nil {
		return checks
	}

	var exposed, kids []string
	named := 0
	for i, k := range set.Keys {
		id, _ := k["kid"].(string)
		name := id
		if name == "" {
			name = fmt.Sprintf("#%d", i+1)
		}
		kids = append(kids, name)
		if id != "" && id == kid {
			named++
		}
		var parts []string
		for _, p := range privateParts {
			if _, ok := k[p]; ok {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			exposed = append(exposed, fmt.Sprintf("key %s has %s", name, strings.Join(parts, ", ")))
		}
	}
	checks = append(checks, rule("key set", "publishes no private key parts", strings.Join(exposed, "; "), "public keys only", len(exposed) == 0,
		"Publish only public keys: kty, kid, n, e, alg and use. Anyone who reads d, p or q can sign as your tool, so make a new key pair."))
	if kid != "" {
		checks = append(checks, rule("kid", "names exactly one key in the key set", kid, "one of "+strings.Join(kids, ", "), named == 1,
			"Publish the key you sign with under the kid in the JWT header, and give every key its own kid."))
	}
	return checks
}
