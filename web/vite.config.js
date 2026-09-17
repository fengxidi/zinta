import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

// 构建产物直接输出到 Go embed 目录(internal/hubui/static),源码即单一事实源。
// dev 模式: npm run dev(5173 端口,/api 代理到本地 hub)。
export default defineConfig({
  plugins: [vue()],
  base: '/ui/',
  build: {
    outDir: fileURLToPath(new URL('../internal/hubui/static', import.meta.url)),
    emptyOutDir: true,
    target: 'es2020',
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:7788',
    },
  },
})
