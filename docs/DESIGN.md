# Greenroom — Design

| | |
|---|---|
| Status | Draft 2, 19 Nov 2026 |
| Language | Go, shipped as one static binary (ADR-001) |
| Requirements | [REQUIREMENTS.md](REQUIREMENTS.md) (IDs in square brackets below, such as [LCH-08], point there) |

## 1. Shape: one engine, three ways in

Everything that understands LTI lives in `internal/core`, which knows nothing about HTTP handlers, the terminal or MCP. Three thin front ends call it: the CLI for pipelines, the HTTP server for the platform endpoints and the inspector, and the MCP server for AI agents. They share one in-memory event log, so a launch started from any of them shows up in all of them.

```mermaid
flowchart LR
  subgraph BIN["greenroom: one static binary"]
    CLI["CLI<br/>up · test · mcp · init · explain · doctor"]
    HOST["HTTP server<br/>platform endpoints + inspector"]
    MCP["MCP server<br/>stdio or loopback HTTP"]
    CORE["internal/core<br/>scenario · keys · tokens · launch engine<br/>checks · AGS and NRPS store · event log"]
    CLI --> CORE
    HOST --> CORE
    MCP --> CORE
  end
  CORE <-->|launches and service calls| TOOL["Your LTI tool"]
  YOU["You, in a browser"] --> HOST
  AGENT["AI agent"] --> MCP
  CI["CI job"] --> CLI
```

## 2. Repository layout

```text
greenroom/
├── cmd/greenroom/        main package: wires the commands together
├── internal/
│   ├── core/             scenario, keys, jws, launch, services, checks, events, clock
│   ├── httpserver/       platform endpoints and inspector handlers
│   ├── inspector/        templ components, htmx, CSS, embedded assets
│   ├── mcpserver/        MCP tools, resources and prompts
│   ├── report/           pretty, JUnit, JSON and GitHub reporters
│   ├── console/          terminal detection: colour, width, Windows escape sequences
│   ├── suggest/          "did you mean" for commands, flags and check IDs
│   └── tools/            build tools: the reference pages (go generate), 1EdTech's descriptions, third-party notices
├── schema/               greenroom.schema.json, and a package that embeds it in the binary
├── samples/
│   ├── dotnet-tool/      built on LtiAdvantage
│   ├── python-tool/      built on PyLTI1p3
│   └── broken-tool/      deliberately vulnerable; local use only
├── tests/
│   ├── e2e/              reference tools through testcontainers-go, no internet
│   ├── ui/               Playwright and axe (TypeScript)
│   └── perf/             performance budgets
├── docs/                 Astro Starlight site: tutorials, how-to, reference, explanation, adr
├── action.yml            the GitHub Action
├── .goreleaser.yaml
├── .golangci.yml
└── go.mod
```

`internal/core` is split into small packages: `scenario`, `keys`, `jws` (signer and the writer primitives for broken tokens), `mutate` (one change to one launch: header, claims, signature or flow), `launch` (user agent, launch engine, outcome classifier), `services` (token service, AGS, NRPS, deep linking), `checks` (catalogue, runner, results), `doctor` (judging the setup between Greenroom and a tool), `events` (event log) and `clock` (time and randomness). `internal/devcert` makes the development certificates for HTTPS (CMP-04). Everything sits under `internal/`, so no public Go API is promised until v1.0.

## 3. Launch engine

A launch is the OpenID Connect third-party-initiated flow. In the inspector a real browser carries the messages. In `greenroom test` and through MCP, Greenroom's built-in user agent plays the browser: it follows redirects, submits auto-posting forms and keeps cookies under browser SameSite rules [LCH-08]. Go's standard cookie jar doesn't apply SameSite rules, so Greenroom wraps it with them. It runs no JavaScript: a page that moves on only in script, setting `window.location` as ltijs 7's login does after keeping its state in `localStorage`, stops the launch, and the launch says so and points to a browser tab. A real browser engine for such tools is LCH-10, for v0.2.

```mermaid
sequenceDiagram
  autonumber
  participant UA as User agent (browser or built-in)
  participant G as Greenroom (platform)
  participant T as Tool
  UA->>T: Login initiation (iss, login_hint, target_link_uri, lti_message_hint, client_id, lti_deployment_id)
  T-->>UA: Redirect to Greenroom's authorization endpoint with state and nonce, plus a state cookie
  UA->>G: Authorization request
  G-->>UA: Auto-submitting form with id_token and state
  UA->>T: POST to the redirect URI with id_token, state and cookies
  T-->>UA: The tool's page, classified as accepted, rejected or inconclusive
  T->>G: Optional token request, then AGS and NRPS calls (recorded and checked)
```

Every step becomes an exchange in the event log, together with the rules Greenroom applied to it [LCH-02, UI-03].

**Signing keys** [KEY-01, KEY-02]. `keys.Ring` holds the key that signs and the keys a rotation replaced. The first key may still be in the making when Greenroom starts serving; whatever signs or publishes waits for it. A rotation, from the Keys section, `POST /api/keys/rotate` or the MCP tool `rotate_keys`, makes a new in-memory key and signs with it at once. The key set at `/.well-known/jwks.json` lists the current key first, then each replaced key until its time is up: `keep`, by default as long as an ID token lasts (5 minutes), up to a day, or `0s` to drop it at once. Retirement follows the wall clock even when `--clock` freezes what messages say. Each rotation is an exchange of kind `KeyRotation`, which gains a `Retired` step when the old key leaves. Rotating is how a tool's handling of a kid it has not seen gets tested: it must fetch the key set again, not reject the launch or trust the unknown key.

