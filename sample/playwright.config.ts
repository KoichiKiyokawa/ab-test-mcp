import { defineConfig } from "@playwright/test";

const baseURL = "http://127.0.0.1:43173";

export default defineConfig({
  testDir: "./e2e",
  webServer: {
    command: "pnpm preview --host 127.0.0.1 --port 43173 --strictPort",
    url: baseURL,
  },
  use: {
    baseURL,
    browserName: "chromium",
    locale: "ja-JP",
    timezoneId: "Asia/Tokyo",
    video: "on",
    launchOptions: { slowMo: 350 },
  },
});
