# Connect your own tool

The tutorials run Greenroom's reference tools. This guide is for a tool of your own, in any language and with any LTI library: what to register, what Greenroom sends at each step of a launch, what it checks, and which check catches each rule your tool must apply.

## Before you start

- Greenroom is installed: `greenroom --version` prints its version.
- Your tool runs locally and has a login URL and a launch URL, such as `http://localhost:3000/login` and `http://localhost:3000/launch`.
- A scenario for it:

  ```sh
  greenroom init --name my-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
  ```

  Add `--deep-linking-url` if your tool answers deep linking requests, `--jwks-url` if it publishes a key set (it needs one to call the services or answer deep linking), and `--accepted-text` with text your launch page shows only when a launch succeeds.

## 1. Register Greenroom in your tool

`greenroom up --scenario greenroom.yaml` prints these values, the inspector shows them, and `GET /api/registration` returns them as JSON. With the default address:

| Your tool's setting | Value |
|---|---|
| Issuer (platform ID) | `http://localhost:7357` |
| Client ID | the tool's `client_id` in the scenario, which defaults to its `name`: `my-tool` |
| Deployment ID | `dep-1`, from the tool's `deployments` |
| Authentication (OIDC auth) URL | `http://localhost:7357/auth` |
| Key set (JWKS) URL | `http://localhost:7357/.well-known/jwks.json` |
| Access token URL | `http://localhost:7357/token` |

The issuer is compared character for character: `http://localhost:7357` is not `http://127.0.0.1:7357`, nor `http://localhost:7357/`. With `--addr` on another port, the issuer follows the port.

Greenroom, in turn, takes from the scenario:

| Scenario field | What Greenroom does with it |
|---|---|
| `login_url` | Starts each launch there. |
| `target_link_uri` | Sends it as the launch's `target_link_uri`. |
| `redirect_uris` | The redirect URIs your authentication request may name. They default to `target_link_uri` and `deep_linking_url`. Matching is exact, query and trailing slash included. |
| `deep_linking_url` | Where deep linking requests go. |
| `jwks_url` or `public_key` | Your tool's public key, to verify its token requests and deep linking responses. |

## 2. The login initiation

A launch starts at your login URL with these parameters:

| Parameter | Value |
|---|---|
| `iss` | The issuer |
| `login_hint` | The user's ID in the scenario |
| `target_link_uri` | Where the launch should land |
| `lti_message_hint` | An opaque value; send it back unchanged |
| `client_id` | Your client ID |
| `lti_deployment_id` | The deployment |

By default Greenroom redirects the browser to your login URL with them in the query string, a GET. With `login_method: post` on the tool in the scenario, it posts them to your login URL with an auto-submitting form instead. Platforms do both, so a tool should take both.

Your tool answers by sending the browser to the authentication URL.

## 3. The authentication request

Send the browser to `http://localhost:7357/auth`, as a GET with a query string or as a form post. Greenroom checks every rule below and records each one in the exchange; the first that fails stops the launch with a page that names the parameter, what it got and what it wanted.

| Parameter | Rule |
|---|---|
| `lti_message_hint` | One Greenroom issued and not used yet; each works once. The login must finish within 5 minutes of starting. |
| `scope` | Includes `openid`. |
| `response_type` | `id_token`. |
| `response_mode` | `form_post`. |
| `prompt` | `none`. |
| `client_id` | Your client ID. |
| `redirect_uri` | Exactly one of the tool's redirect URIs. |
| `login_hint` | The value from the login initiation. |
| `nonce` | Present. Make a new random one for each login, and keep it to check in the token. |
| `state` | Optional to Greenroom, which sends it back unchanged. Your tool needs it to tie the launch to the browser that started it (SEC-11). |

## 4. The launch

Greenroom posts the browser to your redirect URI with an auto-submitting form: `id_token`, and `state` if you sent one. The ID token is signed with RS256 by the key whose `kid` its header names, published at the key set URL. It lasts 5 minutes. It carries `iss`, `aud` and `azp` (your client ID), `sub`, `iat`, `exp`, your `nonce`, and the LTI claims: `message_type`, `version`, `deployment_id`, `target_link_uri`, `roles`, `context`, `tool_platform`, `launch_presentation`, and `resource_link` for a resource link launch or `deep_linking_settings` for a deep linking request. `name`, `given_name`, `family_name` and `email` come unless the user is `private: true`; `custom`, and the AGS and NRPS endpoint claims, come when the scenario gives them.

`greenroom test` sends launches that break one rule each. To pass, your tool must do all of this:

