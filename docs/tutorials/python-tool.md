# Test a Python LTI tool, services included

In this tutorial you run the reference tool in [samples/python-tool](../../samples/python-tool), built on [PyLTI1p3](https://github.com/dmitry-viskov/pylti1.3) and Flask. You launch it from Greenroom, let it post a grade and read the roster, send it a deep linking request, and run every check, the services suite included. Then you take one rule out of the tool and watch the check that catches it fail. It takes about ten minutes.

The same steps work for your own tool: use its URLs instead of the sample's. [Connect your own tool](../how-to/connect-your-own-tool.md) lists what Greenroom sends and checks at each step, and how PyLTI1p3's settings map to Greenroom's values.

## Before you start

- macOS or Linux. On Windows, follow the tutorial in WSL: gunicorn, the server the tool runs in, runs only on Unix-like systems.
- Python 3.12 or later.
- The `greenroom` command, installed as the [quick start](../../README.md#quick-start) shows: `greenroom --version` prints its version. The container image will not do here, because Greenroom must reach the tool on `localhost`.

- A copy of this repository, for the sample, and its dependencies in a virtual environment:

  ```sh
  git clone --branch v0.1.0-rc.3 https://github.com/mghabin/greenroom
  cd greenroom/samples/python-tool
  python3 -m venv .venv && . .venv/bin/activate
  pip install -r requirements.txt
  ```

## 1. Start the tool

```sh
GREENROOM_ISSUER=http://localhost:7357 TOOL_URL=http://localhost:3000 gunicorn --workers 1 --threads 8 --bind localhost:3000 app:app
```

Wait for gunicorn's `Listening at:` line. Run one worker: the tool keeps its launches and nonces in memory. Leave it running and open a second terminal in the same folder, with the virtual environment active.

The tool registers Greenroom with client ID `python-tool` and deployment `dep-1`. It publishes its own public key at `/jwks`, which Greenroom uses to verify the tool's token requests and deep linking responses.

Port 3000 or 7357 taken? Use other ports throughout: the tool's in `TOOL_URL`, `--bind` and the URLs you give `greenroom init`, and Greenroom's in `GREENROOM_ISSUER` and `--addr`, such as `greenroom up --addr 127.0.0.1:8080` with `GREENROOM_ISSUER=http://localhost:8080`.

## 2. Describe the tool to Greenroom

```sh
greenroom init --name python-tool --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch \
  --deep-linking-url http://localhost:3000/launch --jwks-url http://localhost:3000/jwks \
  --accepted-text 'data-greenroom="launched"'
```

`greenroom.yaml` now holds the tool and a course, *Introduction to Biology*, with a teacher, Dana Rivera, and a student, Noor Haddad. The tool's launch page carries `data-greenroom="launched"`, so a launch counts as accepted only when that page comes back, never an error page that happens to answer 200.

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

Open `http://localhost:7357/`. Under *Quiz 1*, choose **Run with actions** for Noor Haddad. Greenroom launches the tool with its own browser, then sends the two actions. The exchange opens with the launch's steps and each action's result.

- The **Services** section shows what the tool did with Greenroom's services: it asked for an access token with a client assertion signed by its key, read the roster, and posted a score.
- The course's **Gradebook** shows Noor Haddad's score: 7 out of 10.

Now, under **Add content**, choose **Open in a tab as Dana Rivera**. Greenroom sends a deep linking request, and the tool answers at once with one resource link, *Quiz from the Python tool*. The link joins the course, with launch buttons of its own.

Without a browser, in a second terminal, the same two launches are:

```sh
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "noor", "actions": true}'
curl -s localhost:7357/api/launches -H 'Content-Type: application/json' -d '{"user": "rivera", "message_type": "LtiDeepLinkingRequest"}'
```

Each answers with `"verdict": "accepted"` and the reason, here that the accepted marker matched, and every step of the way: the first with each action's status, the second with the link it added.

Stop Greenroom with `Ctrl+C` before the next step: `greenroom test` starts its own platform at the same address.

## 4. Run the checks

```sh
greenroom test --scenario greenroom.yaml
```

The core and security checks each make one launch with one thing changed. The deep linking checks judge the tool's response, and the services checks judge every token request and service call the tool's actions make. This tool passes all 29 checks, and the command exits with `0`.

## 5. Break a rule

PyLTI1p3 compares only the first audience with the client ID. So a token issued to several tools passes unless the tool also checks `azp`, the party the token was issued to. [app.py](../../samples/python-tool/app.py) does that in `refusal`. Comment it out:

```python
    # if (len(audiences) > 1 or azp is not None) and azp != CLIENT_ID:
    #     return "the token is for several audiences, and azp is not this tool."
```

Stop the tool with `Ctrl+C`, start it again as in step 1, and run the checks again. **SEC-07** now fails: the tool accepted a token that lists it among its audiences but was issued to another tool. `greenroom explain SEC-07` says why that matters and how to fix it.

Put the two lines back, and SEC-07 passes again.

## Next

- Add the checks to CI with the [GitHub Action](../../README.md#github-action). The [.NET tutorial](dotnet-tool.md#6-run-it-in-ci) shows a job.
- Shorten `token-lifetime` in the scenario's `options`, such as to `30s`, to check that the tool asks for a new token when one expires.
- Rotate Greenroom's signing key from the **Keys** section, and check that the tool fetches the new key set.
