import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

// Every test shares one Greenroom and its timeline, so they run in order and
// each builds on what the ones before it left in the timeline.
test.describe.configure({ mode: "serial" });

// axe's rules for WCAG 2.0, 2.1 and 2.2, levels A and AA (A11Y-01).
const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

// violations lists what axe finds on the page as it is, one line each.
async function violations(page: Page): Promise<string[]> {
  const result = await new AxeBuilder({ page }).withTags(wcag).analyze();
  return result.violations.map(
    (v) => `${v.id} (${v.impact}): ${v.help}. ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
  );
}

const timeline = (page: Page) => page.locator("#timeline a[data-id]");

// refuse sends a token request Greenroom refuses, which adds a failed
// exchange to the timeline.
async function refuse(page: Page) {
  const response = await page.request.post("/token", { form: { grant_type: "password" } });
  expect(response.status()).toBe(400);
}

test("a headless launch and a refused token request reach the timeline live", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#live")).toHaveText("Live");
  await page.getByRole("button", { name: /^Run headless/ }).first().click();
  await expect(page.locator("[data-exchange-detail]")).toBeVisible();
  await refuse(page);
  await expect(timeline(page)).toHaveCount(2);
  await expect(page.locator('#timeline li[data-result="fail"]')).toHaveCount(1);
  await expect(page.locator('#timeline li[data-result="ok"]')).toHaveCount(1);
});

test("j and k move through the timeline, and Enter opens an exchange", async ({ page }) => {
  await page.goto("/");
  await expect(timeline(page)).toHaveCount(2);
  await page.keyboard.press("j");
  await expect(timeline(page).nth(0)).toBeFocused();
  await page.keyboard.press("j");
  await expect(timeline(page).nth(1)).toBeFocused();
  await page.keyboard.press("j"); // the last entry stays put
  await expect(timeline(page).nth(1)).toBeFocused();
  await page.keyboard.press("k");
  await expect(timeline(page).nth(0)).toBeFocused();
  await page.keyboard.press("Enter");
  // The exchange's own URL, with nothing the timeline's fetch sends.
  await expect(page).toHaveURL(/\/exchanges\/ex_[0-9a-f]+$/);
  await expect(page.locator("main#detail [data-exchange-detail]")).toContainText("Token request");
  await expect(timeline(page).nth(0)).toHaveAttribute("aria-current", "true");
  // The detail pane is still there for the next navigation.
  await page.keyboard.press("g");
  await page.keyboard.press("k");
  await expect(page).toHaveURL(/\/keys$/);
  await expect(page.locator("main#detail h1")).toHaveText("Keys");
});

test("f shows failures only, and / searches the timeline", async ({ page }) => {
  await page.goto("/");
  await page.keyboard.press("f");
  await expect(page.locator("#failures-only")).toHaveAttribute("aria-pressed", "true");
  await expect(timeline(page)).toHaveCount(1);
  await expect(page.locator('#timeline li[data-result="ok"]')).toHaveCount(0);
  await page.keyboard.press("f");
  await expect(page.locator("#failures-only")).toHaveAttribute("aria-pressed", "false");
  await expect(timeline(page)).toHaveCount(2);

  await page.keyboard.press("/");
  await expect(page.locator("#timeline-search")).toBeFocused();
  await page.keyboard.type("token");
  await expect(timeline(page)).toHaveCount(1);
  await page.keyboard.type(" nothing-like-this");
  await expect(timeline(page)).toHaveCount(0);
  await expect(page.locator("#timeline")).toContainText("No exchange matches.");
  await page.keyboard.press("Escape");
  await expect(page.locator("#timeline-search")).not.toBeFocused();
  await expect(page.locator("#timeline-search")).toHaveValue("");
  await expect(timeline(page)).toHaveCount(2);
});

// The timeline replaces itself on every fetch. A filter change made the
// moment the new one is in the page, before anything else runs, must still
// refetch it: here f, pressed again as the failures-only list arrives.
test("a filter change as the timeline swaps in still refetches it", async ({ page }) => {
  await page.goto("/");
  await expect(timeline(page)).toHaveCount(2);
  await page.evaluate(() => {
    const parent = document.querySelector("#timeline")?.parentElement;
    if (!parent) throw new Error("the page has no timeline");
    const observer = new MutationObserver(() => {
      const failuresOnly =
        document.querySelectorAll("#timeline a[data-id]").length === 1 &&
        !document.querySelector('#timeline li[data-result="ok"]');
      if (!failuresOnly) return;
      observer.disconnect();
      document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "f", bubbles: true, cancelable: true }));
      document.body.dataset.pressedAsSwapped = "true";
    });
    observer.observe(parent, { childList: true });
  });
  await page.keyboard.press("f");
  await expect(page.locator("body")).toHaveAttribute("data-pressed-as-swapped", "true");
  await expect(page.locator("#failures-only")).toHaveAttribute("aria-pressed", "false");
  await expect(timeline(page)).toHaveCount(2);
});

test("the filter and the focused entry survive the timeline's live refresh", async ({ page }) => {
  await page.goto("/");
  await page.keyboard.press("f");
  await expect(timeline(page)).toHaveCount(1);
  await page.keyboard.press("j");
  const focused = await page.locator("#timeline a[data-id]:focus").getAttribute("data-id");
  expect(focused).toBeTruthy();

  // A new failure arrives: the refreshed timeline still shows failures only.
  await refuse(page);
  await expect(timeline(page)).toHaveCount(2);
  await expect(page.locator('#timeline li[data-result="ok"]')).toHaveCount(0);
  await expect(page.locator(`#timeline a[data-id="${focused}"]`)).toBeFocused();
});

