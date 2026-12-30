import { defineConfig, devices } from '@playwright/test';

// Stage 4 E2E harness: real web build served by Vite dev + real hub binary +
// fake runtime. The hub is started by global-setup.mjs on an E2E-only port
// (default 45995; never `make dev`'s 4517) with a throwaway temp data dir;
// Vite proxies /api/v1 + /events to it.
//
// `E2E_HUB_PORT` overrides the hub port for both global-setup and the Vite
// proxy. `E2E_WEB_PORT` overrides the Playwright web server port; when it is
// omitted the web port is derived from the hub port so two concurrent runs
// that only set distinct E2E_HUB_PORT values also get distinct Vite ports
// (45995 -> 5273, 45990 -> 5268, 45996 -> 5274).
//
// Keep this port block in sync with fixtures/harness-config.mjs. The config
// is loaded as CommonJS by Playwright; importing that ESM helper here would
// cache it as CJS and break ESM named imports from the specs/helpers.
const DEFAULT_HUB_PORT = 45995;
const DEFAULT_WEB_PORT = 5273;
const DEV_HUB_PORT = 4517;
function parsePort(name: string, raw: string | undefined): number | null {
  if (raw === undefined || raw === null || raw.trim() === '') return null;
  const port = Number(raw.trim());
  if (!Number.isInteger(port) || port < 1024 || port > 65535) {
    throw new Error(`${name} must be an integer between 1024 and 65535 (got ${JSON.stringify(raw)})`);
  }
  return port;
}
const hubPort = parsePort('E2E_HUB_PORT', process.env.E2E_HUB_PORT) ?? DEFAULT_HUB_PORT;
if (hubPort === DEV_HUB_PORT) {
  throw new Error(`E2E_HUB_PORT=${DEV_HUB_PORT} is reserved for "make dev"; choose another E2E port`);
}
const webPort = parsePort('E2E_WEB_PORT', process.env.E2E_WEB_PORT) ?? DEFAULT_WEB_PORT + (hubPort - DEFAULT_HUB_PORT);
if (!Number.isInteger(webPort) || webPort < 1024 || webPort > 65535) {
  throw new Error(`derived E2E web port ${webPort} for E2E_HUB_PORT=${hubPort} is out of range; set E2E_WEB_PORT explicitly`);
}
if (webPort === hubPort) {
  throw new Error(`E2E web port equals hub port ${hubPort}; choose distinct E2E_HUB_PORT / E2E_WEB_PORT`);
}

export default defineConfig({
  testDir: './tests',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  // Deliberately NOT fullyParallel: only specs 01/09/11 run on per-test
  // isolated hubs. The remaining specs still share the single suite hub and
  // its serial state, so the default shared path stays one worker/serial.
  // Do not flip this until every shared-state dependency is removed.
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  // Keep traces/screenshots per port so parallel independent runs in the same
  // checkout (45995 vs 45996) do not overwrite each other's artifacts.
  outputDir: `./test-results/${hubPort}-${webPort}`,
  globalSetup: './global-setup.mjs',
  globalTeardown: './global-teardown.mjs',
  use: {
    baseURL: process.env.E2E_WEB_URL || `http://127.0.0.1:${webPort}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    actionTimeout: 30_000,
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
      E2E_HUB_PORT: String(hubPort),
    },
  },
});
