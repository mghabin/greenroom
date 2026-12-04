# Greenroom

**A mock LMS for testing LTI® 1.3 tools.** Run it on your machine, point your tool at it, and launch. Greenroom shows every step of the exchange and tells you exactly which rule failed and how to fix it.

> **Status: pre-alpha.** The launch flow works end to end. Check suites, services (AGS, NRPS, deep linking), the MCP server and installers are on the way to v0.1. See the [requirements](docs/REQUIREMENTS.md) and [design](docs/DESIGN.md).

## Why

Testing an LTI tool today means a hosted test site, a tunnel, and a real LMS you do not control. Greenroom is a stand-in LMS that runs locally and in CI:

- **Fast feedback.** One command, no accounts, no tunnel, nothing to deploy.
- **Clear failures.** When your tool sends a bad authentication request, Greenroom names the parameter, what it got, what it expected and how to fix it.
- **Security checks in CI** *(coming in v0.1)*. Replayed nonces, `alg: none`, wrong audiences, unknown deployments: the attacks your tool must reject, as a test suite with permanent IDs.
- **Built for coding agents** *(coming in v0.1)*. An MCP server lets an AI coding agent launch your tool, read the exchange and run the checks, using synthetic data only.

## Quick start

You need Go 1.26 or later until the first release ships binaries.

```sh
go run github.com/mghabin/greenroom/cmd/greenroom@latest up \
  --tool-login-url  http://localhost:3000/login \
  --tool-launch-url http://localhost:3000/launch
```

Greenroom prints the values to register in your tool (issuer, client ID, deployment ID, auth URL and key set URL), then serves:

| URL | What it is |
|---|---|
| `http://localhost:7357/` | The inspector: registration values and every exchange, step by step |
| `http://localhost:7357/launch` | Starts a resource link launch into your tool |
| `http://localhost:7357/.well-known/jwks.json` | Greenroom's public signing keys |
| `http://localhost:7357/api/exchanges` | The same exchanges as JSON |

Greenroom listens on `127.0.0.1` only and accepts requests only for loopback host names. Use `--allow-host` to add one.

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
go run ./cmd/greenroom up --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch
```

`internal/testtool` is a small, strict tool that the end-to-end tests launch into. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Principles

- **Synthetic data only.** No real people, no telemetry, no calls to AI services.
- **Local by default.** Loopback only, with a Host header allow list.
- **Public specifications only.** Greenroom is built from the public 1EdTech specifications and links to them instead of copying them.

## Licence

[Apache-2.0](LICENSE).

---

LTI® is a trademark of the 1EdTech® Consortium, Inc. (1edtech.org). Greenroom is an independent project. It is not affiliated with 1EdTech, and a passing run is not 1EdTech certification.
