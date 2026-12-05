import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// In development the Go server runs on :8081 and Vite proxies /api to it.
const backend = process.env.BEACONCAL_BACKEND ?? "http://localhost:8081";

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { "/api": { target: backend, changeOrigin: false } },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
  },
});
