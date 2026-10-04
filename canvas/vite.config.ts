import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  // The e2e runner points this at a throwaway dir; unset, Vite uses node_modules/.vite.
  cacheDir: process.env.PREFLIGHT_VITE_CACHE_DIR,
})
