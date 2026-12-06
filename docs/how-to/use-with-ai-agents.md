# Use Greenroom from an AI coding agent

`greenroom mcp` serves the [Model Context Protocol](https://modelcontextprotocol.io) (MCP), so a coding agent such as GitHub Copilot, Claude Code or Cursor can work on your LTI tool the way you would with Greenroom: read the registration, launch the tool, read every message, run the checks, fix the code, and run the checks again. The inspector runs too, so you can watch each launch the agent makes.

The agent reaches only Greenroom and the tools in your scenario, and everything Greenroom sends is synthetic. No tool takes a URL.

## Before you start

- Greenroom is installed and on your `PATH`: `greenroom --version` prints its version.
- Your tool has a scenario. `greenroom init` writes `greenroom.yaml`.
- Your tool runs locally, at the URLs in the scenario.
- `greenroom mcp` runs its own platform at `127.0.0.1:7357`, the address `greenroom up` uses. Stop `greenroom up` first, or give one of them another `--addr` and configure your tool with the matching issuer.

## GitHub Copilot and Claude Code

Both read `.mcp.json` at the root of your repository. Add Greenroom to it:

```json
{
  "mcpServers": {
    "greenroom": {
      "type": "stdio",
      "command": "greenroom",
      "args": ["mcp", "--scenario", "greenroom.yaml"]
    }
  }
}
```

The scenario path is relative to the folder the agent starts the server in, normally the repository root. If the server reports that it cannot find the scenario, use an absolute path.

- **GitHub Copilot in VS Code** starts the server when a chat session needs it. Run **MCP: List Servers** to see its state. Older setups keep servers in `.vscode/mcp.json` under `servers`; the entry is the same.
- **Claude Code** asks you to approve servers from a project's `.mcp.json` the first time. `claude mcp list` shows whether Greenroom connected. To add it for yourself only, without the file, run this in the repository:

  ```sh
  claude mcp add greenroom -- greenroom mcp --scenario greenroom.yaml
  ```

## Cursor

Cursor reads `.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "greenroom": {
      "command": "greenroom",
      "args": ["mcp", "--scenario", "${workspaceFolder}/greenroom.yaml"]
    }
  }
}
```

The server appears under **Customize > MCPs**. If it does not connect, open the Output panel and choose **MCP Logs**.

## Over HTTP

By default, the agent starts Greenroom and talks to it over standard input and output. To keep one Greenroom running across agent sessions, or for an agent that connects to a URL, serve MCP over HTTP:

```sh
greenroom mcp --scenario greenroom.yaml --transport http
```

The endpoint is `http://127.0.0.1:7358/`; `--mcp-addr` changes it. Point the agent at it:

| Agent | Configuration |
|---|---|
| GitHub Copilot, Claude Code (`.mcp.json`) | `"greenroom": { "type": "http", "url": "http://127.0.0.1:7358/" }` |
| Claude Code, from the command line | `claude mcp add --transport http greenroom http://127.0.0.1:7358/` |
| Cursor (`.cursor/mcp.json`) | `"greenroom": { "url": "http://127.0.0.1:7358/" }` |

The HTTP server listens only on a loopback address, and refuses any request whose `Host` is not `localhost` or a loopback address, so a web page cannot reach it.

## What the agent gets

The [MCP reference](../reference/mcp.md) lists everything, generated from the server.

- **Tools.** `get_registration`, `launch`, `list_exchanges`, `get_exchange`, `run_checks`, `explain_check` and `view_gradebook`. Every result is JSON with a one-line `summary`, the `data`, and `next`: the calls worth making next, such as `explain_check id=SEC-10` after SEC-10 fails.
- **Resources.** The running scenario (`greenroom://scenario`), the scenario JSON Schema (`greenroom://scenario/schema`) and the check catalogue (`greenroom://checks`).
- **Prompts.** `verify_launch` asks the agent to check the configuration, launch, run every check and fix what fails. `fix_check` takes a check ID and starts the agent with what the check does and how to fix it. In Claude Code they are the commands `/mcp__greenroom__verify_launch` and `/mcp__greenroom__fix_check`; other agents list them among their slash commands or prompts.

A typical request is "Use Greenroom to make my LTI launch pass every check." The agent then works in a loop:

1. `get_registration`, to compare the issuer, client ID, deployment ID and URLs with your tool's configuration.
2. `launch`. If the tool rejects it, `get_exchange` shows the step that failed.
3. `run_checks`. Each failure comes with why it matters, how to fix it and the exchange to read.
4. A fix in your code, then `run_checks` for that check again, then for every suite.

Open the inspector at `http://localhost:7357` to follow along.

## If something goes wrong

- **The server does not start.** Run the same command in a terminal: `greenroom mcp --scenario greenroom.yaml`. It prints where the platform and inspector are, or what is wrong with the scenario, with the file, line and column, and then waits for an agent. Press Ctrl+C to stop it.
- **"cannot listen" or "address already in use".** Another Greenroom, or something else, uses the port. Stop it, or pass `--addr` (platform) or `--mcp-addr` (HTTP transport).
- **"command not found".** Put the full path to `greenroom` in `command`.
- **"the scenario has 2 tools".** Name one with the `tool` argument, or ask the agent to.
- **The agent says a check failed for no clear reason.** Ask it to call `get_exchange` with the exchange from the failure, or open that exchange in the inspector: it shows every message and every rule Greenroom applied.
