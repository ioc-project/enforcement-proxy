import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': new URL('./src', import.meta.url).pathname } },
  server: { proxy: { '/api': 'http://localhost:18090', '/audit': 'http://localhost:18090', '/stats': 'http://localhost:18090' } },
  test: {
    environment: 'jsdom',
    setupFiles: './src/test/setup.ts',
  },
})
