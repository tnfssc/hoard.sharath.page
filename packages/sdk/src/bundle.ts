// Client-side checks for app bundles, so a deploy fails before the upload
// instead of after it. The rules mirror server/internal/apps/bundle.go
// (extractBundle, stripTopDir, checkBundleShape) and the function routing in
// server/internal/gateway (api/<name> runs api/<name>.js or api/<name>/index.js);
// the function source checks come from skills/hoard-app/validate.mjs.
//
// Pure TS over web APIs that Node 24 also has (Blob, CompressionStream,
// DecompressionStream, TextDecoder), so the same code runs in tests.

export type BundleEntryKind = "file" | "dir" | "link" | "hardlink" | "special";

/** One archive or folder entry. `path` is as found (before top-dir stripping). */
export interface BundleEntry {
  path: string;
  kind: BundleEntryKind;
  size: number;
  mode?: number;
  /** Unix seconds. */
  mtime?: number;
  /** File contents; only files have it. */
  read?: () => Promise<Uint8Array>;
}

export interface BundleIssue {
  level: "error" | "warning";
  path: string;
  message: string;
}

export interface BundleReport {
  issues: BundleIssue[];
  errors: number;
  warnings: number;
  /** Deployable files (after skipping hidden entries). */
  files: number;
  totalBytes: number;
  /** Function scripts, final paths (api/**\/*.js). */
  functions: string[];
}

/** Server limits (apps.MaxUploadBytes, MaxExtractBytes, MaxFiles). */
export const BUNDLE_LIMITS = {
  uploadBytes: 100 * 1024 * 1024,
  extractBytes: 256 * 1024 * 1024,
  files: 5000,
} as const;

const MiB = (n: number) => `${Math.round(n / (1024 * 1024))} MB`;

/** The archive itself is over the upload limit. */
export function checkArchiveSize(bytes: number): BundleIssue | null {
  if (bytes <= BUNDLE_LIMITS.uploadBytes) return null;
  return {
    level: "error",
    path: ".",
    message: `The archive is ${MiB(bytes)}; uploads are limited to ${MiB(BUNDLE_LIMITS.uploadBytes)}.`,
  };
}

// --- analysis ---------------------------------------------------------------

/** apps.PathSegments: null for unsafe paths; drops "" and "." segments. */
function pathSegments(p: string): string[] | null {
  if (/[\\\0]/.test(p) || p.startsWith("/")) return null;
  const segs: string[] = [];
  for (const s of p.split("/")) {
    if (s === "..") return null;
    if (s !== "" && s !== ".") segs.push(s);
  }
  return segs;
}

/** First hidden prefix (dotfile, dot-dir, __MACOSX) of segs, or null. */
function hiddenPrefix(segs: string[]): string | null {
  const i = segs.findIndex((s) => s.startsWith(".") || s === "__MACOSX");
  return i < 0 ? null : segs.slice(0, i + 1).join("/");
}

/** Drop block/line comments but keep string literals, so import specifiers stay visible. */
function stripComments(src: string): string {
  let out = "";
  let i = 0;
  const n = src.length;
  while (i < n) {
    const c = src[i];
    const d = src[i + 1];
    if (c === "/" && d === "/") {
      while (i < n && src[i] !== "\n") {
        out += " ";
        i++;
      }
    } else if (c === "/" && d === "*") {
      const end = src.indexOf("*/", i + 2);
      const stop = end < 0 ? n : end + 2;
      out += src.slice(i, stop).replace(/[^\n]/g, " ");
      i = stop;
    } else if (c === '"' || c === "'" || c === "`") {
      let j = i + 1;
      while (j < n && src[j] !== c && !(c !== "`" && src[j] === "\n")) {
        if (src[j] === "\\") j++;
        j++;
      }
      out += src.slice(i, j + 1);
      i = j + 1;
    } else {
      out += c;
      i++;
    }
  }
  return out;
}

