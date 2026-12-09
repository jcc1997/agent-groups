import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Local dev default is the hub on 4517. The Playwright E2E harness can point the
// proxy at its throwaway hub by exporting E2E_HUB_PORT (or AG_HUB_ORIGIN).
const HUB = process.env.AG_HUB_ORIGIN ?? `http://127.0.0.1:${process.env.E2E_HUB_PORT ?? '4517'}`

// Dev server proxies the boss API (including the SSE stream under /api/v1/events)
// to the local hub. The production build is served by the hub itself (go:embed).
// Port + strictPort are fixed so the Playwright E2E harness (D6 §5.2) can rely
// on a single dev URL.
export default defineConfig({
  plugins: [vue()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/api/v1': { target: HUB, changeOrigin: true },
      '/events': { target: HUB, changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
})
