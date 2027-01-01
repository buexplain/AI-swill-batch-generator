import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
import tailwindcss from '@tailwindcss/vite'
import path from 'node:path'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { '@': path.resolve(import.meta.dirname, './src') },
  },
  server: {
    port: 5173,
    proxy: {
      // 开发态把 /api/* 代理到 Go 服务端（去掉前缀）；生产态前端由服务端直接托管，无前缀。
      '/api': { target: 'http://127.0.0.1:8080', rewrite: (p) => p.replace(/^\/api/, '') },
      '/ws': { target: 'ws://127.0.0.1:8080', ws: true, rewrite: (p) => p.replace(/^\/ws/, '') },
    },
  },
})
