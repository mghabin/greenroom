<!-- Generated from cmd/greenroom by go generate. Edit the commands, not this page. -->

# Command reference

Greenroom is a mock LMS for testing LTI 1.3 tools. It launches your tool as a teacher or a student, its inspector shows every message of every launch, and its checks tell you whether your tool rejects forged and broken launches.

Every flag can also be set with an environment variable, GREENROOM_ and the flag's name, such as GREENROOM_ADDR for --addr, or in the options of the scenario. A flag beats a variable, which beats the scenario.

| Command | What it does |
|---|---|
| [greenroom up](#greenroom-up) | Start the platform and the inspector |
| [greenroom test](#greenroom-test) | Run the checks against your tool |
| [greenroom init](#greenroom-init) | Write a starter scenario for your tool |
| [greenroom explain](#greenroom-explain) | Show what a check tests, why it matters and how to fix it |
| [greenroom doctor](#greenroom-doctor) | Check that Greenroom and your tool work together |
| [greenroom mcp](#greenroom-mcp) | Serve Greenroom to AI coding agents over MCP |

## Global flags

Every command takes these. `greenroom --version` prints the version, and `--help` after any command explains it.

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--json` | `false` | `GREENROOM_JSON` | Print machine-readable JSON on standard output. |
| `--no-color` | `false` | `GREENROOM_NO_COLOR` | Turn colour off (setting NO_COLOR does too). |

## Where a flag's value comes from

A flag given on the command line wins. Otherwise its environment variable sets it, `GREENROOM_` and the flag's name in capitals with `_` for `-`. Otherwise, for up, test, doctor and mcp, the scenario's `options` may set it by the flag's name. A list flag's variable takes a comma-separated list.

## greenroom up

Start Greenroom: an LTI 1.3 platform for your tool to launch from, and the inspector, which shows every message of every launch. With no scenario, Greenroom starts its built-in demo, Greenroom Academy.

With --json, Greenroom prints one line of JSON once it serves: its URL and, for each tool, the values to register Greenroom with.

```text
greenroom up [flags]
```

### Flags

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--scenario` | none | `GREENROOM_SCENARIO` | Scenario file (default: the built-in Greenroom Academy demo). |
| `--tool-login-url` | none | `GREENROOM_TOOL_LOGIN_URL` | Override the first tool's login URL. |
| `--tool-launch-url` | none | `GREENROOM_TOOL_LAUNCH_URL` | Override the first tool's launch URL (target_link_uri). |
| `--addr` | `127.0.0.1:7357` | `GREENROOM_ADDR` | Address to listen on (loopback by default). |
| `--issuer` | none | `GREENROOM_ISSUER` | Issuer and base URL (default: the scenario's, else `http://localhost:<port>`, or `https://` with TLS). |
| `--allow-host` | none | `GREENROOM_ALLOW_HOST` | An extra Host header value to accept; repeat for more. |
| `--key` | none | `GREENROOM_KEY` | Sign with this RSA private key (PEM) instead of a new in-memory key; made there if the file does not exist. |
| `--clock` | none | `GREENROOM_CLOCK` | Freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it. |
| `--seed` | none | `GREENROOM_SEED` | Make exchange IDs and message hints follow a fixed sequence, for reproducible runs. |
| `--verbose` | `false` | `GREENROOM_VERBOSE` | Log every request, with tokens in full. |
| `--token-lifetime` | `1h0m0s` | `GREENROOM_TOKEN_LIFETIME` | How long access tokens for the services work; shorten it, such as to 30s, to test expiry. |
| `--tls` | `false` | `GREENROOM_TLS` | Serve HTTPS with a certificate from Greenroom's development CA, which your tool must trust. |
| `--tls-cert` | none | `GREENROOM_TLS_CERT` | Serve HTTPS with this certificate (PEM), such as one from mkcert, instead. |
| `--tls-key` | none | `GREENROOM_TLS_KEY` | The private key (PEM) of --tls-cert. |
| `--tls-ca-dir` | none | `GREENROOM_TLS_CA_DIR` | Where Greenroom keeps its development CA (default: greenroom in your user configuration directory). |

### Examples

```sh
# The demo, launching your tool
greenroom up --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch

# Your own scenario, written by greenroom init
greenroom up --scenario greenroom.yaml
```

## greenroom test

Run Greenroom's checks against your tool: valid launches it must accept, and broken or forged ones it must reject. Greenroom starts the platform, makes each launch with its own headless browser, and reports each check as it finishes, then what to do about each one that did not pass.

Exit codes: 0 every check passed; 1 a check failed; 2 a usage or scenario error; 3 an environment problem, such as a tool that cannot be reached; 130 the run was interrupted.

```text
greenroom test [flags]
```

### Flags

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--tool` | none | `GREENROOM_TOOL` | The tool to test, by name (default: the scenario's only tool). |
| `--suite` | none | `GREENROOM_SUITE` | Run these suites: core, security, services (default: all). |
| `--check` | none | `GREENROOM_CHECK` | Run these checks, such as SEC-10; repeat the flag or separate with commas. With --suite, both run. |
| `--skip` | none | `GREENROOM_SKIP` | Leave these checks out. |
| `--strict` | `false` | `GREENROOM_STRICT` | Fail the run on warnings too. |
| `--junit` | none | `GREENROOM_JUNIT` | Also write a JUnit XML report to this file. |
| `--html` | none | `GREENROOM_HTML` | Also write a self-contained HTML report to this file, with every message of each check that did not pass. |
| `--github` | `false` | `GREENROOM_GITHUB` | Annotate the GitHub Actions run and write its job summary (on by default in GitHub Actions). |
| `--wait` | `0s` | `GREENROOM_WAIT` | Wait up to this long, such as 30s, for the tool to accept connections before the first check. |
| `--scenario` | none | `GREENROOM_SCENARIO` | Scenario file (default: the built-in Greenroom Academy demo). |
| `--tool-login-url` | none | `GREENROOM_TOOL_LOGIN_URL` | Override the tested tool's login URL. |
| `--tool-launch-url` | none | `GREENROOM_TOOL_LAUNCH_URL` | Override the tested tool's launch URL (target_link_uri). |
| `--addr` | `127.0.0.1:7357` | `GREENROOM_ADDR` | Address to listen on (loopback by default). |
| `--issuer` | none | `GREENROOM_ISSUER` | Issuer and base URL (default: the scenario's, else `http://localhost:<port>`, or `https://` with TLS). |
| `--allow-host` | none | `GREENROOM_ALLOW_HOST` | An extra Host header value to accept; repeat for more. |
| `--key` | none | `GREENROOM_KEY` | Sign with this RSA private key (PEM) instead of a new in-memory key; made there if the file does not exist. |
| `--clock` | none | `GREENROOM_CLOCK` | Freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it. |
| `--seed` | none | `GREENROOM_SEED` | Make exchange IDs and message hints follow a fixed sequence, for reproducible runs. |
| `--verbose` | `false` | `GREENROOM_VERBOSE` | Log every request, with tokens in full. |
| `--token-lifetime` | `1h0m0s` | `GREENROOM_TOKEN_LIFETIME` | How long access tokens for the services work; shorten it, such as to 30s, to test expiry. |
| `--tls` | `false` | `GREENROOM_TLS` | Serve HTTPS with a certificate from Greenroom's development CA, which your tool must trust. |
| `--tls-cert` | none | `GREENROOM_TLS_CERT` | Serve HTTPS with this certificate (PEM), such as one from mkcert, instead. |
| `--tls-key` | none | `GREENROOM_TLS_KEY` | The private key (PEM) of --tls-cert. |
| `--tls-ca-dir` | none | `GREENROOM_TLS_CA_DIR` | Where Greenroom keeps its development CA (default: greenroom in your user configuration directory). |

### Examples

```sh
# Every check, against the tool in your scenario
greenroom test --scenario greenroom.yaml

# The security suite, with a JUnit report for CI
greenroom test --scenario greenroom.yaml --suite security --junit greenroom.xml

# One HTML file to attach to a bug report
greenroom test --scenario greenroom.yaml --html greenroom-report.html

# One check, typed loosely, against your tool on the demo platform
greenroom test --check sec10 --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch

# In CI, with the tool still starting
greenroom test --scenario greenroom.yaml --wait 60s
```

## greenroom init

Write a scenario file for your tool: the platform, a course, and a teacher and a student to launch as, with your tool's URLs filled in. Edit it to match your course, then start Greenroom with it.

```text
greenroom init [flags]
```

### Flags

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--login-url` | none | `GREENROOM_LOGIN_URL` | Your tool's OIDC login initiation URL (required). |
| `--launch-url` | none | `GREENROOM_LAUNCH_URL` | Your tool's launch URL (required). |
| `--name` | `my-tool` | `GREENROOM_NAME` | Tool name, also the default client ID. |
| `--deep-linking-url` | none | `GREENROOM_DEEP_LINKING_URL` | Your tool's deep linking URL. |
| `--jwks-url` | none | `GREENROOM_JWKS_URL` | Your tool's public key set URL. |
| `--accepted-text` | none | `GREENROOM_ACCEPTED_TEXT` | Text your tool shows only after a successful launch. |
| `--out` | `greenroom.yaml` | `GREENROOM_OUT` | File to write, or - for standard output. |
| `--force` | `false` | `GREENROOM_FORCE` | Overwrite the file if it exists. |

### Examples

```sh
greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
greenroom up --scenario greenroom.yaml

# Print the scenario instead of writing a file
greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch --out -
```

## greenroom explain

Show a check's documentation: what it changes in the launch, why it matters, how to make your tool pass it, and the rule it comes from. With no check, list every check.

```text
greenroom explain [CHECK]
```

### Examples

```sh
greenroom explain SEC-10

# Every check, by suite
greenroom explain
```

## greenroom doctor

Check the setup between Greenroom and your tool before running checks: that the tool's login URL answers and sends a valid authentication request back, that the tool accepts a valid launch, that its clock agrees with Greenroom's, and that its key set, if the scenario names one, can be fetched and read. Doctor makes one valid launch, and says what to fix first.

Exit codes: 0 Greenroom and the tool work together, perhaps with warnings; 2 a usage or scenario error; 3 a problem was found; 130 interrupted.

```text
greenroom doctor [flags]
```

### Flags

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--tool` | none | `GREENROOM_TOOL` | The tool to check, by name (default: the scenario's only tool). |
| `--scenario` | none | `GREENROOM_SCENARIO` | Scenario file (default: the built-in Greenroom Academy demo). |
| `--tool-login-url` | none | `GREENROOM_TOOL_LOGIN_URL` | Override the checked tool's login URL. |
| `--tool-launch-url` | none | `GREENROOM_TOOL_LAUNCH_URL` | Override the checked tool's launch URL (target_link_uri). |
| `--addr` | `127.0.0.1:7357` | `GREENROOM_ADDR` | Address to listen on (loopback by default). |
| `--issuer` | none | `GREENROOM_ISSUER` | Issuer and base URL (default: the scenario's, else `http://localhost:<port>`, or `https://` with TLS). |
| `--allow-host` | none | `GREENROOM_ALLOW_HOST` | An extra Host header value to accept; repeat for more. |
| `--key` | none | `GREENROOM_KEY` | Sign with this RSA private key (PEM) instead of a new in-memory key; made there if the file does not exist. |
| `--clock` | none | `GREENROOM_CLOCK` | Freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it. |
| `--seed` | none | `GREENROOM_SEED` | Make exchange IDs and message hints follow a fixed sequence, for reproducible runs. |
| `--verbose` | `false` | `GREENROOM_VERBOSE` | Log every request, with tokens in full. |
| `--token-lifetime` | `1h0m0s` | `GREENROOM_TOKEN_LIFETIME` | How long access tokens for the services work; shorten it, such as to 30s, to test expiry. |
| `--tls` | `false` | `GREENROOM_TLS` | Serve HTTPS with a certificate from Greenroom's development CA, which your tool must trust. |
| `--tls-cert` | none | `GREENROOM_TLS_CERT` | Serve HTTPS with this certificate (PEM), such as one from mkcert, instead. |
| `--tls-key` | none | `GREENROOM_TLS_KEY` | The private key (PEM) of --tls-cert. |
| `--tls-ca-dir` | none | `GREENROOM_TLS_CA_DIR` | Where Greenroom keeps its development CA (default: greenroom in your user configuration directory). |

### Examples

```sh
greenroom doctor --scenario greenroom.yaml

# The demo platform, with your tool's URLs
greenroom doctor --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch
```

## greenroom mcp

Start the platform, and serve the Model Context Protocol so that an AI coding agent can read the registration, launch your tool, read every exchange, run the checks and read how to fix them. The inspector runs too, so you can watch.

By default MCP runs over standard input and output, the way agents start a server: standard output carries only the protocol, and logs go to standard error. With --transport http, it serves on a loopback address instead.

An agent can reach only Greenroom and the tools in the scenario.

```text
greenroom mcp [flags]
```

### Flags

| Flag | Default | Variable | What it does |
|---|---|---|---|
| `--transport` | `stdio` | `GREENROOM_TRANSPORT` | Stdio, or http for streamable HTTP on --mcp-addr. |
| `--mcp-addr` | `127.0.0.1:7358` | `GREENROOM_MCP_ADDR` | Loopback address for --transport http. |
| `--scenario` | none | `GREENROOM_SCENARIO` | Scenario file (default: the built-in Greenroom Academy demo). |
| `--tool-login-url` | none | `GREENROOM_TOOL_LOGIN_URL` | Override the first tool's login URL. |
| `--tool-launch-url` | none | `GREENROOM_TOOL_LAUNCH_URL` | Override the first tool's launch URL (target_link_uri). |
| `--addr` | `127.0.0.1:7357` | `GREENROOM_ADDR` | Address to listen on (loopback by default). |
| `--issuer` | none | `GREENROOM_ISSUER` | Issuer and base URL (default: the scenario's, else `http://localhost:<port>`, or `https://` with TLS). |
| `--allow-host` | none | `GREENROOM_ALLOW_HOST` | An extra Host header value to accept; repeat for more. |
| `--key` | none | `GREENROOM_KEY` | Sign with this RSA private key (PEM) instead of a new in-memory key; made there if the file does not exist. |
| `--clock` | none | `GREENROOM_CLOCK` | Freeze time at this RFC 3339 instant, for reproducible runs; tokens expire 5 minutes after it. |
| `--seed` | none | `GREENROOM_SEED` | Make exchange IDs and message hints follow a fixed sequence, for reproducible runs. |
| `--verbose` | `false` | `GREENROOM_VERBOSE` | Log every request, with tokens in full. |
| `--token-lifetime` | `1h0m0s` | `GREENROOM_TOKEN_LIFETIME` | How long access tokens for the services work; shorten it, such as to 30s, to test expiry. |
| `--tls` | `false` | `GREENROOM_TLS` | Serve HTTPS with a certificate from Greenroom's development CA, which your tool must trust. |
| `--tls-cert` | none | `GREENROOM_TLS_CERT` | Serve HTTPS with this certificate (PEM), such as one from mkcert, instead. |
| `--tls-key` | none | `GREENROOM_TLS_KEY` | The private key (PEM) of --tls-cert. |
| `--tls-ca-dir` | none | `GREENROOM_TLS_CA_DIR` | Where Greenroom keeps its development CA (default: greenroom in your user configuration directory). |

### Examples

```sh
# In your agent's MCP configuration: the command and its arguments
greenroom mcp --scenario greenroom.yaml

# Over HTTP, for agents that connect to a URL
greenroom mcp --scenario greenroom.yaml --transport http --mcp-addr 127.0.0.1:7358
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success: every check passed, or the command did what it was asked. |
| 1 | A check failed (`greenroom test`), or the setup has a problem (`greenroom doctor`). |
| 2 | A mistake in the flags, the arguments or the scenario. The message says what to change. |
| 3 | Something outside the request got in the way: a busy port, an unwritable file, a tool that cannot be reached. |
| 130 | Stopped with Ctrl+C. |