test("g and a section's letter switch section, and ? lists the shortcuts", async ({ page }) => {
  await page.goto("/");
  await page.keyboard.press("g");
  await page.keyboard.press("s");
  await expect(page).toHaveURL(/\/services$/);
  await expect(page.locator("#detail h1")).toHaveText("Services");
  await expect(page.locator('#nav a[aria-current="page"]')).toHaveText("Services");
  await expect(page.locator("#detail")).toBeFocused();

  await page.keyboard.press("g");
  await page.keyboard.press("t");
  await expect(page).toHaveURL(/\/tests$/);
  await expect(page.locator("#detail h1")).toHaveText("Tests");

  await page.keyboard.press("?");
  const help = page.locator("#shortcuts");
  await expect(help).toBeVisible();
  await expect(help).toContainText("Go to Gradebook");
  expect(await violations(page)).toEqual([]);
  await page.keyboard.press("Escape");
  await expect(help).toBeHidden();
});

test("Ctrl+K opens a command palette that goes to any check, section or exchange", async ({ page }) => {
  await page.goto("/");
  const palette = page.locator("#palette");
  const options = page.locator("#palette-list [role=option]");

  await page.keyboard.press("Control+k");
  await expect(palette).toBeVisible();
  await expect(page.locator("#palette-input")).toBeFocused();
  expect(await violations(page)).toEqual([]);
  await page.keyboard.type("SEC-10");
  await expect(options.first()).toContainText("SEC-10");
  await expect(options.first()).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(palette).toBeHidden();
  await expect(page).toHaveURL(/\/tests\/SEC-10$/);
  await expect(page.locator("#detail h1")).toContainText("SEC-10");

  // The arrow keys pick among the matches; an exchange opens as it does from the timeline.
  await page.keyboard.press("Control+k");
  await page.keyboard.type("token request from");
  await expect(options.first()).toContainText("Token request from");
  await page.keyboard.press("ArrowDown");
  await expect(options.nth(1)).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("ArrowUp");
  await expect(options.first()).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/exchanges\/ex_/);

  // A section, by name.
  await page.keyboard.press("Control+k");
  await page.keyboard.type("roster");
  await expect(options.first()).toContainText("Roster");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/roster/);

  // Nothing matches: it says so. Ctrl+K again closes it.
  await page.keyboard.press("Control+k");
  await page.keyboard.type("zzzz-no-such-place");
  await expect(page.locator("#palette-none")).toBeVisible();
  await page.keyboard.press("Control+k");
  await expect(palette).toBeHidden();
});

