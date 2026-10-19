import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      // The Go backend (backend/cmd) listens on :8080 by default.
      '/api': process.env.EDEN_API ?? 'http://localhost:8080',
    },
  },
})
