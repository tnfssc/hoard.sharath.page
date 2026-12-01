// hoard's one path scrubber. Host paths never reach visitors or function
// logs: the main service (boot and worker errors), the shim (uncaught
// exceptions) and the event worker (console lines) all pass text through
// scrub. Go copies this file next to each entry too, so user workers import it
// as ./scrub.js; the services import it as ../scrub.js.

// VFS is where the runtime mounts a worker's modules while it runs; a module
// at <apps root>/<app>/x is evaluated as file://<VFS><app>/x (see
// internal/edge vfsRoot).
export const VFS = "/var/tmp/sb-compile-edge-runtime/";

// vfsDeployDir is deployment <deploy> of app <app> as the worker sees it.
export const vfsDeployDir = (app, deploy) => VFS + app + "/deploys/" + deploy;

const escapeRe = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const PATH_TAIL = "[^\\s\"'`)]*";

// scrub rewrites text for the app: files under deployDirs (the deployment, in
// host and VFS form) become deployment-relative, imports refused by the import
// map (Go writes it next to the entry; see internal/edge) say so, and any
// other path under hideDirs, or any other file: URL, is hidden.
export function scrub(msg, deployDirs, hideDirs) {
  msg = String(msg).replace(
    /Unsupported scheme "hoard-denied" for module "hoard-denied:[^"]*"\.?(?:\s*Supported schemes:(?:\s*- "[^"]*")*)?/g,
    "Import refused: a function can only import files inside its own deployment.",
  );
  msg = msg.replace(/hoard-denied:[^\s"'`)]*/g, "(outside this deployment)");
  for (const dir of deployDirs) {
    if (!dir) continue;
    const enc = new URL("file://" + dir + "/").href;
    msg = msg.replaceAll(enc, "").replaceAll("file://" + dir + "/", "").replaceAll(dir + "/", "");
  }
  for (const dir of [...hideDirs, VFS]) {
    if (!dir) continue;
    const enc = new URL("file://" + dir).href;
    for (const d of new Set([enc, "file://" + dir, dir])) {
      msg = msg.replace(new RegExp(escapeRe(d) + PATH_TAIL, "g"), "(server path)");
    }
  }
  return msg.replace(/file:\/\/\/[^\s"'`)]*/g, "(server path)");
}

// dataDirs reads DATA_DIR (as given and symlink-resolved) from the env Go
// sets on the runtime process. User workers can't read it and don't need it:
// they only see VFS paths.
export function dataDirs() {
  try {
    const v = JSON.parse(Deno.env.get("HOARD_DATA_DIRS") ?? "[]");
    return Array.isArray(v) ? v.filter((d) => typeof d === "string") : [];
  } catch {
    return [];
  }
}
