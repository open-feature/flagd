import { defineConfig } from 'vite'

// builds the homepage rollout demo as a single module
export default defineConfig({
  build: {
    outDir: 'dist-home',
    rollupOptions: {
      input: 'src/home.ts',
      preserveEntrySignatures: false,
      output: { entryFileNames: 'home.js' },
    },
  },
})
