import { test, expect } from '@playwright/test';
import { hubState } from '../helpers.mjs';

// B8/T1: verify the single binary serves the embedded SPA itself (no Vite dev
// server): index shell, hashed assets, client-side deep routes, API 404 JSON.
test('T1 embedded SPA served by the hub binary', async ({ page, request }) => {
  const hub = hubState();

  const home = await request.get(`${hub.baseURL}/`);
  expect(home.status()).toBe(200);
  expect(home.headers()['content-type']).toContain('text/html');
  const html = await home.text();
  expect(html).toContain('id="app"');
  expect(html).not.toContain('web build not embedded');

  // hashed bundle assets must be embedded too
  const assetMatch = html.match(/assets\/[^"']+\.js/);
  expect(assetMatch, 'index.html must reference a built JS asset').not.toBeNull();
  const asset = await request.get(`${hub.baseURL}/${assetMatch[0]}`);
  expect(asset.status()).toBe(200);

  // SPA fallback for client-side routes + static deep asset path
  const deep = await request.get(`${hub.baseURL}/projects`);
  expect(deep.status()).toBe(200);
  expect(await deep.text()).toContain('id="app"');
  const missingApi = await request.get(`${hub.baseURL}/api/v1/definitely-not-real`);
  expect(missingApi.status()).toBe(404);
  expect(missingApi.headers()['content-type']).toContain('application/json');

  // Real browser: load from the hub origin (not Vite), token via URL, then a
  // hard reload of a deep route keeps the SPA working (sessionStorage token).
  await page.goto(`${hub.baseURL}/?token=${hub.token}`);
  await expect(page.getByTestId('app-root')).toBeVisible();
  await page.goto(`${hub.baseURL}/settings`);
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
});
