// The inspector in Safari itself (CMP-02), not Playwright's WebKit build:
// what Playwright's tests in tests/ui check in Chromium, Edge, Firefox and
// WebKit, here driven through Apple's safaridriver, on a Mac. It covers what
// a browser's own networking, events and storage decide: the live event
// stream, htmx's swaps, the keyboard, the command palette, and a launch the
// browser makes itself, through the tool's login and Greenroom's
// authorization redirect.
//
// Run it on a Mac with Safari's remote automation on (sudo safaridriver
// --enable) and safaridriver listening:
//
//	safaridriver -p 4444 &
//	GREENROOM_BIN=... TOOL_BIN=... node --test tests/safari/safari.test.mjs
//
// GREENROOM_BIN and TOOL_BIN are built binaries of Greenroom and
// samples/broken-tool. SCREENSHOTS, if set, is a folder for a screenshot of
// each view. It needs no packages: WebDriver is HTTP, and node:test runs it.

import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const driver = process.env.SAFARIDRIVER_URL ?? "http://127.0.0.1:4444";
const base = "http://127.0.0.1:7357";
const shots = process.env.SCREENSHOTS;
// WEBDRIVER_CAPABILITIES runs the same steps in another browser, to try a
// change to this file without a Mac: chromedriver and
// {"browserName": "chrome"}, for one.
const capabilities = JSON.parse(process.env.WEBDRIVER_CAPABILITIES ?? '{"browserName": "safari"}');

// WebDriver's key codes for the keys the inspector uses.
const Key = { Enter: "", Escape: "", ArrowDown: "", ArrowUp: "", Meta: "" };

const servers = [];
let session;

// start runs one of the binaries and waits until url answers.
async function start(bin, args, env, url) {
  if (!bin) throw new Error("Set GREENROOM_BIN and TOOL_BIN to built binaries.");
  const child = spawn(bin, args, { cwd: join(here, "../ui"), env: { ...process.env, ...env }, stdio: "inherit" });
  servers.push(child);
  await until(async () => (await fetch(url).catch(() => null))?.ok, `${url} to answer`, 60_000);
}

