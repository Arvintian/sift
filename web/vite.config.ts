import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Dev server proxies API calls to a locally running sift server.
export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8081', changeOrigin: true },
      '/health': { target: 'http://127.0.0.1:8081', changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
})