# Changelog

Every release of Greenroom, newest first. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org/). A check's ID never changes meaning (ADR-008).

A release's notes are its section here: tagging `vX.Y.Z` releases the section `## [X.Y.Z]`, and the release fails if there is none.

## [Unreleased]

### Docs

- Releasing in CONTRIBUTING.md says to renew `WINGET_TOKEN` for each release, since an organization with single sign-on can cap how long the token may last, and the release workflow's errors say so too.

### Security

- The docs site's build forces `domutils` 4.1 in place of 3.2, which svgo pulls in through `css-select` 6, for three advisories about slow parsing of deeply nested HTML (GHSA-42h4-gpjh-8xhf among them). It only parses this repository's own Markdown, and Greenroom itself never uses it.

### Tests

- The inspector's browser tests run in Microsoft Edge itself, and new tests drive Safari itself on macOS through `safaridriver`: the live timeline, the keyboard, the command palette, and a launch Safari makes through the tool's login. Both are CI gates, in place of a manual pass in Safari and Edge (CMP-02).

## [0.1.0-rc.3] - 2026-12-17

The third release candidate of 0.1.0, with what a usability test on rc.2 found: three engineers, on .NET, Node and Python, followed only the published docs. A tool whose key set cache waits before it fetches again no longer rejects every launch of a new run, `greenroom test` shows what the tool answered, and there is a guide for connecting a tool of your own. The tutorials now clone this release's tag, so the sample matches the binary. Use the Action as `mghabin/greenroom@v0.1.0-rc.3` and the image as `ghcr.io/mghabin/greenroom:0.1.0-rc.3`; the Action's `v0` tag, the image's `latest` tag and the package managers arrive with 0.1.0.

### Install

- winget, for every release that is not a pre-release: `winget install mghabin.greenroom`. Each release opens a pull request to winget's community repository; the version installs once winget's maintainers merge it.

### Launches

- Greenroom signs with the same key from run to run when you name a key file: `--key`, or `key` in the scenario's options, makes the file if it does not exist. `greenroom init` now writes `key: greenroom-key.pem`. In 0.1.0-rc.2 each run signed with a new key unless you made one with openssl, and a tool whose key set cache waits before fetching again, such as one on jose, which waits 30 s, rejected every launch of the next run.
- In a scenario's `options`, the files `key`, `tls-cert` and `tls-key` name are relative to the scenario's folder, not to where Greenroom runs.
- `greenroom init` names the scenario schema of its own release, not `main`'s.

### Checks

- A launch the tool rejected shows the start of the tool's response, such as `invalid id_token: ERR_JWKS_NO_MATCHING_KEY`, in `greenroom test`'s report and its JUnit and GitHub annotations. In 0.1.0-rc.2 only `--html` and `--json` showed it.
- When CORE-01 fails, the other checks that want a launch accepted say it probably has the same cause, instead of only their own fixes.
- `greenroom test` with `greenroom up` still running says to stop it. In 0.1.0-rc.2 it suggested another `--addr`, which changes the issuer, so the tool rejected every launch.
- `greenroom doctor`'s next command keeps the `--addr` it ran with.
- SEC-09's fix notes that many JWT libraries do not check `iat` on their own, and SEC-17 says why to check `target_link_uri` even if the tool never redirects to it.

### Docs

- Connect your own tool, a new how-to for a tool without a sample, in any language. It covers:
  - the values to register;
  - the parameters of each step of a launch, and every rule Greenroom checks;
  - redirect URIs and cookies;
  - which check catches each rule a tool must apply;
  - notes for Node's `jose`, PyLTI1p3 and LtiAdvantage.
- Signing keys, a new section, explains why a tool can reject every launch of a new Greenroom run: some libraries wait before they fetch a key set again, such as `jose`, which waits 30 seconds. It also explains how `key: greenroom-key.pem` keeps one key across runs.
- Run the checks says to stop `greenroom up` first, and that `test` on another `--addr` changes the issuer. Its sample output is a real 29-check run.
- The quick start says what to change when port 7357 or 3000 is taken, and the `GREENROOM_ADDR` example uses a loopback address.
- The .NET and Python tutorials:
  - turn on deep linking, the services and the accepted marker from the first `greenroom init`, so every one of the 29 checks runs;
  - give the complete YAML for each edit;
  - show the `curl` launch for each inspector button;
  - say what to change when a port is taken;
  - give realistic times.

  In 0.1.0-rc.2, the .NET tutorial skipped 8 checks until a later step, and both tutorials worked only from the inspector.
