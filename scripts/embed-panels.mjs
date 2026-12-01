// Copies the built panels (apps/<name>/dist) into the Go embed dir so
// `go build` bakes them into the hoard binary as system apps.
import { cpSync, existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const target = join(root, "server/internal/sysapps/dist");

for (const name of ["console", "admin"]) {
  const src = join(root, "apps", name, "dist");
  if (!existsSync(join(src, "index.html"))) {
    throw new Error(`apps/${name}/dist/index.html missing: build the panel first (pnpm build)`);
  }
  const dest = join(target, name);
  mkdirSync(dest, { recursive: true });
  for (const entry of readdirSync(dest)) {
    if (entry !== ".gitkeep") rmSync(join(dest, entry), { recursive: true, force: true });
  }
  cpSync(src, dest, { recursive: true });
  writeFileSync(join(dest, ".gitkeep"), "");
  process.stdout.write(`embedded apps/${name}/dist -> server/internal/sysapps/dist/${name}\n`);
}
