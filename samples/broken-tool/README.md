# broken-tool

A deliberately vulnerable LTI 1.3 tool, for seeing Greenroom's security checks fail the way they would against a real bug. It is Greenroom's own strict test tool (`internal/testtool`) with four common bugs switched on: it accepts an unsigned token (SEC-02), does not check the audience (SEC-06) or the nonce (SEC-10), and accepts an unknown deployment (SEC-12). It answers deep linking requests at once, with a graded resource link and a link, signed by a key it makes when it starts and publishes at `/jwks`, so CORE-05 and CORE-06 pass.

**It accepts forged launches by design. Run it on your machine or in CI, never where anyone else can reach it.**

```sh
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 go run ./samples/broken-tool
greenroom init --name broken-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch \
  --deep-linking-url http://localhost:3000/deep-link --jwks-url http://localhost:3000/jwks
greenroom test --scenario greenroom.yaml --suite security
```

| Variable | Meaning | Default |
|---|---|---|
| `GREENROOM_ISSUER` | Greenroom's issuer, as this tool reaches it | required |
| `TOOL_URL` | This tool's URL, as Greenroom reaches it | required |
| `CLIENT_ID`, `DEPLOYMENT_ID` | The registration Greenroom uses | `broken-tool`, `dep-1` |
| `FLAWS` | Comma-separated flaws from `internal/testtool`, or `none` | the four above |
| `ADDR` | Where to listen | `:3000` |

Greenroom's end-to-end tests run it in a container, on a Docker network with no internet access (`tests/e2e`).