test("rotating the signing key lists the replaced key as retiring", async ({ page }) => {
  await page.goto("/keys");
  const signing = page.locator("main#detail dd code").first();
  const kid = (await signing.textContent()) ?? "";
  expect(kid).not.toBe("");
  await page.getByLabel("Keep publishing the old key for").selectOption("1m0s");
  await page.getByRole("button", { name: "Rotate the signing key" }).click();
  await expect(page.getByRole("heading", { name: "Retiring" })).toBeVisible();
  await expect(page.locator("main#detail table")).toContainText(kid);
  await expect(signing).not.toHaveText(kid);
  await expect(page).toHaveURL(/\/keys$/);
  await expect(timeline(page).first()).toContainText("Signing key rotated");
});

// Every view, with what the tests above left in the timeline.
const views = ["/", "/services", "/tests", "/tests/CORE-01", "/gradebook/bio-101", "/roster/bio-101", "/keys", "/scenario"];

for (const path of views) {
  test(`${path} meets the automated WCAG 2.2 AA checks`, async ({ page }) => {
    await page.goto(path);
    expect(await violations(page)).toEqual([]);
  });
}

test("an exchange meets the automated WCAG 2.2 AA checks", async ({ page }) => {
  await page.goto("/");
  // The oldest entry is the launch: every step, the decoded ID token and its checks.
  const href = await timeline(page).last().getAttribute("href");
  expect(href).toMatch(/^\/exchanges\//);
  await page.goto(href!);
  await expect(page.locator("[data-exchange-detail]")).toBeVisible();
  expect(await violations(page)).toEqual([]);
});

// overflow is how far the page scrolls past the viewport: sideways and down.
async function overflow(page: Page) {
  return page.evaluate(() => {
    const root = document.documentElement;
    return { x: root.scrollWidth - root.clientWidth, y: root.scrollHeight - root.clientHeight };
  });
}

// A11Y-01, WCAG 2.2's Reflow (1.4.10): at 320 CSS px, a phone or a 1280 px
// window zoomed to 400%, no view scrolls sideways. A long URL wraps or
// scrolls inside its own pane.
for (const path of [...views, "launch"]) {
  test(`${path === "launch" ? "a launch" : path} fits 320 CSS px without scrolling sideways`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto("/");
    if (path === "launch") {
      // The oldest entry is the launch, whose steps carry the longest URLs.
      await page.goto((await timeline(page).last().getAttribute("href"))!);
      await expect(page.locator("[data-exchange-detail]")).toBeVisible();
    } else {
      await page.goto(path);
    }
    expect((await overflow(page)).x).toBeLessThanOrEqual(0);
  });
}

// UI-02: the three panes fill the window and scroll on their own, so the
// page itself never scrolls. A launch's decoded token has captions for
// screen readers only, which once lengthened the page past the panes.
test("a launch's detail scrolls in its pane, not the page", async ({ page }) => {
  await page.goto("/");
  await page.goto((await timeline(page).last().getAttribute("href"))!);
  await expect(page.locator("[data-exchange-detail]")).toBeVisible();
  expect(await overflow(page)).toEqual({ x: 0, y: 0 });
});

test("a request copies as a curl command, and the copy is announced", async ({ page, browserName }) => {
  // Only Chromium lets a test grant itself clipboard reads; Firefox and
  // WebKit ask the person first. There the test checks the announcement.
  const readable = browserName === "chromium";
  if (readable) await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto("/");
  const href = await timeline(page).last().getAttribute("href");
  await page.goto(href!);
  await page.getByRole("button", { name: "Copy as curl" }).first().click();
  await expect(page.locator("#announce")).toHaveText("Copied as curl.");
  if (readable) expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^curl '/);
});

// Last, as it fills the timeline: the search covers the whole log, not only
// the newest exchanges on screen (PERF-07).
test("the search reaches exchanges older than the timeline shows", async ({ page }) => {
  for (let i = 0; i < 100; i++) await refuse(page);
  await page.goto("/");
  await expect(timeline(page)).toHaveCount(100);
  await expect(page.locator('#timeline li[data-result="ok"]')).toHaveCount(0);
  await page.keyboard.press("/");
  await page.keyboard.type("rivera");
  await expect(timeline(page)).toHaveCount(1);
  await expect(timeline(page).first()).toContainText("Dana Rivera");
});

