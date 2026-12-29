import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

// Unit tests run entirely in-process against jsdom: no Hub, browser, or model
// credentials. Vite's `vitest.config.ts` replaces `vite.config.ts` here, so the
// Vue plugin is declared explicitly. Tests live under `web/test` and never
// enter the production bundle (`include` only covers `test/**/*.test.ts`).
export default defineConfig({
  plugins: [vue()],
  test: {
    environment: 'jsdom',
    environmentOptions: {
      jsdom: { url: 'http://localhost/' },
    },
    setupFiles: ['./test/setup.ts'],
    include: ['test/**/*.test.ts'],
    // Loaded jsdom specs (board-edit, room-window-scroll) can exceed Vitest's
    // 5s default while `go test ./...` saturates the machine; a larger budget
    // keeps them from flaking under load without weakening any assertion.
    testTimeout: 30000,
    clearMocks: true,
    restoreMocks: true,
    unstubEnvs: true,
    unstubGlobals: true,
  },
})
