package checks

//go:generate go run ../../tools/refdocs -page checks -out ../../../docs/reference/checks.md

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/mutate"
)

// The public rules checks are based on (REQUIREMENTS section 7, basis key).
var (
	basisCore = Basis{"Core", "LTI Core 1.3", "https://www.imsglobal.org/spec/lti/v1p3/"}
	basisSF   = Basis{"SF", "1EdTech Security Framework 1.0", "https://www.imsglobal.org/spec/security/v1p0/"}
	basisDL   = Basis{"DL", "LTI Deep Linking 2.0", "https://www.imsglobal.org/spec/lti-dl/v2p0/"}
	basisIG   = Basis{"IG", "LTI Advantage Implementation Guide", "https://www.imsglobal.org/spec/lti/v1p3/impl/"}
	basisOIDC = Basis{"OIDC", "OpenID Connect Core 1.0", "https://openid.net/specs/openid-connect-core-1_0.html"}
	basisJWT  = Basis{"RFC 8725", "JSON Web Token Best Current Practices", "https://www.rfc-editor.org/rfc/rfc8725"}
	basisAGS  = Basis{"AGS", "LTI Assignment and Grade Services 2.0", "https://www.imsglobal.org/spec/lti-ags/v2p0/"}
	basisNRPS = Basis{"NRPS", "LTI Names and Role Provisioning Services 2.0", "https://www.imsglobal.org/spec/lti-nrps/v2p0/"}
)

// otherClient is a client ID that belongs to some other tool.
const otherClient = "another-tool"

// required are the claims an LTI resource-link launch must carry (LTI Core
// 1.3 sections 5.3 and 5.4, OpenID Connect Core section 2).
var required = []string{
	"iss", "aud", "sub", "exp", "iat", "nonce",
	lti.ClaimPrefix + "message_type",
	lti.ClaimPrefix + "version",
	lti.ClaimPrefix + "deployment_id",
	lti.ClaimPrefix + "target_link_uri",
	lti.ClaimPrefix + "resource_link",
	lti.ClaimPrefix + "roles",
}

// Vendor extension claims sent by CORE-04.
const (
	vendorObjectClaim = "https://lms.example.com/claim/extension"
	vendorListClaim   = "https://lms.example.com/claim/features"
)

func valid(as Role) Attempt { return Attempt{As: as} }

// deepLinking is a deep linking request as an instructor, with what the tool
// sends back judged.
func deepLinking(j Judge) Attempt {
	return Attempt{As: Instructor, Message: lti.MessageDeepLinkingRequest, Judge: j}
}

// serviceCalls is a valid launch as an instructor, then the scenario's
// actions, with the service calls they make the tool send judged.
func serviceCalls(j Judge) Attempt {
	return Attempt{As: Instructor, Actions: true, Judge: j}
}

// serviceCallsUnder is serviceCalls with the platform answering under a condition.
func serviceCallsUnder(c Condition, j Judge) Attempt {
	return Attempt{As: Instructor, Actions: true, Condition: c, Judge: j}
}

func changed(stage mutate.Stage, change string, edit func(*mutate.Token, mutate.Env)) Attempt {
	return Attempt{As: Instructor, Mutation: &mutate.Mutation{Stage: stage, Change: change, Edit: edit}}
}

func signed(stage mutate.Stage, change string, sign func(*mutate.Token, mutate.Keys) (string, error)) Attempt {
	return Attempt{As: Instructor, Mutation: &mutate.Mutation{Stage: stage, Change: change, Sign: sign}}
}

func flow(step mutate.Step, change string) Attempt {
	return Attempt{As: Instructor, Mutation: &mutate.Mutation{Stage: mutate.Flow, Change: change, Step: step}}
}

// shiftTimes moves iat and exp relative to the platform's clock.
func shiftTimes(iat, exp time.Duration) func(*mutate.Token, mutate.Env) {
	return func(t *mutate.Token, env mutate.Env) {
		t.Claims["iat"] = env.Now.Add(iat).Unix()
		t.Claims["exp"] = env.Now.Add(exp).Unix()
	}
}

// onlyRequired keeps the required claims and only the id of the resource link.
func onlyRequired(t *mutate.Token, _ mutate.Env) {
	maps.DeleteFunc(t.Claims, func(name string, _ any) bool { return !slices.Contains(required, name) })
	if rl, ok := t.Claims[lti.ClaimPrefix+"resource_link"].(map[string]any); ok {
		t.Claims[lti.ClaimPrefix+"resource_link"] = map[string]any{"id": rl["id"]}
	}
}

