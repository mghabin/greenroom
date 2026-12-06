<!-- Generated from internal/mcpserver by go generate. Edit the server, not this page. -->

# MCP reference

`greenroom mcp` serves the [Model Context Protocol](https://modelcontextprotocol.io) to AI coding agents. To set it up, see [Use Greenroom from an AI coding agent](../how-to/use-with-ai-agents.md).

Every tool, resource and prompt works through the running platform: an agent can reach only Greenroom and the tools in the scenario, and everything Greenroom sends is synthetic.

## Instructions

The server gives the agent these instructions when it connects:

> Greenroom is a mock LMS that launches an LTI 1.3 tool and checks how it handles valid and forged launches.
> Start with get_registration to see what the tool must be configured with, then launch to make a valid launch.
> run_checks runs the conformance and security checks; for each failure, explain_check says why it matters and how to fix it,
> and get_exchange shows every message of a launch. Fix the tool, then run the failing checks again.
> view_gradebook shows the grades the tool posted through grade passback.
> rotate_keys makes Greenroom sign with a new key, to test that the tool fetches the key set again for a kid it has not seen.

## Tools

Every tool returns one JSON object, as text and as structured content:

- `summary`: one line that says what happened.
- `data`: the result. Lists hold IDs and verdicts; `get_exchange` gives the details.
- `next`: the calls worth making next, such as `explain_check id=SEC-02` after a failed check. Left out when there are none.

A tool that cannot do what it was asked returns an error result whose text says why and what to do instead.

| Tool | Title | Annotations |
|---|---|---|
| [`explain_check`](#explain_check) | Explain a check | read-only, closed-world |
| [`get_exchange`](#get_exchange) | Get an exchange | read-only, closed-world |
| [`get_registration`](#get_registration) | Get the registration | read-only, closed-world |
| [`launch`](#launch) | Launch the tool | not destructive, closed-world |
| [`list_exchanges`](#list_exchanges) | List exchanges | read-only, closed-world |
| [`rotate_keys`](#rotate_keys) | Rotate the signing key | closed-world |
| [`run_checks`](#run_checks) | Run the checks | not destructive, closed-world |
| [`view_gradebook`](#view_gradebook) | View the gradebook | read-only, closed-world |

### explain_check

A check's documentation: what it changes in the launch, why it matters, how to fix the tool, and the rule it comes from.

| Argument | Type | Required | Description |
|---|---|---|---|
| `id` | string | yes | the check's ID, such as SEC-10; loose forms such as sec10 work |

### get_exchange

One exchange in full: each step, the HTTP messages, the decoded ID token and every rule Greenroom applied.

| Argument | Type | Required | Description |
|---|---|---|---|
| `id` | string | yes | the exchange's ID, from launch, run_checks or list_exchanges |

### get_registration

The values the tool must be configured with to trust Greenroom: issuer, client ID, deployment IDs, auth URL and key set URL.

| Argument | Type | Required | Description |
|---|---|---|---|
| `tool` | string | no | the tool's name in the scenario; may be left out when the scenario has one tool |

### launch

Launches the tool as a user of the scenario, with Greenroom's headless browser, and says whether the tool accepted. Returns the verdict and the exchange ID; get_exchange shows every message. With message_type LtiDeepLinkingRequest it asks the tool for content instead, and deep_linking says what came back: whether the response passed every check, and the IDs of the resource links it added, which launch takes as link. claims changes the ID token before Greenroom signs it, to see how the tool handles a claim it does not expect.

| Argument | Type | Required | Description |
|---|---|---|---|
| `actions` | boolean | no | also run the tool's after_launch actions from the scenario once it accepts the launch, to make it call grade passback or the roster |
| `claims` | object | no | ID token claims to set, by full name, such as email or https://purl.imsglobal.org/spec/lti/claim/roles, or to leave out with null; Greenroom signs the token with them |
| `context` | string | no | the course's ID in the scenario, such as bio-101 |
| `deployment` | string | no | the deployment ID; default: the tool's first |
| `link` | string | no | the resource link's ID in the context, or the ID of one a tool added through deep linking |
| `message_type` | string | no | LtiDeepLinkingRequest to ask the tool for content to add to the course; default: a resource link launch |
| `role` | string | no | launch as the first member with this context role, such as Learner or Instructor |
| `tool` | string | no | the tool to launch; may be left out when the scenario has one tool |
| `user` | string | no | the user's ID in the scenario, such as noor; default: the first member of the context |

### list_exchanges

Recent exchanges (launches), newest first, with their ID, title, whether they succeeded and which step failed.

| Argument | Type | Required | Description |
|---|---|---|---|
| `failures_only` | boolean | no | list only exchanges with a failed step |
| `limit` | integer | no | the most exchanges to list; default 20, at most 200 |

### rotate_keys

Makes Greenroom sign with a new key from now on, to test that the tool fetches the key set again when it sees a kid it does not know. The key set keeps publishing the replaced key for keep, so tokens it signed still verify. Returns the new and the replaced kid.

| Argument | Type | Required | Description |
|---|---|---|---|
| `keep` | string | no | how long the key set keeps publishing the replaced key, such as 0s to retire it at once, 1m or 1h; default 5m, as long as an ID token lasts |

### run_checks

Runs Greenroom's checks against the tool: valid launches it must accept, and broken or forged ones it must reject. Returns a summary and every check that did not pass, with why it matters and how to fix it, and what the scenario's baseline says of it.

| Argument | Type | Required | Description |
|---|---|---|---|
| `checks` | array of string | no | check IDs to run, such as SEC-10 |
| `skip` | array of string | no | check IDs to leave out |
| `strict` | boolean | no | count warnings as failures |
| `suites` | array of string | no | suites to run: core, security or services; default: all |
| `tool` | string | no | the tool to check; may be left out when the scenario has one tool |

### view_gradebook

A course's line items and each member's latest grade in them, as tools posted them through grade passback (AGS), on each line item's scale.

| Argument | Type | Required | Description |
|---|---|---|---|
| `context` | string | no | the course's ID in the scenario, such as bio-101; default: the first course |

## Resources

| URI | Title | Type | Contents |
|---|---|---|---|
| `greenroom://checks` | Check catalogue | `text/markdown` | Every check: what it changes in the launch, why it matters, how to fix the tool and the rule it comes from. |
| `greenroom://scenario` | Active scenario | `application/yaml` | The scenario Greenroom is running, as a scenario file: the platform, its tools, courses, users and memberships. |
| `greenroom://scenario/schema` | Scenario JSON Schema | `application/schema+json` | The JSON Schema of scenario files: every field, its type and what it means. |

## Prompts

### fix_check

**Fix a failing check.** Reproduce one failing check, find its cause in the tool's code, fix it and prove the fix.

| Argument | Required | Description |
|---|---|---|
| `check` | yes | the failing check's ID, such as SEC-10 |
| `tool` | no | the tool's name in the scenario; may be left out when the scenario has one tool |

### verify_launch

**Verify my LTI launch.** Check that the tool trusts Greenroom and accepts a valid launch, then run every check and fix what fails.

| Argument | Required | Description |
|---|---|---|
| `tool` | no | the tool's name in the scenario; may be left out when the scenario has one tool |
