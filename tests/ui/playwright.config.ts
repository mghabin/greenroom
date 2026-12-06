import { defineConfig, devices } from "@playwright/test";

// The inspector in Chromium, against a real Greenroom and a strict LTI tool:
// samples/broken-tool with its flaws off. CI passes the binaries it built;
// locally the config builds and runs them with go run.
const greenroom = process.env.GREENROOM_BIN ?? "go run ../../cmd/greenroom";
const tool = process.env.TOOL_BIN ?? "go run ../../samples/broken-tool";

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
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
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