**Token service** [TOK-01 to TOK-04, KEY-03]. `POST /token` takes the client credentials grant with a JWT client assertion, and `internal/core/services` validates it with go-jose: RS256 only, so `alg: none` and HMAC tokens fail before anything else is read; `iss` a registered client ID and `sub` equal to it; `aud` naming the token endpoint; `exp` and `iat` within a minute of Greenroom's clock; a `jti` not seen before; and a signature from the tool's key. Every rule is evaluated and recorded in a `TokenRequest` exchange, pass or fail, with the assertion decoded, so one refused request shows every problem at once. The tool's keys come from its `jwks_url`, fetched with Greenroom's own user agent under the outbound rules of launches (SAFE-03), limited to 64 KB, cached for five minutes, and fetched again for an unknown `kid` at most every two seconds; or from `public_key` in the scenario. A key set that cannot be fetched is an error even when an older copy is cached, because Greenroom reports the tool's problems rather than hiding them. Access tokens are opaque, granted for the scopes both requested and registered, and last an hour (`--token-lifetime` shortens them to test expiry). Service calls get 401 for a missing, unknown or expired token and 403 for a missing scope, with an RFC 6750 `WWW-Authenticate` challenge. Accepted `jti` values and tokens are kept until they expire, at most 10,000 of each.

**Grade passback** [AGS-01 to AGS-04]. `internal/core/services` holds the gradebook: line items owned by one tool each, with every accepted score kept as history. Each tool with a grade passback scope starts with a line item for each link that has a `score_maximum`; the launch's `https://purl.imsglobal.org/spec/lti-ags/claim/endpoint` claim carries the tool's AGS scopes, `lineitems` for a tool that may read or manage line items, and `lineitem` when the link has exactly one of the tool's line items (AGS 2.0, section 3.1). The endpoints are `/ags/{context}/lineitems` and `/ags/{context}/lineitems/{id}`, with `/scores` and `/results` under a line item. Every call checks its token for the scope its method needs (TOK-04) and becomes an `AGS` exchange with each rule. Media types are checked without stopping the call, so SVC-03 can report them; line items and scores are validated as AGS 2.0 requires, a score no newer than the user's last one is ignored and flagged, and another tool's line item is a 404. Results are scaled to the line item's `scoreMaximum`; users whose latest score has no `scoreGiven` are left out (section 3.3.5). Paging takes `limit` (100 at most) and a `page` that the `Link: rel="next"` URL carries along with the call's filters. The inspector's Gradebook section (`/gradebook/{context}`) shows the line items as columns and the members as rows; each cell opens to every score in the order it arrived [AGS-05].

**Conformance with 1EdTech's description** [AGS-06]. `TestAGSMatchesOpenAPI` drives all seven operations of 1EdTech's OpenAPI description of AGS 2.0, both calls that succeed and calls Greenroom refuses. Since the description's paths are illustrations, each call names its `operationId`. For each response, the test checks against that operation:

- the status is one the description lists. An error status may instead be one of three that Greenroom answers with on purpose: 403 for a token without the scope (TOK-04, RFC 6750; the description lists 403 only for `Scores.POST`), 405 and 413;
- the media type is one listed for that status;
- the body matches the schema, with `date-time` read as RFC 3339 and `uri` as an absolute URI.

The test also checks its own requests against the description, except those meant to be refused. It fails if any operation goes uncalled.

Greenroom answers with a line item as the tool sent it, so it refuses what it could not echo within the schema: a `startDateTime` or `endDateTime` that isn't an RFC 3339 date and time, and a `resourceId` or `tag` over 256 characters.

The description is 1EdTech's, so the repository doesn't carry it. `internal/specs` pins its URL and SHA-256, and `go run ./internal/tools/specs` downloads it into the git-ignored `.specs`, keeping it only if the hash matches. If 1EdTech publishes a new version, the download fails until someone reviews it and moves the pin. Locally the test is skipped without the file; in CI it fails.

**Roster** [NRPS-01, NRPS-02]. A tool with the membership scope gets the `https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice` claim, with `context_memberships_url` (`/nrps/{context}/memberships`) and `service_versions: ["2.0"]`. The endpoint answers the membership container from the scenario: every member with status `Active`, `user_id` and context role URIs, and name, given and family names and email unless the user is `private`, in which case launches leave them out too. `role` filters by a context role, short or full URI; paging works as for grade passback. Calls are `NRPS` exchanges, through the same token check and recording as grade passback (`internal/httpserver/services.go`).

**Deep linking** [DL-01 to DL-04]. A launch with `message_type=LtiDeepLinkingRequest`, in `/launch`, `POST /api/launches` or the MCP tool `launch`, is a deep linking request. It targets the tool's `deep_linking_url`, has no resource link, and carries `deep_linking_settings`: a return URL for that request alone, `accept_types` of `ltiResourceLink` and `link`, both presentation targets, `accept_multiple`, `accept_lineitem`, `auto_create`, and opaque `data`. The return URL, `/deep-linking/{id}` with an unguessable ID, takes one response within an hour. `services.ValidateDeepLinkingResponse` checks the JWT the tool posts back with go-jose and the tool's keys, from the same cache as client assertions: RS256 and the signature; `iss` the client ID and `aud` the platform; `exp`, `iat` and a `nonce`; the request's deployment; the message type and version; and `data` echoed unchanged. Each content item must be of an accepted type, a link needs an absolute URL, and a line item declared with a resource link needs a `scoreMaximum` above 0; more than one item needs `accept_multiple`. A response with no items is valid: the user chose nothing. A response that passes every check adds its items to the course (`services.AddedLinks`). A resource link gets an ID and launches like the scenario's links, with the tool that added it and in the request's deployment; its `url` becomes `target_link_uri`, its `text` the resource link's description, and its `custom` parameters override the tool's. A line item declared with it joins the gradebook under the link's ID, labelled with the link's title when it has no label. A link is listed with them. The response becomes a step of the request's exchange, with every check and the tool's `msg`, `log`, `errormsg` and `errorlog`, and the browser lands on a page listing what was added, with a launch for each new resource link. A headless request follows the tool's auto-submitted response to the return URL and reports it as `deep_linking`; when a tool shows a content picker instead, its page is judged as for any launch, with a note that no response came back. A tool's default redirect URIs include its `deep_linking_url`, so the request's ID token can be posted there.

Greenroom serves at `http://localhost:7357` by default ("7357" spells TEST). The host name `localhost` is deliberate: a tool at `http://localhost:5000` is then same-site with Greenroom, so ordinary cookies survive the launch's form post and a first launch just works. A real LMS is cross-site with the tool, though, so this default hides cookie settings that fail in production. The cross-site launch check in v0.2 (XS-01) closes that gap.

