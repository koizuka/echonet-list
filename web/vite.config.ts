import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'
import path from 'path'

// https://vite.dev/config/
const wsUrl = loadEnv('development', process.cwd()).VITE_WS_URL || 'wss://localhost:8080/ws'

export default defineConfig({
  plugins: [react()],
  build: {
    outDir: 'bundle',
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: 'react',
              test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
              priority: 20,
            },
            {
              // @dnd-kit is only used by the lazy-loaded LocationSettingsDialog,
              // so leave it out of the eagerly loaded vendor chunk.
              name: 'vendor',
              test: /node_modules[\\/](?!@dnd-kit[\\/])/,
              priority: 10,
            },
          ],
        },
      },
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
    },
  },
  server: {
    port: 3000,
    proxy: {
      '/api/weather': {
        target: new URL(wsUrl.replace(/^ws/, 'http')).origin,
        changeOrigin: true,
        secure: false,
      },
    },
    host: true,
    https: {
      key: '../certs/localhost+2-key.pem',
      cert: '../certs/localhost+2.pem'
    }
  },
  define: {
    'import.meta.env.BUILD_DATE': JSON.stringify(new Date().toISOString()),
  },
})