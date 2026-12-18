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

## Conventions

- Add tests as `test/<area>/*.test.ts` (the config includes `test/**/*.test.ts`).
- Exercise the real Pinia store/component; stub only the boundary (for example
  `vi.stubGlobal('fetch', fetchMock)` in `meta-store.test.ts`). Do not mock the
  store under test; stores created after setup use the fresh Pinia.
- Mounted components are unmounted automatically after each test. Query
  Teleport targets (for example `ToastHost`) from `document.body`.
- `pnpm typecheck` is the existing `vue-tsc` check over `src/**`; test files are
  transpiled by Vitest and are not part of that command's tsconfig include.