## 4. How negative checks are built

Every negative check starts from a launch that passes CORE-01 and changes exactly one thing [CHK-03]:

| Stage | What changes | Checks |
|---|---|---|
| Header | `alg`: `none`, or HS256 keyed with the platform's public key | SEC-02, SEC-03 |
| Signature | Signed by a key outside the JWKS (named in `kid`); payload changed after signing | SEC-01, SEC-04 |
| Claims | `iss`, `aud`, `azp`, `exp`, `iat`, `deployment_id`, version, message type, resource link, roles, `target_link_uri` | SEC-05 to SEC-09, SEC-12 to SEC-17 |
| Flow | Replay an accepted token, posted again as it was and in answer to a new login; answer with a `state` the tool did not send; post with no login first | SEC-10, SEC-11 |

A negative check counts only if its positive control passed in the same run. If CORE-01 fails, every security check is inconclusive, because a tool that rejects everything would otherwise pass them all [CHK-04]. When a security check is selected on its own, the runner adds CORE-01 in front of it.

How it is built:

- `internal/core/checks` holds the catalogue (metadata and attempts for each check), selection, the runner and results. It knows nothing about HTTP: it asks a `Launcher` for each launch.
- `internal/core/mutate` describes one change as a `Mutation` with a stage, a short description and one hook: `Edit` (header or claims before signing), `Sign` (replaces RS256 with the platform key) or a flow `Step`. Every ID token the platform signs goes through `Mutation.Build`, so a valid launch and a mutated one share every other byte.
- The platform (`internal/httpserver`) is the `Launcher`. Token mutations are applied when it signs the ID token at the authorization endpoint. Flow steps change the headless browser's path: `replay` posts the accepted launch's form a second time from the same browser; `replay-in-new-login` starts a new login from the same browser and answers it with the accepted launch's ID token, whose nonce belongs to the old login; `wrong-state` answers the authentication request with a state the tool never sent; `no-login` posts a freshly signed token straight to the redirect URI from a new browser. Every launch, replays included, is one exchange in the event log, titled with its check ID.
- A check that needs a role the scenario lacks (CORE-02 needs a learner) is skipped with the reason, not failed.
- A check passes only when every one of its attempts reaches the expected verdict. One opposite verdict fails it; otherwise an unclear response makes it inconclusive. Failed or inconclusive checks of severity error fail the run; warnings do so only with `--strict`.
- **Baselines** (CHK-06). A scenario's `baseline` lists checks expected to fail for now, each with a reason, a last day and, optionally, a tool; an entry for the tool beats one for every tool. The scenario package checks each entry's shape, and `checks.CheckBaseline`, a `scenario.Rule`, that its check exists, so both kinds of problem come with line numbers. The runner marks each result with its entry, read against the platform's clock, so `--clock` makes it reproducible. `Result.Blocks` then decides:
  - a failed or inconclusive result its entry expects does not fail the run; reports count it as an expected failure (`~`, a notice in GitHub, `<skipped>` in JUnit);
  - once the entry's day has ended in UTC, the entry fails the run whenever its check runs, passed or not, until it is renewed or removed (ADR-008 keeps IDs stable, so entries stay valid until then);
  - a check that passes despite a live entry is reported, so the entry can go;
  - a check that could not run is an environment problem and is never excused.

  `greenroom test`, the inspector's Tests section and the MCP server's `run_checks` all take their runner from `Server.CheckRunner`, so they agree on what the baseline excuses.
- Checks run one at a time, in catalogue order: tools keep state between launches, and a fixed order makes runs repeatable. Once the tool cannot be reached, the rest are skipped and the run ends as an environment problem (exit code 3).
- Each check has a matching flaw in the test tool (`internal/testtool`), one per attempt for checks with several. A test runs the whole catalogue against the tool with each flaw: exactly that check fails, on exactly that attempt, and every other check passes. Against the tool with no flaws, every check passes [QLT-03].
- Some checks also judge what the tool sends back. An attempt can send a deep linking request (`Message`) and name a `Judge`; the launcher then turns the rules what came back broke into `Problems`, and an attempt with problems fails even though the tool accepted the launch. CORE-05 judges the deep linking response by every rule. CORE-06 judges the key: the response's signature, and the key set at the tool's `jwks_url`, fetched again and audited against the response's `kid` (`services.AuditKeySet`): the JWT names its key, the set has exactly one key with that name, and no key gives away private parts. The audit is a step of the exchange. A tool without a `deep_linking_url`, or a `jwks_url` for CORE-06, is skipped, and so is a tool that answers with a content picker: Greenroom's browser does not pick content, so it cannot judge, and a skipped check does not fail the run.
- The services suite judges what the tool sends to the platform's services [CFG-08]. Each check launches the tool as an instructor, runs the scenario's actions after the accepted launch, and judges the token requests and service calls recorded from just before the launch until the last action ends: those of the tool, and those with no token Greenroom knows, which only the tool under test can send while its check runs. A tool keeps its tokens, so the token requests judged also include those that issued the tokens its calls used, even from before the check: each grant remembers its token request's exchange, and each service call's step names it. Each check covers its own rules: SVC-01 every token request rule but the scopes, including a client assertion that lasts more than an hour; SVC-02 the scopes; SVC-03 the media types of grade and roster calls; SVC-04 the scores, except a score no newer than the last, which a platform ignores by design. Greenroom applies all of these rules on every call; the long assertion, the scopes and the media types do not refuse it, so one mistake does not hide the rest. While a check's launch runs, the tool's service calls are titled with the check's ID. With no actions in the scenario, or no call with the check's rules, the check is skipped and says what the actions got.
- Two services checks change how the platform answers while their launch and actions run, as a mutation changes a launch: a `Condition`, applied to the tool under test only. Under `paged-roster` (SVC-05) a roster page holds one member whatever `limit` asks for, as a platform may page at a size of its own; the check fails for each `Link: rel="next"` the tool never requested. Under `query-in-service-urls` (SVC-06) every service URL Greenroom gives the tool, in the launch's claims, line item IDs, results and next page links, carries `greenroom=<random>`, as Moodle's line item URLs carry `type_id`; each call records whether it kept the query, without refusing it. AGS requires the scores and results URLs to be the line item URL with the path appended, query kept. Calls under `/ags/` and `/nrps/` that no endpoint serves are recorded with the rule they broke and answered 404, or 405 with `Allow` (a POST to a line item URL, which is where `/scores` added after the query lands); SVC-06 judges those, and calls to a context or line item Greenroom never gave the tool, too.

