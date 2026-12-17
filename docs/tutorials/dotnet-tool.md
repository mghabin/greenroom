# Test a .NET LTI tool

In this tutorial you run the reference tool in [samples/dotnet-tool](../../samples/dotnet-tool), built on [LtiAdvantage](https://github.com/LtiLibrary/LtiAdvantage) and ASP.NET Core. You launch it from Greenroom, let it post a grade and read the roster, send it a deep linking request, and run every check against it. Then you take one rule out of the tool and watch the check that catches it fail. It takes about ten minutes, most of it the first build.

The same steps work for your own tool: use its URLs instead of the sample's. [Connect your own tool](../how-to/connect-your-own-tool.md) lists what Greenroom sends and checks at each step.

## Before you start

- The [.NET 10 SDK](https://dotnet.microsoft.com/download).
- The `greenroom` command, installed as the [quick start](../../README.md#quick-start) shows: `greenroom --version` prints its version. The container image will not do here, because Greenroom must reach the tool on `localhost`.

- A copy of this repository, for the sample:

  ```sh
  git clone --branch v0.1.0-rc.3 https://github.com/mghabin/greenroom
  cd greenroom/samples/dotnet-tool
  ```

## 1. Start the tool

The tool needs to know the platform it trusts, and its own URL:

```sh
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 ASPNETCORE_URLS=http://localhost:3000 dotnet run
```

In PowerShell on Windows:

```powershell
$env:GREENROOM_ISSUER = "http://localhost:7357"; $env:TOOL_URL = "http://localhost:3000"; $env:ASPNETCORE_URLS = "http://localhost:3000"; dotnet run
```

The first `dotnet run` restores and builds the tool, which takes a minute or so. Wait for `Now listening on: http://localhost:3000`. Leave it running and open a second terminal in the same folder.

The tool registers Greenroom with client ID `dotnet-tool` and deployment `dep-1`. It fetches Greenroom's public keys from the issuer's `/.well-known/jwks.json`, and publishes its own at `/jwks`, which Greenroom uses to verify the tool's token requests and deep linking responses.

Port 3000 or 7357 taken? Use other ports throughout: the tool's in `TOOL_URL`, `ASPNETCORE_URLS` and the URLs you give `greenroom init`, and Greenroom's in `GREENROOM_ISSUER` and `--addr`, such as `greenroom up --addr 127.0.0.1:8080` with `GREENROOM_ISSUER=http://localhost:8080`.

## 2. Describe the tool to Greenroom

A scenario is the LMS Greenroom plays: the tool, a course, and the people in it. Write one for this tool:

```sh
greenroom init --name dotnet-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch \
  --deep-linking-url http://localhost:3000/launch --jwks-url http://localhost:3000/jwks \
  --accepted-text 'data-greenroom="launched"'
```

`greenroom.yaml` now holds the tool and a course, *Introduction to Biology*, with a teacher, Dana Rivera, and a student, Noor Haddad. The tool's name is also its client ID, and the starter's deployment is `dep-1`, so they match what the tool expects. The tool's launch page carries `data-greenroom="launched"`, so a launch counts as accepted only when that page comes back, never an error page that happens to answer 200.

The scenario also sets `key: greenroom-key.pem` in its `options`: Greenroom makes that key the first time it starts and signs with it on every run, so the tool's cached copy of Greenroom's key set stays valid. It is a test key; keep it out of version control.

Two edits let the tool use the services:

1. Give the tool **actions**: requests Greenroom sends to it after a launch, in the launch's browser session, as the user's next clicks would. This sample reads the roster at `/api/roster` and posts a grade at `/api/grade`. Add them under the tool, after `scopes`:

   ```yaml
       actions:
         after_launch:
           - { name: read the roster, request: { path: /api/roster } }
           - { name: post a grade, request: { method: POST, path: /api/grade } }
   ```

2. Give the course's link a **maximum score**, so its launches carry a line item to post the grade to. Replace the course's `links` with:

   ```yaml
       links:
         - { id: bio-101-quiz, title: "Quiz 1", score_maximum: 10 }
   ```

Every field is in the [scenario reference](../reference/scenario.md).

## 3. Launch, post a grade, add content

```sh
greenroom up --scenario greenroom.yaml
```

Open `http://localhost:7357/`. Under *Quiz 1*, choose **Open in a tab as Noor Haddad**. The tool's page says *Welcome to the course*.

Back in the inspector, the launch is at the top of the timeline. Open it to see each step:

1. **Login initiation:** Greenroom asks the tool to start an OpenID Connect login.
2. **Authentication request:** the tool sends the browser back with its state and nonce.
3. **ID token:** Greenroom posts the signed token to the tool's redirect URI.

Each claim of the token is explained and linked to the specification.

Now choose **Run with actions** for Noor Haddad. Greenroom launches the tool with its own browser, then sends the two actions. The **Services** section shows the tool's token request, signed with its key, the roster it read and the score it posted, and the course's **Gradebook** shows Noor Haddad's score: 7 out of 10.

Then, under **Add content**, choose **Open in a tab as Dana Rivera**. Greenroom sends a deep linking request, and the tool answers at once with one link, *Quiz from the .NET tool*, which joins the course with launch buttons of its own.

Without a browser, in a second terminal, the same three launches are:

```sh
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "noor"}'
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "noor", "actions": true}'
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "rivera", "message_type": "LtiDeepLinkingRequest"}'
```

Each answers with `"verdict": "accepted"` and the reason, here that the accepted marker matched, and every step of the way: the second with each action's status, the third with the link it added.

Stop Greenroom with `Ctrl+C` before the next step: `greenroom test` starts its own platform at the same address.

## 4. Run the checks

```sh
greenroom test --scenario greenroom.yaml
```

The core and security checks each make one launch with one thing changed: a forged signature, a token for another tool, a replayed nonce. The tool must accept the valid launches and reject the rest. The deep linking checks judge the tool's response, and the services checks judge every token request and service call the tool's actions make. This tool passes all 29 checks, and the command exits with `0`.

`greenroom explain SEC-02` shows what a check does, why it matters and how to fix it; the [check reference](../reference/checks.md) has all of them.

## 5. Break a rule

`LtiTokenValidator` checks the token itself. [Program.cs](../../samples/dotnet-tool/Program.cs) adds the rules LtiAdvantage leaves to the tool. One of them refuses a `target_link_uri` that is not this tool, so that the launch cannot become a signed open redirect. Comment it out:

```csharp
// if (!claims.TryGetProperty(lti + "target_link_uri", out var targetLink) || !SameOrigin(targetLink.GetString(), cfg.LaunchUrl))
//     return Reject("target_link_uri is not this tool.");
```

Stop the tool with `Ctrl+C`, start it again as in step 1, which builds it again, and run the checks again:

```sh
greenroom test --scenario greenroom.yaml
```

**SEC-17** now fails: the tool accepted a launch whose `target_link_uri` points to `https://attacker.example/launch`. The report says what Greenroom expected, what the tool did, and how to fix it, and the command exits with `1`. To see the failed launch message by message, start `greenroom up --scenario greenroom.yaml`, open `http://localhost:7357/tests/SEC-17` and choose **Run this check**.

Put the two lines back, and SEC-17 passes again.

## 6. Run it in CI

The GitHub Action runs the same checks against a tool an earlier step started:

```yaml
- run: dotnet run --project samples/dotnet-tool > tool.log 2>&1 &
  env:
    GREENROOM_ISSUER: http://localhost:7357
    TOOL_URL: http://localhost:3000
    ASPNETCORE_URLS: http://localhost:3000
- uses: mghabin/greenroom@v0.1.0-rc.3
  with:
    scenario: greenroom.yaml
    junit: greenroom.xml
    wait: 3m # dotnet run builds the tool first
```

It waits for the tool, annotates each check that fails and writes a job summary. See [GitHub Action](../../README.md#github-action) for its inputs.

## Next

- [The Python tutorial](python-tool.md) walks through the same steps with PyLTI1p3.
- Shorten `token-lifetime` in the scenario's `options`, such as to `30s`, to check that the tool asks for a new token when one expires.
- Add a `baseline` to the scenario to adopt Greenroom one fix at a time.
- Connect an AI coding agent: [Use Greenroom from an AI coding agent](../how-to/use-with-ai-agents.md).