| Your tool | Check |
|---|---|
| Accepts a valid launch as an instructor and as a learner. | CORE-01, CORE-02 |
| Accepts a launch with only the required claims, and ignores claims it does not know. | CORE-03, CORE-04 |
| Verifies the signature with the key the `kid` names, from the platform's key set. | SEC-01, SEC-04 |
| Accepts RS256 only, set in your code, never taken from the token's header, and verifies with an RSA key object. | SEC-02, SEC-03 |
| Checks `iss` against the issuer registered for this client ID. | SEC-05 |
| Checks that `aud` is, or contains, its client ID, and when `aud` has several values, that `azp` is its client ID. | SEC-06, SEC-07 |
| Rejects an expired token, and one issued in the future, with a minute or two of clock skew at most. | SEC-08, SEC-09 |
| Checks that `nonce` is the one it issued for this login, and accepts each nonce once. | SEC-10 |
| Checks that the posted `state` matches the one it stored for this browser at login. | SEC-11 |
| Checks `deployment_id` against the deployments it knows for this issuer and client ID. | SEC-12 |
| Requires `version` `1.3.0`, and a `message_type` it handles. | SEC-13, SEC-14 |
| Requires `resource_link.id` in a resource link launch, and a `roles` claim; an empty list is valid. | SEC-15, SEC-16 |
| Checks that `target_link_uri` is one of its own URLs, whether or not it redirects there. | SEC-17 |
| Answers a deep linking request with a signed `LtiDeepLinkingResponse`, posted as `JWT` to the request's `deep_link_return_url`: `iss` its client ID, `aud` the issuer, and `data` from the settings, unchanged. | CORE-05 |
| Publishes the key it signs with at its `jwks_url`, with the `kid` its tokens name. | CORE-06 |

`greenroom explain` and the [check reference](../reference/checks.md) give each check's launches and fix. For the services suite, see [Call the services](../../README.md#call-the-services).

## Cookies

Your tool's state cookie must come back on the form post that delivers the ID token. To a browser, that post comes from Greenroom's site, so a cookie your login set is sent only if it allows cross-site requests: `SameSite=None; Secure`. A cookie with `SameSite=Lax`, or with no `SameSite`, which browsers treat as Lax, stays behind.

Ports do not count toward a site, so with Greenroom and your tool both on `localhost`, the post is same-site and a Lax cookie gets through. It will not in production, where the LMS is another site. Register your tool as `127.0.0.1` and keep Greenroom on `localhost` to test the cross-site case.

`Secure` cookies work over plain http on loopback hosts: `localhost`, names ending in `.localhost`, `127.0.0.1` and `::1` count as secure, in browsers and in Greenroom's headless browser alike. A launch reports every cookie it did not send, and why.

## Keys and caches

Your tool caches Greenroom's key set. Without `--key`, each run of Greenroom signs with a new key, so after a restart the next launch names a `kid` your cache does not hold. Fetch the key set again when that happens, and keep one key across runs: a scenario from `greenroom init` sets `key: greenroom-key.pem` in its `options`, and Greenroom makes the file the first time. See [Signing keys](../../README.md#signing-keys).

## Library notes

**Node, with `jose`.**

- `createRemoteJWKSet` fetches the key set again for an unknown `kid` at most every 30 seconds, its `cooldownDuration`. Keep Greenroom's key stable with `options.key` as above, or lower the cooldown while you develop.
- `jwtVerify` checks `exp` and `nbf`, and `iss` and `aud` when you pass `issuer` and `audience`. It rejects an `iat` in the future only when you pass `maxTokenAge`, such as `'5m'`, so pass it, with `clockTolerance`, for SEC-09.
- Pass `algorithms: ['RS256']` (SEC-02, SEC-03).
- Check `azp`, the nonce, the state and the LTI claims yourself.
- ltijs 7's login page moves on only in JavaScript, which Greenroom's headless browser does not run: launch it in a tab.

**Python, with PyLTI1p3.** Register Greenroom in `ToolConfDict` under the issuer:

```python
ToolConfDict({
    "http://localhost:7357": {
        "client_id": "my-tool",
        "auth_login_url": "http://localhost:7357/auth",
        "auth_token_url": "http://localhost:7357/token",
        "key_set_url": "http://localhost:7357/.well-known/jwks.json",
        "key_set": None,
        "deployment_ids": ["dep-1"],
    }
})
```

PyLTI1p3 compares only the first audience with the client ID, so check `azp` yourself (SEC-07). It also keeps a nonce after the launch that used it, so refuse a nonce the second time (SEC-10), and not every PyJWT version rejects an `iat` in the future (SEC-09). [The Python sample](../../samples/python-tool/app.py) adds all three.

**.NET, with LtiAdvantage.** `JwksCache` takes a `minimumRefreshInterval`: within it after a fetch, a token with an unknown `kid` is rejected without fetching again. Keep Greenroom's key stable, or set it low while you develop; [the .NET sample](../../samples/dotnet-tool/Program.cs) uses `TimeSpan.Zero`. `LtiTokenValidator` checks the token itself; the state, the message type, the resource link, the roles claim and `target_link_uri` are left to your code.

## Check your setup

1. `greenroom doctor --scenario greenroom.yaml` makes one launch and names the first thing in the way: a login URL that does not answer, an unregistered redirect URI, a cookie that stayed behind, a clock that disagrees with Greenroom's, or a key set it cannot read.
2. With `greenroom up --scenario greenroom.yaml` running, launch without a browser:

   ```sh
   curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "noor"}'
   ```

   The verdict is `accepted`, `rejected` or `inconclusive`, with each step of the browser's way and your tool's answer.
3. Stop `greenroom up`, then run every check: `greenroom test --scenario greenroom.yaml`.