Negative checks need tokens that JWT libraries are designed not to make: an HS256 signature keyed with an RSA public key, a payload edited after signing, a header with exactly the wrong `kid`. So outbound tokens come from Greenroom's own small JWS writer (compact serialization and base64url on top of Go's `crypto/rsa`, `crypto/hmac` and `crypto/sha256`), which controls every byte. Inbound tokens, meaning the tool's client assertions and deep-linking responses, are validated with go-jose v4, a maintained JOSE library with JWKS support [TOK-02, DL-02].

## 5. Deciding accepted or rejected

A tool answers a launch with a page, not an API result, so each tool declares markers [LCH-07]:

```yaml
markers:
  accepted: { status: 200, body_contains: 'data-greenroom="launched"' }
  rejected: { status: [400, 401, 403] }
```

Without markers, a 2xx response counts as accepted and a 4xx as rejected. A 5xx counts as rejected with a warning, because crashing on bad input is a bug of its own. Anything else is inconclusive and shows the evidence: status, headers and the first 2 KB of the body [CHK-04]. `greenroom init` asks for the markers, and the docs show how to add `data-greenroom="launched"` to a tool's launch page in test builds.

## 6. Scenario file

```yaml
# yaml-language-server: $schema=https://<docs-site>/schema/greenroom.schema.json
platform:
  issuer: http://localhost:7357
  name: Greenroom Academy
tools:
  - name: my-tool
    client_id: my-tool
    login_url: http://localhost:5000/lti/login
    redirect_uris: [http://localhost:5000/lti/launch]
    target_link_uri: http://localhost:5000/lti/launch
    deep_linking_url: http://localhost:5000/lti/deeplink
    jwks_url: http://localhost:5000/.well-known/jwks.json
    deployments: [dep-1]
    scopes: [ags.lineitem, ags.score, ags.result.readonly, nrps.membership.readonly]
    markers:
      accepted: { status: 200, body_contains: 'data-greenroom="launched"' }
    actions:
      after_launch:
        - name: post a grade
          request: { method: POST, path: /api/grade, json: { score: 9 } }
          expect: { status: 200 }
contexts:
  - { id: bio-101, label: BIO 101, title: Introduction to Biology }
users:
  - { id: rivera, name: Dana Rivera }
  - { id: noor, name: Noor Haddad }
memberships:
  - { context: bio-101, user: rivera, roles: [Instructor] }
  - { context: bio-101, user: noor, roles: [Learner] }
```

Actions [CFG-08] are the user's clicks after a launch: requests Greenroom's headless browser sends to the tool, with the launch's cookies, so the tool calls the platform's services as it would for a person. They run only when a headless launch asks for them (`"actions": true`) and the tool accepted it, in order, and stop at the first that does not get its expected status (any 2xx by default). Each is a `fetch` from the tool's own page, never a navigation, to a path on the origin of the tool's `target_link_uri`, so actions cannot reach anywhere else (SAFE-03); Greenroom sets `Cookie`, `Host`, `Content-Type` and `Content-Length` itself. Each action is a step of the launch's exchange with its request and the first 2 KB of the response.

The file is parsed with goccy/go-yaml, whose errors point at the exact line and column, then validated against the JSON Schema [CFG-01]. Short role names and scope aliases expand to full URIs in every message [LCH-06]. The schema also gives completion in any editor that reads the `yaml-language-server` comment.

## 7. State and data

- All state lives in memory: the scenario, keys, issued tokens, the AGS and NRPS store, and the event log (ADR-005).
- The event log is a capped ring buffer, 10,000 exchanges by default. The inspector and the MCP server subscribe to it.
- `--record run.jsonl` writes a run as JSON lines for bug reports. Nothing else touches the disk except the reports you ask for [REL-04].
- All people and courses are synthetic, generated from the scenario and `--seed` [CFG-07].

## 8. Inspector

- HTML is rendered on the server with templ components, which are type-checked and compiled to Go. htmx swaps page fragments for navigation and filters, and one server-sent events stream pushes new exchanges [UI-04].
- The Tests section runs the checks against a tool in the background, as `greenroom test` does, through the same runner and launcher, one run at a time: a tool keeps state between launches. While a run is in progress the section polls a fragment of itself, so each check's result appears as it finishes and its launches stream into the timeline. Each check keeps its latest result per tool, in memory, so running one check again updates its row and leaves the rest. The home page shows the last run.
- **Replay with edits** [UI-08]. A launch's exchange offers its ID token claims as JSON to edit. `POST /exchanges/{id}/replay`, same-origin only, makes the launch again (same tool, person, course, link, deployment and message type) with a claims mutation, through the engine the checks use. The token carries exactly the edited claims. The claims that belong to one login (`nonce`, `iat`, `exp`, and a deep linking request's `deep_link_return_url` and `data`) are made fresh unless they were changed, so a replay is valid wherever it was not edited.
  - Headless, the new exchange answers in the detail pane.
  - In a tab, the edits wait under a single-use replay ID for five minutes, and the browser makes the launch from `/launch?replay=…`.
  - The new exchange's title starts "Replay of ex_…", and its ID token step says which claims were changed, added or removed.
  - The live refresh leaves the pane alone while its replay form is open, so edits are never lost.
  - `POST /api/launches` and the MCP tool `launch` take `claims` to set, or to leave out with `null`, the same way.
