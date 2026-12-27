# Greenroom — Requirements

**A mock LMS for testing LTI® 1.3 tools.** Greenroom plays the LMS on your laptop or in CI. It launches your tool, answers the tool's service calls, attacks its launch validation, and tells you exactly what passed and what to fix. People use the web inspector, pipelines use the CLI, and AI coding agents use the MCP server.

| | |
|---|---|
| Status | Draft 2, 19 Nov 2026 (implementation language: Go) |
| Owner | Mohammad Ghabin |
| Scope | v0.1 in detail; v0.2 to v1.0 at feature level |
| Design | [DESIGN.md](DESIGN.md) |

> LTI® is a trademark of the 1EdTech® Consortium, Inc. (1edtech.org). Greenroom is an independent project. It is not affiliated with 1EdTech, and a passing run is not 1EdTech certification.

**How to read the tables.** Every requirement has an ID that is never reused. **Pri**: M = must (blocks the release), S = should, C = could. **Rel**: the release it first ships in. **Verify**: how it is proven. *Unit* = unit or snapshot test, *E2E* = end-to-end test against the reference tools, *CI gate* = measured on every pull request, *Manual* = release checklist, *Review* = code or docs review.

## Contents

1. [Problem](#1-problem)
2. [Goals and non-goals](#2-goals-and-non-goals)
3. [Users](#3-users)
4. [Glossary](#4-glossary)
5. [Releases](#5-releases)
6. [Functional requirements](#6-functional-requirements)
7. [Check catalogue (v0.1)](#7-check-catalogue-v01)
8. [Non-functional requirements](#8-non-functional-requirements)
9. [v0.1 definition of done](#9-v01-definition-of-done)
10. [Open questions](#10-open-questions)
11. [References](#11-references)

## 1. Problem

- Testing an LTI 1.3 tool needs an LMS. A real instance usually takes a partnership or an admin account. Hosted test platforms need the tool to be reachable from the internet, so every developer runs a tunnel and CI can't use them at all.
- Launch validation is easy to get subtly wrong: the signing algorithm, the audience, the nonce, the state, the deployment. Nothing tells you until someone forges a launch.
- AI coding agents now write much of this code, and they have no way to check it.

## 2. Goals and non-goals

| ID | Goal | Measured by |
|---|---|---|
| G1 | Test a tool with no LMS account, no tunnel and no internet. | PERF-10; the E2E job runs with no internet access |
| G2 | Catch launch-security bugs before release. | 17 security checks in v0.1 ([§7](#7-check-catalogue-v01)) |
| G3 | Drop into any CI with one command. | CLI-03, CLI-06, DST-04 |
| G4 | Let AI coding agents launch, test and fix in a loop. | MCP-01 to MCP-07 |
| G5 | Be fast enough that nobody waits for it. | PERF-01 to PERF-09 |
| G6 | Be safe to run anywhere. | SAFE-01 to SAFE-09 |

Non-goals:

- **NG1** Not an LMS: no course content, real users, accounts or long-term storage.
- **NG2** Not certification. A green run never means 1EdTech conformance and is never presented that way.
- **NG3** Not a library for building tools. LtiAdvantage, ltijs, pylti1.3 and others already do that.
- **NG4** No member-only specifications (for example Asset Processor and the Platform Notification Service) until they are publicly readable.
- **NG5** No hosted public instance.
- **NG6** No LTI 1.1 or OAuth 1.0a.
- **NG7** Not a general-purpose OpenID Connect or OAuth test server.

## 3. Users

| Persona | Job to be done | Uses |
|---|---|---|
| P1 Tool developer, any language | "Launch my tool as a teacher or a student and see exactly what it received and what it did." | Inspector, `greenroom up` |
| P2 CI pipeline | "Fail the build if the tool accepts a forged launch or breaks grade passback." | `greenroom test`, GitHub Action |
| P3 AI coding agent | "Check the LTI code I just wrote, then fix what fails." | MCP server |
| P4 Library maintainer | "Run the same checks against my library's sample tool on every pull request." | `greenroom test`, GitHub Action |
| P5 Security reviewer | "Run the attack checks against a tool I'm authorised to test." | `greenroom test --suite security` |

## 4. Glossary

One name per concept. The inspector, CLI, MCP server and docs use exactly these words.

| Term | Meaning |
|---|---|
| Platform | The LMS side of LTI. Greenroom plays it. |
| Tool | The application under test. |
| MCP tool | An operation Greenroom offers to AI agents. Always written "MCP tool", never just "tool". |
| Scenario | One YAML file that describes the platform, tools, courses, users, roles and seed data. |
| Registration | The platform's record of a tool: client ID, URLs, keys and scopes. |
| Deployment | One install of a registration, identified by `deployment_id`. |
| Context | A course or a section. |
| Launch | An OpenID Connect third-party-initiated login that ends with a signed ID token posted to the tool. |
| Exchange | One recorded HTTP interaction (a message or a service call) with its decoded content and check results. |
| Check | One rule with a permanent ID, for example `SEC-10`, that passes, fails or is inconclusive. |
| Suite | A named set of checks: `core`, `security` or `services`. |
| Run | One execution of one or more suites against one scenario. |
| Marker | What the tool's response must show for Greenroom to count a launch as accepted or rejected. |
| Persona (v0.2) | A profile that reproduces one LMS's publicly documented behaviour. |

## 5. Releases

| Release | Theme | Scope | Target |
|---|---|---|---|
| v0.1 | Launch, check, automate | Platform core (launch, deep linking, JWKS, tokens, AGS, NRPS); `core`, `security` and `services` suites; CLI; inspector; MCP server; binaries, container image and GitHub Action | Q1 2027 |
| v0.2 | Real-world behaviour | LMS personas, fault injection, cross-site launches, Dynamic Registration, Platform Storage, SARIF output, MCP Apps view | Q2 2027 |
| v0.3 | Both directions | Tool-side console for exploring a real LMS sandbox with your own registration, Testcontainers modules, MCP Tasks for long runs | Q3 2027 |
| v1.0 | Stable | Frozen check IDs, scenario schema v1, a compatibility promise, at least three outside projects running it in CI | Q4 2027 |

## 6. Functional requirements

### 6.1 Scenario (CFG)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| CFG-01 | Load one YAML scenario and validate it against a published JSON Schema. Errors give file, line, column and a fix hint, and exit with code 2. | M | 0.1 | Unit |
| CFG-02 | With no scenario, `greenroom up` starts a built-in demo, "Greenroom Academy": two courses, one instructor, one teaching assistant, three learners and an administrator. | M | 0.1 | E2E |
| CFG-03 | `greenroom init` writes a commented scenario for one tool from prompts or flags: login URL, launch URL, deep-linking URL, JWKS URL and markers. | M | 0.1 | E2E |
| CFG-04 | A scenario describes the platform (issuer, name); tools (client ID, URLs, JWKS URL or inline public key, deployments, redirect URIs, scopes, custom parameters, markers); contexts; users; memberships with roles; and seed line items. | M | 0.1 | Unit |
| CFG-05 | Reproducible runs: the same scenario, `--seed`, `--clock` and key file produce identical messages. | S | 0.1 | Unit |
| CFG-06 | Every option can be set by flag, by `GREENROOM_*` environment variable or in the scenario, in that order of precedence. | S | 0.1 | Unit |
| CFG-07 | Synthetic data only. The schema has no way to connect to a real LMS or import real people. | M | 0.1 | Review |
| CFG-08 | Scenario actions: HTTP steps the runner sends to the tool after a launch, with the launch's cookies, to trigger behaviour such as a roster sync or a grade post. | M | 0.1 | E2E |

### 6.2 Launch (LCH)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| LCH-01 | Start third-party-initiated login at the tool's login URL with `iss`, `login_hint`, `target_link_uri`, `lti_message_hint`, `client_id` and `lti_deployment_id`, by form POST or GET (set per tool). | M | 0.1 | E2E |
| LCH-02 | The authorization endpoint checks the tool's request (`scope=openid`, `response_type=id_token`, `response_mode=form_post`, `prompt=none`, a known `client_id`, an exactly registered `redirect_uri`, matching hints, a `nonce`) and records every rule it applied. | M | 0.1 | Unit |
| LCH-03 | Sign the ID token with RS256. Include the required OpenID and LTI claims (`iss`, `aud`, `sub`, `exp`, `iat`, `nonce`, `azp` when `aud` is a list, message type, version `1.3.0`, deployment ID, target link URI, resource link, roles) plus context, platform, launch presentation, custom and service claims as the scenario says. | M | 0.1 | Unit |
| LCH-04 | Return the ID token and `state` to the tool's redirect URI as an auto-submitting form post. | M | 0.1 | E2E |
| LCH-05 | Message types `LtiResourceLinkRequest` and `LtiDeepLinkingRequest`. | M | 0.1 | E2E |
| LCH-06 | Roles are sent as full LIS v2 role URIs (context, institution and system roles). | M | 0.1 | Unit |
| LCH-07 | Classify the tool's final response as accepted, rejected or inconclusive using the tool's markers (status, header, body text or regex, redirect target). Inconclusive never counts as a pass. | M | 0.1 | Unit |
| LCH-08 | Run whole launches headless with a built-in user agent (cookie jar with browser SameSite rules, redirects, auto-submitting forms). Launches started from the inspector use the same engine. | M | 0.1 | E2E |
| LCH-09 | Launch inside an iframe from the inspector to reproduce third-party cookie problems. | S | 0.2 | Manual |
| LCH-10 | Run headless launches through a real browser engine, when one is installed, for tools whose login or launch pages continue only in JavaScript, such as ltijs 7, which keeps its state in `localStorage` or the platform's storage (LTI Client Side postMessages). Until then, a launch that stops at such a page says why. | S | 0.2 | E2E |

### 6.3 Keys (KEY)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| KEY-01 | Generate an RSA 2048 signing key in memory for each run (or load one from a file, made there if it does not exist) and publish it with a `kid` at the platform's JWKS URL. Private keys are never written to disk unless asked: `greenroom init`'s scenario asks, so that a tool's cached key set stays valid from run to run. | M | 0.1 | Unit |
| KEY-02 | Rotate keys on demand (CLI, inspector, MCP): publish a new key, keep the old one for a set time, then retire it, so a tool's JWKS caching can be tested. | S | 0.1 | E2E |
| KEY-03 | Fetch and cache each tool's JWKS (or use its inline key) to verify its client assertions and deep-linking responses. Refetch on an unknown `kid`, within size and time limits. | M | 0.1 | Unit |

### 6.4 Tokens (TOK)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| TOK-01 | Token endpoint for the OAuth 2.0 client credentials grant with a JWT client assertion (`client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer`). | M | 0.1 | E2E |
| TOK-02 | Validate the assertion: signed by the tool's key, `iss` and `sub` equal the client ID, `aud` names the token endpoint, `exp` in the future, `iat` not in the future beyond the allowed skew, `jti` not used before. Record each rule. | M | 0.1 | Unit |
| TOK-03 | Issue opaque bearer tokens limited to scopes that are both requested and registered. Default lifetime 1 hour, configurable for expiry tests. | M | 0.1 | Unit |
| TOK-04 | Every service call checks its token: 401 for a missing, unknown or expired token, 403 for a missing scope. | M | 0.1 | Unit |

### 6.5 Deep linking (DL)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| DL-01 | Send `LtiDeepLinkingRequest` with deep-linking settings: return URL, accepted types and presentation targets, `accept_multiple`, `auto_create` and opaque `data`. | M | 0.1 | E2E |
| DL-02 | Validate the tool's response JWT at the return URL: signed by the tool's key, `iss` is the client ID, `aud` is the platform issuer, `nonce` present, deployment ID, message type `LtiDeepLinkingResponse`, version, `data` echoed unchanged, `exp` and `iat`. | M | 0.1 | Unit |
| DL-03 | Accept `ltiResourceLink` and `link` content items. New resource links become launchable; line items declared in content items appear in the gradebook. | M | 0.1 | E2E |
| DL-04 | Show the response's `msg`, `log`, `errormsg` and `errorlog` in the inspector. | S | 0.1 | Manual |

### 6.6 Assignment and Grade Services (AGS)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| AGS-01 | Line item container: `GET` with `resource_link_id`, `resource_id`, `tag` and `limit` filters and `Link: rel="next"` paging; `POST` to create. Media types `application/vnd.ims.lis.v2.lineitemcontainer+json` and `application/vnd.ims.lis.v2.lineitem+json`. | M | 0.1 | E2E |
| AGS-02 | Line item: `GET`, `PUT` and `DELETE`. | M | 0.1 | E2E |
| AGS-03 | Scores: `POST {lineitem}/scores` with `application/vnd.ims.lis.v1.score+json`. Validate that the user is a member, the timestamp, and the `activityProgress` and `gradingProgress` values; flag a timestamp older than the last accepted one. | M | 0.1 | Unit |
| AGS-04 | Results: `GET {lineitem}/results` with `user_id` and `limit` filters and paging, media type `application/vnd.ims.lis.v2.resultcontainer+json`. | M | 0.1 | E2E |
| AGS-05 | Gradebook view per context: line items by user, the latest result and the full score history. | M | 0.1 | Manual |
| AGS-06 | Greenroom's own tests validate its AGS responses against 1EdTech's public AGS OpenAPI description. | S | 0.1 | CI gate |

Scopes: `https://purl.imsglobal.org/spec/lti-ags/scope/lineitem`, `…/lineitem.readonly`, `…/result.readonly` and `…/score`. Scenarios may use the short aliases `ags.lineitem`, `ags.lineitem.readonly`, `ags.result.readonly` and `ags.score`.

### 6.7 Names and Role Provisioning Services (NRPS)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| NRPS-01 | Context membership: `GET` with `role` and `limit` filters and `Link: rel="next"` paging, media type `application/vnd.ims.lti-nrps.v2.membershipcontainer+json`. | M | 0.1 | E2E |
| NRPS-02 | Members carry `status`, `user_id`, `roles` and name fields; email and picture follow each user's privacy setting in the scenario. | M | 0.1 | Unit |

Scope: `https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly` (alias `nrps.membership.readonly`).

### 6.8 Checks (CHK)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| CHK-01 | Each check has a permanent ID, a title, a suite, a severity (error or warning), a basis (the public rule or known attack it comes from) and three short texts: what it tests, why it matters, how to fix it. | M | 0.1 | Unit |
| CHK-02 | Suites `core`, `security` and `services`. Select with `--suite`, run one with `--check`, exclude with `--skip`. | M | 0.1 | Unit |
| CHK-03 | A negative check changes exactly one thing in an otherwise valid launch (a header, a claim, the signature or a flow step), so each failure points at one rule. | M | 0.1 | Unit |
| CHK-04 | A check passes only on the expected outcome: accepted for positive checks, rejected for negative ones. An unclear response is reported as inconclusive, with the evidence. A negative check counts only if its positive control (CORE-01) passed in the same run, so a tool that rejects everything can't pass the security suite. | M | 0.1 | Unit |
| CHK-05 | Check reference docs are generated from the same metadata as the code; CI fails if they drift. | S | 0.1 | CI gate |
| CHK-06 | Baselines: a project can mark known failures as expected, with a reason and an expiry date, to adopt Greenroom gradually. Expired entries fail the run. | S | 0.1 | Unit |

### 6.9 Command line (CLI)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| CLI-01 | Exactly six commands in v0.1: `up` (platform and inspector), `test` (run suites), `mcp` (MCP server), `init` (write a scenario), `explain` (show a check's docs) and `doctor` (diagnose the setup). | M | 0.1 | Review |
| CLI-02 | Every command's `--help` shows at least one runnable example. A mistyped command or option gets a "did you mean" suggestion. | M | 0.1 | Unit |
| CLI-03 | Exit codes: 0 all passed, 1 a check failed, 2 usage or scenario error, 3 tool unreachable or environment problem. | M | 0.1 | Unit |
| CLI-04 | Readable output by default; colour only on a terminal and never when `NO_COLOR` is set; `--json` on every command. In `mcp` mode stdout carries only the protocol and logs go to stderr. | M | 0.1 | Unit |
| CLI-05 | `test` shows each check live with its duration, then a summary with failures first, each with why it matters, how to fix it and the `greenroom explain` command. | M | 0.1 | Manual |
| CLI-06 | Reporters: pretty, JUnit XML, JSON and GitHub (annotations plus a job summary). SARIF follows in v0.2. | M | 0.1 | E2E |
| CLI-07 | Shell completion for bash, zsh and PowerShell. | C | 0.2 | Manual |

`doctor` checks that the tool's URLs answer, certificates are valid, the tool's JWKS can be fetched and parsed, the redirect URI is registered, and the clocks agree.

Target output (CORE-01 runs first as the positive control):

```text
$ greenroom test --suite security
Greenroom 0.1.0 · scenario greenroom.yaml · tool my-tool (http://localhost:5000/login)

  ✓ CORE-01  accepts an instructor resource-link launch (control)      38 ms
  ✓ SEC-01   rejects a token signed by an unknown key                  21 ms
  ✓ SEC-02   rejects an unsigned token (alg: none)                     11 ms
  …
  ✗ SEC-10   rejects a replayed nonce                                  17 ms
  …

  ✗ SEC-10   rejects a replayed nonce
             expected  rejected
             got       accepted: HTTP 200 from http://localhost:5000/launch
             when      the accepted launch's ID token sent in answer to a new login
             reason    The accepted marker matched: status 200 and body contains "Course home".
             why       Anyone who captures one launch can replay it as that user.
             fix       Check that the token's nonce is the one you issued for this login, …
             more      greenroom explain SEC-10

18 checks · 17 passed · 1 failed · 0 inconclusive · 1.4 s
```

### 6.10 Inspector (UI)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| UI-01 | Serves at `http://localhost:7357` by default (bound to loopback). The home screen shows the scenario, a "Launch as…" button for each user and resource link, and the last run. | M | 0.1 | E2E |
| UI-02 | Three panes: sections on the left (Launches, Services, Tests, Gradebook, Roster, Keys, Scenario), a live timeline of exchanges in the middle, details on the right. | M | 0.1 | Manual |
| UI-03 | Exchange detail: request and response (headers and body); the decoded JWT header and claims, with each claim's meaning on hover and a link to its spec section; and every check applied, with its result and reason. | M | 0.1 | Manual |
| UI-04 | New exchanges appear without a reload, within 250 ms (server-sent events). | M | 0.1 | E2E |
| UI-05 | Keyboard first: `j` and `k` move, `Enter` opens, `/` searches, `f` shows failures only, `g` then a section letter switches section, `?` lists shortcuts, and `Ctrl+K` or `Cmd+K` opens a command palette. Every action works without a mouse. | M | 0.1 | Manual |
| UI-06 | Every view and every exchange has a stable URL to share or bookmark. | M | 0.1 | E2E |
| UI-07 | Copy as curl, copy a JWT, download an exchange as JSON, and export a run as one self-contained HTML report for bug reports. | S | 0.1 | Manual |
| UI-08 | Replay with edits: change claims in a launch and send it again, signed by Greenroom, to the same registered tool. | S | 0.1 | E2E |
| UI-09 | Compare two exchanges side by side. | C | 0.2 | Manual |
| UI-10 | Light and dark themes that follow the operating system. | M | 0.1 | Manual |
| UI-11 | No outside requests: every asset is embedded; no CDNs, web fonts or analytics. | M | 0.1 | CI gate |

### 6.11 MCP server (MCP)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| MCP-01 | `greenroom mcp` serves MCP over stdio by default and over HTTP on the loopback interface with `--transport http`. | M | 0.1 | E2E |
| MCP-02 | Offers the eight MCP tools in the table below. | M | 0.1 | E2E |
| MCP-03 | MCP tools carry annotations: read-only ones are marked read-only; `launch` and `run_checks` are marked non-destructive and closed-world, because they touch only Greenroom and the tools in the scenario. | M | 0.1 | Unit |
| MCP-04 | Results are structured JSON that starts with a one-line summary, stays small by default (summaries and IDs, with details on request through `get_exchange`), and keeps its shape across minor releases. | M | 0.1 | Unit |
| MCP-05 | Resources (the active scenario, its JSON Schema, the check catalogue) and prompts ("verify my LTI launch", "fix a failing check"). | S | 0.1 | E2E |
| MCP-06 | Never fetches or launches a URL that isn't in the scenario. The HTTP transport binds only to loopback and checks the `Host` header against DNS rebinding. | M | 0.1 | Unit |
| MCP-07 | Documented, tested setup for VS Code with GitHub Copilot, Claude Code and Cursor; CI drives the server with an MCP client. | M | 0.1 | E2E |

| MCP tool | What it does | Main inputs | Annotations |
|---|---|---|---|
| `get_registration` | The values to paste into the tool's configuration: issuer, client ID, deployment ID, and the authorization, token and JWKS URLs. | tool | read-only |
| `launch` | Launches the tool as a user into a context or resource link, or starts deep linking. Returns the steps and the checks applied. | user, context, message type, optional claim overrides | closed-world |
| `list_exchanges` | Recent exchanges with ID, kind, status and failed checks. | since, kind, failures only, limit | read-only |
| `get_exchange` | One exchange in full, with decoded tokens and check results. | exchange ID, parts | read-only |
| `run_checks` | Runs suites or single checks. Returns a summary and every failure with why it matters and how to fix it. | suites, check IDs | closed-world |
| `explain_check` | A check's documentation. | check ID | read-only |
| `view_gradebook` | Line items, scores and results for a context. | context | read-only |
| `rotate_keys` | Signs with a new key from now on; the key set keeps publishing the old one for a set time (KEY-02). | how long to keep the old key | destructive, closed-world |

### 6.12 Distribution (DST)

| ID | Requirement | Pri | Rel | Verify |
|---|---|---|---|---|
| DST-01 | Static single-file binaries for linux-x64, linux-arm64, osx-arm64 and win-x64 on GitHub Releases, all built in one CI job. | M | 0.1 | CI gate |
| DST-02 | Multi-architecture container image on GitHub Container Registry, running as a non-root user on a distroless static base image. | M | 0.1 | CI gate |
| DST-03 | Package managers: `brew install`, `scoop install`, `winget install` and `go install`. | S | 0.1 | E2E |
| DST-04 | GitHub Action in the same repository (`uses: <owner>/greenroom@v0`) that runs suites against a tool started earlier in the job and posts a summary and annotations. | M | 0.1 | E2E |
| DST-05 | Signed releases: checksums, build provenance attestations, a signed container image and an SBOM. | M | 0.1 | CI gate |
| DST-06 | Linux packages (deb, rpm, apk) and a Nix package. | C | 0.2 | Manual |

### 6.13 Later releases (feature level)

| ID | Feature | Rel |
|---|---|---|
| PER-01 | LMS personas (Canvas-like, Moodle-like, Brightspace-like, Blackboard-like, Schoology-like), with every quirk cited to public documentation; selected with `--persona`. | 0.2 |
| FLT-01 | Fault injection: 429 with `Retry-After`, 5xx responses, slow responses, token expiry mid-run, key rotation mid-session and clock skew. | 0.2 |
| REG-01 | Dynamic Registration 1.0, platform side: OpenID configuration, registration endpoint and checks on the tool's registration request. | 0.2 |
| PST-01 | Platform Storage over `postMessage` (`lti.capabilities`, `lti.put_data`, `lti.get_data`) for iframe launches. | 0.2 |
| XS-01 | Cross-site launch check: the platform runs on a different site from the tool, as a real LMS does, to catch cookie settings that only work same-site. | 0.2 |
| SRF-01 | SARIF reporter for GitHub code scanning. | 0.2 |
| APP-01 | MCP Apps view: the exchange timeline rendered inside MCP hosts. | 0.2 |
| TSC-01 | Tool-side console: Greenroom acts as a tool in a real LMS sandbox, so you can explore that LMS's AGS and NRPS with your own registration. Local only; service URLs come only from the validated launch. | 0.3 |
| TC-01 | Testcontainers modules for .NET, Java, Node and Python. | 0.3 |
| TSK-01 | MCP Tasks for long runs. | 0.3 |
| SUB-01 | `LtiSubmissionReviewRequest` message. | 0.3 |

## 7. Check catalogue (v0.1)

A failed **error** fails the run. A failed **warning** is reported but fails the run only with `--strict`.

Basis key: **Core** = LTI Core 1.3; **SF** = 1EdTech Security Framework 1.0; **DL** = Deep Linking 2.0; **AGS** = Assignment and Grade Services 2.0; **NRPS** = Names and Role Provisioning Services 2.0; **IG** = LTI Advantage Implementation Guide; **OIDC** = OpenID Connect Core 1.0; **RFC 8725** = JSON Web Token Best Current Practices.

### Core suite: the tool must work

| ID | The tool must | Severity | Basis |
|---|---|---|---|
| CORE-01 | accept an instructor resource-link launch | error | Core |
| CORE-02 | accept a learner resource-link launch | error | Core |
| CORE-03 | accept a launch that carries only the required claims | error | Core |
| CORE-04 | accept a launch with unknown extra claims (vendor extensions) | warning | Core |
| CORE-05 | answer a deep-linking request with a valid signed response | error | DL |
| CORE-06 | publish a JWKS containing the key it signs its messages with | error | SF |

### Security suite: the tool must reject

| ID | The tool must reject | Severity | Basis |
|---|---|---|---|
| SEC-01 | a token signed by a key that isn't in the platform's JWKS | error | SF |
| SEC-02 | an unsigned token (`alg: none`) | error | RFC 8725 |
| SEC-03 | an HS256 token signed with the platform's public key | error | RFC 8725 |
| SEC-04 | a token whose payload was changed after signing | error | SF |
| SEC-05 | the wrong `iss` | error | SF |
| SEC-06 | an `aud` that doesn't contain its client ID | error | SF |
| SEC-07 | several audiences without an `azp` equal to its client ID | error | SF, OIDC |
| SEC-08 | an expired token | error | SF |
| SEC-09 | a token issued in the future, beyond the allowed skew | warning | SF |
| SEC-10 | a replayed nonce | error | SF |
| SEC-11 | a launch whose `state` doesn't match the one it issued, or that arrives with no login first | error | SF, OIDC |
| SEC-12 | an unknown `deployment_id` | error | Core, IG |
| SEC-13 | a missing or wrong LTI `version` claim | warning | Core |
| SEC-14 | a missing or unknown `message_type` | warning | Core |
| SEC-15 | a resource-link launch with no resource link ID | warning | Core |
| SEC-16 | a launch with no `roles` claim | warning | Core |
| SEC-17 | a `target_link_uri` outside its own domain | error | IG |

### Services suite: what the tool sends

Service checks judge the calls the tool makes during a run. Scenario actions (CFG-08) trigger them.

| ID | The tool must | Severity | Basis | Rel |
|---|---|---|---|---|
| SVC-01 | request tokens with a valid client assertion (`iss` = `sub` = client ID, `aud` = token endpoint, unique `jti`, short `exp`) | error | SF | 0.1 |
| SVC-02 | ask only for scopes it was granted | warning | SF | 0.1 |
| SVC-03 | send the right media types in `Accept` and `Content-Type` | warning | AGS, NRPS | 0.1 |
| SVC-04 | post well-formed scores (`userId`, `timestamp`, `activityProgress`, `gradingProgress`) | error | AGS | 0.1 |
| SVC-05 | follow `Link: rel="next"` when it reads a roster that spans pages | warning | NRPS | 0.1 |
| SVC-06 | call only the service URLs the platform advertised | warning | Greenroom guidance | 0.1 |
| SVC-07 | back off on 429 as `Retry-After` says | warning | HTTP | 0.2 |
| SVC-08 | get a new token after the old one expires | error | SF | 0.2 |

## 8. Non-functional requirements

All of these are M for v0.1 unless marked (S).

### 8.1 Performance (PERF)

Budgets are measured on GitHub's `ubuntu-latest` runner with the release build (a static Go binary). Go usually clears them with a wide margin, so the Phase 0 spike measures the real numbers and tightens the budgets; after that they are CI gates.

| ID | Metric | Budget | Verify |
|---|---|---|---|
| PERF-01 | Start to ready (`greenroom up`) | ≤ 150 ms (p95) | CI gate |
| PERF-02 | `greenroom --help` | ≤ 100 ms | CI gate |
| PERF-03 | Greenroom's own time per exchange, excluding the tool's | ≤ 5 ms (p95) | CI gate |
| PERF-04 | All v0.1 suites against the .NET reference tool | ≤ 10 s | CI gate |
| PERF-05 | Inspector first load on localhost | ≤ 300 ms to interactive; page ≤ 100 KB; JavaScript ≤ 50 KB gzipped | CI gate |
| PERF-06 | Opening an exchange | ≤ 50 ms server time | CI gate |
| PERF-07 | Search across 10,000 exchanges | ≤ 100 ms | CI gate |
| PERF-08 | Memory | ≤ 60 MB idle; ≤ 250 MB holding 10,000 exchanges (a capped ring buffer) | CI gate |
| PERF-09 | Size | Binary ≤ 40 MB; container image ≤ 60 MB compressed | CI gate |
| PERF-10 | Time to first launch for a new user | ≤ 5 minutes | Manual (three users) and a scripted quick start in CI |

### 8.2 Usability (USE)

| ID | Requirement | Verify |
|---|---|---|
| USE-01 | The README quick start fits on one screen: install, `greenroom up`, paste four values into the tool, click Launch. | Review |
| USE-02 | Every error says what happened, why, and what to do next, and links to a docs page. | Review |
| USE-03 | Glossary terms are used the same way in the inspector, CLI, MCP server and docs. | Review |
| USE-04 | The CLI follows the Command Line Interface Guidelines (clig.dev). | Review |
| USE-05 | Docs are split into tutorials, how-to guides, reference and explanation (Diátaxis). Reference pages for every check, command, MCP tool and scenario field are generated. | CI gate |
| USE-06 | Before v0.1, three engineers (.NET, Node and Python) try the quick start without help. Anything that blocks someone for more than two minutes is fixed. | Manual |

### 8.3 Reliability (REL)

| ID | Requirement | Verify |
|---|---|---|
| REL-01 | No flaky checks: a nightly job runs every check 50 times against the reference tools and gets identical results. | CI gate |
| REL-02 | Time and randomness are injected; `--clock` freezes time. | Unit |
| REL-03 | Every outbound call has a timeout (10 s by default). Failing to reach the tool is an environment error (exit code 3), never a failed check. | Unit |
| REL-04 | Clean shutdown; a run leaves no files behind except the reports asked for. | E2E |

### 8.4 Safety, security and privacy (SAFE)

| ID | Requirement | Verify |
|---|---|---|
| SAFE-01 | Listens on loopback by default. Any other interface needs `--addr` and prints a warning; the container docs publish ports to 127.0.0.1 only. | E2E |
| SAFE-02 | Every HTTP surface checks the `Host` header against an allow list (DNS rebinding). | Unit |
| SAFE-03 | Outbound requests go only to URLs from the scenario's tool entries. Link-local and cloud metadata addresses are blocked unless explicitly allowed. | Unit |
| SAFE-04 | Signing keys exist only in memory for the run. Greenroom signs only its own launch messages to registered tools and never signs caller-supplied content for any other audience. | Review |
| SAFE-05 | No telemetry, analytics, update checks or calls to AI services. Synthetic data only. | CI gate |
| SAFE-06 | Attack checks run only against tools named in the scenario. The docs say to test only systems you own or are authorised to test. | Review |
| SAFE-07 | Supply chain: locked dependencies, automated updates, CodeQL, dependency review, and an OpenSSF Scorecard of 7 or more at v0.1 (8 by v1.0). | CI gate |
| SAFE-08 | `SECURITY.md` with GitHub private vulnerability reporting; reports are acknowledged within 7 days. | Review |
| SAFE-09 | Logs never contain private keys; tokens are shortened unless `--verbose` is set. | Unit |

### 8.5 Compatibility (CMP)

| ID | Requirement | Verify |
|---|---|---|
| CMP-01 | Runs on Linux (x64, arm64), macOS (arm64) and Windows (x64). | CI gate |
| CMP-02 | The inspector works in the latest two versions of Chrome, Edge, Firefox and Safari. | CI gate: the browser tests in Chromium, Microsoft Edge, Firefox and WebKit, and in Safari itself on macOS |
| CMP-03 | Works with tools on localhost, in Docker networks and at remote URLs. | E2E |
| CMP-04 | (S) Optional HTTPS with a generated development certificate, for tools that require an HTTPS issuer. | E2E |
| CMP-05 | CI proves it works with reference tools built on LtiAdvantage (.NET) and pylti1.3 (Python), and, once LCH-10 lands, ltijs 7 (Node). | E2E |

### 8.6 Accessibility (A11Y)

| ID | Requirement | Verify |
|---|---|---|
| A11Y-01 | The inspector meets WCAG 2.2 AA. Automated accessibility checks run in CI, and a keyboard-only walkthrough is part of every release. | CI gate |
| A11Y-02 | Status is never shown by colour alone. | Review |

### 8.7 Code quality (QLT)

| ID | Requirement | Verify |
|---|---|---|
| QLT-01 | Current stable Go, built with `CGO_ENABLED=0`; `go vet`, golangci-lint and govulncheck report nothing. | CI gate |
| QLT-02 | Unit, golden-file, end-to-end and MCP protocol tests, run with the race detector; line coverage of 85% or more on `internal/core`. | CI gate |
| QLT-03 | Every check has one test that makes it pass and one that makes it fail. | CI gate |
| QLT-04 | Short decision records for significant choices, a CHANGELOG in Keep a Changelog format, and semantic versioning. | Review |
| QLT-05 | Pull request CI finishes in under 10 minutes. | CI gate |

### 8.8 Legal (LGL)

| ID | Requirement | Verify |
|---|---|---|
| LGL-01 | Apache-2.0 licence; contributions signed off under the Developer Certificate of Origin (DCO). | Review |
| LGL-02 | Built only from public specifications. The docs summarise in their own words and link to 1EdTech instead of copying spec text. | Review |
| LGL-03 | "LTI®" with the attribution line at its first prominent use; never claims certification or affiliation. | Review |
| LGL-04 | A generated third-party notices file ships with every release. | CI gate |

## 9. v0.1 definition of done

- Every M requirement marked 0.1 is met and verified the way its table says.
- Every PERF budget passes as a CI gate.
- The .NET and Python reference tools pass the `core` and `services` suites. The deliberately broken sample tool fails exactly the checks its README lists. The Node reference tool (ltijs 7) follows in 0.2: its login continues only in JavaScript, so it needs LCH-10 (CMP-05).
- The usability test (USE-06) is done and its findings are fixed.
- Docs: a quick start, one tutorial per reference language, MCP setup for three hosts, and the generated reference.
- Signed binaries, the container image, the SBOM and the GitHub Action are published.
- No open bugs labelled `security` or `wrong-result`.

## 10. Open questions

| ID | Question | Decide by | Decision |
|---|---|---|---|
| Q1 | Is `greenroom` free as a Homebrew, Scoop and winget package name? Fallback: `greenroom-cli`. | Phase 0 | `greenroom`, in Greenroom's own Homebrew tap (`mghabin/tap/greenroom`) and Scoop bucket (`mghabin/greenroom`), where the name cannot clash. For winget, `mghabin.greenroom`, whose publisher part is Greenroom's own, with the moniker `greenroom`; no package used that identifier. |
| Q2 | Default login-initiation method (GET or POST), based on what major LMSs document. | M1 | GET, a redirect. A tool that wants POST sets `login_method: post`. |
| Q3 | Default clock-skew allowance and token lifetimes. | M2 | Greenroom allows one minute of clock skew in the client assertions and deep linking responses tools send. The ID tokens it signs expire after 5 minutes, and its access tokens after an hour, changed with `--token-lifetime`. |
| Q4 | Which LMSs the first personas cover, based on what users ask for after v0.1. | v0.2 | Open. |

## 11. References

- 1EdTech LTI standards: [overview](https://www.1edtech.org/standards/lti), [LTI Core 1.3](https://www.imsglobal.org/spec/lti/v1p3/), [Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/), [Deep Linking 2.0](https://www.imsglobal.org/spec/lti-dl/v2p0/), [Assignment and Grade Services 2.0](https://www.imsglobal.org/spec/lti-ags/v2p0/), [Names and Role Provisioning Services 2.0](https://www.imsglobal.org/spec/lti-nrps/v2p0/), [LTI Advantage Implementation Guide](https://standards.1edtech.org/lti/guides/implementation_guide/implementation-guide), [trademark policy](https://www.1edtech.org/about/legal/trademarks)
- OpenID and IETF: [OpenID Connect Core 1.0](https://openid.net/specs/openid-connect-core-1_0.html), [OAuth 2.0 Form Post Response Mode](https://openid.net/specs/oauth-v2-form-post-response-mode-1_0.html), [RFC 7515 JWS](https://www.rfc-editor.org/rfc/rfc7515), [RFC 7517 JWK](https://www.rfc-editor.org/rfc/rfc7517), [RFC 7519 JWT](https://www.rfc-editor.org/rfc/rfc7519), [RFC 7523 JWT client authentication](https://www.rfc-editor.org/rfc/rfc7523), [RFC 8725 JWT best current practices](https://www.rfc-editor.org/rfc/rfc8725)
- MCP: [specification](https://modelcontextprotocol.io/specification), [SDK tiers](https://modelcontextprotocol.io/docs/2026-07-28/sdk), [Go SDK documentation](https://go.sdk.modelcontextprotocol.io/)
- Engineering: [Go documentation](https://go.dev/doc/), [templ](https://templ.guide), [htmx](https://htmx.org), [GoReleaser](https://goreleaser.com), [Command Line Interface Guidelines](https://clig.dev), [Diátaxis](https://diataxis.fr), [WCAG 2.2](https://www.w3.org/TR/WCAG22/), [OpenSSF Scorecard](https://github.com/ossf/scorecard)
