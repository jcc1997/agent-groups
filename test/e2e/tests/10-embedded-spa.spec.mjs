import { test, expect } from '@playwright/test';
import { go, hubState, openShell } from '../helpers.mjs';

// B8/T1 (Stage 4): the single hub binary serves the embedded SPA itself — no
// Vite dev server involved. Checks index shell, hashed assets, client-side
// deep routes, JSON 404 for unknown API paths, and a real browser session on
// the hub origin (sessionStorage token survives a hard reload of a deep route).
test('T1 embedded SPA served by the hub binary: assets, deep routes and 4 nav entries', async ({ page, request }) => {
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
  for (const deepPath of ['/projects', '/leaders', '/meetings', '/settings/nodes']) {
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
  // four nav routes through the SPA.
  await openShell(page);
  expect(page.url().startsWith(hub.baseURL), 'browser must be on the hub origin, not Vite').toBe(true);
  for (const id of ['leaders', 'meetings', 'projects', 'settings']) {
    await expect(page.getByTestId(`nav-${id}`)).toBeVisible();
  }

  await go(page, '/leaders');
  await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 20_000 });
  await go(page, '/meetings');
  await expect(page.getByTestId('meetings-page')).toBeVisible({ timeout: 20_000 });
  await go(page, '/projects');
  await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
  await go(page, '/settings/nodes');
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('nodes-section')).toBeVisible({ timeout: 20_000 });

  // A hard reload of the deep route keeps the SPA working (token in
  // sessionStorage, server falls back to index.html).
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  expect(page.url()).toContain('/settings/nodes');
});
