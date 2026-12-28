/* Agent Groups service worker (PWA).
 *
 * Policy:
 * - Only same-origin static GET resources are cached (the app shell's hashed
 *   assets, icons, manifest, the offline page).
 * - API responses are NEVER cached: /api/**, /events (SSE), /mcp, any
 *   non-GET request and any request carrying an Authorization header are left
 *   entirely to the browser/network. Sensitive data must not survive offline.
 * - Navigation is network-first: online always gets the current shell; when the
 *   hub cannot be reached, a clear offline page is returned (never a stale
 *   fake-online shell).
 * - Versioned cache: activate deletes every older `ag-static-*` cache.
 * - Updates are user-driven: this worker never calls skipWaiting on install.
 *   The page prompts, posts {type:'SKIP_WAITING'}, and reloads on
 *   controllerchange. Drafts live in localStorage, so a reload keeps them.
 *
 * Bump CACHE_VERSION when the caching policy changes so browsers detect a new
 * worker byte stream and show the update prompt.
 */
const CACHE_PREFIX = 'ag-static-';
const CACHE_VERSION = `${CACHE_PREFIX}v1`;
const OFFLINE_URL = '/offline.html';

// Small, version-independent shell pieces. Hashed build assets are cached at
// runtime instead (their names are not known here).
const PRECACHE_URLS = [
  OFFLINE_URL,
  '/offline.js',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  '/icons/icon-maskable-512.png',
];

self.addEventListener('install', (event) => {
  event.waitUntil(
    (async () => {
      const cache = await caches.open(CACHE_VERSION);
      // One missing optional file must not block the worker from installing.
      await Promise.allSettled(PRECACHE_URLS.map((url) => cache.add(new Request(url, { cache: 'reload' }))));
    })(),
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const keys = await caches.keys();
      await Promise.all(
        keys
          .filter((key) => key.startsWith(CACHE_PREFIX) && key !== CACHE_VERSION)
          .map((key) => caches.delete(key)),
      );
      await self.clients.claim();
    })(),
  );
});

self.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'SKIP_WAITING') self.skipWaiting();
});

function isPrivateEndpoint(url) {
  return (
    url.pathname.startsWith('/api/') ||
    url.pathname === '/events' ||
    url.pathname.startsWith('/mcp')
  );
}

async function offlineFallback() {
  const cache = await caches.open(CACHE_VERSION);
  const cached = await cache.match(OFFLINE_URL);
  if (cached) return cached;
  return new Response('离线，且没有可用的兜底页。', {
    status: 503,
    headers: { 'Content-Type': 'text/plain; charset=utf-8' },
  });
}

async function handleNavigation(request) {
  try {
    return await fetch(request);
  } catch {
    return offlineFallback();
  }
}

async function handleStatic(request) {
  const cache = await caches.open(CACHE_VERSION);
  const cached = await cache.match(request);
  if (cached) return cached;
  try {
    const response = await fetch(request);
    // Hashed build assets are immutable; the manifest/icons are refreshed by
    // the next CACHE_VERSION bump (activate clears the old cache).
    if (response.ok && !response.redirected && !/no-store|private/i.test(response.headers?.get?.('cache-control') || '')) {
      // A full disk must not turn a successful asset fetch into a 503.
      await cache.put(request, response.clone()).catch(() => {});
    }
    return response;
  } catch {
    return new Response('离线', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
  }
}

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (request.method !== 'GET') return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  // Never intercept private endpoints or authenticated requests.
  if (isPrivateEndpoint(url)) return;
  if (request.headers.get('authorization')) return;

  if (request.mode === 'navigate') {
    event.respondWith(handleNavigation(request));
    return;
  }
  if (url.search || (!url.pathname.startsWith('/assets/') && !PRECACHE_URLS.includes(url.pathname))) return;
  event.respondWith(handleStatic(request));
});
