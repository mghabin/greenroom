<!-- Generated from schema/greenroom.schema.json by go generate. Edit the schema, not this page. -->

# Scenario reference

The LMS Greenroom pretends to be: platform, tools, contexts, users and memberships, with the checks expected to fail for now and the options of the commands that run it. Synthetic data only.

A scenario is a YAML file; `greenroom init` writes one to start from. Its fields are described by [schema/greenroom.schema.json](../../schema/greenroom.schema.json), which validates every scenario Greenroom loads and gives editors completion and checks.

| Field | Type | Required | Description |
|---|---|---|---|
| [`platform`](#platform) | object |  | The LMS Greenroom plays: its issuer and its name. |
| [`tools`](#tools) | list of object | yes | Tools registered with the platform. |
| [`contexts`](#contexts) | list of object | yes | Courses and other groups. |
| [`users`](#users) | list of object | yes | Made-up people. |
| [`memberships`](#memberships) | list of object | yes | Who is in which context, with which roles. |
| [`baseline`](#baseline) | list of object |  | Checks the project expects to fail for now, so it can adopt Greenroom one fix at a time. |
| [`options`](#options) | map of (string or number or boolean or list of (string or number)) |  | Options for the commands that load this scenario, by flag name, such as token-lifetime: 30s or suite: [core, security]. |

## platform

The LMS Greenroom plays: its issuer and its name.

| Field | Type | Required | Description |
|---|---|---|---|
| `platform.issuer` | string |  | Issuer URL. Defaults to `http://localhost:<port>`. An absolute URI; pattern `^https?://`. |
| `platform.name` | string |  | Platform name shown in launches. Defaults to Greenroom. |

## tools

Tools registered with the platform. At least 1 item.

| Field | Type | Required | Description |
|---|---|---|---|
| `tools[].name` | string | yes | Unique tool name. Pattern `^[A-Za-z0-9][A-Za-z0-9._:-]*$`. |
| `tools[].client_id` | string |  | OAuth client ID. Defaults to the tool name. |
| `tools[].login_url` | string | yes | OIDC login initiation URL. An absolute URI; pattern `^https?://`. |
| `tools[].login_method` | string |  | How login initiation reaches the tool. Defaults to get. One of `get`, `post`. |
| `tools[].target_link_uri` | string | yes | Where launches land. An absolute URI; pattern `^https?://`. |
| `tools[].redirect_uris` | list of string |  | Allowed redirect URIs, matched exactly. Defaults to [target_link_uri]. Each item: an absolute URI; pattern `^https?://`. |
| `tools[].deep_linking_url` | string |  | Deep linking request URL. An absolute URI; pattern `^https?://`. |
| `tools[].jwks_url` | string |  | The tool's public key set URL. An absolute URI; pattern `^https?://`. |
| `tools[].public_key` | string |  | The tool's RSA public key in PEM, for a tool with no key set URL. Greenroom verifies the tool's client assertions and deep-linking responses with it. Set jwks_url or public_key, not both. Pattern `-----BEGIN (RSA )?PUBLIC KEY-----`. |
| `tools[].deployments` | list of string |  | Deployment IDs. Defaults to ["1"]. Each item: at least 1 character. |
| `tools[].scopes` | list of string |  | Service scopes the tool may request. Each item: either one of `ags.lineitem`, `ags.lineitem.readonly`, `ags.result.readonly`, `ags.score`, `nrps.membership.readonly`, or pattern `^https://purl\.imsglobal\.org/spec/lti-(ags\|nrps)/scope/`. |
| `tools[].custom` | map of string |  | Custom parameters sent in the custom claim. |
| `tools[].markers` | object |  | How to recognise the tool's response to a launch. |
| `tools[].markers.accepted` | object |  | How Greenroom knows the tool accepted a launch. Every condition given must hold. At least 1 field. |
| `tools[].markers.accepted.status` | integer |  | HTTP status code the response must have. From 100 to 599. |
| `tools[].markers.accepted.body_contains` | string |  | Text the response body must contain. |
| `tools[].markers.accepted.body_regex` | string |  | Go (RE2) regular expression the response body must match. |
| `tools[].markers.accepted.header` | string |  | A response header as "Name: value"; the value is matched as a substring. |
| `tools[].markers.accepted.redirect_to` | string |  | URL the response must redirect to. An absolute URI; pattern `^https?://`. |
| `tools[].markers.rejected` | object |  | How Greenroom knows the tool rejected a launch. Every condition given must hold. At least 1 field. |
| `tools[].markers.rejected.status` | integer |  | HTTP status code the response must have. From 100 to 599. |
| `tools[].markers.rejected.body_contains` | string |  | Text the response body must contain. |
| `tools[].markers.rejected.body_regex` | string |  | Go (RE2) regular expression the response body must match. |
| `tools[].markers.rejected.header` | string |  | A response header as "Name: value"; the value is matched as a substring. |
| `tools[].markers.rejected.redirect_to` | string |  | URL the response must redirect to. An absolute URI; pattern `^https?://`. |
| `tools[].actions` | object |  | Requests Greenroom sends to the tool after a launch, in the launch's browser session, to make it call the platform's services. |
| `tools[].actions.after_launch` | list of object |  | Run in order after a launch the tool accepted, with the launch's cookies, as the user's next clicks would. |
| `tools[].actions.after_launch[].name` | string | yes | What the action does, such as post a grade. Reports and the inspector show it. At least 1 character. |
| `tools[].actions.after_launch[].request` | object | yes | The request to send to the tool. |
| `tools[].actions.after_launch[].request.method` | string |  | GET when left out. One of `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `get`, `post`, `put`, `patch`, `delete`. |
| `tools[].actions.after_launch[].request.path` | string | yes | A path on the tool's own site, such as /api/grade: the scheme, host and port of its target_link_uri. It may have a query. Pattern `^/([^/].*)?$`. |
| `tools[].actions.after_launch[].request.json` | any |  | A body sent as application/json. |
| `tools[].actions.after_launch[].request.form` | map of string |  | A body sent as application/x-www-form-urlencoded. |
| `tools[].actions.after_launch[].request.headers` | map of string |  | Extra request headers. Greenroom sets Cookie, Host, Content-Type and Content-Length itself. |
| `tools[].actions.after_launch[].expect` | object |  | The response the action needs; without it, any 2xx will do. |
| `tools[].actions.after_launch[].expect.status` | integer | yes | The HTTP status the response must have. From 100 to 599. |

## contexts

Courses and other groups. At least 1 item.

| Field | Type | Required | Description |
|---|---|---|---|
| `contexts[].id` | string | yes | Unique context ID. Pattern `^[A-Za-z0-9][A-Za-z0-9._:-]*$`. |
| `contexts[].label` | string |  | Short label such as BIO 101. |
| `contexts[].title` | string | yes | Full title. |
| `contexts[].links` | list of object |  | Resource links in the context. Defaults to one link. |
| `contexts[].links[].id` | string | yes | Unique link ID within the context. Pattern `^[A-Za-z0-9][A-Za-z0-9._:-]*$`. |
| `contexts[].links[].title` | string | yes | Link title. |
| `contexts[].links[].score_maximum` | number |  | Makes the link graded: each tool with a grade passback scope starts with a line item for it, with this maximum score. More than 0. |

## users

Made-up people. At least 1 item.

| Field | Type | Required | Description |
|---|---|---|---|
| `users[].id` | string | yes | Unique user ID, sent as sub. Pattern `^[A-Za-z0-9][A-Za-z0-9._:-]*$`. |
| `users[].name` | string | yes | Full name. |
| `users[].given_name` | string |  | Given name. Defaults to the first word of name. |
| `users[].family_name` | string |  | Family name. Defaults to the rest of name. |
| `users[].email` | string |  | Email on a reserved domain (example.com, example.org, example.net, \*.example, \*.invalid, \*.test). Defaults to \<id>@example.invalid. Pattern `@([A-Za-z0-9-]+\.)*([Ee][Xx][Aa][Mm][Pp][Ll][Ee](\.([Cc][Oo][Mm]\|[Oo][Rr][Gg]\|[Nn][Ee][Tt]))?\|[Ii][Nn][Vv][Aa][Ll][Ii][Dd]\|[Tt][Ee][Ss][Tt]\|[Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt])$`. |
| `users[].roles` | list of string |  | Institution roles, or system roles written as system:\<name>. Each item: either one of `Administrator`, `Alumni`, `Faculty`, `Guest`, `Instructor`, `Learner`, `Member`, `Mentor`, `None`, `Observer`, `Other`, `ProspectiveStudent`, `Staff`, `Student`, `system:Administrator`, `system:Creator`, `system:SysAdmin`, `system:SysSupport`, `system:User`, `system:AccountAdmin`, `system:None`, or pattern `^http://purl\.imsglobal\.org/vocab/lis/v2/`. |
| `users[].private` | boolean |  | Keeps the user's name and email from tools, as an LMS privacy setting does: launches and the roster leave them out. |

## memberships

Who is in which context, with which roles. At least 1 item.

| Field | Type | Required | Description |
|---|---|---|---|
| `memberships[].context` | string | yes | A context id. |
| `memberships[].user` | string | yes | A user id. |
| `memberships[].roles` | list of string | yes | Context roles. At least 1 item. Each item: either one of `Administrator`, `ContentDeveloper`, `Instructor`, `Learner`, `Manager`, `Member`, `Mentor`, `Officer`, `TeachingAssistant`, or pattern `^http://purl\.imsglobal\.org/vocab/lis/v2/`. |

## baseline

Checks the project expects to fail for now, so it can adopt Greenroom one fix at a time. A failure an entry expects does not fail greenroom test. Once the entry's last day has ended, the entry fails the run whenever its check runs, until it is renewed or removed. A check that passes despite its entry is reported, so the entry can go.

| Field | Type | Required | Description |
|---|---|---|---|
| `baseline[].check` | string | yes | The check's ID, such as SEC-10, as greenroom explain lists it. Pattern `^[A-Z]+-[0-9]+$`. |
| `baseline[].tool` | string |  | The tool the check is expected to fail for, by name. Leave it out to cover every tool. |
| `baseline[].reason` | string | yes | Why the check fails and what will fix it. At least 1 character. |
| `baseline[].until` | string | yes | The last day the failure is expected, as YYYY-MM-DD, such as 2027-03-31. The entry expires when that day ends, in UTC. A date, YYYY-MM-DD; pattern `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`. |

## options

Options for the commands that load this scenario, by flag name, such as token-lifetime: 30s or suite: [core, security]. A flag or a GREENROOM_\* environment variable beats them. Each names a flag of greenroom up, test, doctor or mcp; scenario, help and version come only from the command line. Names match `^[a-z][a-z0-9]*([-_][a-z0-9]+)*$`.

