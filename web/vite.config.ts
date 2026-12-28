import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The Go server guards requests by Host and Origin. In dev the proxy presents itself as the
// server's own origin, so the guard sees the same thing as when the server serves the UI.
const target = process.env.AIPM_URL ?? "http://127.0.0.1:7717";

export default defineConfig({
  base: "/",
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target, changeOrigin: true, headers: { origin: target } },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    // Two pages: the board, and the vault's own one, which aipm vault serve shows.
    rollupOptions: { input: { index: "index.html", vault: "vault.html" } },
  },
});
