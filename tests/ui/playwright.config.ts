import { defineConfig, devices } from "@playwright/test";

// The inspector in a real browser, against a real Greenroom and a strict LTI
// tool: samples/broken-tool with its flaws off. CI passes the binaries it
// built; locally the config builds and runs them with go run.
const greenroom = process.env.GREENROOM_BIN ?? "go run ../../cmd/greenroom";
const tool = process.env.TOOL_BIN ?? "go run ../../samples/broken-tool";

// One browser per run, chosen with BROWSER: chromium (the default), msedge
// (Microsoft Edge itself, which must be installed), firefox or webkit. The
// tests share one Greenroom and its timeline, so a run of two browsers would
// see each other's exchanges. CI runs each browser in its own job (CMP-02);
// Safari itself has its own tests, in tests/safari.
const engines = {
  chromium: devices["Desktop Chrome"],
  msedge: { ...devices["Desktop Edge"], channel: "msedge" },
  firefox: devices["Desktop Firefox"],
  webkit: devices["Desktop Safari"],
};
const browser = process.env.BROWSER ?? "chromium";
if (!(browser in engines)) {
  throw new Error(`BROWSER is ${browser}; use one of ${Object.keys(engines).join(", ")}.`);
}

export default defineConfig({
  testDir: ".",
  // One Greenroom and one timeline for every test, so they run in order.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  timeout: 30_000,
  expect: { timeout: 10_000 },
  reporter: process.env.CI ? [["list"], ["github"], ["html", { open: "never" }]] : [["list"]],
  use: {
    baseURL: "http://127.0.0.1:7357",
    trace: "retain-on-failure",
  },
  projects: [{ name: browser, use: { ...engines[browser as keyof typeof engines] } }],
  webServer: [
    {
      command: tool,
      url: "http://127.0.0.1:3000/jwks",
      env: {
        FLAWS: "none",
        CLIENT_ID: "strict-tool",
        ADDR: "127.0.0.1:3000",
        GREENROOM_ISSUER: "http://localhost:7357",
        TOOL_URL: "http://localhost:3000",
      },
      timeout: 120_000,
      stdout: "pipe",
    },
    {
      command: `${greenroom} up --scenario greenroom.yaml --addr 127.0.0.1:7357`,
      url: "http://127.0.0.1:7357/healthz",
      timeout: 120_000,
      stdout: "pipe",
    },
  ],
});
