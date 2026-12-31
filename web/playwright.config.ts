import { randomUUID } from "node:crypto";
process.env.VPS_TEST_ID ??= randomUUID();
import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./tests",
  use: { baseURL: "http://127.0.0.1:8080", browserName: "chromium" },
  webServer: {
    command: "node tests/server.mjs",
    url: "http://127.0.0.1:8080/login/",
    gracefulShutdown: { signal: "SIGTERM", timeout: 8000 },
    reuseExistingServer: false,
  },
});