- The sample READMEs link the published tutorials and show where `score_maximum` goes. The Python sample's README explains why its scopes differ from the ones `greenroom init` writes.

### Samples

- The .NET reference tool answers deep linking requests, publishes its key at `/jwks`, and after a launch reads the roster and posts a grade at `/api/roster` and `/api/grade`, as the Python one does. It passes every check, deep linking and the services suite included. In 0.1.0-rc.2 it skipped those 8 checks.
- The .NET tool fetches Greenroom's key set again whenever a token names a key it does not have. In 0.1.0-rc.2 it waited up to five seconds between fetches, so a `greenroom test` started just after another run saw every launch rejected.

## [0.1.0-rc.2] - 2026-12-13

The second release candidate of 0.1.0, with what a usability pass on rc.1 found: following the .NET tutorial as written no longer fails, Replay with edits works in a tab, the inspector fits a phone or a zoomed page, and installing from an archive is written down. Use the Action as `mghabin/greenroom@v0.1.0-rc.2` and the image as `ghcr.io/mghabin/greenroom:0.1.0-rc.2`; the Action's `v0` tag and the image's `latest` tag arrive with 0.1.0.

### Install

- Homebrew and Scoop, for every release that is not a pre-release: `brew install --cask mghabin/tap/greenroom`, or `scoop bucket add mghabin https://github.com/mghabin/scoop-bucket` then `scoop install mghabin/greenroom`.

### Docs

- A documentation site, built from this repository's Markdown on every change to `main`: the tutorials, how-to guides, generated reference and design, with every link and anchor checked as it builds.
- Install from a release archive, step by step: which archive fits your machine, how to check it with or without cosign, and how to put `greenroom` on your `PATH` on Linux, macOS and Windows. The release notes link to it.

### Inspector

- Tested in Chromium, Firefox and WebKit on every change: the keyboard, the live timeline and the automated WCAG 2.2 AA checks.
- The timeline and the Services section's activity no longer miss a filter change, or the last change of a launch, that comes just as they refresh. A missed one left the list filtered the old way, or without that change.
- A downloaded report's file name ends its time with `Z`, such as `greenroom-my-tool-20261212-181014Z.html`: the time is UTC, as in the report. In 0.1.0-rc.1 nothing said so, and it differed from the inspector's local times.
- **Run this check**, on a check's page, stays on that page and shows the result when the run ends. In 0.1.0-rc.1 it went to the Tests section, where the check was one row among 29.
- **Replay with edits** opens in a tab again. In 0.1.0-rc.1, the browser stopped the replay at the tool's login URL and the tab stayed blank, in Chrome and Edge at least: the inspector's Content Security Policy allows forms to post only to Greenroom, and the replay's redirects to the tool counted as part of the form.
- A launch whose browser has not come back from the tool's login shows **… Waiting**, not **✓ Passed**, and its exchange says what it waits for. A launch in a tab can stop there for good, such as when the tool's login fails.
- Fits a narrow window or a zoomed page: at 320 CSS px, such as a phone or 400% zoom, no view scrolls sideways. The header and its buttons wrap, and long URLs wrap in the timeline and an exchange's steps. In 0.1.0-rc.1 the header pushed every view wider than the window, and an exchange's request lines scrolled the whole detail pane sideways.
- An exchange no longer lengthens the page past the panes. Text for screen readers only, such as a token table's caption, sat below the panes, so focusing a control there scrolled the whole inspector up and left a blank band.
- The home page's **Last exchange** card updates live, as the timeline does. In 0.1.0-rc.1 it kept the exchange and result it had when the page loaded.

### For agents and CI

- The MCP server takes an integer argument written as `5.0` or `5e0`, as some agents write every number. In 0.1.0-rc.1, `list_exchanges` refused `limit: 5.0`.
- `run_checks` lists the checks that did not run, grouped by why, such as a tool with no `deep_linking_url`. In 0.1.0-rc.1 it counted them, and an agent could only guess which they were.

### Checks

- CORE-05 and CORE-06 judge a tool's deep linking response without adding its content to the course. In 0.1.0-rc.1, each run of the checks from the inspector or an agent added the tool's links to the course again.
- When CORE-01 fails, its fix also names a tool that still trusts an earlier run's signing key: each Greenroom run signs with a new key unless `--key` names one.

### Samples

