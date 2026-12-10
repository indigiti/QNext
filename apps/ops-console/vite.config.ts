import { defineConfig } from 'vite';

export default defineConfig({
  base: '/qnext/admin/',
  server: {
    fs: { allow: ['.', '../shared'] },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    emptyOutDir: true,
  },
});
