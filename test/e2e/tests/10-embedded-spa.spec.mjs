import { test, expect } from '@playwright/test';
import { go, hubState, openShell } from '../helpers.mjs';

// B8/T1 (Stage 4): the single hub binary serves the embedded SPA itself — no
// Vite dev server involved. Checks index shell, hashed assets, client-side
// deep routes, JSON 404 for unknown API paths, and a real browser session on
// the hub origin (localStorage token survives a hard reload and new tabs).
test('T1 embedded SPA served by the hub binary: assets, deep routes and 3 nav entries', async ({ page, request }) => {
  const hub = hubState();

  const home = await request.get(`${hub.baseURL}/`);
  expect(home.status()).toBe(200);
  expect(home.headers()['content-type']).toContain('text/html');
  const html = await home.text();
  expect(html).toContain('id="app"');
  expect(html).not.toContain('web build not embedded');
  // Real production build, not a Vite dev page.
  expect(html).not.toContain('@vite/client');
  expect(html).not.toContain('/src/main.ts');

  // Hashed bundle + stylesheet must be embedded too.
  const scriptMatch = html.match(/assets\/[^"']+\.js/);
  expect(scriptMatch, 'index.html must reference a built JS asset').not.toBeNull();
  const asset = await request.get(`${hub.baseURL}/${scriptMatch[0]}`);
  expect(asset.status()).toBe(200);
  expect(asset.headers()['content-type']).toContain('javascript');
  const cssMatch = html.match(/assets\/[^"']+\.css/);
  expect(cssMatch, 'index.html must reference a built CSS asset').not.toBeNull();
  const css = await request.get(`${hub.baseURL}/${cssMatch[0]}`);
  expect(css.status()).toBe(200);
  expect(css.headers()['content-type']).toContain('text/css');

  // SPA fallback for client-side routes; unknown API paths stay JSON 404.
  for (const deepPath of ['/projects', '/rooms', '/settings/nodes']) {
    const deep = await request.get(`${hub.baseURL}${deepPath}`);
    expect(deep.status(), `${deepPath} SPA fallback`).toBe(200);
    const body = await deep.text();
    expect(body).toContain('id="app"');
    expect(body).toContain('assets/');
  }
  const missingApi = await request.get(`${hub.baseURL}/api/v1/definitely-not-real`);
  expect(missingApi.status()).toBe(404);
  expect(missingApi.headers()['content-type']).toContain('application/json');

  // Real browser on the hub origin: token via URL → shell, then navigate all
  // three current nav routes through the SPA.
  await openShell(page);
  expect(page.url().startsWith(hub.baseURL), 'browser must be on the hub origin, not Vite').toBe(true);
  for (const id of ['leaders', 'projects', 'settings']) {
    await expect(page.getByTestId(`nav-${id}`)).toBeVisible();
  }

  await go(page, '/rooms');
  await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 20_000 });
  // Removed old address: shows the not-found page inside the shell.
  await go(page, '/meetings');
  await expect(page.getByTestId('not-found-page')).toBeVisible({ timeout: 20_000 });
  await go(page, '/projects');
  await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
  await go(page, '/settings/nodes');
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('nodes-section')).toBeVisible({ timeout: 20_000 });

  // A hard reload of the deep route keeps the SPA working (token in
  // localStorage, server falls back to index.html).
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  expect(page.url()).toContain('/settings/nodes');
});

// A boss opening the hub in a second tab (or after a browser restart) must not
// be sent back to the token gate: the token lives in localStorage, while
// sessionStorage is per-tab and would look like a lost/rotated boss token.
test('T1b boss login survives a new tab without re-entering the token', async ({ page, context }) => {
  const hub = hubState();
  await openShell(page);
  const second = await context.newPage();
  await second.goto(`${hub.baseURL}/rooms`, { waitUntil: 'domcontentloaded' });
  await expect(second.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  await expect(second.getByTestId('access-gate')).toHaveCount(0);
  expect(second.url()).not.toMatch(/[?&]token=/);
  await second.reload({ waitUntil: 'domcontentloaded' });
  await expect(second.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  await second.close();
});

// A page load that lands while the hub is restarting (deploy) must retry
// /meta instead of dropping a valid stored token to the AccessGate.
test('T1c transient meta failure at boot retries instead of showing the token gate', async ({ page }) => {
  await openShell(page);
  let aborted = 0;
  await page.route('**/api/v1/meta', async (route) => {
    if (aborted < 2) {
      aborted += 1;
      await route.abort('failed');
      return;
    }
    await route.continue();
  });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('access-gate')).toHaveCount(0);
  expect(aborted).toBe(2);
  await page.unroute('**/api/v1/meta');
});
