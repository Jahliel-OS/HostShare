import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

function fromRoot(relPath: string): string {
  const pathname = new URL(relPath, import.meta.url).pathname;
  return decodeURIComponent(pathname.replace(/^\/([A-Za-z]:)/, '$1'));
}

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': fromRoot('./src'),
    },
  },
  server: {
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
        ws: true,
      },
      '/admin/api': {
        target: 'http://127.0.0.1:8081',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      input: {
        client: fromRoot('./index.html'),
        admin: fromRoot('./admin.html'),
      },
    },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.ts'],
  },
});
