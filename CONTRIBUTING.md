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

CI runs the same commands, plus `govulncheck` and cross-platform builds.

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
