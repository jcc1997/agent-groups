import { defineConfig, devices } from '@playwright/test';

// Stage 4 E2E harness: real web build served by Vite dev + real hub binary +
// fake runtime. The hub is started by global-setup.mjs on an E2E-only port
// (default 45995; never `make dev`'s 4517) with a throwaway temp data dir;
// Vite proxies /api/v1 + /events to it.
//
// `E2E_HUB_PORT` overrides the hub port for both global-setup and the Vite
// proxy; `E2E_WEB_PORT` overrides the Playwright web server port.
const hubPort = process.env.E2E_HUB_PORT || '45995';
const webPort = process.env.E2E_WEB_PORT || '5273';

export default defineConfig({
  testDir: './tests',
  timeout: 120_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  // Keep traces/screenshots per port so parallel independent runs in the same
  // checkout (45995 vs 45996) do not overwrite each other's artifacts.
  outputDir: `./test-results/${hubPort}`,
  globalSetup: './global-setup.mjs',
  globalTeardown: './global-teardown.mjs',
  use: {
    baseURL: process.env.E2E_WEB_URL || `http://127.0.0.1:${webPort}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } },
    },
  ],
  webServer: {
    command: `cd ../../web && pnpm dev --port ${webPort}`,
    url: `http://127.0.0.1:${webPort}`,
    reuseExistingServer: false,
    timeout: 120_000,
    env: {
      ...process.env,
      AG_HUB_ORIGIN: `http://127.0.0.1:${hubPort}`,
      E2E_HUB_PORT: hubPort,
    },
  },
});
