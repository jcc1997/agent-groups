import { defineConfig, devices } from '@playwright/test';

// Stage 4 E2E harness (D6 §5.2): real web build + real hub + fake runtime.
// The hub is started by global-setup.mjs; the frontend runs on Vite dev/preview
// server with /api/v1 + /events proxied to the hub.
export default defineConfig({
  testDir: './tests',
  timeout: 90_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  globalSetup: './global-setup.mjs',
  globalTeardown: './global-teardown.mjs',
  use: {
    baseURL: process.env.E2E_WEB_URL || 'http://127.0.0.1:5273',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
  webServer: {
    command: 'cd ../../web && pnpm dev --port 5273',
    url: 'http://127.0.0.1:5273',
    reuseExistingServer: false,
    timeout: 120_000,
    env: {
      ...process.env,
      AG_HUB_ORIGIN: `http://127.0.0.1:${process.env.E2E_HUB_PORT || 45990}`,
    },
  },
});
