import { defineConfig } from 'vite';
import { velaRangePatch } from './scripts/vela-range-patch';

export default defineConfig({
  plugins: [velaRangePatch()],
  base: '/qnext/',
  server: {
    fs: { allow: ['.', '../shared'] },
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
        ws: true,
      },
      '/health': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
      },
      '/ready': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    emptyOutDir: true,
  },
});
