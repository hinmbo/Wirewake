import { defineConfig } from "vite";

// In development the Go server still provides the data. changeOrigin plus the
// Origin rewrite keep its same-origin check satisfied through the proxy.
export default defineConfig({
  server: {
    proxy: {
      "/ws": {
        target: "ws://127.0.0.1:8080",
        ws: true,
        changeOrigin: true,
        rewriteWsOrigin: true,
      },
    },
  },
  // Assets stay as files: the server's CSP does not allow data: fonts.
  build: { chunkSizeWarningLimit: 900, assetsInlineLimit: 0 },
});
