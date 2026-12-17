# Greenroom

**A mock LMS for testing LTI® 1.3 tools.** Run it on your machine, point your tool at it, and launch. Greenroom shows every step of the exchange and tells you exactly which rule failed and how to fix it.

[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/17839/badge)](https://www.bestpractices.dev/projects/17839)

> **Status: release candidate.** [0.1.0-rc.3](https://github.com/mghabin/greenroom/releases/tag/v0.1.0-rc.3) is out for feedback before 0.1.0. Scenarios, resource link launches, headless launches with a verdict, and the core, security and services check suites work end to end. The MCP server works for launches and checks, and tools can get service tokens, pass grades back, read the roster and add content through deep linking. See the [requirements](docs/REQUIREMENTS.md) and [design](docs/DESIGN.md).

## Why

Testing an LTI tool today means a hosted test site, a tunnel, and a real LMS you do not control. Greenroom is a stand-in LMS that runs locally and in CI:

- **Fast feedback.** One command, no accounts, no tunnel, nothing to deploy.
- **Clear failures.** When your tool sends a bad authentication request, Greenroom names the parameter, what it got, what it expected and how to fix it.
- **Security checks in CI.** Replayed nonces, `alg: none`, wrong audiences, unknown deployments: the attacks your tool must reject, as a test suite with permanent IDs.
- **Built for coding agents.** An MCP server lets an AI coding agent launch your tool, read the exchange and run the checks, using synthetic data only.

## Quick start

Greenroom is one static binary. Install it one of three ways:

- Download the archive for your system from the [releases](https://github.com/mghabin/greenroom/releases) and put `greenroom` on your `PATH`, as [below](#from-a-release-archive).
- Run the image: `docker run --rm -p 127.0.0.1:7357:7357 ghcr.io/mghabin/greenroom:0.1.0-rc.3`
- With Go 1.26 or later: `go install github.com/mghabin/greenroom/cmd/greenroom@latest`

Homebrew, Scoop and winget follow with 0.1.0.

```sh
# Try the built-in demo school, Greenroom Academy
greenroom up

# Describe your own tool, then launch it
greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
greenroom up --scenario greenroom.yaml
```

Open the inspector at `http://localhost:7357/`. It shows the values to register in your tool (issuer, client ID, deployment ID, auth URL, key set URL, token URL) and, for every person in every course, two buttons: **Open in a tab** launches in your browser, and **Run headless** launches with Greenroom's own browser and reports whether your tool accepted. When your tool has a `deep_linking_url`, each course also has an **Add content** row, whose buttons send a deep linking request; the links your tool sends back join the course with launch buttons of their own. Every exchange appears live in the timeline. Open one to see each step: the checks Greenroom applied, the HTTP messages, and the ID token decoded, with each claim explained and linked to the spec. Copy a request as a curl command or a token as it was sent, or download the exchange as JSON. **Replay with edits** opens a launch's ID token claims as JSON: change them and send the launch again to the same tool, signed by Greenroom, headless or in a tab. The token carries exactly your claims, except that the nonce, the times and a deep linking request's return URL and data are made fresh unless you change them. After a run in the Tests section, **Download the report** saves the run as one HTML file for a bug report: every result, and every step of each check that did not pass, with nothing to load.

The inspector works from the keyboard: `j` and `k` move through the timeline and `Enter` opens an exchange, `/` searches every exchange Greenroom has kept, `f` shows failures only, and `g` then a section's letter switches section. `Ctrl+K` (`⌘K` on a Mac) opens a command palette that goes to any section, course, check or exchange. `?` lists every shortcut.

| URL | What it is |
|---|---|
| `/` | The inspector: launch buttons and registration values |
| `/exchanges/{id}`, `/services`, `/tests`, `/gradebook/{course}`, `/roster/{course}`, `/keys`, `/scenario` | Inspector views; every view has its own URL to share or bookmark |
| `/launch?context=bio-101&user=rivera` | Starts a launch as one person in one course. Every parameter is optional: `tool`, `context`, `user`, `role` (the first member with a context role, such as `Learner`), `link`, `deployment`, and `message_type=LtiDeepLinkingRequest` for a deep linking request |
| `/.well-known/jwks.json` | Greenroom's public signing keys |
| `/api/registration`, `/api/exchanges` | The same information as JSON |
| `POST /api/launches` | Runs a launch without a browser and returns the verdict |
| `POST /api/keys/rotate` | Signs with a new key from now on; see [Rotate keys](#rotate-keys) |
| `/api/events` | A server-sent events stream of exchanges as they happen; the inspector uses it to update live |

Greenroom listens on `127.0.0.1` only and accepts requests only for loopback host names. Use `--allow-host` to add one.

**Port 7357 or 3000 taken?** Give Greenroom another address with `--addr 127.0.0.1:8080`, or `addr: 127.0.0.1:8080` in the scenario's `options`, which `up`, `test` and `doctor` all read. The issuer and every URL Greenroom prints follow the port, so configure your tool with the new issuer, such as `http://localhost:8080`. For your tool's own port, change the URLs you give `greenroom init` and the port your tool listens on together.

`greenroom init` also sets `key: greenroom-key.pem` in the scenario's `options`. Greenroom makes that key the first time and signs with it on every run, so your tool's cached copy of Greenroom's key set stays valid from one run to the next; see [Signing keys](#signing-keys).

Two tutorials walk through a real tool from first launch to a failing check: [a .NET tool](docs/tutorials/dotnet-tool.md) built on LtiAdvantage, and [a Python tool](docs/tutorials/python-tool.md) built on PyLTI1p3, with grades, the roster and deep linking. For a tool of your own, in any language, [Connect your own tool](docs/how-to/connect-your-own-tool.md) lists what Greenroom sends and checks at each step.

### From a release archive

1. **Pick the archive.** Its name gives the system, `linux`, `darwin` (macOS) or `windows`, and the processor, `amd64` or `arm64`. On Linux and macOS, `uname -m` says which: `x86_64` is `amd64`; `aarch64` and `arm64` are `arm64`. On Windows, **Settings > System > About** says x64 (`amd64`) or ARM64. Download `checksums.txt` too.
2. **Verify it.** The release notes check the signature on `checksums.txt` with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/), then the archive against it. To check the archive alone, in the download folder:

   ```sh
   sha256sum --check --ignore-missing checksums.txt              # Linux
   shasum -a 256 --check --ignore-missing checksums.txt          # macOS
   ```

   On Windows, compare `(Get-FileHash greenroom_*_windows_amd64.zip).Hash`, ignoring case, with the archive's line in `checksums.txt`.
3. **Put it on your `PATH`.** On Linux and macOS, with `~/.local/bin` on your `PATH`:

   ```sh
   mkdir -p ~/.local/bin
   tar -xzf greenroom_*_linux_amd64.tar.gz -C ~/.local/bin greenroom
   greenroom --version
   ```

   Use your archive's name. The binaries are not signed by Apple, so if macOS says `greenroom` cannot be opened, clear the download's quarantine once you have verified it: `xattr -d com.apple.quarantine ~/.local/bin/greenroom`.

   On Windows, in PowerShell:

   ```powershell
   Expand-Archive greenroom_*_windows_amd64.zip -DestinationPath "$env:LOCALAPPDATA\Programs\greenroom"
   [Environment]::SetEnvironmentVariable("Path", [Environment]::GetEnvironmentVariable("Path", "User") + ";$env:LOCALAPPDATA\Programs\greenroom", "User")
   ```

   Then open a new terminal and run `greenroom --version`.

## Scenarios

A scenario is a small YAML file describing the LMS Greenroom pretends to be: the platform, your tools, courses, made-up people and their roles. Short role names (`Learner`, `TeachingAssistant`, `system:Administrator`) and scope aliases (`ags.score`) expand to the full URIs in every message.

```yaml
tools:
  - name: my-tool
    login_url: http://localhost:3000/login
    target_link_uri: http://localhost:3000/launch
contexts:
  - { id: bio-101, label: BIO 101, title: Introduction to Biology }
users:
  - { id: noor, name: Noor Haddad, roles: [Student] }
memberships:
  - { context: bio-101, user: noor, roles: [Learner] }
```

Mistakes are reported all at once, with line, column and a fix:

```text
greenroom.yaml:3:16: tools[0].login_url: "localhost:3000/login" is not an absolute http or https URL
    fix: Write the full URL with http:// or https://, for example http://localhost:3000/login.
```

Files made by `greenroom init` start with a `yaml-language-server` comment, so editors with the YAML extension offer completion and checks from [schema/greenroom.schema.json](schema/greenroom.schema.json); the [scenario reference](docs/reference/scenario.md), generated from it, lists every field. Email addresses must use reserved example domains: Greenroom has no way to hold real people's data.

A scenario can also hold the options you would otherwise type, by flag name, for every command that loads it:

```yaml
options:
  token-lifetime: 30s
  suite: [core, security]
```

A scenario's `baseline` lists the checks your tool is expected to fail for now; [Run the checks](#run-the-checks) shows how.

## Launch without a browser

Greenroom has its own headless browser for scripts and CI. It follows redirects, submits auto-posting forms and keeps cookies by the rules current browsers use, SameSite included, then decides whether your tool **accepted**, **rejected** or gave an **inconclusive** answer to the launch. It runs no JavaScript, so a tool whose login page moves on only in script, as ltijs 7's does, needs a browser tab; the launch says when that happened.

```sh
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "noor"}'
```

```json
{
  "verdict": "rejected",
  "reason": "The tool answered 401.",
  "browser": [
    { "method": "POST", "url": "http://127.0.0.1:3000/launch", "via": "form", "cross_site": true, "status": 401,
      "cookie_notes": [{ "cookie": "state", "message": "not sent: SameSite=Lax and this is a cross-site form post. To receive it in an LTI launch, set SameSite=None; Secure" }] }
  ]
}
```

(Output shortened.) Here the tool is registered as `127.0.0.1:3000` while Greenroom is `localhost:7357`. Those are different sites, so the final form post is cross-site, as it is from a real LMS, and the tool's `SameSite=Lax` state cookie stays behind. With both on `localhost` the same tool passes, which is why many tools break only in production.

Without markers, a 2xx counts as accepted and a 4xx or 5xx as rejected. To be sure, tell Greenroom what your launch page looks like:

```yaml
tools:
  - name: my-tool
    # ...
    markers:
      accepted: { status: 200, body_contains: 'data-greenroom="launched"' }
```

To see how your tool takes a claim it does not expect, give `claims`: each one replaces what Greenroom would send, and `null` leaves it out. Greenroom signs the token as usual.

```sh
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' \
  -d '{"user": "noor", "claims": {"email": null, "https://purl.imsglobal.org/spec/lti/claim/roles": []}}'
```

With an accepted marker set, a 200 page without it is inconclusive, so an error page served with status 200 never passes. The headless browser only sends requests to Greenroom and the URLs of the tools in your scenario, never to link-local or cloud metadata addresses, and gives up on a request after 10 seconds.

## Call the services

A tool calls LTI Advantage services with an access token from Greenroom's token endpoint, `http://localhost:7357/token`: the OAuth 2.0 client credentials grant with a JWT client assertion signed by the tool's key. Greenroom verifies the assertion with the keys at the tool's `jwks_url`, or with the `public_key` in the scenario, checks `iss`, `sub`, `aud`, `exp`, `iat` and that the `jti` is new, and grants the scopes that were both requested and listed in the tool's `scopes`:

```yaml
tools:
  - name: my-tool
    # ...
    jwks_url: http://localhost:3000/.well-known/jwks.json
    scopes: [ags.lineitem, ags.score, ags.result.readonly, nrps.membership.readonly]
```

Every token request appears in the inspector with each rule Greenroom applied and the assertion decoded, so a refused request says exactly why. Tokens last an hour; `--token-lifetime 30s` shortens them to test how your tool handles expiry.

The inspector's **Services** section puts it together for each tool: what its token request needs, the scopes it may ask for and what each allows, every course's line items and roster URLs, and its tokens and calls as they happen, each token with the calls made with it.

**Grade passback (AGS).** A tool with an `ags.*` scope finds the AGS endpoint claim in every launch: the course's line items URL, and the link's own line item when the link is graded. A link is graded when the scenario gives it a `score_maximum`, as an LMS creates a grade column with an assignment:

```yaml
contexts:
  - id: bio-101
    title: Introduction to Biology
    links:
      - { id: quiz-1, title: "Quiz 1", score_maximum: 10 }
```

The tool can list its line items (with the `resource_link_id`, `resource_id`, `tag` and `limit` filters, and `Link: rel="next"` paging), create, change and delete them, post scores and read results. Greenroom checks each score: the user is a member of the course; `timestamp` is ISO 8601 with a time zone, has sub-second precision, and is newer than the user's last score; `activityProgress` and `gradingProgress` are AGS values; and `scoreGiven` comes with `scoreMaximum`. A score that is not newer is ignored, as AGS requires, and flagged in the inspector. A line item needs a `label` and a `scoreMaximum` above 0. Its `startDateTime` and `endDateTime`, when given, must be dates and times with a time zone, and its `resourceId` and `tag` at most 256 characters. Results are on the line item's scale. Each tool sees only its own line items. The inspector's **Gradebook** shows each course's line items with every member's latest grade, and every score behind it; agents read the same through the MCP tool `view_gradebook`.

**The roster (NRPS).** A tool with the `nrps.membership.readonly` scope finds the roster's URL in every launch, and reads each member's status, user ID and context roles, filtered by `role` and paged with `limit`. A user marked `private: true` in the scenario keeps their name and email from tools, in the roster and in launches, as an LMS privacy setting does.

A call to a service URL that no endpoint serves, such as `/scores` added after a line item URL's query, is recorded too, answered 404, or 405 with `Allow` when the path takes other methods, so a misbuilt URL shows in the inspector like any other call.

**Deep linking.** Give the tool a `deep_linking_url` and a key (`jwks_url` or `public_key`), then start a deep linking request: open `/launch?message_type=LtiDeepLinkingRequest&context=bio-101&user=rivera`, or send `"message_type": "LtiDeepLinkingRequest"` to `POST /api/launches` or the MCP tool `launch`. Greenroom gives each request its own return URL and `data` to send back. When the tool posts its response JWT there, Greenroom checks the signature, `iss`, `aud`, `nonce`, deployment, message type, version, `data` and every content item, shows each rule in the inspector with the tool's `msg`, `log`, `errormsg` and `errorlog`, and adds what passed to the course. New resource links launch with their own URL and custom parameters, and a declared `lineItem` becomes a line item in the gradebook. A headless request reports what came back in `deep_linking`, with the new links' IDs; a tool that waits for someone to pick content needs a browser tab.

**Actions.** A tool calls the platform's services when someone does something in it, such as submitting an answer. Scenario actions stand in for those clicks: requests Greenroom sends to the tool after it accepts a launch, in order, with the launch's cookies.

```yaml
tools:
  - name: my-tool
    actions:
      after_launch:
        - name: post a grade
          request: { method: POST, path: /api/grade, json: { score: 9 } }
          expect: { status: 200 }
```

Ask for them with `"actions": true` in `POST /api/launches` or the MCP tool `launch`. Each one becomes a step of the launch's exchange, next to the service calls it causes, and they stop at the first that fails. Paths are on the tool's own site: actions go nowhere else. The services checks run them too, after a launch as the scenario's first instructor.

## Run the checks

`greenroom test` runs Greenroom's checks against your tool: valid launches it must accept, and broken or forged ones it must reject, such as a token signed by an unknown key, `alg: none`, the wrong audience or a replayed nonce. Each check changes one thing in an otherwise valid launch, so a failure points at one rule. When your tool has a `deep_linking_url`, CORE-05 also checks its answer to a deep linking request, and CORE-06 that it signs with a key published at its `jwks_url`. A tool that answers with a content picker skips them, as Greenroom's browser does not pick content. With [actions](#call-the-services) in the scenario, the services suite judges the calls your tool makes: the client assertions of its token requests (SVC-01), the scopes it asks for (SVC-02), the media types of its grade and roster calls (SVC-03) and the scores it posts (SVC-04). Two checks make Greenroom answer as some platforms do: SVC-05 pages the roster one member at a time, and the tool must follow `Link: rel="next"` to the end; SVC-06 gives every service URL a query, as Moodle's line item URLs have one, and the tool must call them as given, adding `/scores` to the path, not after the query. Without actions, the suite is skipped.

`greenroom test` starts its own platform at the address `greenroom up` uses, `127.0.0.1:7357` unless you set another, so stop `greenroom up` first. Giving `test` another `--addr` changes the issuer too, to `http://localhost:` and the new port, and your tool must trust that issuer, or every launch fails. To run the checks while `greenroom up` keeps running, use the inspector's **Tests** section.

```sh
greenroom test --scenario greenroom.yaml                    # every check
greenroom test --scenario greenroom.yaml --suite security   # one suite
greenroom test --scenario greenroom.yaml --check sec10      # one check, typed loosely
greenroom explain SEC-10                                    # what a check does, and how to pass it
greenroom doctor --scenario greenroom.yaml                  # first, check that Greenroom and your tool work together
```

```text
Greenroom 0.1.0 · scenario greenroom.yaml · tool my-tool (http://localhost:3000/login)

  ✓ CORE-01  accepts an instructor resource-link launch                          78 ms
  ✓ CORE-02  accepts a learner resource-link launch                               1 ms
  …
  ✓ SEC-09   rejects a token issued in the future                                 2 ms
  ✗ SEC-10   rejects a replayed nonce                                             4 ms
  ✓ SEC-11   rejects a launch with the wrong state, or no login first             3 ms
  …
  - SVC-01   requests tokens with a valid client assertion                     skipped
  …

  ✗ SEC-10   rejects a replayed nonce
             expected  rejected
             got       accepted: HTTP 200 from http://localhost:3000/launch
             when      the accepted launch's ID token sent in answer to a new login
             reason    The tool answered 200 and the scenario sets no markers, so a 2xx counts as accepted.
             why       Anyone who captures one launch can replay it as that user.
             fix       Check that the token's nonce is the one you issued for this login, …
             more      greenroom explain SEC-10

  - SVC-01, SVC-02, SVC-03 and 3 more
             reason    Not run: the scenario gives my-tool no actions, so it calls no services during the checks. Add actions.after_launch with the requests that make it post a grade or read the roster.

29 checks · 22 passed · 1 failed · 0 inconclusive · 6 skipped · 160 ms
```

The inspector's **Tests** section runs the same checks, every check, a suite or one at a time, and keeps each check's latest result with links to its launches. On the command line, each check shows as it finishes; then each one that did not pass is explained, and checks skipped for a reason, such as a scenario without actions, are listed under that reason, once. A security check counts only if the valid launch, CORE-01, passed in the same run, so a tool that rejects everything cannot pass the security suite. Every check is described in the [check reference](docs/reference/checks.md), generated from the catalogue the runner uses.

To adopt Greenroom one fix at a time, list the checks your tool fails for now in the scenario's `baseline`, each with a reason and the last day you expect it to fail:

```yaml
baseline:
  - check: SEC-10
    reason: The nonce store ships with the March release.
    until: 2027-03-31
  - { check: SEC-12, tool: my-tool, reason: Deployment IDs come with multi-tenancy., until: 2027-06-30 }
```

A failure an entry expects shows as `~` and does not fail the run. When the entry's day has ended, in UTC, the entry fails the run whenever its check runs, until you fix the check and remove the entry, or renew it with a new reason and date. A check that passes despite its entry is reported, so the entry can go. An entry never excuses a check that could not run. `tool` limits an entry to one tool. With `--clock`, dates are read against the frozen clock, so a run comes out the same every time.

`greenroom doctor` makes one valid launch and says what stands in the way, and what to fix first: a login URL that does not answer, an untrusted certificate, an authentication request with an unregistered redirect URI, a tool that rejects a valid launch (and the cookie that stayed behind), a clock that disagrees with Greenroom's, or a key set that cannot be read.

In CI, `--junit FILE` writes JUnit XML, `--html FILE` the same self-contained report the inspector downloads, and `--json` prints the whole run as JSON. In GitHub Actions, each check that did not pass becomes an annotation and the run gets a job summary (`--github=false` turns that off). `--strict` makes warnings fail the run, and `--wait 60s` gives a tool that is still starting a minute to accept connections.

## GitHub Action

The action runs the checks against a tool that an earlier step started:

```yaml
- run: npm start > tool.log 2>&1 &   # start your tool; send its output to a file
- uses: mghabin/greenroom@v0.1.0-rc.3
  with:
    scenario: greenroom.yaml
    suite: core,security
    junit: greenroom.xml
```

It waits up to a minute for the tool, then fails the step if a check fails, with an annotation for each one and a job summary. Its inputs are `scenario`, `tool`, `suite`, `check`, `skip`, `strict`, `junit`, `html`, `wait`, `working-directory`, and `args` for anything else `greenroom test` takes. `html` writes a self-contained report to upload with `actions/upload-artifact`. It runs on Linux, macOS and Windows runners. It builds Greenroom from the action's own source with the runner's Go (1.21 or later fetches the version Greenroom needs), and sets Go up only on runners without it. A release candidate is used by its own tag; from 0.1.0, `@v0` follows each release.

## Use it from an AI coding agent

`greenroom mcp` serves the [Model Context Protocol](https://modelcontextprotocol.io), so that a coding agent can launch your tool, read every exchange, run the checks and fix what fails, in a loop. GitHub Copilot and Claude Code read `.mcp.json` at the root of your repository:

```json
{ "mcpServers": { "greenroom": { "type": "stdio", "command": "greenroom", "args": ["mcp", "--scenario", "greenroom.yaml"] } } }
```

Then ask the agent to "use Greenroom to make my LTI launch pass every check". It gets eight tools (`get_registration`, `launch`, `list_exchanges`, `get_exchange`, `run_checks`, `explain_check`, `view_gradebook`, `rotate_keys`), the scenario, its schema and the check catalogue as resources, and two prompts, `verify_launch` and `fix_check`. Every tool result is JSON with a one-line `summary`, the `data`, and the calls worth making `next`. The agent can reach only Greenroom and the tools in your scenario.

[Use Greenroom from an AI coding agent](docs/how-to/use-with-ai-agents.md) covers Cursor, the HTTP transport and troubleshooting; the [MCP reference](docs/reference/mcp.md) is generated from the server.

## Command line

`greenroom --help` lists the commands, and each command's `--help` starts with examples. A mistyped command, flag or check ID gets a suggestion. `--json` makes a command print JSON for scripts; `greenroom up --json` prints one line, with the URL and each tool's registration values, once it serves. Colour appears only on a terminal, and never with `NO_COLOR` set or `--no-color`.

Every flag can also come from an environment variable, `GREENROOM_` and the flag's name in capitals, such as `GREENROOM_ADDR=127.0.0.1:8080` for `--addr`, or from the scenario's `options`. A flag beats a variable, which beats the scenario. A list flag takes a comma-separated variable, or a YAML list in the scenario. A misspelt option in a scenario is an error, with a suggestion.

Exit codes: `0` success, `1` a check failed, `2` a usage or scenario error, `3` an environment problem, such as a tool that cannot be reached or a port already in use, and `130` interrupted.

The [command reference](docs/reference/commands.md), generated from the commands themselves, lists every flag with its default and variable.

## Rotate keys

To test how your tool handles a new signing key, rotate Greenroom's: with **Rotate the signing key** in the inspector's Keys section, `rotate_keys` from an AI agent, or from a script:

```sh
curl -X POST -H 'Content-Type: application/json' -d '{"keep": "0s"}' http://localhost:7357/api/keys/rotate
```

Greenroom signs with the new key at once. Its key set keeps publishing the old key for `keep`, 5 minutes unless you say otherwise, which is as long as an ID token lasts, so tokens the old key signed still verify; `0s` retires it at once. A tool that caches the key set must fetch it again when a launch names a kid it has not seen. The timeline shows each rotation, and when the old key left the key set. Keys made by rotation live in memory only and are never written to disk.

## Serve HTTPS

Some tools accept only an HTTPS issuer. `--tls` serves Greenroom at `https://localhost:7357` with a certificate from Greenroom's development certificate authority. Greenroom makes the authority the first time, in your user configuration directory (`--tls-ca-dir` chooses another), and reuses it after, so your tool trusts it once. Greenroom names the file to trust when it starts:

- Node: `NODE_EXTRA_CA_CERTS=<file>`.
- Python with requests, as PyLTI1p3 uses: `REQUESTS_CA_BUNDLE=<file>`.
- Anything else, and your browser for **Open in a tab**: add the file to the system's trust store. **Run headless** needs no browser set up: Greenroom's own browser trusts it already.

The authority can vouch only for `localhost`, loopback addresses and names under `.test`, `.example` and `.invalid`, the names reserved for testing. Those limits are written into the authority itself, so trusting it puts no real site at risk, even if its key leaked. For any other name, bring your own certificate: `--tls-cert` and `--tls-key`, such as from [mkcert](https://github.com/FiloSottile/mkcert). Greenroom's headless browser trusts the system's authorities for your tool.

## Signing keys

Without `--key`, each run of Greenroom signs with a new key, made in memory and never written to disk. A tool caches the key set it fetched, so after a restart of Greenroom its cache holds the last run's key, and the next launch names a kid it has not seen. A tool should then fetch the key set again, but many libraries wait first: Node's `jose`, in `createRemoteJWKSet`, fetches again at most every 30 seconds. Until 30 seconds have passed since its last fetch, it rejects every launch of the new run. That is easy to hit when `greenroom test` follows `greenroom up`, or one test run follows another.

`--key greenroom-key.pem`, or `key: greenroom-key.pem` in the scenario's `options`, signs with the same key on every run. If the file does not exist, Greenroom makes it, a 2048-bit RSA key readable only by you, and says so; after that it loads it, which also makes start-up faster. `greenroom init` writes the option for you, so a scenario from `init` keeps one key. A relative path in the scenario's `options` is relative to the scenario's folder, so the key sits next to the scenario; on the command line, it is relative to the folder you run Greenroom in. It is a test key, for a platform that exists only on your machine; keep it out of version control all the same, as secret scanners flag private keys. To bring your own key:

```sh
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out greenroom-key.pem
```

Delete the option for a new key on each run again, as when you test how your tool handles a key it has not seen; [Rotate keys](#rotate-keys) does that within one run.

## Reproducible runs

For snapshot tests and bug reports, make every message come out byte for byte the same:

```sh
greenroom up --key greenroom-key.pem --clock 2026-12-01T09:00:00Z --seed 7
```

`--key` signs with the same key every time, as [above](#signing-keys). `--clock` freezes time; tokens still expire five minutes after that instant, so pick a time your tool accepts. `--seed` makes exchange IDs and `lti_message_hint` values follow a fixed sequence. They become predictable, so use it only for testing.

`--verbose` logs every request to stderr. Logs never contain private keys, and tokens are shortened unless `--verbose` is on.

## How a launch works

```mermaid
sequenceDiagram
    participant B as Browser
    participant G as Greenroom
    participant T as Your tool
    B->>G: GET /launch
    G-->>B: 302 to your login URL (iss, login_hint, lti_message_hint, ...)
    B->>T: Login initiation
    T-->>B: 302 to Greenroom /auth (state, nonce, redirect_uri, ...)
    B->>G: Authentication request
    Note over G: Checks 8 rules and records each one
    G-->>B: Auto-submitting form with the signed ID token
    B->>T: POST id_token + state to your launch URL
```

## Develop

```sh
go test -race ./...
go run ./cmd/greenroom up
```

`internal/testtool` is a small, strict tool that the end-to-end tests launch into; [samples/broken-tool](samples/broken-tool) runs it with four security bugs switched on. [samples/dotnet-tool](samples/dotnet-tool) is a reference tool built on the LtiAdvantage library for .NET, and [samples/python-tool](samples/python-tool) one built on PyLTI1p3, with actions that post a grade and read the roster; both pass every check they take. The container tests run Greenroom against both tools on a Docker network with no internet access:

```sh
go test -tags e2e ./tests/e2e
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Principles

- **Synthetic data only.** No real people, no telemetry, no calls to AI services.
- **Local by default.** Loopback only, with a Host header allow list.
- **Authorised testing only.** The security checks send broken and forged launches, only ever to the tool your scenario names. Test only tools you own or are authorised to test.
- **Public specifications only.** Greenroom is built from the public 1EdTech specifications and links to them instead of copying them.

## Licence

[Apache-2.0](LICENSE). Every release carries `THIRD_PARTY_NOTICES.txt` with the licences of the software it includes.

---

LTI® is a trademark of the 1EdTech® Consortium, Inc. (1edtech.org). Greenroom is an independent project. It is not affiliated with 1EdTech, and a passing run is not 1EdTech certification.
