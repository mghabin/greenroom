# Greenroom

**A mock LMS for testing LTI® 1.3 tools.** Run it on your machine, point your tool at it, and launch. Greenroom shows every step of the exchange and tells you exactly which rule failed and how to fix it.

> **Status: pre-alpha.** Scenarios and resource link launches work end to end. Check suites, services (AGS, NRPS, deep linking), the MCP server and installers are on the way to v0.1. See the [requirements](docs/REQUIREMENTS.md) and [design](docs/DESIGN.md).

## Why

Testing an LTI tool today means a hosted test site, a tunnel, and a real LMS you do not control. Greenroom is a stand-in LMS that runs locally and in CI:

- **Fast feedback.** One command, no accounts, no tunnel, nothing to deploy.
- **Clear failures.** When your tool sends a bad authentication request, Greenroom names the parameter, what it got, what it expected and how to fix it.
- **Security checks in CI** *(coming in v0.1)*. Replayed nonces, `alg: none`, wrong audiences, unknown deployments: the attacks your tool must reject, as a test suite with permanent IDs.
- **Built for coding agents** *(coming in v0.1)*. An MCP server lets an AI coding agent launch your tool, read the exchange and run the checks, using synthetic data only.

## Quick start

You need Go 1.26 or later until the first release ships binaries.

```sh
# Try the built-in demo school, Greenroom Academy
go run github.com/mghabin/greenroom/cmd/greenroom@latest up

# Describe your own tool, then launch it
greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
greenroom up --scenario greenroom.yaml
```

Open the inspector at `http://localhost:7357/`. It shows the values to register in your tool (issuer, client ID, deployment ID, auth URL, key set URL), a **Launch as** button for every person in every course, and each exchange step by step.

| URL | What it is |
|---|---|
| `/` | The inspector |
| `/launch?context=bio-101&user=rivera` | Starts a launch as one person in one course (every parameter is optional) |
| `/.well-known/jwks.json` | Greenroom's public signing keys |
| `/api/registration`, `/api/exchanges` | The same information as JSON |

Greenroom listens on `127.0.0.1` only and accepts requests only for loopback host names. Use `--allow-host` to add one.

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

Files made by `greenroom init` start with a `yaml-language-server` comment, so editors with the YAML extension offer completion and checks from [schema/greenroom.schema.json](schema/greenroom.schema.json). Email addresses must use reserved example domains: Greenroom has no way to hold real people's data.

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

`internal/testtool` is a small, strict tool that the end-to-end tests launch into. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Principles

- **Synthetic data only.** No real people, no telemetry, no calls to AI services.
- **Local by default.** Loopback only, with a Host header allow list.
- **Public specifications only.** Greenroom is built from the public 1EdTech specifications and links to them instead of copying them.

## Licence

[Apache-2.0](LICENSE).

---

LTI® is a trademark of the 1EdTech® Consortium, Inc. (1edtech.org). Greenroom is an independent project. It is not affiliated with 1EdTech, and a passing run is not 1EdTech certification.