- **Sharing** [UI-07]:
  - Each request in an exchange copies as a curl command for a POSIX shell, and each token as it was sent. Tokens the event log shortened stay shortened (SAFE-09), except the step's own ID token, which the step shows in full anyway, so a launch's form post can be replayed. The buttons need the script, so they show only when it marks the page.
  - An exchange downloads as JSON from `/api/exchanges/{id}`.
  - A finished run downloads from `/tests/report` as one HTML file, built by `Server.WriteHTMLReport`, which `greenroom test --html` also uses. The file holds the run's summary, the tool's registration, every result, and every step of each check that did not pass. Its stylesheet is inline, it has no script, and its own Content-Security-Policy lets it load nothing, even opened from disk [UI-11].
- The Services section is built from the same sources as the token endpoint and the launch claims: the token service's grants and the tool's key, and the functions that put each course's line items and roster URLs in launches, so it cannot show a URL or a key that launches and token requests would not use. Its tokens and calls refetch on every change the event stream reports, as the timeline does.
- A few kilobytes of plain JavaScript add keyboard shortcuts and the command palette [UI-05]. There is no client framework and no Node build, and every asset is embedded in the binary with Go's `embed` package [UI-11]. The palette takes the sections and the timeline's exchanges from the page as it is when it opens, and the courses, tools and checks from a JSON block that full pages carry, so it offers every place without a request of its own. Controls that need the script start hidden, so a page without it shows nothing that does not work. Exchange titles reach the page from tools, so the script sets them only as text.
- The timeline shows the newest hundred exchanges. Its search and its failures-only filter run on the server across the whole log, so a search finds an exchange that has scrolled off [PERF-07]; the timeline sends the filter's inputs with every fetch, so live refreshes keep it. The event log copies only the exchanges a view shows, so a full log costs the timeline no more than an empty one.
- Every state-changing action (launch, key rotation, replay) is a POST that only Greenroom's own pages can send: Go's `http.CrossOriginProtection` rejects requests whose `Sec-Fetch-Site` or `Origin` header shows another site, so no anti-forgery token is needed. The `Host` allow list blocks DNS rebinding [SAFE-02].

Stable URLs [UI-06]:

| URL | Shows |
|---|---|
| `/` | Scenario summary, launch buttons and the last run |
| `/exchanges/{id}` | One exchange in full |
| `/services` | How the tool gets a token, its scopes, each course's service URLs, and its tokens and calls |
| `/tests` | Every check with its latest result against the tool, and the run in progress |
| `/tests/{id}` | One check: what it does, why, how to pass it, its latest result |
| `/tests/report` | The last run as one self-contained HTML file, to download |
| `/gradebook/{context}` | Line items and scores |
| `/roster/{context}` | Members and roles |
| `/keys` | Platform keys and rotation |
| `/scenario` | The loaded scenario |

## 9. MCP server

- Built on the official Go SDK (`github.com/modelcontextprotocol/go-sdk`), a Tier 1 SDK that supports the 2026-07-28 revision of the protocol. It serves stdio and stateless HTTP [MCP-01].
- Each MCP tool is a thin adapter over one `internal/core` operation, so the MCP server, the CLI and the inspector can't disagree. Typed inputs give every MCP tool a generated input schema.
- Every result has the same shape [MCP-04]:

```json
{
  "summary": "17 checks: 16 passed, 1 failed (SEC-10).",
  "data": { "run": "run_7", "failed": [{ "check": "SEC-10", "exchange": "ex_42" }] },
  "next": ["get_exchange id=ex_42", "explain_check id=SEC-10"]
}
```

- `next` holds the calls an agent may want to make: after a failed check, `explain_check` and `get_exchange` for it; after an accepted launch, `run_checks`.
- `internal/mcpserver` holds the tools; `greenroom mcp` starts the platform and the inspector, then serves MCP, so a person can watch what the agent does. Launches and check runs go through the platform, which sends requests only to Greenroom and the scenario's tools [SAFE-03, MCP-06].
- Every tool has a title and is annotated closed-world; `launch` and `run_checks` are non-destructive, `rotate_keys` is destructive because the key it replaces stops verifying once it retires, and the others are read-only [MCP-03]. `view_gradebook` reads the gradebook that grade passback fills: a course's line items and each member's latest grade on the line item's scale, with how many updates came before.
- Resources [MCP-05]: `greenroom://scenario` (the running scenario as YAML that loads again, with defaults and command-line overrides applied), `greenroom://scenario/schema` (the scenario JSON Schema, embedded from `schema/` by the `schema` package) and `greenroom://checks` (the check catalogue, the same Markdown as the reference page).
- Prompts [MCP-05]: `verify_launch` (configure, launch, run every check, fix) and `fix_check` (one check: reproduce, find the cause, fix, prove). `fix_check` carries the check's documentation, so the agent starts with what the check does and how to fix it. Both tell the agent never to make the tool treat Greenroom or a check as a special case.
- In stdio mode, stdout carries only protocol messages and logs go to stderr [CLI-04]. The HTTP transport is stateless, refuses to bind to anything but a loopback address, and answers only requests whose `Host` is a loopback name, against DNS rebinding [MCP-06].
- Protocol tests drive the server with the SDK's own client, over in-memory transports and over HTTP [MCP-07].

## 10. Command line

`cmd/greenroom` wires cobra commands to the engine. It holds flags and output, no logic of its own.

- **Commands.** `up` and `test` share one set of platform flags (`--scenario`, `--addr`, `--issuer`, `--tool-login-url`, `--tool-launch-url`, `--allow-host`, `--key`, `--clock`, `--seed`, `--verbose`) and one start-up path, so a scenario that works in the inspector works in CI. Cobra's shell completion works but is hidden from the command list (CLI-01, CLI-07).
- **Options from three places** (CFG-06). Before any command runs, the root's hook sets each flag the command line did not give from its `GREENROOM_*` variable. pflag marks such a flag changed, just as if it had been typed.

  Then each command that loads a scenario loads it before it runs, and sets each flag the scenario's `options` name that is still unchanged. So a flag beats a variable, which beats the scenario, and the command reads its flags only after all three.

  An option may name a flag of another command that loads a scenario, so one scenario serves `up` and `test`. One that names none of their flags is a usage error, with the nearest flag as a suggestion. `--scenario`, `--help` and `--version` come only from the command line.

  The release image sets `GREENROOM_ADDR=0.0.0.0:7357` and runs `up` by default, so a published port reaches it; the Host allow list still admits only loopback names unless `--allow-host` adds one.
