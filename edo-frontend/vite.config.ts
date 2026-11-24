import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// In development the API is proxied, so the browser sees one origin — the same as in
// production, where the backend serves the built frontend. The session cookie needs that.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': path.resolve(import.meta.dirname, './src') } },
  server: {
    port: 5173,
    proxy: { '/api': { target: process.env.EDO_API ?? 'http://localhost:8080', changeOrigin: false } },
  },
})
