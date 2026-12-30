# Frontend unit tests

W1 test base for the Vue 3 SPA. Vitest runs in-process with jsdom: no Hub, no
browser, no model credentials and no real network.

```bash
cd web
pnpm install --frozen-lockfile
pnpm test:unit
pnpm typecheck
```

- `vitest.config.ts` — jsdom environment, Vue SFC plugin, `test/**/*.test.ts`.
- `test/setup.ts` — per-test isolation: a fresh Pinia, Vue Test Utils
  auto-unmount, cleared DOM/theme/storage, restored timers/mocks/globals, and a
  `fetch` guard that fails if a test forgets to stub the network boundary.
- `test/smoke/*` — real-store tests and real component-interaction tests.

## Layers: jsdom vs browser

- **Vitest + jsdom** proves component/logic behaviour: stores, selectors,
  conditional rendering, ARIA/testid, keyboard interaction, empty states.
  It cannot prove pixels, scroll metrics, wrapping, or a real Service Worker.
- **Playwright** (`test/e2e`) proves the real-browser layer: routing, SSE,
  scroll/overflow/viewport, offline/PWA, request interception, fake-runtime flows.
- **preview toolchain** (`test/preview/preview_test.sh`) only covers
  `deploy/preview/preview.sh`; it should run when `deploy/preview/**` changes.
- Timeouts are tunable without editing files: `VITEST_TEST_TIMEOUT_MS` /
  `VITEST_HOOK_TIMEOUT_MS` (Vitest), `E2E_UI_WAIT_MS` / `E2E_HARNESS_EXIT_MS` (e2e).
- Full layering + the 15 overlap-candidate decisions and file-level migration
  list: [docs/engineering/frontend-test-strategy.md](../../docs/engineering/frontend-test-strategy.md).

## Conventions

- Add tests as `test/<area>/*.test.ts` (the config includes `test/**/*.test.ts`).
- Exercise the real Pinia store/component; stub only the boundary (for example
  `vi.stubGlobal('fetch', fetchMock)` in `meta-store.test.ts`). Do not mock the
  store under test; stores created after setup use the fresh Pinia.
- Mounted components are unmounted automatically after each test. Query
  Teleport targets (for example `ToastHost`) from `document.body`.
- `pnpm typecheck` is the existing `vue-tsc` check over `src/**`; test files are
  transpiled by Vitest and are not part of that command's tsconfig include.