- The .NET tool fetches Greenroom's key set again within five seconds of seeing a key it does not know, not a minute. In 0.1.0-rc.1, a `greenroom test` started within a minute of a launch from `greenroom up`, as the tutorial goes, saw every launch rejected.

## [0.1.0-rc.1] - 2026-12-08

The first release candidate of 0.1.0: a pre-release, to prove the release pipeline and gather feedback before 0.1.0. Use the Action as `mghabin/greenroom@v0.1.0-rc.1` and the image as `ghcr.io/mghabin/greenroom:0.1.0-rc.1`; the Action's `v0` tag and the image's `latest` tag arrive with 0.1.0.

### Launches

- A mock LMS for LTI 1.3: OpenID Connect login initiation, signed ID tokens, and the registration values a tool needs. Courses, people and tools come from a YAML scenario, or from the built-in Greenroom Academy.
- Launch as anyone in any course, in a browser tab or with Greenroom's own headless browser, which reports whether the tool accepted the launch.
- Deep linking: requests with their own return URLs, and responses verified rule by rule, whose content items join the course.
- Key rotation from the inspector, the API or an AI agent: Greenroom signs with a new key at once and keeps publishing the old one for as long as you ask, to test how a tool handles a kid it has not seen.

### Install

- Binaries for Linux, macOS and Windows on amd64 and arm64, with checksums signed with cosign, an SBOM per archive and build provenance.
- Every archive and the image carry `THIRD_PARTY_NOTICES.txt`: the licence and notice files of Go, each module compiled in, and htmx.
- A container image, `ghcr.io/mghabin/greenroom`, that runs `greenroom up` by default: `docker run --rm -p 127.0.0.1:7357:7357 ghcr.io/mghabin/greenroom:0.1.0-rc.1`.
- Every change is scanned with CodeQL; pull requests get dependency review, and the OpenSSF Scorecard is checked weekly and on every change to `main`.

### Configuration

- Every flag can also come from a `GREENROOM_*` environment variable, such as `GREENROOM_ADDR` for `--addr`, or from the scenario's `options`. A flag beats a variable, which beats the scenario.
- HTTPS, for tools that accept only an HTTPS issuer: `--tls` serves a certificate from Greenroom's development certificate authority, which can vouch only for localhost and test names; `--tls-cert` and `--tls-key` serve your own.

### Checks

- `greenroom test` runs the check catalogue against a tool:
  - valid launches it must accept;
  - broken and forged launches it must reject;
  - what it sends to the services.
- Reports for people, JSON, JUnit and GitHub annotations. `greenroom explain` describes each check.
- A scenario's `baseline` lists the checks a tool is expected to fail for now, each with a reason and a date, so a project can adopt Greenroom one fix at a time. An entry past its date fails the run.
- `greenroom doctor` judges the setup between Greenroom and a tool.

### Services

- A token endpoint: the client credentials grant with a JWT client assertion.
- Assignment and Grade Services: line items, scores and results. Every response follows 1EdTech's OpenAPI description of AGS 2.0, checked in CI.
- Names and Role Provisioning Services: the roster, paged and filtered.
- Every call is recorded with each rule Greenroom applied.

### Inspector

- Every exchange appears live in a timeline: each step's checks, the HTTP messages, and the ID token decoded and explained.
- Copy a request as curl or a token; download an exchange as JSON, or a run as one self-contained HTML report for a bug report (also `greenroom test --html` and the Action's `html` input).
- Replay a launch with its claims edited, signed by Greenroom, headless or in a tab. `POST /api/launches` and the MCP tool `launch` take `claims` to set or leave out.
- Sections for Launches, Services, Tests, Gradebook, Roster, Keys and Scenario, with a stable URL for every view.
- Keyboard first:
  - `j` and `k` move, `Enter` opens;
  - `/` searches every exchange, `f` shows failures only;
  - `g` then a section's letter switches section, `?` lists the shortcuts;
  - `Ctrl+K` opens a command palette.

### For agents and CI

- `greenroom mcp` gives AI coding agents eight tools, the scenario and the check catalogue as resources, and two prompts.
- A GitHub Action runs the checks against a tool started earlier in the job.

### Docs

- Reference pages generated from the source for every check, command, MCP tool and scenario field, so they cannot drift from what Greenroom does.
- Tutorials for the .NET and Python reference tools: launch, services, deep linking, the checks, and a rule taken out to watch its check fail.

### Samples

- Reference tools on LtiAdvantage (.NET) and PyLTI1p3 (Python) that pass every check, and a deliberately broken tool for seeing the security checks fail.
