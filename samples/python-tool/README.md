# python-tool

A reference LTI 1.3 tool built on [PyLTI1p3](https://github.com/dmitry-viskov/pylti1.3) 2.0 and Flask. Greenroom's end-to-end tests launch it, and it must pass every check, the services suite included (CMP-05). [The tutorial](https://mghabin.github.io/greenroom/tutorials/python-tool/) walks through it step by step.

PyLTI1p3 checks the state against the cookie its login set, the signature against the platform's key set (RS256, with the key the header's `kid` names), `exp`, the issuer and the first audience against the registration, the deployment, the message type, version, resource link and roles, and that the nonce is one this tool issued. [app.py](app.py) adds what is left to the tool:

- `azp`: PyLTI1p3 turns PyJWT's audience check off and compares only the first audience with the client ID, so a token for several audiences must also name the tool in `azp`.
- `iat` not in the future, with a minute of clock skew: not every PyJWT version checks it.
- Each nonce used once: PyLTI1p3 keeps a nonce after the launch that used it, so a captured launch would work again until its cache forgets it.
- `target_link_uri` on the tool's own site.

After a launch, `GET /api/roster` reads the roster page by page and `POST /api/grade` posts a score of 7 out of 10 for the user who launched, with tokens from client assertions signed by the tool's key, which `GET /jwks` publishes. A deep linking request is answered at once with one resource link. Give the scenario actions that call them, and the services checks judge what the tool sends. The grade needs a link with a `score_maximum`, so the launch carries a line item:

```yaml
tools:
  - name: python-tool
    login_url: http://localhost:3000/login
    target_link_uri: http://localhost:3000/launch
    deep_linking_url: http://localhost:3000/launch
    jwks_url: http://localhost:3000/jwks
    scopes: [ags.lineitem.readonly, ags.score, nrps.membership.readonly]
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

`scopes` lists the three the tool uses, as Greenroom's end-to-end tests grant them. The scenario `greenroom init` writes grants a wider set, `[ags.lineitem, ags.score, ags.result.readonly, nrps.membership.readonly]`; the tool passes every check with either, as it asks only for what it uses.

```sh
pip install -r requirements.txt
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 gunicorn --workers 1 --threads 8 --bind localhost:3000 app:app
greenroom test --scenario greenroom.yaml
```

| Variable | Meaning | Default |
|---|---|---|
| `GREENROOM_ISSUER` | The platform's issuer | required |
| `TOOL_URL` | This tool's URL, as the platform reaches it | required |
| `CLIENT_ID`, `DEPLOYMENT_ID` | The registration | `python-tool`, `dep-1` |

Run one worker: the tool keeps its launches, nonces and caches in memory.

`requirements.in` lists the tool's own dependencies. `requirements.txt` locks them, and everything they need, by hash; regenerate it with `pip-compile --generate-hashes --allow-unsafe --strip-extras requirements.in`.