- **`test`.** Selection errors are found before anything starts. Then the platform starts on its real port, because the tool fetches Greenroom's keys over HTTP; the runner plays the plan through the platform's `Launcher`; and the platform shuts down before the reports are written. The pretty report is the runner's `Observer`, so each check shows as it finishes.
- **`--wait`.** `test --wait 60s` waits until the tool accepts TCP connections at its login URL's host and port before the first check, so CI can start the tool and Greenroom together. It opens connections and sends nothing, to nothing else (SAFE-03).
- **`doctor`.** `internal/core/doctor` judges; the platform observes. `Server.Diagnose` makes one valid launch and reads the tool's clock from the `Date` header of its answer, and fetches the tool's key set through the headless agent, so every request stays within SAFE-03. Each finding says what to do, and a part after a problem is skipped, so one cause is reported once.
- **Generated reference** (CHK-05, USE-05). Every reference page is generated by `go generate`: `docs/reference/checks.md` from the check catalogue, `docs/reference/mcp.md` from the MCP server as a client lists it, and `docs/reference/scenario.md` from the scenario's JSON Schema, each by `internal/tools/refdocs`; `docs/reference/commands.md` from the cobra command tree by `cmd/greenroom`'s `TestCommandReference -update-reference`, since a tool cannot import package main. The command page shows each flag's default and its `GREENROOM_*` variable, and is rendered with `GITHUB_ACTIONS` cleared so that `--github`'s default is the same everywhere. CI's normalize step regenerates them on branches and fails on `main` if they differ, and a test fails locally until they are regenerated.
- **Reports** (`internal/report`). Pretty, JSON, JUnit XML and GitHub (annotations and a job summary). All of them count results the same way: a failed warning outside `--strict` is a warning, never a failure, so every report agrees with the exit code. Checks that made no launch for one reason, such as the security checks after a failed control, are explained once, as a group. The JSON report carries `format` and `version`; the version changes only when a field is removed or changes meaning.
- **Terminal** (`internal/console`). Colour and the live line for the running check appear only on a terminal, never with `NO_COLOR`, `--no-color` or `TERM=dumb` (CLI-04). On Windows, Greenroom turns on the console's escape sequences and falls back to plain text if it cannot. Styling is four ANSI colours, written directly.
- **Output.** stdout carries results; stderr carries messages and logs. `--json` is a global flag; with it, stdout holds only JSON. `up --json` prints one line once it serves, for scripts that start Greenroom in the background. GitHub annotations go to stderr when stdout holds JSON.
- **Errors.** A command returns an error that carries its exit code, and `main` prints it the same way for every command (USE-02). Cobra's own errors (an unknown command, flag or argument) are usage errors, with the nearest command or flag as "did you mean" (CLI-02). A long flag typed with one dash, such as `-scenario`, gets its two-dash spelling.
- **Exit codes** (CLI-03): 0 success; 1 a check failed; 2 usage or scenario error; 3 environment problem, such as an unreachable tool, a busy port or an unwritable report; 130 interrupted (128 + SIGINT, as shells report it).

## 11. Performance

- One static binary (ADR-001): built with `CGO_ENABLED=0`, `-trimpath` and stripped symbols. The HTTP server is the standard library's `net/http`; there is no web framework and no reflection-heavy dependency.
- The Phase 0 spike builds a skeleton with every dependency for all four platforms and records binary size, start time and memory. Those numbers set the final PERF budgets.
- Making a new RSA signing key is the slowest part of start-up, and its time has a long tail. So `greenroom up` serves while the key is made, and the first request that signs with it or publishes it waits for it [PERF-01]. A key from `--key` is loaded before Greenroom serves, so a bad file stops it at once; if the file does not exist, Greenroom makes the key and writes it there, readable only by its owner. `greenroom init`'s scenario names `greenroom-key.pem`, because tools cache the key set and some fetch it again only after a cooldown, so a new key each run got their launches rejected [KEY-01]. In a scenario's `options`, a relative file path is relative to the scenario.
- `tests/perf` measures the release binary against the PERF budgets in CI, and fails the build when one is over:
  - start to ready and `greenroom --help`, 20 runs each [PERF-01, PERF-02];
  - Greenroom's own time per launch: 200 browser launches against an in-process strict tool, counting only Greenroom's responses [PERF-03];
  - then, with the log filled by 10,000 launches: the inspector page and its gzipped scripts [PERF-05], opening an exchange [PERF-06], a search that finds the oldest exchange [PERF-07], and memory, idle and full [PERF-08];
  - the binary's size [PERF-09]; the release snapshot job measures the image's.

  The end-to-end tests time every suite against the .NET tool [PERF-04], and the browser tests a first load's time to interactive [PERF-05]. The job summary lists each budget with what was measured.

## 12. Security model

| Threat | Mitigation | Requirement |
|---|---|---|
| Greenroom used as a signing oracle | It signs only its own launches to registered tools, with per-run keys that nothing else trusts. | SAFE-04 |
| Server-side request forgery through scenario or MCP input | Outbound URLs come only from tool entries; link-local and metadata addresses are blocked. | SAFE-03, MCP-06 |
| A web page attacking the local inspector (DNS rebinding, cross-site request forgery) | `Host` allow list; every change is a POST that `http.CrossOriginProtection` limits to same-origin requests. | SAFE-02 |
| Exposure on a shared network | Loopback by default; any other interface needs a flag and prints a warning. | SAFE-01 |
| A development certificate authority that a user's tools trust, used to impersonate real sites | `internal/devcert` writes name constraints into the authority itself: it can vouch only for loopback addresses and names under `localhost`, `.test`, `.example` and `.invalid` (RFC 2606, RFC 6761), so a client that checks constraints rejects anything it signs for a real domain, even with the key. The key is stored readable by the user only, and certificates it signs last a week. Other names need the user's own certificate. | CMP-04 |
| Supply-chain compromise | Few dependencies, govulncheck, CodeQL, signed releases with provenance and an SBOM. | SAFE-07, DST-05 |
| Attack checks aimed at someone else's system | Targets come only from the scenario; the docs cover authorised testing. | SAFE-06 |
| The deliberately broken sample deployed by mistake | It binds to loopback only, refuses to start anywhere else and says so on every page. | — |

