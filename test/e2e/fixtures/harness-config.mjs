// Port resolution shared by playwright.config.ts, global setup/teardown and
// the helpers. The shared suite hub and its Vite dev server are E2E-only
// processes; neither may collide with `make dev` (hub 4517) or with another
// concurrent Playwright invocation.
//
// `E2E_HUB_PORT` selects the shared suite hub port (default 45995).
// `E2E_WEB_PORT` selects the Vite port; when omitted it is derived from the
// hub port so two runs that only set distinct hub ports still get distinct
// web ports (5273 for the default 45995, 5268 for make e2e's 45990, ...).
export const DEFAULT_HUB_PORT = 45995;
export const DEFAULT_WEB_PORT = 5273;
export const DEV_HUB_PORT = 4517;

function parsePort(name, raw) {
  if (raw === undefined || raw === null || String(raw).trim() === '') return null;
  const port = Number(String(raw).trim());
  if (!Number.isInteger(port) || port < 1024 || port > 65535) {
    throw new Error(`${name} must be an integer between 1024 and 65535 (got ${JSON.stringify(raw)})`);
  }
  return port;
}

export function resolveHubPort(env = process.env) {
  const hubPort = parsePort('E2E_HUB_PORT', env.E2E_HUB_PORT) ?? DEFAULT_HUB_PORT;
  if (hubPort === DEV_HUB_PORT) {
    throw new Error(`E2E_HUB_PORT=${DEV_HUB_PORT} is reserved for "make dev"; choose another E2E port`);
  }
  return hubPort;
}

export function resolveWebPort(hubPort, env = process.env) {
  const explicit = parsePort('E2E_WEB_PORT', env.E2E_WEB_PORT);
  const webPort = explicit ?? DEFAULT_WEB_PORT + (hubPort - DEFAULT_HUB_PORT);
  if (!Number.isInteger(webPort) || webPort < 1024 || webPort > 65535) {
    throw new Error(
      `derived E2E web port ${webPort} for E2E_HUB_PORT=${hubPort} is out of range; set E2E_WEB_PORT explicitly`,
    );
  }
  if (webPort === hubPort) {
    throw new Error(`E2E web port equals hub port ${hubPort}; choose distinct E2E_HUB_PORT / E2E_WEB_PORT`);
  }
  return webPort;
}

export function resolveHarnessPorts(env = process.env) {
  const hubPort = resolveHubPort(env);
  return { hubPort, webPort: resolveWebPort(hubPort, env) };
}
