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
    clearMocks: true,
    restoreMocks: true,
    unstubEnvs: true,
    unstubGlobals: true,
  },
})