const IMPORT_RE = /\bimport\s*(?:[\w$*{}\s,]+?\s*from\s*)?["']/;
const REEXPORT_RE = /\bexport\s*\{[^}]*\}\s*from\s*["']|\bexport\s*\*\s*(?:as\s+[\w$]+\s*)?from\s*["']/;
const DYNAMIC_IMPORT_RE = /\bimport\s*\(/;
const REQUIRE_RE = /\brequire\s*\(/;
const DEFAULT_EXPORT_RE = /\bexport\s+default\b|\bexport\s*\{[^}]*\bas\s+default\b/;

/** Problems with one function's source: each api/**\/*.js is one self-contained ES module. */
function functionProblems(text: string): string[] {
  const code = stripComments(text);
  const out: string[] = [];
  if (!DEFAULT_EXPORT_RE.test(code)) {
    out.push(
      "No default export. Use `export default async function (req, env, ctx) {…}` or `export default { async fetch(req, env, ctx) {…} }`.",
    );
  }
  for (const re of [IMPORT_RE, REEXPORT_RE]) {
    const m = re.exec(code);
    if (m) out.push(`Imports another module (${m[0].trim()}…). Each function must be one self-contained file.`);
  }
  if (DYNAMIC_IMPORT_RE.test(code)) out.push("Dynamic import() isn't available in functions.");
  if (REQUIRE_RE.test(code)) out.push("require() isn't available; functions are ES modules without imports.");
  return out;
}

interface Item {
  entry: BundleEntry;
  segs: string[];
  dir: boolean;
}

/**
 * Applies the server's bundle rules to raw entries. Errors mean the server
 * would refuse the bundle (or a function would never run); warnings mean it
 * deploys but probably not as intended.
 */
export async function analyzeBundle(entries: BundleEntry[]): Promise<BundleReport> {
  const issues: BundleIssue[] = [];
  const error = (path: string, message: string) => issues.push({ level: "error", path, message });
  const warn = (path: string, message: string) => issues.push({ level: "warning", path, message });

  const skipped = new Set<string>();
  let items: Item[] = [];
  let files = 0;
  let totalBytes = 0;
  for (const e of entries) {
    // Same order as the server: unsafe paths and links fail the bundle even
    // inside skipped (hidden) directories.
    const segs = pathSegments(e.path);
    if (!segs) {
      error(e.path, "Unsafe path (absolute, backslash or ..). The server refuses the whole bundle.");
      continue;
    }
    if (e.kind === "link" || e.kind === "hardlink") {
      error(e.path, "Links aren't allowed. Replace it with a copy of the file.");
      continue;
    }
    if (e.kind === "special") {
      error(e.path, "Devices, pipes and sockets aren't allowed.");
      continue;
    }
    if (segs.length === 0) continue;
    const hidden = hiddenPrefix(segs);
    if (hidden) {
      skipped.add(hidden);
      continue;
    }
    if (e.kind === "file") {
      files++;
      totalBytes += Math.max(0, e.size);
    }
    items.push({ entry: e, segs, dir: e.kind === "dir" });
  }
  for (const p of skipped) warn(p, "Dotfiles and __MACOSX are skipped by the server; this isn't deployed.");

  if (files === 0) error(".", "No files to deploy.");
  if (files > BUNDLE_LIMITS.files) error(".", `${files} files; an app can have at most ${BUNDLE_LIMITS.files}.`);
  if (totalBytes > BUNDLE_LIMITS.extractBytes) {
    error(".", `${MiB(totalBytes)} of files; an app is limited to ${MiB(BUNDLE_LIMITS.extractBytes)}.`);
  }

  items = stripTopDir(items);
  issues.push(...shapeProblems(items));

  const live = items.filter((it) => it.segs.length > 0);
  const seen = new Set<string>();
  for (const it of live) {
    if (it.dir) continue;
    const p = it.segs.join("/");
    if (seen.has(p)) warn(p, "Listed twice; the last copy wins.");
    seen.add(p);
  }
  if (files > 0 && !seen.has("index.html")) {
    warn("index.html", "No index.html at the top, so the app's root URL shows 404.");
  }

  const functions: string[] = [];
  for (const it of live) {
    if (it.dir || it.segs[0] !== "api") continue;
    const p = it.segs.join("/");
    if (!p.endsWith(".js")) {
      warn(p, "Not reachable: everything under api/ is a function path, and only .js files run.");
      continue;
    }
    functions.push(p);
    let text: string;
    try {
      text = new TextDecoder().decode(await (it.entry.read?.() ?? Promise.resolve(new Uint8Array())));
    } catch (err) {
      error(p, err instanceof Error ? err.message : "Could not read this file.");
      continue;
    }
    for (const msg of functionProblems(text)) error(p, msg);
  }

  const errors = issues.filter((i) => i.level === "error").length;
  return { issues, errors, warnings: issues.length - errors, files, totalBytes, functions };
}

/** apps.stripTopDir: drop one shared top-level directory when every entry is under it. */
function stripTopDir(items: Item[]): Item[] {
  const top = items[0]?.segs[0];
  if (top === undefined) return items;
  for (const it of items) {
    if (it.segs[0] !== top || (it.segs.length === 1 && !it.dir)) return items;
  }
  return items.map((it) => ({ ...it, segs: it.segs.slice(1) }));
}

/** apps.checkBundleShape: one path can't be both a file and a directory. */
function shapeProblems(items: Item[]): BundleIssue[] {
  const kinds = new Map<string, boolean>();
  for (const it of items) {
    for (let i = 1; i <= it.segs.length; i++) {
      const p = it.segs.slice(0, i).join("/");
      const isDir = i < it.segs.length || it.dir;
      const prev = kinds.get(p);
      if (prev !== undefined && prev !== isDir) {
        return [{ level: "error", path: p, message: "Used as both a file and a directory." }];
      }
      kinds.set(p, isDir);
    }
  }
  return [];
}

// --- reading archives -------------------------------------------------------

const unreadable = (what: string) => new Error(`This archive can't be read (${what}). Upload a .zip or .tar.gz.`);

/** Reads a zip or gzipped tar (sniffed by magic bytes, like the server). */
export async function readArchive(file: Blob): Promise<BundleEntry[]> {
  const head = new Uint8Array(await file.slice(0, 4).arrayBuffer());
  if (head[0] === 0x50 && head[1] === 0x4b) return readZip(file);
  if (head[0] === 0x1f && head[1] === 0x8b) return parseTar(await gunzip(file));
  throw new Error("Not a .zip or .tar.gz archive.");
}

async function streamBytes(stream: ReadableStream<Uint8Array>, max: number): Promise<Uint8Array<ArrayBuffer>> {
  const reader = stream.getReader();
  const chunks: Uint8Array[] = [];
  let n = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    n += value.length;
    if (n > max) {
      await reader.cancel();
      throw new Error(`The archive extracts to more than ${MiB(BUNDLE_LIMITS.extractBytes)}, the app size limit.`);
    }
    chunks.push(value);
  }
  const out = new Uint8Array(n);
  let off = 0;
  for (const c of chunks) {
    out.set(c, off);
    off += c.length;
  }
  return out;
}

async function gunzip(file: Blob): Promise<Uint8Array<ArrayBuffer>> {
  try {
    // Tar headers add a little on top of the file bytes the server counts.
    return await streamBytes(
      file.stream().pipeThrough(new DecompressionStream("gzip")),
      BUNDLE_LIMITS.extractBytes + 16 * 1024 * 1024,
    );
  } catch (err) {
    if (err instanceof Error && err.message.startsWith("The archive extracts")) throw err;
    throw unreadable("corrupt gzip data");
  }
}

const latin = new TextDecoder("utf-8");

/** NUL-terminated string field. */
function field(h: Uint8Array, start: number, len: number): string {
  const b = h.subarray(start, start + len);
  const z = b.indexOf(0);
  return latin.decode(z < 0 ? b : b.subarray(0, z));
}

/** Octal or base-256 numeric field. */
function num(h: Uint8Array, start: number, len: number): number {
  const b = h.subarray(start, start + len);
  if ((b[0] ?? 0) & 0x80) {
    let v = BigInt((b[0] ?? 0) & 0x7f);
    for (const x of b.subarray(1)) v = (v << 8n) | BigInt(x);
    return Number(v);
  }
  return parseInt(field(h, start, len).trim() || "0", 8) || 0;
}

function paxRecords(data: Uint8Array): Map<string, string> {
  const out = new Map<string, string>();
  let i = 0;
  while (i < data.length) {
    const sp = data.indexOf(0x20, i);
    if (sp < 0) break;
    const len = parseInt(latin.decode(data.subarray(i, sp)), 10);
    if (!(len > 0)) break;
    const rec = latin.decode(data.subarray(sp + 1, i + len - 1));
    const eq = rec.indexOf("=");
    if (eq > 0) out.set(rec.slice(0, eq), rec.slice(eq + 1));
    i += len;
  }
  return out;
}

/** Minimal ustar/PAX/GNU reader with Go archive/tar's typeflag semantics. */
function parseTar(buf: Uint8Array): BundleEntry[] {
  const out: BundleEntry[] = [];
  let off = 0;
  let nextName: string | null = null;
  let nextSize: number | null = null;
  while (off + 512 <= buf.length) {
    const h = buf.subarray(off, off + 512);
    if (h.every((x) => x === 0)) break;
    let unsigned = 0;
    let signed = 0;
    for (let i = 0; i < 512; i++) {
      const v = i >= 148 && i < 156 ? 32 : (h[i] ?? 0);
      unsigned += v;
      signed += v > 127 ? v - 256 : v;
    }
    const sum = num(h, 148, 8);
    if (sum !== unsigned && sum !== signed) throw unreadable(`bad tar header at byte ${off}`);

    const type = String.fromCharCode(h[156] || 0x30);
    const meta = "xLgK".includes(type);
    const size = meta || nextSize === null ? num(h, 124, 12) : nextSize;
    const start = off + 512;
    if (start + size > buf.length) throw unreadable("truncated tar");
    const data = buf.subarray(start, start + size);
    off = start + Math.ceil(size / 512) * 512;

    if (type === "x") {
      const pax = paxRecords(data);
      const p = pax.get("path");
      const s = pax.get("size");
      if (p !== undefined) nextName = p;
      if (s !== undefined) nextSize = Number(s);
      continue;
    }
    if (type === "L") {
      nextName = field(data, 0, data.length);
      continue;
    }
    if (type === "g" || type === "K") continue;

    let name = field(h, 0, 100);
    if (field(h, 257, 6).startsWith("ustar")) {
      const prefix = field(h, 345, 155);
      if (prefix) name = `${prefix}/${name}`;
    }
    if (nextName !== null) name = nextName;
    nextName = null;
    nextSize = null;

    // Go: '0' and the old '\0' are regular files ('\0' with a trailing slash
    // is a directory); everything else, including contiguous '7', is refused.
    let kind: BundleEntryKind;
    if (type === "5" || (type === "\0" && name.endsWith("/"))) kind = "dir";
    else if (type === "0" || type === "\0") kind = "file";
    else if (type === "2") kind = "link";
    else if (type === "1") kind = "hardlink";
    else kind = "special";
    const bytes = data;
    out.push({
      path: name,
      kind,
      size: kind === "file" ? data.length : 0,
      mode: num(h, 100, 8) & 0o777,
      mtime: num(h, 136, 12),
      read: kind === "file" ? () => Promise.resolve(bytes) : undefined,
    });
  }
  return out;
}

const u16 = (b: DataView, o: number) => b.getUint16(o, true);
const u32 = (b: DataView, o: number) => b.getUint32(o, true);
const u64 = (b: DataView, o: number) => Number(b.getBigUint64(o, true));

async function view(file: Blob, start: number, end: number): Promise<DataView> {
  return new DataView(await file.slice(start, end).arrayBuffer());
}

/** Lists a zip from its central directory; file bodies are read lazily. */
async function readZip(file: Blob): Promise<BundleEntry[]> {
  // End of central directory: last 22..65557 bytes.
  const tailStart = Math.max(0, file.size - 65557);
  const tail = await view(file, tailStart, file.size);
  let eocd = -1;
  for (let i = tail.byteLength - 22; i >= 0; i--) {
    if (u32(tail, i) === 0x06054b50) {
      eocd = i;
      break;
    }
  }
  if (eocd < 0) throw unreadable("no zip directory");
  let count = u16(tail, eocd + 10);
  let cdSize = u32(tail, eocd + 12);
  let cdOffset = u32(tail, eocd + 16);
  if (count === 0xffff || cdSize === 0xffffffff || cdOffset === 0xffffffff) {
    // Zip64: the locator sits right before the EOCD record.
    const loc = eocd - 20;
    if (loc < 0 || u32(tail, loc) !== 0x07064b50) throw unreadable("bad zip64 directory");
    const rec = await view(file, u64(tail, loc + 8), u64(tail, loc + 8) + 56);
    if (u32(rec, 0) !== 0x06064b50) throw unreadable("bad zip64 directory");
    count = u64(rec, 32);
    cdSize = u64(rec, 40);
    cdOffset = u64(rec, 48);
  }
  if (cdOffset + cdSize > file.size) throw unreadable("truncated zip");
  const cd = await view(file, cdOffset, cdOffset + cdSize);
  const names = new TextDecoder("utf-8");
  const out: BundleEntry[] = [];
  let p = 0;
  for (let n = 0; n < count; n++) {
    if (p + 46 > cd.byteLength || u32(cd, p) !== 0x02014b50) throw unreadable("bad zip directory entry");
    const creator = u16(cd, p + 4) >> 8;
    const method = u16(cd, p + 10);
    const dosTime = u16(cd, p + 12);
    const dosDate = u16(cd, p + 14);
    let csize = u32(cd, p + 20);
    let usize = u32(cd, p + 24);
    const nameLen = u16(cd, p + 28);
    const extraLen = u16(cd, p + 30);
    const commentLen = u16(cd, p + 32);
    const attrs = u32(cd, p + 38);
    let local = u32(cd, p + 42);
    const name = names.decode(new Uint8Array(cd.buffer, cd.byteOffset + p + 46, nameLen));
    // Zip64 extra field (0x0001) holds whichever sizes overflowed, in order.
    let e = p + 46 + nameLen;
    const extraEnd = e + extraLen;
    while (e + 4 <= extraEnd) {
      const id = u16(cd, e);
      const len = u16(cd, e + 2);
      if (id === 0x0001) {
        let q = e + 4;
        if (usize === 0xffffffff) {
          usize = u64(cd, q);
          q += 8;
        }
        if (csize === 0xffffffff) {
          csize = u64(cd, q);
          q += 8;
        }
        if (local === 0xffffffff) local = u64(cd, q);
      }
      e += 4 + len;
    }
    p = extraEnd + commentLen;

    // Go zip.FileHeader.Mode(): Unix/macOS creators keep a st_mode in the
    // high 16 bits; others only flag directories. A trailing slash is a dir.
    let kind: BundleEntryKind = "file";
    let mode: number | undefined;
    if (creator === 3 || creator === 19) {
      const m = attrs >>> 16;
      mode = m & 0o777;
      const t = m & 0o170000;
      kind = t === 0o040000 ? "dir" : t === 0o120000 ? "link" : t === 0 || t === 0o100000 ? "file" : "special";
    } else if (attrs & 0x10) {
      kind = "dir";
    }
    if (name.endsWith("/")) kind = "dir";

    const at = local;
    const size = csize;
    out.push({
      path: name,
      kind,
      size: kind === "file" ? usize : 0,
      mode,
      mtime: dosToUnix(dosDate, dosTime),
      read:
        kind === "file"
          ? async () => {
              const lh = await view(file, at, at + 30);
              if (u32(lh, 0) !== 0x04034b50) throw unreadable("bad zip entry");
              const start = at + 30 + u16(lh, 26) + u16(lh, 28);
              const body = file.slice(start, start + size);
              if (method === 0) return new Uint8Array(await body.arrayBuffer());
              if (method === 8) {
                try {
                  return await streamBytes(
                    body.stream().pipeThrough(new DecompressionStream("deflate-raw")),
                    BUNDLE_LIMITS.extractBytes,
                  );
                } catch {
                  throw unreadable(`corrupt data in ${name}`);
                }
              }
              throw new Error(`Compression method ${method} isn't supported; zip with deflate (the default).`);
            }
          : undefined,
    });
  }
  return out;
}

function dosToUnix(date: number, time: number): number {
  const d = Date.UTC(
    1980 + (date >> 9),
    ((date >> 5) & 0xf) - 1,
    date & 0x1f,
    time >> 11,
    (time >> 5) & 0x3f,
    (time & 0x1f) * 2,
  );
  return Math.floor(d / 1000);
}

// --- writing tar.gz ---------------------------------------------------------

const enc = new TextEncoder();
const octal = (n: number, width: number) => n.toString(8).padStart(width, "0");
const padding = (len: number) => new Uint8Array((512 - (len % 512)) % 512);

function paxRecord(key: string, value: string): Uint8Array<ArrayBuffer> {
  const rest = enc.encode(` ${key}=${value}\n`).length;
  let len = rest + 1;
  while (String(len).length + rest !== len) len = String(len).length + rest;
  return enc.encode(`${len} ${key}=${value}\n`);
}

function ustarHeader(o: { name: string; prefix?: string; mode: number; size: number; mtime: number; type: string }) {
  const h = new Uint8Array(512);
  const put = (s: string, at: number, len: number) => h.set(enc.encode(s).subarray(0, len), at);
  put(o.name, 0, 100);
  put(octal(o.mode, 7), 100, 8);
  put(octal(0, 7), 108, 8);
  put(octal(0, 7), 116, 8);
  put(octal(o.size, 11), 124, 12);
  put(octal(o.mtime, 11), 136, 12);
  put("        ", 148, 8);
  put(o.type, 156, 1);
  put("ustar\u000000", 257, 8);
  put(o.prefix ?? "", 345, 155);
  let sum = 0;
  for (const b of h) sum += b;
  put(`${octal(sum, 6)}\0 `, 148, 8);
  return h;
}

/** Splits a long name into ustar name + prefix, or null when it needs a PAX header. */
function splitName(name: string): { name: string; prefix: string } | null {
  const bytes = (s: string) => enc.encode(s).length;
  if (bytes(name) <= 100) return { name, prefix: "" };
  for (let i = name.length - 1; i > 0; i--) {
    if (name[i] !== "/") continue;
    const prefix = name.slice(0, i);
    const rest = name.slice(i + 1);
    if (rest && bytes(prefix) <= 155 && bytes(rest) <= 100) return { name: rest, prefix };
  }
  return null;
}

/**
 * Packs files and directories into a gzipped tar the server accepts. Entries
 * the server would refuse or skip (unsafe paths, links, dotfiles such as
 * .git) are left out, so a folder upload doesn't carry them.
 */
export async function packTarGz(entries: BundleEntry[]): Promise<Blob> {
  const keep = entries
    .map((e) => ({ e, segs: pathSegments(e.path) }))
    .filter(
      (x): x is { e: BundleEntry; segs: string[] } =>
        x.segs !== null && x.segs.length > 0 && !hiddenPrefix(x.segs) && (x.e.kind === "file" || x.e.kind === "dir"),
    )
    .map(({ e, segs }) => ({ e, path: segs.join("/") }))
    .sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));

  const parts: BlobPart[] = [];
  for (const { e, path } of keep) {
    const dir = e.kind === "dir";
    const data: Uint8Array = dir ? new Uint8Array() : ((await e.read?.()) ?? new Uint8Array());
    const name = dir ? `${path}/` : path;
    const mtime = Math.max(0, Math.floor(e.mtime ?? 0));
    let short = splitName(name);
    if (!short) {
      const rec = paxRecord("path", name);
      parts.push(
        ustarHeader({ name: "PaxHeaders/entry", mode: 0o644, size: rec.length, mtime: 0, type: "x" }),
        rec,
        padding(rec.length),
      );
      short = { name: name.slice(-100), prefix: "" };
    }
    const mode = e.mode ? e.mode & 0o777 : dir ? 0o755 : 0o644;
    parts.push(
      ustarHeader({ ...short, mode, size: data.length, mtime, type: dir ? "5" : "0" }),
      data as Uint8Array<ArrayBuffer>,
      padding(data.length),
    );
  }
  parts.push(new Uint8Array(1024));
  const gz = new Blob(parts).stream().pipeThrough(new CompressionStream("gzip"));
  return new Blob([await new Response(gz).arrayBuffer()], { type: "application/gzip" });
}
