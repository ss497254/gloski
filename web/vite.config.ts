import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import path from 'path'
import { defineConfig } from 'vite'
import pkg from './package.json'

export default defineConfig({
  define: {
    __APP_VERSION__: JSON.stringify(pkg.version),
  },
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    allowedHosts: true,
    port: 3000,
    proxy: {
      // Host is left as localhost:3000 so it matches the browser's Origin,
      // which the master checks on writes and WebSocket handshakes.
      '/api': {
        target: 'http://localhost:8080',
        ws: true,
      },
    },
  },
  build: {
    cssCodeSplit: false,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('monaco-editor') || id.includes('@monaco-editor')) {
            // Monaco is large and desktop-only; keep it out of the shared
            // vendor chunk so the lazy editor import is the only loader.
            return 'vendor.monaco'
          } else if (id.includes('@codemirror')) {
            return 'vendor.code-editor'
          } else if (id.includes('@xterm')) {
            return 'vendor.xterm'
          } else if (id.includes('@lezer')) {
            return 'vendor.lezer'
          } else if (id.includes('node_modules')) {
            return 'vendor'
          } else if (id.includes('src/features/')) {
            const featureName = id.split('src/features/')[1].split('/')[0] ?? '[fix-me]'
            return 'feature_' + featureName
          }
        },
      },
    },
  },
})