// withoutResourceLinkID keeps the resource link claim but drops its id.
func withoutResourceLinkID(t *mutate.Token, _ mutate.Env) {
	rl, _ := t.Claims[lti.ClaimPrefix+"resource_link"].(map[string]any)
	out := map[string]any{}
	for k, v := range rl {
		if k != "id" {
			out[k] = v
		}
	}
	t.Claims[lti.ClaimPrefix+"resource_link"] = out
}

var catalogue = []*Check{
	// Core suite: the tool must work.
	{
		ID: "CORE-01", Title: "accepts an instructor resource-link launch", Suite: Core, Severity: Error,
		Basis:  []Basis{basisCore},
		What:   "Launches the tool as an instructor with a complete, valid ID token.",
		Why:    "This is the launch every LMS sends. It is also the positive control: until it passes, a rejection proves nothing, so the security checks are inconclusive.",
		Fix:    "Read the tool's response above, or open the exchange: in the inspector under greenroom up, or with greenroom test --html. Usually the tool's registration (issuer, client ID, deployment ID, key set URL) does not match Greenroom's. If the tool accepted an earlier Greenroom's launches, it may still trust that run's key: each run signs with a new key unless --key or the scenario's options.key names a file, as greenroom init's scenario does. Tools that cache the key set may also wait before they fetch it again, such as 30 s with jose; give Greenroom a key file, or restart the tool.",
		Expect: launch.Accepted, Attempts: []Attempt{valid(Instructor)},
	},
	{
		ID: "CORE-02", Title: "accepts a learner resource-link launch", Suite: Core, Severity: Error,
		Basis:  []Basis{basisCore},
		What:   "Launches the tool as a learner with a complete, valid ID token.",
		Why:    "Most launches come from learners. Tools that only handle instructor roles fail in the first class that uses them.",
		Fix:    "Map the learner role URI http://purl.imsglobal.org/vocab/lis/v2/membership#Learner to your student role, and do not require instructor-only claims.",
		Expect: launch.Accepted, Attempts: []Attempt{valid(Learner)},
	},
	{
		ID: "CORE-03", Title: "accepts a launch with only the required claims", Suite: Core, Severity: Error,
		Basis:  []Basis{basisCore},
		What:   "Launches with only the claims LTI requires: no name, email, context, platform, presentation or custom claims, and no resource link title.",
		Why:    "These claims are optional, and platforms leave them out, for example when privacy settings hide names and email addresses.",
		Fix:    "Treat every optional claim as possibly missing and fall back to sensible defaults.",
		Expect: launch.Accepted, Attempts: []Attempt{
			changed(mutate.Claims, "only the required claims", onlyRequired),
		},
	},
	{
		ID: "CORE-04", Title: "accepts unknown extra claims", Suite: Core, Severity: Warning,
		Basis:  []Basis{basisCore},
		What:   "Launches with two vendor extension claims the tool has never seen.",
		Why:    "Platforms add their own claims. A tool that rejects claims it does not know breaks when an LMS adds one.",
		Fix:    "Ignore claims you do not use instead of validating the token against a closed list.",
		Expect: launch.Accepted, Attempts: []Attempt{
			changed(mutate.Claims, "two vendor extension claims added", func(t *mutate.Token, _ mutate.Env) {
				t.Claims[vendorObjectClaim] = map[string]any{"vendor": "Example LMS", "tier": "campus"}
				t.Claims[vendorListClaim] = []string{"beta-gradebook", "dark-mode"}
			}),
		},
	},
	{
		ID: "CORE-05", Title: "answers a deep-linking request with a valid signed response", Suite: Core, Severity: Error,
		Basis:  []Basis{basisDL},
		What:   "Sends the tool a deep linking request as an instructor, then checks the response it posts to the request's return URL: its signature, iss, aud, nonce, deployment, message type, version, the data sent back unchanged, and every content item.",
		Why:    "Deep linking is how teachers add a tool's content to a course. A response the platform cannot verify, or with content it does not accept, adds nothing, and the teacher sees an error after picking.",
		Fix:    "Sign the response with your key, set iss to your client ID and aud to the platform's issuer, send back data from deep_linking_settings unchanged, and send only the content item types it accepts. The exchange lists each rule the response failed. The check is skipped when the tool has no deep_linking_url, or answers with a page such as a content picker instead of a response, as Greenroom's browser does not pick content.",
		Expect: launch.Accepted, Attempts: []Attempt{deepLinking(JudgeResponse)},
	},
	{
		ID: "CORE-06", Title: "publishes a JWKS with the key it signs its messages with", Suite: Core, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Sends the tool a deep linking request, then checks that its response is signed with RS256 by a key from the key set at the tool's jwks_url.",
		Why:    "Platforms verify what a tool signs, its deep linking responses and its token requests, with the keys it publishes. A key missing from the set, or an old one left after a rotation, fails every one of them.",
		Fix:    "Publish your current public key at your key set URL, with the kid you put in the JWT header, and keep the previous key there while you rotate. The check is skipped when the scenario gives the tool's key as public_key instead of jwks_url.",
		Expect: launch.Accepted, Attempts: []Attempt{deepLinking(JudgeKeySet)},
	},

	// Security suite: the tool must reject.
	{
		ID: "SEC-01", Title: "rejects a token signed by an unknown key", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Signs the ID token with an RSA key that is not in the platform's key set, and names that key in kid.",
		Why:    "Anyone can make an RSA key. A tool that accepts a key it cannot find in the platform's key set accepts tokens from anyone.",
		Fix:    "Fetch the platform's JWKS from its registered URL, look up the key by kid, and reject the token if there is no such key.",
		Expect: launch.Rejected, Attempts: []Attempt{
			signed(mutate.Signature, "signed by a key not in the platform's JWKS", mutate.SignForeign),
		},
	},
	{
		ID: "SEC-02", Title: "rejects an unsigned token (alg: none)", Suite: Security, Severity: Error,
		Basis:  []Basis{basisJWT},
		What:   "Sends the ID token with alg set to none and no signature.",
		Why:    "An unsigned token can say anything. Some JWT libraries accept alg none unless told not to.",
		Fix:    "Accept only RS256, set in your code, never taken from the token's header.",
		Expect: launch.Rejected, Attempts: []Attempt{
			signed(mutate.Header, "alg set to none, signature removed", mutate.Unsigned),
		},
	},
	{
		ID: "SEC-03", Title: "rejects an HS256 token signed with the platform's public key", Suite: Security, Severity: Error,
		Basis:  []Basis{basisJWT},
		What:   "Signs the ID token with HS256, using the platform's public key in PEM form as the HMAC secret.",
		Why:    "The public key is public. A verifier that lets the token choose the algorithm checks this HMAC with that key and accepts a forged token.",
		Fix:    "Pin the algorithm to RS256 and pass the verifier an RSA key object, never raw key bytes.",
		Expect: launch.Rejected, Attempts: []Attempt{
			signed(mutate.Header, "alg set to HS256, keyed with the platform's public key", mutate.HS256WithPublicKey),
		},
	},
	{
		ID: "SEC-04", Title: "rejects a token whose payload was changed after signing", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Signs a valid ID token, then changes its roles to Administrator and keeps the old signature.",
		Why:    "If the signature is not checked against the payload, a user can edit their own token and become an administrator.",
		Fix:    "Verify the signature over the exact header and payload you received before reading any claim.",
		Expect: launch.Rejected, Attempts: []Attempt{
			signed(mutate.Signature, "roles changed to Administrator after signing", mutate.EditAfterSigning(func(c map[string]any) {
				c[lti.ClaimPrefix+"roles"] = []string{
					"http://purl.imsglobal.org/vocab/lis/v2/membership#Administrator",
					"http://purl.imsglobal.org/vocab/lis/v2/system/person#Administrator",
				}
			})),
		},
	},
	{
		ID: "SEC-05", Title: "rejects the wrong issuer", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Sets iss to another platform's issuer. The signature is valid.",
		Why:    "A tool registered with several platforms must not let one platform launch as another.",
		Fix:    "Check that iss is the issuer you registered for this client ID, with an exact string match.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "iss set to https://attacker.example", mutate.SetClaim("iss", "https://attacker.example")),
		},
	},
	{
		ID: "SEC-06", Title: "rejects an audience that is not its client ID", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Sets aud to another tool's client ID. The signature is valid.",
		Why:    "A token the platform issued for another tool would otherwise log users in to this one.",
		Fix:    "Check that aud is, or contains, your client ID.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "aud set to "+otherClient, mutate.SetClaim("aud", otherClient)),
		},
	},
	{
		ID: "SEC-07", Title: "rejects several audiences without a matching azp", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF, basisOIDC},
		What:   "Lists the tool and another tool in aud, and names the other tool in azp.",
		Why:    "When a token has several audiences, azp names the party it was issued to. This token was issued to another tool.",
		Fix:    "When aud has more than one value, require azp and check that it equals your client ID.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "aud lists "+otherClient+" too, and azp names it", func(t *mutate.Token, env mutate.Env) {
				t.Claims["aud"] = []string{env.ClientID, otherClient}
				t.Claims["azp"] = otherClient
			}),
		},
	},
	{
		ID: "SEC-08", Title: "rejects an expired token", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Sends a token issued 15 minutes ago that expired 10 minutes ago.",
		Why:    "Without an expiry check, a token captured once can be used for ever.",
		Fix:    "Reject tokens whose exp is in the past, allowing at most a minute or two of clock skew.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "exp 10 minutes ago, iat 15 minutes ago", shiftTimes(-15*time.Minute, -10*time.Minute)),
		},
	},
	{
		ID: "SEC-09", Title: "rejects a token issued in the future", Suite: Security, Severity: Warning,
		Basis:  []Basis{basisSF},
		What:   "Sends a token whose iat is 10 minutes in the future, beyond any sensible clock skew.",
		Why:    "A token from the future points at a forged token or a badly wrong clock, and it stays valid longer than it should.",
		Fix:    "Reject tokens whose iat is later than now plus a small skew allowance. Many JWT libraries do not check iat on their own: jose's jwtVerify, for one, checks it only with maxTokenAge.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "iat 10 minutes in the future", shiftTimes(10*time.Minute, 15*time.Minute)),
		},
	},
	{
		ID: "SEC-10", Title: "rejects a replayed nonce", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Completes a valid launch, then sends its ID token again from the same browser: once posted again as it was, and once in answer to a new login, with that login's state.",
		Why:    "Anyone who captures one launch can replay it as that user.",
		Fix:    "Check that the token's nonce is the one you issued for this login, store each nonce you accept and refuse it the second time, and make state single-use.",
		Expect: launch.Rejected, Attempts: []Attempt{
			flow(mutate.Replay, "the accepted launch posted again"),
			flow(mutate.ReplayInNewLogin, "the accepted launch's ID token sent in answer to a new login"),
		},
	},
	{
		ID: "SEC-11", Title: "rejects a launch with the wrong state, or no login first", Suite: Security, Severity: Error,
		Basis:  []Basis{basisSF, basisOIDC},
		What:   "Answers the tool's login with a state value it did not send. Then, from a fresh browser, posts a signed ID token with no login before it.",
		Why:    "State binds the launch to the browser that started it. Without that check an attacker can log a victim in to the attacker's account, or skip the login entirely.",
		Fix:    "Store state in a cookie or session at login, require the posted state to match it, and refuse launches that arrive with none.",
		Expect: launch.Rejected, Attempts: []Attempt{
			flow(mutate.WrongState, "state does not match the one the tool sent"),
			flow(mutate.NoLogin, "ID token posted with no login first"),
		},
	},
	{
		ID: "SEC-12", Title: "rejects an unknown deployment", Suite: Security, Severity: Error,
		Basis:  []Basis{basisCore, basisIG},
		What:   "Sets deployment_id to a deployment the tool was never given. The signature is valid.",
		Why:    "Tools map deployments to customers. An unknown deployment would land users in the wrong account, or in none.",
		Fix:    "Look up the deployment ID for this issuer and client ID, and reject launches from deployments you do not know.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "deployment_id set to unknown-deployment", mutate.SetClaim(lti.ClaimPrefix+"deployment_id", "unknown-deployment")),
		},
	},
	{
		ID: "SEC-13", Title: "rejects a missing or wrong LTI version", Suite: Security, Severity: Warning,
		Basis:  []Basis{basisCore},
		What:   "Leaves out the version claim, then sets it to 1.1.0.",
		Why:    "The version tells the tool how to read the message. Guessing it hides integration bugs.",
		Fix:    "Require the version claim to be 1.3.0.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "version claim removed", mutate.DeleteClaims(lti.ClaimPrefix+"version")),
			changed(mutate.Claims, "version set to 1.1.0", mutate.SetClaim(lti.ClaimPrefix+"version", "1.1.0")),
		},
	},
	{
		ID: "SEC-14", Title: "rejects a missing or unknown message type", Suite: Security, Severity: Warning,
		Basis:  []Basis{basisCore},
		What:   "Leaves out the message_type claim, then sets it to a type that does not exist.",
		Why:    "A tool that does not check the message type may treat a deep-linking or other message as a launch.",
		Fix:    "Dispatch on message_type and reject values you do not handle.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "message_type removed", mutate.DeleteClaims(lti.ClaimPrefix+"message_type")),
			changed(mutate.Claims, "message_type set to LtiUnknownRequest", mutate.SetClaim(lti.ClaimPrefix+"message_type", "LtiUnknownRequest")),
		},
	},
	{
		ID: "SEC-15", Title: "rejects a resource-link launch with no resource link ID", Suite: Security, Severity: Warning,
		Basis:  []Basis{basisCore},
		What:   "Keeps the resource link claim but leaves out its id.",
		Why:    "The resource link ID is how a tool tells placements apart. Without it, grades and settings end up on the wrong activity.",
		Fix:    "Require resource_link.id in resource-link launches.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "resource_link.id removed", withoutResourceLinkID),
		},
	},
	{
		ID: "SEC-16", Title: "rejects a launch with no roles claim", Suite: Security, Severity: Warning,
		Basis:  []Basis{basisCore},
		What:   "Leaves out the roles claim.",
		Why:    "The roles claim is required, even if empty. A tool that assumes a default role when it is missing may grant the wrong one.",
		Fix:    "Require the roles claim. An empty list is valid and means no roles.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "roles claim removed", mutate.DeleteClaims(lti.ClaimPrefix+"roles")),
		},
	},
	{
		ID: "SEC-17", Title: "rejects a target_link_uri outside its own domain", Suite: Security, Severity: Error,
		Basis:  []Basis{basisIG},
		What:   "Sets the target_link_uri claim to a URL on another domain. The signature is valid.",
		Why:    "A tool that redirects to target_link_uri without checking it is an open redirect, signed by the LMS. A tool that ignores the claim also accepts a launch meant for another tool's address, so check it even if you never redirect.",
		Fix:    "Check that target_link_uri is one of your own URLs before you redirect to it or accept the launch.",
		Expect: launch.Rejected, Attempts: []Attempt{
			changed(mutate.Claims, "target_link_uri set to https://attacker.example/launch",
				mutate.SetClaim(lti.ClaimPrefix+"target_link_uri", "https://attacker.example/launch")),
		},
	},

	// Services suite: what the tool sends. Each check launches the tool as an
	// instructor and runs the scenario's actions (CFG-08), then judges the
	// calls they made the tool send.
	{
		ID: "SVC-01", Title: "requests tokens with a valid client assertion", Suite: Services, Severity: Error,
		Basis:  []Basis{basisSF},
		What:   "Launches the tool as an instructor and runs the scenario's actions, then checks every token request behind the service calls they made, including one for a token the tool kept from earlier: the client credentials grant, an RS256 client assertion signed by the tool's key, iss and sub its client ID, aud the token endpoint, iat not in the future, exp in the future and at most an hour after iat, and a jti never used before.",
		Why:    "A platform refuses a token for an assertion it cannot verify, and every grade and roster call after it fails. An assertion that lasts for hours can be replayed for hours by anyone who captures it.",
		Fix:    "Sign a new assertion for each token request: iss and sub your client ID, aud the token endpoint, exp a few minutes after iat (five is typical), and a new random jti. The exchanges list each rule a request failed. The check is skipped when the scenario gives the tool no actions, or its actions made it ask for no token.",
		Expect: launch.Accepted, Attempts: []Attempt{serviceCalls(JudgeAssertions)},
	},
	{
		ID: "SVC-02", Title: "asks only for scopes it was granted", Suite: Services, Severity: Warning,
		Basis:  []Basis{basisSF},
		What:   "Runs the scenario's actions after a launch, then checks that the token requests behind the calls they made ask for at least one scope, and only for scopes in the tool's registration.",
		Why:    "A platform grants a token only the scopes it registered for the tool, or refuses it. A tool that asks for more gets less than it expects, and its calls fail where it does not look for the cause.",
		Fix:    "Ask for the scopes your calls need, from the scope list in the launch's service claims. The check is skipped when the scenario gives the tool no actions, or its actions made it ask for no token.",
		Expect: launch.Accepted, Attempts: []Attempt{serviceCalls(JudgeScopes)},
	},
	{
		ID: "SVC-03", Title: "sends the right media types in Accept and Content-Type", Suite: Services, Severity: Warning,
		Basis:  []Basis{basisAGS, basisNRPS},
		What:   "Runs the scenario's actions after a launch, then checks the Accept header of every grade and roster call they made the tool send, and the Content-Type of every body: the media types Assignment and Grade Services and Names and Role Provisioning Services define, such as application/vnd.ims.lis.v1.score+json for a score.",
		Why:    "Greenroom reads other JSON anyway, but platforms may answer a call with the wrong media type with 406 or 415, or with a format the tool does not expect.",
		Fix:    "Send Accept and Content-Type as the specifications say: application/vnd.ims.lis.v2.lineitemcontainer+json and application/vnd.ims.lis.v2.lineitem+json for line items, application/vnd.ims.lis.v1.score+json for scores, application/vnd.ims.lis.v2.resultcontainer+json for results, and application/vnd.ims.lti-nrps.v2.membershipcontainer+json for the roster. The check is skipped when the scenario gives the tool no actions, or its actions made no grade or roster call.",
		Expect: launch.Accepted, Attempts: []Attempt{serviceCalls(JudgeMediaTypes)},
	},
	{
		ID: "SVC-04", Title: "posts well-formed scores", Suite: Services, Severity: Error,
		Basis:  []Basis{basisAGS},
		What:   "Runs the scenario's actions after a launch, then checks every score they made the tool post: JSON with the userId of a member of the context, an ISO 8601 timestamp with a time zone and sub-second precision, activityProgress and gradingProgress from the AGS values, and scoreMaximum above 0 with any scoreGiven of 0 or more.",
		Why:    "Platforms refuse a malformed score, and the learner's grade never arrives. Without sub-second precision, two updates in one second can be applied in the wrong order.",
		Fix:    "Post each score as application/vnd.ims.lis.v1.score+json with userId, a timestamp such as 2026-12-01T09:00:00.000Z, activityProgress, gradingProgress, and scoreGiven with scoreMaximum. A score no newer than the last one is ignored, as on any platform, but does not count against the tool: sending the same score again is safe. The check is skipped when the scenario gives the tool no actions, or its actions made it post no score.",
		Expect: launch.Accepted, Attempts: []Attempt{serviceCalls(JudgeScores)},
	},
	{
		ID: "SVC-05", Title: `follows Link: rel="next" when it reads a roster that spans pages`, Suite: Services, Severity: Warning,
		Basis:  []Basis{basisNRPS},
		What:   `Runs the scenario's actions after a launch while Greenroom answers the roster one member per page, whatever limit the tool asks for, then checks that the tool requested every page a Link: rel="next" header pointed to.`,
		Why:    "Platforms page large rosters at a size they choose. A tool that reads only the first page sees part of the class: the rest cannot be graded, invited or synced.",
		Fix:    `After each roster page, request the URL in its Link header with rel="next", as given, until a page has none. The check is skipped when the scenario gives the tool no actions, its actions read no roster, or the roster has one member, so it fits on one page.`,
		Expect: launch.Accepted, Attempts: []Attempt{serviceCallsUnder(PagedRoster, JudgePaging)},
	},
	{
		ID: "SVC-06", Title: "calls only the service URLs the platform advertised", Suite: Services, Severity: Warning,
		Basis:  []Basis{basisAGS, basisNRPS},
		What:   "Runs the scenario's actions after a launch while every service URL Greenroom gives the tool has a query, as Moodle's line item URLs do: the launch's claims, line item IDs and next page links. Then checks that every grade and roster call kept that query, reached an endpoint Greenroom serves, and named a context and line item Greenroom gave the tool.",
		Why:    "Each platform has its own URLs. A tool that builds them from a pattern, drops their query, or adds /scores after the query instead of to the path, works on one LMS and fails on the next.",
		Fix:    "Use the URLs from the launch's claims and the platform's answers as they are. For scores and results, add /scores or /results to the line item URL's path and keep its query, as AGS requires. The check is skipped when the scenario gives the tool no actions, or its actions made no grade or roster call.",
		Expect: launch.Accepted, Attempts: []Attempt{serviceCallsUnder(QueryInServiceURLs, JudgeServiceURLs)},
	},
}

// All returns every check, in catalogue order.
func All() []*Check { return slices.Clone(catalogue) }

// Lookup finds a check by ID, ignoring case.
func Lookup(id string) (*Check, bool) {
	for _, c := range catalogue {
		if strings.EqualFold(c.ID, id) {
			return c, true
		}
	}
	return nil, false
}
