// Config for the recorded walkthroughs.
//
//   npx playwright test --config scripts/walkthrough/playwright.config.js --headed
//
// Without it Playwright reports "No tests found", because the default test directory is not this one.
//
// These are recordings, slow on purpose (`slowMo`, and pauses where a person would read), so the timeout is five
// minutes and not the default 30 seconds.
require("../lib/no-logon-probe.js")
const { defineConfig } = require("@playwright/test")

// The pace, in milliseconds between actions. The only knob worth turning.
const SLOW = Number(process.env.ATRIUM_SLOW || 600)

module.exports = defineConfig({
  testDir: __dirname,
  // One at a time and in order. These drive one board, one provider row and the same directory `D:/zztest`.
  workers: 1,
  fullyParallel: false,
  // A retry would re-record over a perfectly good failure, and the failure is
  // the thing worth watching.
  retries: 0,
  timeout: 5 * 60 * 1000,
  outputDir: "../../test-results",
  reporter: [["list"]],
  use: {
    baseURL: process.env.ATRIUM_BOARD || "http://localhost:7778",
    launchOptions: { slowMo: SLOW },
    video: "on",
    screenshot: "only-on-failure",
    viewport: { width: 1600, height: 1000 },
    // A recording nobody can read is a recording nobody watches.
    deviceScaleFactor: 2,
  },
})
