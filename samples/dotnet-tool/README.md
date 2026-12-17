# dotnet-tool

A reference LTI 1.3 tool built on [LtiAdvantage](https://github.com/LtiLibrary/LtiAdvantage) and ASP.NET Core 10. Greenroom's end-to-end tests launch it, and it must pass every check, the services suite included (CMP-05). [The tutorial](https://mghabin.github.io/greenroom/tutorials/dotnet-tool/) walks through it step by step.

`LtiTokenValidator` checks the signature against the platform's key set (RS256 only), `iss`, `aud`, `azp`, `exp`, `iat`, the LTI version, that `message_type` is present, the deployment, and that the nonce is the one this login sent and is used once. [Program.cs](Program.cs) adds what is left to the tool: the state bound to the browser by a cookie, the message type, the resource link, the roles claim and `target_link_uri`.

After a launch, `GET /api/roster` reads the roster page by page and `POST /api/grade` posts a score of 7 out of 10 for the user who launched, with tokens from client assertions signed by the tool's key, which `GET /jwks` publishes. A deep linking request is answered at once with one resource link, signed by the same key. The score is posted with `HttpClient` rather than LtiAdvantage's `PostScoreAsync`, which takes only https line items, so that it also works against a platform on plain http, as in Greenroom's tests.

```sh
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 ASPNETCORE_URLS=http://localhost:3000 dotnet run
greenroom init --name dotnet-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch \
  --deep-linking-url http://localhost:3000/launch --jwks-url http://localhost:3000/jwks \
  --accepted-text 'data-greenroom="launched"'
greenroom test --scenario greenroom.yaml
```

Give the scenario actions that call the services, and the services checks judge what the tool sends. The grade needs a link with a `score_maximum`, so the launch carries a line item:

```yaml
tools:
  - name: dotnet-tool
    # ...
    actions:
      after_launch:
        - { name: read the roster, request: { path: /api/roster } }
        - { name: post a grade, request: { method: POST, path: /api/grade } }

contexts:
  - id: bio-101
    # ...
    links:
      - { id: bio-101-quiz, title: "Quiz 1", score_maximum: 10 }
```

| Variable | Meaning | Default |
|---|---|---|
| `GREENROOM_ISSUER` | The platform's issuer | required |
| `TOOL_URL` | This tool's URL, as the platform reaches it | required |
| `CLIENT_ID`, `DEPLOYMENT_ID` | The registration | `dotnet-tool`, `dep-1` |