## 13. Decisions

| ADR | Decision | Why | Rejected |
|---|---|---|---|
| 001 | Write Greenroom in Go and ship one static binary | Builds all four platforms from one CI job; starts in milliseconds; the standard library covers HTTP, TLS, crypto, JSON and embedding, so few dependencies; the official MCP SDK is Tier 1 | .NET 10 Native AOT (no cross-OS builds, hand-built release pipeline); TypeScript with Bun (larger binaries, npm supply chain); Rust (months of learning for no gain users can see) |
| 002 | Server-rendered inspector with templ and htmx | Type-checked templates, no Node build, fast first paint | `html/template` (no compile-time checks); a single-page app (second toolchain) |
| 003 | Own JWS writer for outbound tokens; go-jose for inbound validation | Negative checks need deliberately invalid tokens; validation needs a maintained library | One library for both |
| 004 | YAML scenarios parsed with goccy/go-yaml and checked with a JSON Schema | Comments and readability; errors with line and column; editor completion | JSON only; `gopkg.in/yaml.v3`, unmaintained since April 2025 |
| 005 | All state in memory | Speed, repeatable runs, nothing to clean up, no stored data | SQLite |
| 006 | Synthetic data only; no telemetry; no AI calls | Trust and privacy; people bring their own agent through MCP | Opt-in telemetry |
| 007 | Apache-2.0 with DCO sign-off | The patent grant suits security tooling used by companies; DCO is lighter than a CLA | MIT; a CLA |
| 008 | Check IDs are permanent | Baselines, docs links and CI configs depend on them | Renumbering |
| 009 | Release with GoReleaser | One config builds the four platforms, checksums, SBOM, signatures, the multi-architecture image and the Homebrew, Scoop and winget packages | Hand-written release workflows |
| 010 | Browser tests with Playwright and axe, in TypeScript | The most complete browser automation and accessibility checks; only CI needs Node | chromedp |

## 14. CI and releases