// until polls fn until it returns something truthy, and returns that.
async function until(fn, what, timeout = 10_000) {
  const end = Date.now() + timeout;
  let last;
  while (Date.now() < end) {
    try {
      const value = await fn();
      if (value) return value;
    } catch (err) {
      last = err;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Waited ${timeout} ms for ${what}${last ? `: ${last.message}` : ""}`);
}

// wd sends one WebDriver command in this session.
async function wd(method, path, body) {
  const res = await fetch(`${driver}/session${session ? `/${session}` : ""}${path}`, {
    method,
    headers: { "content-type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const json = await res.json();
  if (!res.ok) throw new Error(`${method} ${path}: ${json.value?.error}: ${json.value?.message}`);
  return json.value;
}

const go = (path) => wd("POST", "/url", { url: base + path });
const url = () => wd("GET", "/url");
// js runs a script in the page; its arguments are arguments[0], [1] and on.
const js = (script, ...args) => wd("POST", "/execute/sync", { script, args });
const text = (selector) => js("return document.querySelector(arguments[0])?.textContent ?? null", selector);
const count = (selector) => js("return document.querySelectorAll(arguments[0]).length", selector);
const timeline = "#timeline a[data-id]";

async function click(selector) {
  const el = await until(() => wd("POST", "/element", { using: "css selector", value: selector }), selector);
  await wd("POST", `/element/${Object.values(el)[0]}/click`, {});
}

// clickText clicks the first element matching selector whose text starts with label.
async function clickText(selector, label) {
  const el = await until(
    () =>
      js(
        "return [...document.querySelectorAll(arguments[0])].find((e) => e.textContent.trim().startsWith(arguments[1])) ?? null",
        selector,
        label,
      ),
    `${selector} "${label}"`,
  );
  await wd("POST", `/element/${Object.values(el)[0]}/click`, {});
}

// press presses keys one after another; a chord is an array, such as [Key.Meta, "k"].
async function press(...keys) {
  const actions = [];
  for (const key of keys) {
    const chord = Array.isArray(key) ? key : [key];
    for (const k of chord) actions.push({ type: "keyDown", value: k });
    for (const k of [...chord].reverse()) actions.push({ type: "keyUp", value: k });
  }
  await wd("POST", "/actions", { actions: [{ type: "key", id: "keyboard", actions }] });
  await wd("DELETE", "/actions");
}

const type = (s) => press(...s);

async function shot(name) {
  if (!shots) return;
  mkdirSync(shots, { recursive: true });
  // Two animation frames, so the page is painted before the capture.
  await wd("POST", "/execute/async", {
    script: "const done = arguments[0]; requestAnimationFrame(() => requestAnimationFrame(() => done()));",
    args: [],
  });
  writeFileSync(join(shots, `${name}.png`), Buffer.from(await wd("GET", "/screenshot"), "base64"));
}

// refuse sends a token request Greenroom refuses: a failed exchange.
async function refuse() {
  const res = await fetch(`${base}/token`, { method: "POST", body: new URLSearchParams({ grant_type: "password" }) });
  assert.equal(res.status, 400);
}

before(async () => {
  await start(
    process.env.TOOL_BIN,
    [],
    {
      FLAWS: "none",
      CLIENT_ID: "strict-tool",
      ADDR: "127.0.0.1:3000",
      GREENROOM_ISSUER: "http://localhost:7357",
      TOOL_URL: "http://localhost:3000",
    },
    "http://127.0.0.1:3000/jwks",
  );
  await start(
    process.env.GREENROOM_BIN,
    ["up", "--scenario", "greenroom.yaml", "--addr", "127.0.0.1:7357"],
    {},
    `${base}/healthz`,
  );
  const created = await wd("POST", "", { capabilities: { alwaysMatch: capabilities } });
  session = created.sessionId;
  // A window in front, as large as the screen: on a runner, Safari may not
  // paint one it takes for hidden, and the screenshots come out blank.
  await wd("POST", "/window/maximize", {}).catch(() => {});
  const caps = created.capabilities;
  console.log(`${caps.browserName} ${caps.browserVersion} on ${caps.platformName}`);
});

after(async () => {
  if (session) await wd("DELETE", "").catch(() => {});
  for (const child of servers) child.kill();
});

test("a headless launch and a refused token request reach the timeline live", async () => {
  await go("/");
  await until(async () => (await text("#live")) === "Live", "the event stream to be live");
  await clickText("button", "Run headless");
  await until(() => count("[data-exchange-detail]"), "the launch's detail");
  await refuse();
  await until(async () => (await count(timeline)) === 2, "two exchanges in the timeline");
  assert.equal(await count('#timeline li[data-result="fail"]'), 1);
  await shot("home");
});

test("j and Enter open an exchange, and g then a letter switches section", async () => {
  await go("/");
  await until(async () => (await count(timeline)) === 2, "the timeline");
  await press("j");
  await until(() => js("return document.activeElement?.matches(arguments[0])", timeline), "j to focus an entry");
  await press(Key.Enter);
  await until(async () => /\/exchanges\/ex_[0-9a-f]+$/.test(await url()), "an exchange's URL");
  await until(() => count("main#detail [data-exchange-detail]"), "the exchange's detail");
  await shot("exchange");
  await press("g", "k");
  await until(async () => (await url()).endsWith("/keys"), "the Keys section");
  assert.equal(await text("main#detail h1"), "Keys");
  await shot("keys");
});

test("f shows failures only, and / searches the timeline", async () => {
  await go("/");
  await until(async () => (await count(timeline)) === 2, "the timeline");
  await press("f");
  await until(async () => (await count(timeline)) === 1, "failures only");
  await press("f");
  await until(async () => (await count(timeline)) === 2, "every exchange again");
  await press("/");
  await until(() => js("return document.activeElement?.id === 'timeline-search'"), "the search to have focus");
  await type("token");
  await until(async () => (await count(timeline)) === 1, "one match");
  await press(Key.Escape);
  await until(async () => (await count(timeline)) === 2, "the search to clear");
});

test("Cmd+K opens the command palette, which goes to a check", async () => {
  await go("/");
  await press([Key.Meta, "k"]);
  await until(() => js("return document.querySelector('#palette').open && document.activeElement?.id === 'palette-input'"), "the palette");
  await type("SEC-10");
  await until(async () => (await text("#palette-list [role=option]"))?.includes("SEC-10"), "SEC-10 among the options");
  await shot("palette");
  await press(Key.Enter);
  await until(async () => (await url()).endsWith("/tests/SEC-10"), "SEC-10's page");
  assert.match(await text("#detail h1"), /SEC-10/);
});

test("a launch replays with an edited claim in a new tab", async () => {
  const exchanges = await (await fetch(`${base}/api/exchanges`)).json();
  const first = exchanges.find((e) => e.kind === "LtiResourceLinkRequest");
  assert.ok(first, "a launch in the log");
  await go(`/exchanges/${first.id}`);
  await clickText("summary", "Replay with edits");
  await js(
    `const box = document.getElementById(arguments[0]);
     const claims = JSON.parse(box.value);
     claims.name = "Dana In Safari";
     box.value = JSON.stringify(claims, null, 2);`,
    `replay-${first.id}`,
  );
  const tabs = await wd("GET", "/window/handles");
  await clickText("button", "Open in a tab");
  const tab = await until(async () => (await wd("GET", "/window/handles")).find((h) => !tabs.includes(h)), "a new tab");
  await wd("POST", "/window", { handle: tab });
  // The tab goes through the tool's login and Greenroom's authorization
  // redirect, as a launch from a real LMS does, and lands on the tool.
  await until(async () => (await url()).startsWith("http://localhost:3000/launch"), "the tool's launch page", 20_000);
  await until(async () => (await text("body"))?.includes("Hello, Dana In Safari! Launch verified."), "the tool to greet the edited name");
  await shot("launched");
  await wd("DELETE", "/window");
  await wd("POST", "/window", { handle: tabs[0] });
  const replays = (await (await fetch(`${base}/api/exchanges`)).json()).filter((e) =>
    e.title.startsWith(`Replay of ${first.id}`),
  );
  const replay = await (await fetch(`${base}/api/exchanges/${replays[0].id}`)).json();
  const token = replay.steps.find((s) => s.name === "ID token");
  assert.equal(token?.ok, true);
  assert.match(token.detail, /changed name/);
});

test("Run this check stays on the check's page and shows its result", async () => {
  await go("/tests/CORE-01?tool=strict-tool");
  await clickText("button", "Run this check");
  await until(async () => (await text("#test-detail"))?.includes("✓ Passed"), "CORE-01 to pass", 20_000);
  assert.ok((await url()).endsWith("/tests/CORE-01?tool=strict-tool"));
  await shot("check");
});

test("the Last exchange card updates live", async () => {
  await go("/");
  await until(async () => (await text("#live")) === "Live", "the event stream to be live");
  await refuse();
  await until(async () => (await text("#last-exchange"))?.includes("✗ Failed"), "the card to show the failure");
});
