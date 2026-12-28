import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import tailwind from '@tailwindcss/vite'

export default defineConfig({
  root: 'web',
  publicDir: false,
  plugins: [svelte(), tailwind()],
  build: {
    target: 'es2022',
    assetsInlineLimit: 0,
    reportCompressedSize: true,
    // PDF.js is a separate, on-demand document viewer.
    chunkSizeWarningLimit: 500,
  },
})
