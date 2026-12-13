import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// "npm run dev" serves the UI on :5173 and forwards /api to a local
// cartograph-server, so you can edit the UI while real data flows in.
export default defineConfig({
  plugins: [react()],
  base: "./",
  build: { outDir: "dist", emptyOutDir: true },
  server: { proxy: { "/api": "http://127.0.0.1:8080" } },
});
