# Test a .NET LTI tool

In this tutorial you run the reference tool in [samples/dotnet-tool](../../samples/dotnet-tool), built on [LtiAdvantage](https://github.com/LtiLibrary/LtiAdvantage) and ASP.NET Core, launch it from Greenroom, and run every check against it. Then you take one rule out of the tool and watch the check that catches it fail. It takes about fifteen minutes.

The same steps work for your own tool: use its URLs instead of the sample's.

## Before you start

- The [.NET 10 SDK](https://dotnet.microsoft.com/download).
- The `greenroom` command, installed as the [quick start](../../README.md#quick-start) shows: `greenroom --version` prints its version. The container image will not do here, because Greenroom must reach the tool on `localhost`.

- A copy of this repository, for the sample:

  ```sh
  git clone https://github.com/mghabin/greenroom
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

Wait for `Now listening on: http://localhost:3000`. Leave it running and open a second terminal in the same folder.

The tool registers Greenroom with client ID `dotnet-tool` and deployment `dep-1`. It fetches Greenroom's public keys from the issuer's `/.well-known/jwks.json`.

## 2. Describe the tool to Greenroom

A scenario is the LMS Greenroom plays: the tool, a course, and the people in it. Write one for this tool:

```sh
greenroom init --name dotnet-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
```

`greenroom.yaml` now holds a course, *Introduction to Biology*, with a teacher, Dana Rivera, and a student, Noor Haddad. The tool's name is also its client ID, and the starter's deployment is `dep-1`, so they match what the tool expects. Every field is in the [scenario reference](../reference/scenario.md).

## 3. Launch it yourself

```sh
greenroom up --scenario greenroom.yaml
```

Open `http://localhost:7357/`. Under *Introduction to Biology*, choose **Open in a tab as Noor Haddad**. The tool's page says *Welcome to the course*.

Back in the inspector, the launch is at the top of the timeline. Open it to see each step:

1. **Login initiation:** Greenroom asks the tool to start an OpenID Connect login.
2. **Authentication request:** the tool sends the browser back with its state and nonce.
3. **ID token:** Greenroom posts the signed token to the tool's redirect URI.

Each claim of the token is explained and linked to the specification. **Run headless** does the same launch with Greenroom's own browser and reports whether the tool accepted it.

Stop Greenroom with `Ctrl+C` before the next step: `greenroom test` starts its own platform on the same port.

## 4. Run the checks

```sh
greenroom test --scenario greenroom.yaml
```

Each check makes one launch with one thing changed: a forged signature, a token for another tool, a replayed nonce. The tool must accept the valid launches and reject the rest. This tool passes every check it takes. Deep linking and the services suite are skipped, with the reason: this scenario gives the tool no `deep_linking_url` and no actions. The sample handles both; [Next](#next) says how to turn them on. The command exits with `0`.

`greenroom explain SEC-02` shows what a check does, why it matters and how to fix it; the [check reference](../reference/checks.md) has all of them.

## 5. Break a rule

`LtiTokenValidator` checks the token itself. [Program.cs](../../samples/dotnet-tool/Program.cs) adds the rules LtiAdvantage leaves to the tool. One of them refuses a `target_link_uri` that is not this tool, so that the launch cannot become a signed open redirect. Comment it out:

```csharp
// if (!claims.TryGetProperty(lti + "target_link_uri", out var targetLink) || !SameOrigin(targetLink.GetString(), cfg.LaunchUrl))
//     return Reject("target_link_uri is not this tool.");
```

Stop the tool with `Ctrl+C`, start it again as in step 1, and run the checks again:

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
- uses: mghabin/greenroom@v0.1.0-rc.2
  with:
    scenario: greenroom.yaml
    junit: greenroom.xml
    wait: 3m # dotnet run builds the tool first
```

It waits for the tool, annotates each check that fails and writes a job summary. See [GitHub Action](../../README.md#github-action) for its inputs.

## Next

- Check deep linking and the service calls too: the sample answers deep linking requests, publishes its key at `/jwks`, and reads the roster and posts a grade at `/api/roster` and `/api/grade`. Give the scenario a `deep_linking_url`, a `jwks_url` and actions, as [the sample's README](../../samples/dotnet-tool/README.md) shows, and every check runs. [The Python tutorial](python-tool.md) walks through the same steps.
- Add a `baseline` to the scenario to adopt Greenroom one fix at a time.
- Connect an AI coding agent: [Use Greenroom from an AI coding agent](../how-to/use-with-ai-agents.md).
