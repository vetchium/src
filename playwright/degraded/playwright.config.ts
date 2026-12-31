import { defineConfig } from "@playwright/test";

// These tests stop containers of the CI stack and change the global directory,
// so nothing may run beside them: one worker, after the API and UI suites.
export default defineConfig({
  testDir: ".",
  globalTeardown: "../lib/global-teardown.ts",
  workers: 1,
  fullyParallel: false,
  forbidOnly: Boolean(process.env.CI),
  // A retry would start from a stack that a failed test left behind.
  retries: 0,
  reporter: "list",
  timeout: 180_000,
  expect: { timeout: 30_000 },
});
