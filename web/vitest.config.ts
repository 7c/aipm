import { defineConfig } from "vitest/config";

// Kept apart from vite.config.ts: Vitest 3 brings its own Vite, and the tests need neither
// the Tailwind nor the React refresh plugin. JSX is compiled by esbuild.
export default defineConfig({
  esbuild: { jsx: "automatic" },
  test: {
    environment: "jsdom",
    environmentOptions: { jsdom: { url: "http://127.0.0.1:7717/" } },
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    css: false,
    restoreMocks: true,
    // Room for the three-second async waits in src/test/setup.ts on a busy machine.
    testTimeout: 15000,
  },
});
