import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import istanbul from 'vite-plugin-istanbul'

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    react(),
    // Instrument the bundle only for `make ui-coverage` (VITE_COVERAGE=true).
    // Production builds are left untouched.
    istanbul({
      include: 'src/**/*.{js,jsx}',
      extension: ['.js', '.jsx'],
      requireEnv: true,
      forceBuildInstrument: true,
    }),
  ],
  server: {
    port: 5173,
    proxy: {
      // Proxy API calls to the strangle server during development.
      '/api': 'http://localhost:8080',
    },
  },
  build: {
    outDir: 'dist',
  },
})
