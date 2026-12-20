import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const outDir = resolve(import.meta.dirname, "../../server/dist");

// Builds directly into server/dist for go:embed. In `pnpm dev` the Go server on
// :3000 proxies here, so HMR connects back through :3000.
export default defineConfig({
  base: "/",
  plugins: [
    react(),
    tailwindcss(),
    {
      name: "keep-embed-dir",
      closeBundle() {
        writeFileSync(resolve(outDir, ".gitkeep"), "");
      },
    },
  ],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  build: { outDir, emptyOutDir: true },
  server: { hmr: { clientPort: 3000 } },
});