- **Pull request, under 10 minutes:** `go vet`, golangci-lint and govulncheck; unit and golden-file tests with the race detector, with `internal/core` at 85% line coverage or more [QLT-02], grade passback among them checked against 1EdTech's OpenAPI description [AGS-06]; a GoReleaser snapshot of the whole release (every archive with its SBOM, the checksums, the image for each platform, the Homebrew cask, the Scoop manifest and the winget manifests; the amd64 image must serve `greenroom up` on a published port and stay within its PERF-09 budget, and every checksum the cask and the manifests name must be the release's own), built without signing or publishing; E2E against the reference tools in containers with no internet; PERF gates; Playwright inspector tests with axe, in Chromium, Microsoft Edge, Firefox and WebKit, and WebDriver tests in Safari itself on macOS [CMP-02]; docs drift check; CodeQL and dependency review.
- **Nightly** (`.github/workflows/nightly.yml`): every check 50 times against the strict tool [REL-01], the end-to-end tests 10 times, and each fuzz target for five minutes: `FuzzVerifyRS256` (no token verifies without the key, seeded with alg none, algorithm confusion and tampering) and `FuzzParse` (every scenario the parser accepts holds the validator's guarantees). `go test` runs their seeds on every change.
- **Supply chain** [SAFE-07]: dependencies are locked by hash: Go modules and the tools CI runs, templ and govulncheck, in `go.sum`; `tests/ui/package-lock.json` and `site/package-lock.json`; the samples' `requirements.txt` (pip-compile with hashes, installed with `--require-hashes`) and `packages.lock.json` (restored in locked mode); and every container base image by digest. Every action is pinned to a full commit SHA. Dependabot proposes updates weekly for Go modules, Actions, npm, pip, NuGet and the images, as one pull request per ecosystem and directory, so updates that share a lock file cannot conflict with each other. The .NET sample's images stay on .NET 10, the long-term support release: a new major also changes the project's target framework and lock file, so it is moved by hand. CodeQL (`codeql.yml`) scans Go, JavaScript and TypeScript, and the workflows themselves, with the security-extended queries on every push and weekly; each run lists its findings as annotations. Dependency review (`dependency-review.yml`) fails a pull request that adds a dependency with a known vulnerability of moderate severity or worse, or under a licence outside the permissive list in §15. OpenSSF Scorecard (`scorecard.yml`) runs on every change to `main` and weekly, reports the score and each check below 10, and fails under 7, the v0.1 bar (8 by v1.0). Results stay in the run; they are not published to the Scorecard API. The project's answers to the OpenSSF Best Practices criteria are on bestpractices.dev, [project 17839](https://www.bestpractices.dev/projects/17839): the badge in the README shows the level they reach, and Scorecard's CII-Best-Practices check reads the same entry.
- **End to end in containers:** `tests/e2e` builds Greenroom and `samples/broken-tool` from source and runs them with testcontainers-go on an internal Docker network, so nothing can reach the internet. Greenroom and the tool share a site (`lms.e2e.test`, `tool.e2e.test`), as an LMS and a tool on one domain would. The broken tool must fail exactly its four checks; `samples/dotnet-tool`, built on LtiAdvantage 4.1, must pass every check (CMP-05). Its `LtiTokenValidator` covers the token itself (signature, `iss`, `aud`, `azp`, `exp`, `iat`, version, deployment, nonce); the sample adds what each tool must do itself (state, message type, resource link, roles, `target_link_uri`), which is what its README teaches. `samples/python-tool`, built on PyLTI1p3 2.0, must pass every check too. Both pass the services suite and deep linking: each answers a deep linking request with a signed resource link, and each scenario's actions read the roster and post a grade. PyLTI1p3 leaves `azp`, an `iat` in the future, single-use nonces and `target_link_uri` to the tool, and its README says so. ltijs 7 carries its login state through `localStorage`, with a page that continues only in JavaScript, which Greenroom's headless browser does not run; a Node reference tool waits for a browser engine for headless launches.
- **GitHub Action** (`action.yml`, DST-04). A composite action: it builds Greenroom from the action's own source, then runs `greenroom test` with its inputs, which reach the script as environment variables, never as script text. The runner's Go builds it when it is 1.21 or later, which fetches the toolchain `go.mod` asks for in that step only, so the job's Go is left alone; only a runner without such a Go gets `actions/setup-go`. `--wait` covers the tool that an earlier step started in the background. `.github/workflows/action-test.yml` runs the action against two copies of `samples/broken-tool`: with its flaws off it must pass, and with them on it must fail exactly its four checks. CI runs it on Linux, macOS and Windows for every push. Once releases exist, the action downloads the release binary for its tag and checks its checksum instead of building; its inputs stay the same.
- **Docs site** [USE-05]: `site/` builds the repository's Markdown into the site at https://mghabin.github.io/greenroom/ with Astro Starlight, so every page reads the same on GitHub and nothing is written twice. `site/scripts/pages.mjs` lists each page and the file it comes from; `site/scripts/sync.mjs` gives each its title from its first heading and its description from its first paragraph, and rewrites its links: to another page, its URL; to any other file, GitHub. A link to a path that does not exist, a link or anchor between pages that does not resolve (starlight-links-validator), or a Markdown file under `docs/` that the site leaves out stops the build. Mermaid diagrams show as source with a link to GitHub, which draws them. CI builds the site on every push and publishes `main`'s to GitHub Pages.
- **Third-party notices** [LGL-04]. GoReleaser's before hook runs `internal/tools/notices`, which writes `THIRD_PARTY_NOTICES.txt`: Go's licence, then each module compiled into `greenroom` on any release platform (from `go list -deps`), then each file the inspector vendors (`inspector.Vendored`, whose licences `scripts/vendor-assets.sh` downloads with them). Each entry has the version, where it comes from, and its licence, notice and patent files verbatim. The file is generated for every release, never committed, so it cannot go stale. After each build GoReleaser checks the binary's embedded build information against it, so a module that reaches a binary without its notice stops the release before anything is archived or published; the snapshot job also checks that every archive and the image (`/usr/share/doc/greenroom/`) carry it.
- **Release (tag `v*`):** GoReleaser builds the four binaries, checksums, SBOM and cosign signatures, and a signed multi-architecture image on GHCR; GitHub adds build provenance attestations; release notes come from the CHANGELOG. A release that is not a pre-release also pushes the Homebrew cask to `mghabin/homebrew-tap` and the Scoop manifest to `mghabin/scoop-bucket` [DST-03], with the `PACKAGE_MANAGERS_TOKEN` secret, and opens a pull request with the winget manifest from the fork `mghabin/winget-pkgs` to `microsoft/winget-pkgs`, with `WINGET_TOKEN`; the workflow tries both tokens before anything is published, and moves the `v0` Action tag forward. Then a verify job checks the release as a user would, signed out: the cosign signature on the checksums and every file against them, each file's provenance, the binary's version, and the image, pulled without a login, with its signature and version.

## 15. Dependencies

| Module or tool | Used for |
|---|---|
| `github.com/modelcontextprotocol/go-sdk` | MCP server |
| `github.com/a-h/templ` | Inspector templates |
| htmx (vendored and embedded) | Partial page updates |
| `github.com/spf13/cobra` | Command line, shell completions and reference docs |
| `golang.org/x/term`, `golang.org/x/sys` | Terminal detection and width; escape sequences on Windows |
| `github.com/goccy/go-yaml` | Scenario parsing with line-and-column errors |
| `github.com/santhosh-tekuri/jsonschema/v6` | Scenario validation (or `github.com/google/jsonschema-go`, which the MCP SDK already uses; the Phase 0 spike decides) |
| `github.com/go-jose/go-jose/v4` | Validating the tool's JWTs |
| `github.com/google/go-cmp`, `github.com/testcontainers/testcontainers-go`, Playwright with `@axe-core/playwright` | Tests only |
| `github.com/getkin/kin-openapi` | Tests only: checking grade passback against 1EdTech's OpenAPI description [AGS-06] |
| GoReleaser, golangci-lint, govulncheck, syft, cosign | Build and release tooling |
| Astro, `@astrojs/starlight`, `starlight-links-validator` | The docs site only (`site/`); none of it reaches a release |

A new dependency must be pure Go (no cgo, so the binary stays static), permissively licensed and maintained within the last six months.

Dependency review allows one of Greenroom's own dependencies by name: the MCP Go SDK. Its `LICENSE` puts new code under Apache-2.0, code whose authors have not yet agreed to relicense it under MIT, and the SDK's documentation under CC-BY-4.0. Licence scanners report the three as one expression, `Apache-2.0 AND MIT AND CC-BY-4.0`, and CC-BY-4.0 is not on the list, which is for code. Only the SDK's code reaches Greenroom, and a release's notices reproduce its `LICENSE` in full.

The sample tools and the docs site are not part of Greenroom. The samples are separate programs, built on the libraries real tools use, so the pure-Go rule does not apply to them, nor to the site's build tools; dependency review holds both to the same licence list, with exceptions by name for two LGPL-3.0-or-later components. jwcrypto, which PyLTI1p3 needs: the Python sample installs it unmodified, as a package of its own, which the LGPL allows. libvips, in the sharp packages that carry it, which Astro uses to optimise images while the site builds. Neither reaches the published site or a Greenroom release.

An npm override is the last resort for a security fix that a dependency of a dependency has not adopted yet. The docs site has one: `css-what` ^8.1.0, the first release without GHSA-4x64-245j-54h4, where svgo, which Astro loads, and its css-select still ask for ^7.0.0. `site/scripts/overrides.test.mjs` fails once every package asking for an overridden dependency asks for the override's version or later, so an override goes as soon as it is not needed.