// PERF-05: a first load of the inspector, with a full timeline, is
// interactive within 300 ms: the page parsed and its scripts run.
test("the inspector is interactive within 300 ms of a first load", async ({ page }) => {
  await page.goto("/");
  await expect(timeline(page)).toHaveCount(100);
  const interactive = await page.evaluate(() => {
    const [nav] = performance.getEntriesByType("navigation") as PerformanceNavigationTiming[];
    return nav.domContentLoadedEventEnd;
  });
  expect(interactive).toBeGreaterThan(0);
  expect(interactive).toBeLessThanOrEqual(300);
});

// UI-08: change a claim of a launch and send it again, signed by Greenroom.
// Last, as it adds a launch that the search above would also find.
test("a launch replays with an edited claim, signed by Greenroom", async ({ page }) => {
  const exchanges = await (await page.request.get("/api/exchanges")).json();
  const first = exchanges.find((e: { kind: string }) => e.kind === "LtiResourceLinkRequest");
  expect(first).toBeTruthy();
  await page.goto(`/exchanges/${first.id}`);
  await page.getByText("Replay with edits").click();
  const box = page.getByLabel("ID token claims, as JSON");
  const claims = JSON.parse(await box.inputValue());
  claims.name = "Dana Replayed";
  await box.fill(JSON.stringify(claims, null, 2));
  await page.getByRole("button", { name: "Run headless" }).click();
  await expect(page.locator("main#detail h1")).toContainText(`Replay of ${first.id}`);
  await expect(page).toHaveURL(/\/exchanges\/ex_[0-9a-f]+$/);
  await expect(page.locator("main#detail")).toContainText("changed name");
  // The scan follows the label lookup above without a reload. Playwright
  // 1.65's Firefox (build 1572) crashed on that pairing; 1.66's (build 1586)
  // does not (https://github.com/microsoft/playwright/issues/44135).
  expect(await violations(page)).toEqual([]);
});

// UI-08 in a tab: the browser makes the replay. The replay form's redirect
// once carried the launch on to the tool inside the form's submission, which
// the inspector's form-action 'self' blocked: the tab stayed blank.
test("a launch replays with an edited claim in a new tab", async ({ page, context }) => {
  const exchanges = await (await page.request.get("/api/exchanges")).json();
  const first = exchanges.find(
    (e: { kind: string; title: string }) => e.kind === "LtiResourceLinkRequest" && !e.title.startsWith("Replay"),
  );
  expect(first).toBeTruthy();
  await page.goto(`/exchanges/${first.id}`);
  await page.getByText("Replay with edits").click();
  const box = page.getByLabel("ID token claims, as JSON");
  const claims = JSON.parse(await box.inputValue());
  claims.name = "Dana In A Tab";
  await box.fill(JSON.stringify(claims, null, 2));
  const [tab] = await Promise.all([
    context.waitForEvent("page"),
    page.getByRole("button", { name: "Open in a tab" }).click(),
  ]);
  // The tab reaches the tool's launch URL, past its login.
  await expect(tab).toHaveURL(/^http:\/\/localhost:3000\/launch/);
  const replays = (await (await page.request.get("/api/exchanges")).json()).filter(
    (e: { title: string }) => e.title.startsWith(`Replay of ${first.id}`),
  );
  const replay = await (await page.request.get(`/api/exchanges/${replays[0].id}`)).json();
  const token = replay.steps.find((s: { name: string }) => s.name === "ID token");
  expect(token?.ok).toBe(true);
  expect(token.detail).toContain("changed name");
});

// Run this check, on a check's page: the run stays there, and the page
// follows it to its result.
test("Run this check stays on the check's page and shows its result", async ({ page }) => {
  await page.goto("/tests/CORE-01?tool=strict-tool");
  await page.getByRole("button", { name: "Run this check" }).click();
  await expect(page).toHaveURL(/\/tests\/CORE-01\?tool=strict-tool$/);
  await expect(page.locator("#test-detail")).toContainText("✓ Passed");
  await expect(page.getByRole("button", { name: "Run this check" })).toBeEnabled();
});

// UI-04: the home page's Last exchange card follows the event stream, as
// the timeline does, without a reload.
test("the Last exchange card updates live", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#live")).toHaveText("Live");
  await refuse(page);
  await expect(page.locator("#last-exchange")).toContainText("✗ Failed");
  await expect(page.locator("#last-exchange")).toContainText("Token request");
});
