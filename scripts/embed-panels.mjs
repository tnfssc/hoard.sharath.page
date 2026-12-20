// Copies apps/console/dist into server/internal/sysapps/dist/console for go:embed.
import { cpSync, existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const src = join(root, "apps/console/dist");
const dest = join(root, "server/internal/sysapps/dist/console");

if (!existsSync(join(src, "index.html"))) {
  throw new Error("apps/console/dist/index.html missing: run pnpm build first");
}
mkdirSync(dest, { recursive: true });
for (const entry of readdirSync(dest)) {
  if (entry !== ".gitkeep") rmSync(join(dest, entry), { recursive: true, force: true });
}
cpSync(src, dest, { recursive: true });
writeFileSync(join(dest, ".gitkeep"), "");
process.stdout.write("embedded apps/console/dist -> server/internal/sysapps/dist/console\n");
