import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";

const embeddedDist = fileURLToPath(
  new URL("../../internal/botchat/server/dist", import.meta.url),
);

export default defineConfig({
  root: ".",
  plugins: [react()],
  build: {
    outDir: embeddedDist,
    emptyOutDir: false,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:5757",
      "/healthz": "http://127.0.0.1:5757",
    },
  },
});
