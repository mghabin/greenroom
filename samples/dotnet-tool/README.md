# dotnet-tool

A reference LTI 1.3 tool built on [LtiAdvantage](https://github.com/LtiLibrary/LtiAdvantage) and ASP.NET Core 10. Greenroom's end-to-end tests launch it, and it must pass every check (CMP-05). [The tutorial](../../docs/tutorials/dotnet-tool.md) walks through it step by step.

`LtiTokenValidator` checks the signature against the platform's key set (RS256 only), `iss`, `aud`, `azp`, `exp`, `iat`, the LTI version, that `message_type` is present, the deployment, and that the nonce is the one this login sent and is used once. [Program.cs](Program.cs) adds what is left to the tool: the state bound to the browser by a cookie, the message type, the resource link, the roles claim and `target_link_uri`.

```sh
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 ASPNETCORE_URLS=http://localhost:3000 dotnet run
greenroom init --name dotnet-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
greenroom test --scenario greenroom.yaml
```

| Variable | Meaning | Default |
|---|---|---|
| `GREENROOM_ISSUER` | The platform's issuer | required |
| `TOOL_URL` | This tool's URL, as the platform reaches it | required |
| `CLIENT_ID`, `DEPLOYMENT_ID` | The registration | `dotnet-tool`, `dep-1` |
