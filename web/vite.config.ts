import path from 'path'
import { createRequire } from 'module'
import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const src = (...segments: string[]) => path.resolve(process.cwd(), 'src', ...segments)
const pkg = createRequire(import.meta.url)('./package.json') as { version: string }

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "")

  return {
    plugins: [react(), tailwindcss()],
    define: {
      __APP_VERSION__: JSON.stringify(pkg.version),
    },
    // The sutra binary serves the built console at /sutra-con/ (internal/ui.BasePath),
    // and the API at /sutra-con/api/v1 on the same origin. Keep both in sync.
    base: "/sutra-con/",
    build: {
      outDir: "dist",
      rollupOptions: {
        output: {
          // Split rarely-changing vendor code into its own long-cache chunk,
          // separate from app code which changes on every deploy.
          manualChunks: {
            "react-vendor": ["react", "react-dom", "react-router-dom"],
            "query-vendor": ["@tanstack/react-query"],
            "form-vendor": ["react-hook-form", "@hookform/resolvers", "zod"],
          },
        },
      },
    },
    resolve: {
      alias: {
        '@': src(),
        '@app': src('app'),
        '@components': src('components'),
        '@feature': src('feature'),
        '@hooks': src('hooks'),
        '@pages': src('pages'),
        '@services': src('services'),
        '@store': src('store'),
        '@styles': src('styles'),
        '@utils': src('utils'),
        '@constants': src('constants'),
        '@types': src('types'),
      },
    },
    server: {
      // Dev: forward API calls to the Sutra server started by `make dev` (no rewrite;
      // the server answers /sutra-con/api/... too).
      proxy: {
        "/sutra-con/api": {
          target: env.SUTRA_API_ORIGIN || "http://localhost:7233",
          changeOrigin: false,
        },
      },
      host: "0.0.0.0",
      port: 5174,
      strictPort: false,
      allowedHosts: ["localhost"],
      headers: {
        'X-Content-Type-Options': 'nosniff',
        'X-Frame-Options': 'DENY',
        'Referrer-Policy': 'strict-origin-when-cross-origin',
      },
    },
  }
})
