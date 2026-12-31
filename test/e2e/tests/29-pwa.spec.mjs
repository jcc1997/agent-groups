import { test, expect } from '@playwright/test';
import { openShell, startIsolatedHub } from '../helpers.mjs';

// PWA in a real browser against one throwaway isolated hub:
// - the manifest and the 192/512 install icons are actually served;
// - the production build registers the service worker and it controls the page;
// - an offline navigation gets the explicit offline fallback (never a fake
//   "online" stale shell);
// - API data is not served from the service-worker cache while offline.
test('PWA: manifest/icons served, worker controls the page, offline navigation falls back and API is not cached', async ({ page, context }) => {
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  try {
    await openShell(page, { hub });

    await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest.webmanifest');
    const manifestResponse = await page.request.get(`${hub.baseURL}/manifest.webmanifest`);
    expect(manifestResponse.status()).toBe(200);
    expect(manifestResponse.headers()['content-type']).toContain('application/manifest+json');
    const manifest = await manifestResponse.json();
    expect(manifest.name).toBe('Agent Groups');
    expect(manifest.short_name).toBe('Agent Groups');
    expect(manifest.display).toBe('standalone');
    expect(manifest.start_url).toBe('/');
    expect(manifest.icons.map((icon) => icon.sizes)).toEqual(expect.arrayContaining(['192x192', '512x512']));
    for (const icon of manifest.icons) {
      const response = await page.request.get(`${hub.baseURL}${icon.src}`);
      expect(response.status(), icon.src).toBe(200);
      expect(response.headers()['content-type'], icon.src).toContain('image/png');
    }

    // Chrome's manifest parser credentials: this is what decides the installed
    // app name. A wrong Content-Type makes Chrome reject the manifest and fall
    // back to the origin (domain) as the app name.
    const cdp = await context.newCDPSession(page);
    try {
      const appManifest = await cdp.send('Page.getAppManifest');
      expect(appManifest.url).toContain('/manifest.webmanifest');
      expect(appManifest.errors).toEqual([]);
      expect(appManifest.data, `CDP data=${JSON.stringify(appManifest.data)}`).toBeTruthy();
      const parsed = JSON.parse(appManifest.data);
      expect(parsed.name).toBe('Agent Groups');
      expect(parsed.short_name).toBe('Agent Groups');
    } finally {
      await cdp.detach();
    }

    // Registration happens only in the built app; wait for the active worker
    // and the controller (clients.claim on activate).
    await expect
      .poll(
        () =>
          page.evaluate(async () => {
            if (!('serviceWorker' in navigator)) return 'unsupported';
            const registration = await Promise.race([
              navigator.serviceWorker.ready,
              new Promise((resolve) => setTimeout(() => resolve(null), 5000)),
            ]);
            if (!registration) return 'timeout';
            return `${Boolean(registration.active)}:${Boolean(navigator.serviceWorker.controller)}`;
          }),
        { timeout: 25_000 },
      )
      .toBe('true:true');

    // Read API data once while online: a wrong cache policy would have
    // something to serve offline. /health is public, so no bearer header is
    // needed here (authenticated requests are never intercepted either).
    expect(await page.evaluate(async () => (await fetch('/api/v1/health')).status)).toBe(200);

    await context.setOffline(true);
    // A never-visited route cannot be satisfied by the browser HTTP cache.
    await page.goto(`${hub.baseURL}/offline-probe`, { waitUntil: 'domcontentloaded' }).catch(() => {});
    const offline = page.getByTestId('offline-page');
    await expect(offline).toBeVisible({ timeout: 15_000 });
    await expect(offline).toContainText('现在连不上本地 Hub');
    await expect(offline).toContainText('不是实时数据');

    // The service worker must not answer API requests from its cache.
    const apiWhileOffline = await page.evaluate(async () => {
      try {
        await fetch('/api/v1/health');
        return 'answered';
      } catch {
        return 'failed';
      }
    });
    expect(apiWhileOffline).toBe('failed');

    await context.setOffline(false);
    await page.goto(`${hub.baseURL}/rooms`, { waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  } finally {
    await iso.stop();
  }
});
