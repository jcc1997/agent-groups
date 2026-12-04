import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Vue 3.6 RC 的 Vapor 编译默认开启；用 AG_VAPOR=0 可一键回退到标准渲染。
// 回退时 main.ts 会走 createApp，插件也不会强制 SFC 进 Vapor 模式。
const vapor = process.env.AG_VAPOR !== '0'

export default defineConfig({
  root: new URL('.', import.meta.url).pathname,
  // 相对资源路径，让 web/dist 可以被任意静态服务器直接打开。
  base: './',
  plugins: [vue({ features: { vapor } })],
  define: { __AG_VAPOR__: JSON.stringify(vapor) },
  build: { outDir: 'dist', emptyOutDir: true },
  server: {
    port: 4518,
    proxy: { '/api': 'http://127.0.0.1:4517' },
  },
})
