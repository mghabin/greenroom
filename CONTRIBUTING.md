# Contributing to Greenroom

Thank you for helping. Greenroom aims to be the fastest, clearest way to test an LTI® 1.3 tool, so small, focused changes with tests are the best kind.

## Before you start

- For anything bigger than a bug fix, open an issue first so we can agree on the approach.
- Read the [requirements](docs/REQUIREMENTS.md) and [design](docs/DESIGN.md). Every change should trace to a requirement ID such as `LCH-02`.
- Work only from public specifications. Do not paste text from 1EdTech member-only documents.

## Build and test

```sh
go test -race ./...
go vet ./...
gofmt -l .
```

One test checks grade passback against 1EdTech's OpenAPI description of AGS (AGS-06). The repository doesn't carry the description, so download it first, or the test is skipped:

```sh
go run ./internal/tools/specs
```

That puts it in `.specs`, which git ignores. If 1EdTech publishes a new version, the download stops on a SHA-256 mismatch. Review what changed, then update the pin in `internal/specs`.

CI runs the same commands, plus `govulncheck` and cross-platform builds, and fails if `internal/core` falls below 85% statement coverage (QLT-02). It also measures the performance budgets (PERF-01 to PERF-09) with the release build; to run them yourself (the memory budgets need Linux):

```sh
go test -tags perf -count=1 -v ./tests/perf
```

## Working on the inspector

The inspector is server-rendered with [templ](https://templ.guide) and [htmx](https://htmx.org) (ADR-002). There is no Node build.

- Edit the `.templ` files in `internal/inspector`, then regenerate the Go code. templ is pinned in `go.mod` as a tool, so everyone uses the same version:

  ```sh
  go tool templ generate
  ```

  Commit the generated `*_templ.go` files too: `go install` and `go run ...@latest` need them. On feature branches CI regenerates and commits them for you if you forget.
- htmx is vendored into `internal/inspector/assets/vendor` and checked against the Subresource Integrity hash its project publishes. To update it, change the version and hash in `scripts/vendor-assets.sh` and `HTMXIntegrity` in `internal/inspector/assets.go`, then run `bash scripts/vendor-assets.sh`, which also downloads the package's licence for the third-party notices. A new vendored file goes in `inspector.Vendored` too.
- Pages must load nothing from other origins (UI-11) and must show status with words, not colour alone (A11Y-02). Tests check both.
- Every view has a stable URL (UI-06). Handlers in `internal/httpserver/inspector.go` return the whole page, or just the detail pane for htmx navigation.
- `tests/ui` drives the inspector with Playwright: the keyboard (UI-05), and axe's WCAG 2.2 AA rules on every view (A11Y-01). CI runs it in Chromium, Microsoft Edge, Firefox and WebKit, one job each (CMP-02). It starts Greenroom and a strict tool (`samples/broken-tool` with its flaws off) with `go run`, so it needs Go and Node:

  ```sh
  cd tests/ui
  npm ci
  npx playwright install chromium
  npx playwright test
  ```

  For another browser, install it and name it in `BROWSER`: `npx playwright install firefox`, then `BROWSER=firefox npx playwright test`; `msedge` is Microsoft Edge. Run one browser at a time: the tests share one Greenroom and its timeline.
- `tests/safari` drives Safari itself through its WebDriver, `safaridriver`, on a Mac: the live timeline, the keyboard, the command palette, and a launch Safari makes through the tool's login (CMP-02). It needs no packages, only Node and the two binaries. CI runs it on macOS and keeps a screenshot of each view. On a Mac, after `sudo safaridriver --enable` once:

  ```sh
  go build -o /tmp/greenroom ./cmd/greenroom && go build -o /tmp/strict-tool ./samples/broken-tool
  safaridriver -p 4444 &
  GREENROOM_BIN=/tmp/greenroom TOOL_BIN=/tmp/strict-tool node --test tests/safari/safari.test.mjs
  ```

  Without a Mac, the same steps run in Chrome to try a change: start `chromedriver --port=4444` and set `WEBDRIVER_CAPABILITIES='{"browserName": "chrome"}'`.

  CI keeps `tests/ui/package-lock.json` in step with `package.json` on feature branches.

## Releasing

Maintainers release from `main` with a tag; `.github/workflows/release.yml` and GoReleaser do the rest (ADR-009).

1. In `CHANGELOG.md`, rename `## [Unreleased]` to the version and date, such as `## [0.1.0] - 2026-12-20`, and start a new, empty `## [Unreleased]` above it. Merge that.
2. For a release that is not a pre-release, renew `WINGET_TOKEN` (below) the same day.
3. Tag the merge commit and push the tag: `git tag v0.1.0 && git push origin v0.1.0`. A tag with a hyphen, such as `v0.1.0-rc.1`, makes a pre-release.
4. The workflow then:
   - publishes the binaries, checksums signed with cosign, an SBOM per archive, and the image `ghcr.io/mghabin/greenroom`;
   - attests their provenance;
   - for a release that is not a pre-release, pushes the Homebrew cask to `mghabin/homebrew-tap` and the Scoop manifest to `mghabin/scoop-bucket`, opens a pull request with the winget manifest from `mghabin/winget-pkgs` to `microsoft/winget-pkgs`, and moves the `v0` tag that workflows use the Action by;
   - checks the release as a user would, signed out: signatures, checksums, provenance, the version, and an anonymous pull of the image.

   Its notes are the version's section of `CHANGELOG.md`.

The package managers need the repository secret `PACKAGE_MANAGERS_TOKEN`: a fine-grained token with Contents read and write on those two repositories, and nothing else. winget needs a second secret, `WINGET_TOKEN`: a classic token with the `public_repo` scope, since a fine-grained token cannot open a pull request on a repository its owner does not own. If the account belongs to an organization whose SAML single sign-on covers `microsoft/winget-pkgs`, authorize the token for it: Settings, Developer settings, Personal access tokens, Configure SSO. Such an organization can cap how long a token it authorizes may last, and Configure SSO cannot authorize one that lasts longer. Then, for each release that is not a pre-release:

1. Make a classic token with only the `public_repo` scope that expires within that cap.
2. Under Configure SSO, authorize it for the organization.
3. Save it as `WINGET_TOKEN` in the repository's Actions secrets, replacing the old one, then delete the old token.

A release that needs either token stops before publishing anything if it is missing or cannot do its job. winget lists a new version once its maintainers merge the pull request.

Every archive and the image carry `THIRD_PARTY_NOTICES.txt`, generated during the release by `go run ./internal/tools/notices` (LGL-04); GoReleaser stops if a binary compiles in a module the notices miss. To see the file locally, run `go run ./internal/tools/notices -out THIRD_PARTY_NOTICES.txt`.

Every change to `main` already builds a snapshot of all of this in CI, without signing or publishing.

## Pull requests

- One change per pull request, with tests.
- Name the requirement IDs in the description.
- Keep dependencies to pure Go (`CGO_ENABLED=0`). New dependencies need a reason in the pull request.

## Developer Certificate of Origin

Contributions are accepted under the [Developer Certificate of Origin](https://developercertificate.org/). Sign off every commit:

```sh
git commit -s -m "Explain what and why"
```

This adds a `Signed-off-by` line confirming you have the right to submit the change under the project's licence.

## Code of conduct

This project follows the [Code of Conduct](CODE_OF_CONDUCT.md).
