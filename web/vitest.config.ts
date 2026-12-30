import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

// Unit tests run entirely in-process against jsdom: no Hub, browser, or model
// credentials. Vite's `vitest.config.ts` replaces `vite.config.ts` here, so the
// Vue plugin is declared explicitly. Tests live under `web/test` and never
// enter the production bundle (`include` only covers `test/**/*.test.ts`).
//
// Override the timeout budgets per run with VITEST_TEST_TIMEOUT_MS /
// VITEST_HOOK_TIMEOUT_MS (issue #68 T3: one tunable knob instead of editing
// this file when a CI/local machine is loaded).
const testTimeout = Number(process.env.VITEST_TEST_TIMEOUT_MS) || 30_000
const hookTimeout = Number(process.env.VITEST_HOOK_TIMEOUT_MS) || 30_000

export default defineConfig({
  plugins: [vue()],
  test: {
    environment: 'jsdom',
    environmentOptions: {
      jsdom: { url: 'http://localhost/' },
    },
    setupFiles: ['./test/setup.ts'],
    include: ['test/**/*.test.ts'],
    // Vitest defaults to a 5s test timeout and a 10s hook timeout. Under heavy
    // load (e.g. while `go test ./...` saturates the machine) the loaded jsdom
    // specs (board-edit, room-window-scroll) can exceed those defaults, so
    // raise both budgets; assertions are unchanged.
    testTimeout,
    hookTimeout,
    clearMocks: true,
    restoreMocks: true,
    unstubEnvs: true,
    unstubGlobals: true,
  },
})
