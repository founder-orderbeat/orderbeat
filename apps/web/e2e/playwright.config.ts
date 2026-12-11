import { defineConfig, devices } from "@playwright/test";

// Browser tests for the web app. Run through ../../scripts/e2e.sh --browser,
// which starts a throwaway API and this app and sets E2E_WEB_URL / E2E_API_URL.
export default defineConfig({
  testDir: ".",
  timeout: 60_000,
  retries: 0,
  workers: 1,
  forbidOnly: !!process.env.CI,
  globalSetup: "./global-setup.ts",
  reporter: [["list"], ["html", { outputFolder: "../../../.verify/playwright", open: "never" }]],
  use: {
    baseURL: process.env.E2E_WEB_URL || "http://127.0.0.1:3100",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "phone", use: { ...devices["Pixel 7"] } },
  ],
});
