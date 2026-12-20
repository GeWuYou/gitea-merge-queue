import path from 'node:path'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    manifest: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          const normalized = id.replaceAll('\\', '/')
          if (!normalized.includes('/node_modules/')) return undefined
          if (normalized.includes('/node_modules/zrender/')) return 'vendor-zrender'
          if (normalized.includes('/node_modules/echarts/')) return 'vendor-echarts'
          if (normalized.includes('/node_modules/three/')) return 'vendor-three'
          if (normalized.includes('/node_modules/@radix-ui/')) return 'vendor-radix'
          if (normalized.includes('/node_modules/@tanstack/')) return 'vendor-query'
          if (normalized.includes('/node_modules/react-router')) return 'vendor-router'
          if (
            normalized.includes('/node_modules/react/') ||
            normalized.includes('/node_modules/react-dom/') ||
            normalized.includes('/node_modules/scheduler/')
          ) {
            return 'vendor-react'
          }
          return undefined
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8090',
      '/webhook': 'http://127.0.0.1:8090',
    },
  },
  test: {
    environment: 'happy-dom',
    setupFiles: ['./src/test/setup.ts'],
    css: {
      include: [/tokens\.css$/],
    },
  },
})
