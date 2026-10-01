import { defineConfig, devices } from "@playwright/test";

const macChromeExecutable =
  process.platform === "darwin"
    ? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
    : undefined;

export default defineConfig({
  testDir: "./e2e",
  timeout: 30_000,
  expect: { timeout: 5_000 },
  reporter: [["list"]],
  use: { baseURL: "http://127.0.0.1:5175", trace: "on-first-retry" },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        launchOptions: macChromeExecutable
          ? { executablePath: macChromeExecutable }
          : undefined,
      },
    },
  ],
  webServer: {
    command: "yarn dev --host 127.0.0.1 --port 5175",
    url: "http://127.0.0.1:5175",
    reuseExistingServer: !process.env.CI,
    timeout: 30_000,
  },
});
