<!-- Generated from internal/core/checks by go generate. Edit the catalogue, not this page. -->

# Check reference

Greenroom has 29 checks. Each one changes a single thing in an otherwise valid launch, so a failure points at one rule. A check's ID never changes ([ADR-008](../adr/008-permanent-check-ids.md)). Run one with `greenroom test --check ID`, or read it in the terminal with `greenroom explain ID`.

A security check counts only if the positive control, CORE-01, passed in the same run: until a valid launch is accepted, a rejection proves nothing.

The security checks send broken and forged launches, only ever to the tool your scenario names. Test only tools you own or are authorised to test.

| ID | Check | Suite | Severity |
|---|---|---|---|
| [CORE-01](#core-01) | accepts an instructor resource-link launch | core | error |
| [CORE-02](#core-02) | accepts a learner resource-link launch | core | error |
| [CORE-03](#core-03) | accepts a launch with only the required claims | core | error |
| [CORE-04](#core-04) | accepts unknown extra claims | core | warning |
| [CORE-05](#core-05) | answers a deep-linking request with a valid signed response | core | error |
| [CORE-06](#core-06) | publishes a JWKS with the key it signs its messages with | core | error |
| [SEC-01](#sec-01) | rejects a token signed by an unknown key | security | error |
| [SEC-02](#sec-02) | rejects an unsigned token (alg: none) | security | error |
| [SEC-03](#sec-03) | rejects an HS256 token signed with the platform's public key | security | error |
| [SEC-04](#sec-04) | rejects a token whose payload was changed after signing | security | error |
| [SEC-05](#sec-05) | rejects the wrong issuer | security | error |
| [SEC-06](#sec-06) | rejects an audience that is not its client ID | security | error |
| [SEC-07](#sec-07) | rejects several audiences without a matching azp | security | error |
| [SEC-08](#sec-08) | rejects an expired token | security | error |
| [SEC-09](#sec-09) | rejects a token issued in the future | security | warning |
| [SEC-10](#sec-10) | rejects a replayed nonce | security | error |
| [SEC-11](#sec-11) | rejects a launch with the wrong state, or no login first | security | error |
| [SEC-12](#sec-12) | rejects an unknown deployment | security | error |
| [SEC-13](#sec-13) | rejects a missing or wrong LTI version | security | warning |
| [SEC-14](#sec-14) | rejects a missing or unknown message type | security | warning |
| [SEC-15](#sec-15) | rejects a resource-link launch with no resource link ID | security | warning |
| [SEC-16](#sec-16) | rejects a launch with no roles claim | security | warning |
| [SEC-17](#sec-17) | rejects a target_link_uri outside its own domain | security | error |
| [SVC-01](#svc-01) | requests tokens with a valid client assertion | services | error |
| [SVC-02](#svc-02) | asks only for scopes it was granted | services | warning |
| [SVC-03](#svc-03) | sends the right media types in Accept and Content-Type | services | warning |
| [SVC-04](#svc-04) | posts well-formed scores | services | error |
| [SVC-05](#svc-05) | follows Link: rel="next" when it reads a roster that spans pages | services | warning |
| [SVC-06](#svc-06) | calls only the service URLs the platform advertised | services | warning |

## Core: valid launches your tool must accept

### CORE-01

**Accepts an instructor resource-link launch.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Launches the tool as an instructor with a complete, valid ID token.
- **Why it matters:** This is the launch every LMS sends. It is also the positive control: until it passes, a rejection proves nothing, so the security checks are inconclusive.
- **How to fix it:** Read the tool's response above, or open the exchange: in the inspector under greenroom up, or with greenroom test --html. Usually the tool's registration (issuer, client ID, deployment ID, key set URL) does not match Greenroom's. If the tool accepted an earlier Greenroom's launches, it may still trust that run's key: each run signs with a new key unless --key or the scenario's options.key names a file, as greenroom init's scenario does. Tools that cache the key set may also wait before they fetch it again, such as 30 s with jose; give Greenroom a key file, or restart the tool.
- **Launches:**
  1. As Instructor: a valid launch.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### CORE-02

**Accepts a learner resource-link launch.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Launches the tool as a learner with a complete, valid ID token.
- **Why it matters:** Most launches come from learners. Tools that only handle instructor roles fail in the first class that uses them.
- **How to fix it:** Map the learner role URI http://purl.imsglobal.org/vocab/lis/v2/membership#Learner to your student role, and do not require instructor-only claims.
- **Launches:**
  1. As Learner: a valid launch.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### CORE-03

**Accepts a launch with only the required claims.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Launches with only the claims LTI requires: no name, email, context, platform, presentation or custom claims, and no resource link title.
- **Why it matters:** These claims are optional, and platforms leave them out, for example when privacy settings hide names and email addresses.
- **How to fix it:** Treat every optional claim as possibly missing and fall back to sensible defaults.
- **Launches:**
  1. As Instructor: only the required claims.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### CORE-04

**Accepts unknown extra claims.** Severity: warning. The tool must accept every launch this check makes.

- **What it does:** Launches with two vendor extension claims the tool has never seen.
- **Why it matters:** Platforms add their own claims. A tool that rejects claims it does not know breaks when an LMS adds one.
- **How to fix it:** Ignore claims you do not use instead of validating the token against a closed list.
- **Launches:**
  1. As Instructor: two vendor extension claims added.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### CORE-05

**Answers a deep-linking request with a valid signed response.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Sends the tool a deep linking request as an instructor, then checks the response it posts to the request's return URL: its signature, iss, aud, nonce, deployment, message type, version, the data sent back unchanged, and every content item.
- **Why it matters:** Deep linking is how teachers add a tool's content to a course. A response the platform cannot verify, or with content it does not accept, adds nothing, and the teacher sees an error after picking.
- **How to fix it:** Sign the response with your key, set iss to your client ID and aud to the platform's issuer, send back data from deep_linking_settings unchanged, and send only the content item types it accepts. The exchange lists each rule the response failed. The check is skipped when the tool has no deep_linking_url, or answers with a page such as a content picker instead of a response, as Greenroom's browser does not pick content.
- **Launches:**
  1. As Instructor: a deep linking request; the response must pass every check.
- **Based on:** [LTI Deep Linking 2.0](https://www.imsglobal.org/spec/lti-dl/v2p0/)

### CORE-06

**Publishes a JWKS with the key it signs its messages with.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Sends the tool a deep linking request, then checks that its response is signed with RS256 by a key from the key set at the tool's jwks_url.
- **Why it matters:** Platforms verify what a tool signs, its deep linking responses and its token requests, with the keys it publishes. A key missing from the set, or an old one left after a rotation, fails every one of them.
- **How to fix it:** Publish your current public key at your key set URL, with the kid you put in the JWT header, and keep the previous key there while you rotate. The check is skipped when the scenario gives the tool's key as public_key instead of jwks_url.
- **Launches:**
  1. As Instructor: a deep linking request; the key that signed the response must be in the tool's key set.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

## Security: broken and forged launches your tool must reject

### SEC-01

**Rejects a token signed by an unknown key.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Signs the ID token with an RSA key that is not in the platform's key set, and names that key in kid.
- **Why it matters:** Anyone can make an RSA key. A tool that accepts a key it cannot find in the platform's key set accepts tokens from anyone.
- **How to fix it:** Fetch the platform's JWKS from its registered URL, look up the key by kid, and reject the token if there is no such key.
- **Launches:**
  1. As Instructor: signed by a key not in the platform's JWKS.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-02

**Rejects an unsigned token (alg: none).** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sends the ID token with alg set to none and no signature.
- **Why it matters:** An unsigned token can say anything. Some JWT libraries accept alg none unless told not to.
- **How to fix it:** Accept only RS256, set in your code, never taken from the token's header.
- **Launches:**
  1. As Instructor: alg set to none, signature removed.
- **Based on:** [JSON Web Token Best Current Practices](https://www.rfc-editor.org/rfc/rfc8725)

### SEC-03

**Rejects an HS256 token signed with the platform's public key.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Signs the ID token with HS256, using the platform's public key in PEM form as the HMAC secret.
- **Why it matters:** The public key is public. A verifier that lets the token choose the algorithm checks this HMAC with that key and accepts a forged token.
- **How to fix it:** Pin the algorithm to RS256 and pass the verifier an RSA key object, never raw key bytes.
- **Launches:**
  1. As Instructor: alg set to HS256, keyed with the platform's public key.
- **Based on:** [JSON Web Token Best Current Practices](https://www.rfc-editor.org/rfc/rfc8725)

### SEC-04

**Rejects a token whose payload was changed after signing.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Signs a valid ID token, then changes its roles to Administrator and keeps the old signature.
- **Why it matters:** If the signature is not checked against the payload, a user can edit their own token and become an administrator.
- **How to fix it:** Verify the signature over the exact header and payload you received before reading any claim.
- **Launches:**
  1. As Instructor: roles changed to Administrator after signing.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-05

**Rejects the wrong issuer.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sets iss to another platform's issuer. The signature is valid.
- **Why it matters:** A tool registered with several platforms must not let one platform launch as another.
- **How to fix it:** Check that iss is the issuer you registered for this client ID, with an exact string match.
- **Launches:**
  1. As Instructor: iss set to https://attacker.example.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-06

**Rejects an audience that is not its client ID.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sets aud to another tool's client ID. The signature is valid.
- **Why it matters:** A token the platform issued for another tool would otherwise log users in to this one.
- **How to fix it:** Check that aud is, or contains, your client ID.
- **Launches:**
  1. As Instructor: aud set to another-tool.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-07

**Rejects several audiences without a matching azp.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Lists the tool and another tool in aud, and names the other tool in azp.
- **Why it matters:** When a token has several audiences, azp names the party it was issued to. This token was issued to another tool.
- **How to fix it:** When aud has more than one value, require azp and check that it equals your client ID.
- **Launches:**
  1. As Instructor: aud lists another-tool too, and azp names it.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/), [OpenID Connect Core 1.0](https://openid.net/specs/openid-connect-core-1_0.html)

### SEC-08

**Rejects an expired token.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sends a token issued 15 minutes ago that expired 10 minutes ago.
- **Why it matters:** Without an expiry check, a token captured once can be used for ever.
- **How to fix it:** Reject tokens whose exp is in the past, allowing at most a minute or two of clock skew.
- **Launches:**
  1. As Instructor: exp 10 minutes ago, iat 15 minutes ago.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-09

**Rejects a token issued in the future.** Severity: warning. The tool must reject every launch this check makes.

- **What it does:** Sends a token whose iat is 10 minutes in the future, beyond any sensible clock skew.
- **Why it matters:** A token from the future points at a forged token or a badly wrong clock, and it stays valid longer than it should.
- **How to fix it:** Reject tokens whose iat is later than now plus a small skew allowance. Many JWT libraries do not check iat on their own: jose's jwtVerify, for one, checks it only with maxTokenAge.
- **Launches:**
  1. As Instructor: iat 10 minutes in the future.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-10

**Rejects a replayed nonce.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Completes a valid launch, then sends its ID token again from the same browser: once posted again as it was, and once in answer to a new login, with that login's state.
- **Why it matters:** Anyone who captures one launch can replay it as that user.
- **How to fix it:** Check that the token's nonce is the one you issued for this login, store each nonce you accept and refuse it the second time, and make state single-use.
- **Launches:**
  1. As Instructor: the accepted launch posted again.
  2. As Instructor: the accepted launch's ID token sent in answer to a new login.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SEC-11

**Rejects a launch with the wrong state, or no login first.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Answers the tool's login with a state value it did not send. Then, from a fresh browser, posts a signed ID token with no login before it.
- **Why it matters:** State binds the launch to the browser that started it. Without that check an attacker can log a victim in to the attacker's account, or skip the login entirely.
- **How to fix it:** Store state in a cookie or session at login, require the posted state to match it, and refuse launches that arrive with none.
- **Launches:**
  1. As Instructor: state does not match the one the tool sent.
  2. As Instructor: ID token posted with no login first.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/), [OpenID Connect Core 1.0](https://openid.net/specs/openid-connect-core-1_0.html)

### SEC-12

**Rejects an unknown deployment.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sets deployment_id to a deployment the tool was never given. The signature is valid.
- **Why it matters:** Tools map deployments to customers. An unknown deployment would land users in the wrong account, or in none.
- **How to fix it:** Look up the deployment ID for this issuer and client ID, and reject launches from deployments you do not know.
- **Launches:**
  1. As Instructor: deployment_id set to unknown-deployment.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/), [LTI Advantage Implementation Guide](https://www.imsglobal.org/spec/lti/v1p3/impl/)

### SEC-13

**Rejects a missing or wrong LTI version.** Severity: warning. The tool must reject every launch this check makes.

- **What it does:** Leaves out the version claim, then sets it to 1.1.0.
- **Why it matters:** The version tells the tool how to read the message. Guessing it hides integration bugs.
- **How to fix it:** Require the version claim to be 1.3.0.
- **Launches:**
  1. As Instructor: version claim removed.
  2. As Instructor: version set to 1.1.0.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### SEC-14

**Rejects a missing or unknown message type.** Severity: warning. The tool must reject every launch this check makes.

- **What it does:** Leaves out the message_type claim, then sets it to a type that does not exist.
- **Why it matters:** A tool that does not check the message type may treat a deep-linking or other message as a launch.
- **How to fix it:** Dispatch on message_type and reject values you do not handle.
- **Launches:**
  1. As Instructor: message_type removed.
  2. As Instructor: message_type set to LtiUnknownRequest.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### SEC-15

**Rejects a resource-link launch with no resource link ID.** Severity: warning. The tool must reject every launch this check makes.

- **What it does:** Keeps the resource link claim but leaves out its id.
- **Why it matters:** The resource link ID is how a tool tells placements apart. Without it, grades and settings end up on the wrong activity.
- **How to fix it:** Require resource_link.id in resource-link launches.
- **Launches:**
  1. As Instructor: resource_link.id removed.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### SEC-16

**Rejects a launch with no roles claim.** Severity: warning. The tool must reject every launch this check makes.

- **What it does:** Leaves out the roles claim.
- **Why it matters:** The roles claim is required, even if empty. A tool that assumes a default role when it is missing may grant the wrong one.
- **How to fix it:** Require the roles claim. An empty list is valid and means no roles.
- **Launches:**
  1. As Instructor: roles claim removed.
- **Based on:** [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/)

### SEC-17

**Rejects a target_link_uri outside its own domain.** Severity: error. The tool must reject every launch this check makes.

- **What it does:** Sets the target_link_uri claim to a URL on another domain. The signature is valid.
- **Why it matters:** A tool that redirects to target_link_uri without checking it is an open redirect, signed by the LMS. A tool that ignores the claim also accepts a launch meant for another tool's address, so check it even if you never redirect.
- **How to fix it:** Check that target_link_uri is one of your own URLs before you redirect to it or accept the launch.
- **Launches:**
  1. As Instructor: target_link_uri set to https://attacker.example/launch.
- **Based on:** [LTI Advantage Implementation Guide](https://www.imsglobal.org/spec/lti/v1p3/impl/)

## Services: the calls your tool makes to the platform's services

### SVC-01

**Requests tokens with a valid client assertion.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Launches the tool as an instructor and runs the scenario's actions, then checks every token request behind the service calls they made, including one for a token the tool kept from earlier: the client credentials grant, an RS256 client assertion signed by the tool's key, iss and sub its client ID, aud the token endpoint, iat not in the future, exp in the future and at most an hour after iat, and a jti never used before.
- **Why it matters:** A platform refuses a token for an assertion it cannot verify, and every grade and roster call after it fails. An assertion that lasts for hours can be replayed for hours by anyone who captures it.
- **How to fix it:** Sign a new assertion for each token request: iss and sub your client ID, aud the token endpoint, exp a few minutes after iat (five is typical), and a new random jti. The exchanges list each rule a request failed. The check is skipped when the scenario gives the tool no actions, or its actions made it ask for no token.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions; every token request behind its service calls must have a valid client assertion.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SVC-02

**Asks only for scopes it was granted.** Severity: warning. The tool must accept every launch this check makes.

- **What it does:** Runs the scenario's actions after a launch, then checks that the token requests behind the calls they made ask for at least one scope, and only for scopes in the tool's registration.
- **Why it matters:** A platform grants a token only the scopes it registered for the tool, or refuses it. A tool that asks for more gets less than it expects, and its calls fail where it does not look for the cause.
- **How to fix it:** Ask for the scopes your calls need, from the scope list in the launch's service claims. The check is skipped when the scenario gives the tool no actions, or its actions made it ask for no token.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions; those token requests must ask only for the tool's scopes.
- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)

### SVC-03

**Sends the right media types in Accept and Content-Type.** Severity: warning. The tool must accept every launch this check makes.

- **What it does:** Runs the scenario's actions after a launch, then checks the Accept header of every grade and roster call they made the tool send, and the Content-Type of every body: the media types Assignment and Grade Services and Names and Role Provisioning Services define, such as application/vnd.ims.lis.v1.score+json for a score.
- **Why it matters:** Greenroom reads other JSON anyway, but platforms may answer a call with the wrong media type with 406 or 415, or with a format the tool does not expect.
- **How to fix it:** Send Accept and Content-Type as the specifications say: application/vnd.ims.lis.v2.lineitemcontainer+json and application/vnd.ims.lis.v2.lineitem+json for line items, application/vnd.ims.lis.v1.score+json for scores, application/vnd.ims.lis.v2.resultcontainer+json for results, and application/vnd.ims.lti-nrps.v2.membershipcontainer+json for the roster. The check is skipped when the scenario gives the tool no actions, or its actions made no grade or roster call.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions; its grade and roster calls must send the right media types.
- **Based on:** [LTI Assignment and Grade Services 2.0](https://www.imsglobal.org/spec/lti-ags/v2p0/), [LTI Names and Role Provisioning Services 2.0](https://www.imsglobal.org/spec/lti-nrps/v2p0/)

### SVC-04

**Posts well-formed scores.** Severity: error. The tool must accept every launch this check makes.

- **What it does:** Runs the scenario's actions after a launch, then checks every score they made the tool post: JSON with the userId of a member of the context, an ISO 8601 timestamp with a time zone and sub-second precision, activityProgress and gradingProgress from the AGS values, and scoreMaximum above 0 with any scoreGiven of 0 or more.
- **Why it matters:** Platforms refuse a malformed score, and the learner's grade never arrives. Without sub-second precision, two updates in one second can be applied in the wrong order.
- **How to fix it:** Post each score as application/vnd.ims.lis.v1.score+json with userId, a timestamp such as 2026-12-01T09:00:00.000Z, activityProgress, gradingProgress, and scoreGiven with scoreMaximum. A score no newer than the last one is ignored, as on any platform, but does not count against the tool: sending the same score again is safe. The check is skipped when the scenario gives the tool no actions, or its actions made it post no score.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions; the scores it posts must be well-formed.
- **Based on:** [LTI Assignment and Grade Services 2.0](https://www.imsglobal.org/spec/lti-ags/v2p0/)

### SVC-05

**Follows Link: rel="next" when it reads a roster that spans pages.** Severity: warning. The tool must accept every launch this check makes.

- **What it does:** Runs the scenario's actions after a launch while Greenroom answers the roster one member per page, whatever limit the tool asks for, then checks that the tool requested every page a Link: rel="next" header pointed to.
- **Why it matters:** Platforms page large rosters at a size they choose. A tool that reads only the first page sees part of the class: the rest cannot be graded, invited or synced.
- **How to fix it:** After each roster page, request the URL in its Link header with rel="next", as given, until a page has none. The check is skipped when the scenario gives the tool no actions, its actions read no roster, or the roster has one member, so it fits on one page.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions with the roster one member per page; it must read every page of the roster it starts.
- **Based on:** [LTI Names and Role Provisioning Services 2.0](https://www.imsglobal.org/spec/lti-nrps/v2p0/)

### SVC-06

**Calls only the service URLs the platform advertised.** Severity: warning. The tool must accept every launch this check makes.

- **What it does:** Runs the scenario's actions after a launch while every service URL Greenroom gives the tool has a query, as Moodle's line item URLs do: the launch's claims, line item IDs and next page links. Then checks that every grade and roster call kept that query, reached an endpoint Greenroom serves, and named a context and line item Greenroom gave the tool.
- **Why it matters:** Each platform has its own URLs. A tool that builds them from a pattern, drops their query, or adds /scores after the query instead of to the path, works on one LMS and fails on the next.
- **How to fix it:** Use the URLs from the launch's claims and the platform's answers as they are. For scores and results, add /scores or /results to the line item URL's path and keep its query, as AGS requires. The check is skipped when the scenario gives the tool no actions, or its actions made no grade or roster call.
- **Launches:**
  1. As Instructor: a valid launch, then the scenario's actions with a query in every service URL; it must call the service URLs as given, query and all.
- **Based on:** [LTI Assignment and Grade Services 2.0](https://www.imsglobal.org/spec/lti-ags/v2p0/), [LTI Names and Role Provisioning Services 2.0](https://www.imsglobal.org/spec/lti-nrps/v2p0/)
