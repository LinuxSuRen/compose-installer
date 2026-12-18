import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Dev server proxies /api to the local Go service; the build output is
// embedded into the Go binary (web/dist).
export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8765'
    }
  },
  build: {
    outDir: 'dist',
    // Keep the tracked web/dist/.keep placeholder. go:embed needs at least one
    // file on a clean checkout, while a release build must leave the git tree
    // clean (generated index.html/static are gitignored) or goreleaser aborts
    // with "git is in a dirty state". Generated output is cleaned explicitly
    // by the Makefile/release workflow before building.
    emptyOutDir: false,
    // Avoid repo-wide ignore rules that sometimes match "assets", so the
    // embedded dist stays complete.
    assetsDir: 'static'
  }
})
