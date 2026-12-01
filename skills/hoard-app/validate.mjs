#!/usr/bin/env node
// Validate a hoard app before deploying it. Zero dependencies, Node >= 20.
// Same rules as `hoard validate` (server/internal/cli/validate.go); both run
// the shared cases in server/internal/cli/testdata/validate-cases.json.
// Prefer the hoard binary when you have it: `hoard deploy` validates too.
//
//   node validate.mjs <app-dir>                     validate a directory
//   node validate.mjs <app-dir> --out app.tar.gz    validate; write a tar.gz if no errors
//   node validate.mjs <bundle.tar.gz>               validate an existing tarball
//   add --json for one JSON document on stdout
//
// Output: "ERROR path: message [code]" / "WARN  path: message [code]", then a summary.
// Exit: 0 no errors (warnings allowed), 3 errors found, 2 usage or unreadable input.

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

// Server limits (server/internal/apps/bundle.go).
export const MAX_UPLOAD_BYTES = 100 * 1024 * 1024;
export const MAX_EXTRACT_BYTES = 256 * 1024 * 1024;
export const MAX_FILES = 5000;

const QUIET_HIDDEN = new Set(['.hoard.json', '.git', '.gitignore', '.DS_Store', '__MACOSX', '.env', '.vscode', '.idea']);

export const fmtBytes = (n) =>
  n < 1024
    ? `${n} B`
    : n < 1024 ** 2
      ? `${(n / 1024).toFixed(1)} KiB`
      : n < 1024 ** 3
        ? `${(n / 1024 ** 2).toFixed(1)} MiB`
        : `${(n / 1024 ** 3).toFixed(1)} GiB`;

// apps.PathSegments: reject backslash, NUL, absolute and ".."; drop "" and ".".
function pathSegments(p) {
  if (p.includes('\\') || p.includes('\0') || p.startsWith('/')) return null;
  const segs = [];
  for (const s of p.split('/')) {
    if (s === '..') return null;
    if (s !== '' && s !== '.') segs.push(s);
  }
  return segs;
}

const isHiddenSeg = (s) => s.startsWith('.') || s === '__MACOSX';

// --- inputs ------------------------------------------------------------------

// Directory walk in lexical order. Never follows symlinks; hidden directories
// are listed but not descended into (the server drops them).
export function walkDir(root) {
  const out = [];
  const visit = (dir, rel) => {
    const names = fs.readdirSync(dir).sort();
    for (const name of names) {
      const r = rel ? `${rel}/${name}` : name;
      const abs = path.join(dir, name);
      const st = fs.lstatSync(abs);
      const hidden = isHiddenSeg(name);
      if (st.isSymbolicLink()) out.push({ path: r, kind: hidden ? 'file' : 'link', size: 0 });
      else if (st.isDirectory()) {
        out.push({ path: r, kind: 'dir', size: 0 });
        if (!hidden) visit(abs, r);
      } else if (st.isFile()) out.push({ path: r, kind: 'file', size: st.size, read: () => fs.readFileSync(abs) });
      else out.push({ path: r, kind: 'special', size: 0 });
    }
  };
  visit(root, '');
  return out;
}

function paxRecords(data) {
  const out = [];
  let i = 0;
  while (i < data.length) {
    const sp = data.indexOf(0x20, i);
    if (sp < 0) break;
    const len = parseInt(data.subarray(i, sp).toString('utf8'), 10);
    if (!(len > 0)) break;
    const rec = data.subarray(sp + 1, i + len - 1).toString('utf8');
    const eq = rec.indexOf('=');
    if (eq > 0) out.push([rec.slice(0, eq), rec.slice(eq + 1)]);
    i += len;
  }
  return out;
}

// Minimal ustar/PAX/GNU tar reader.
export function parseTar(buf) {
  const out = [];
  const field = (h, s, n) => {
    const b = h.subarray(s, s + n);
    const z = b.indexOf(0);
    return b.subarray(0, z < 0 ? n : z).toString('utf8');
  };
  const num = (h, s, n) => {
    const b = h.subarray(s, s + n);
    if (b[0] & 0x80) {
      let v = BigInt(b[0] & 0x7f);
      for (const x of b.subarray(1)) v = (v << 8n) | BigInt(x);
      return Number(v);
    }
    return parseInt(field(h, s, n).trim(), 8) || 0;
  };
  let off = 0;
  let nextName = null;
  let nextSize = null;
  while (off + 512 <= buf.length) {
    const h = buf.subarray(off, off + 512);
    if (h.every((x) => x === 0)) break;
    let sum = 0;
    for (let i = 0; i < 512; i++) sum += i >= 148 && i < 156 ? 32 : h[i];
    if (sum !== num(h, 148, 8)) throw new Error(`bad header checksum at byte ${off}`);
    const type = String.fromCharCode(h[156] || 48);
    const meta = 'xLgK'.includes(type);
    const size = meta || nextSize === null ? num(h, 124, 12) : nextSize;
    const start = off + 512;
    if (start + size > buf.length) throw new Error('truncated archive');
    const data = buf.subarray(start, start + size);
    off = start + Math.ceil(size / 512) * 512;
    if (type === 'x') {
      for (const [k, v] of paxRecords(data)) {
        if (k === 'path') nextName = v;
        if (k === 'size') nextSize = Number(v);
      }
      continue;
    }
    if (type === 'L') {
      nextName = data.toString('utf8').replace(/\0[\s\S]*$/, '');
      continue;
    }
    if (type === 'g' || type === 'K') continue;
    let name = field(h, 0, 100);
    if (field(h, 257, 6).startsWith('ustar')) {
      const prefix = field(h, 345, 155);
      if (prefix) name = `${prefix}/${name}`;
    }
    if (nextName !== null) name = nextName;
    nextName = null;
    nextSize = null;
    const kind =
      type === '5' ? 'dir' : type === '2' || type === '1' ? 'link' : type === '0' || type === '7' ? 'file' : 'special';
    out.push({ path: name, kind, size: kind === 'file' ? data.length : 0, read: () => data });
  }
  return out;
}

// --- JS scanning (server/internal/cli/jsscan.go) -----------------------------

export function stripComments(src) {
  let out = '';
  let i = 0;
  const n = src.length;
  while (i < n) {
    const c = src[i];
    const d = src[i + 1];
    if (c === '/' && d === '/') {
      while (i < n && src[i] !== '\n') (out += ' '), i++;
    } else if (c === '/' && d === '*') {
      const end = src.indexOf('*/', i + 2);
      const stop = end < 0 ? n : end + 2;
      out += src.slice(i, stop).replace(/[^\n]/g, ' ');
      i = stop;
    } else if (c === '"' || c === "'" || c === '`') {
      let j = i + 1;
      while (j < n && src[j] !== c && !(c !== '`' && src[j] === '\n')) {
        if (src[j] === '\\') j++;
        j++;
      }
      if (j >= n) j = n - 1;
      out += src.slice(i, j + 1);
      i = j + 1;
    } else {
      out += c;
      i++;
    }
  }
  return out;
}

const STATIC_IMPORT_RE = /(?:^|[^.\w$])import\s*(?:[\w$*{}\s,]+?\s*from\s*)?["']([^"'\n]+)["']/g;
const REEXPORT_RE = /(?:^|[^.\w$])export\s*(?:\*\s*(?:as\s+[\w$]+\s*)?|\{[^}]*\}\s*)from\s*["']([^"'\n]+)["']/g;
const DYNAMIC_LITERAL_RE = /(?:^|[^.\w$])import\s*\(\s*["'`]([^"'`\n$]+)["'`]\s*\)/g;
const DYNAMIC_ANY_RE = /(?:^|[^.\w$])import\s*\(/g;
const REQUIRE_RE = /(?:^|[^.\w$])require\s*\(/;
const DEFAULT_EXPORT_RE = /(?:^|[^.\w$])export\s+default\b|(?:^|[^.\w$])export\s*\{[^}]*\bas\s+default\b/;

export function scanJS(src) {
  const code = stripComments(src);
  const specifiers = [];
  const seen = new Set();
  const add = (re) => {
    let n = 0;
    for (const m of code.matchAll(re)) {
      n++;
      if (!seen.has(m[1])) {
        seen.add(m[1]);
        specifiers.push(m[1]);
      }
    }
    return n;
  };
  add(STATIC_IMPORT_RE);
  add(REEXPORT_RE);
  const literal = add(DYNAMIC_LITERAL_RE);
  return {
    specifiers,
    dynamicUnknown: [...code.matchAll(DYNAMIC_ANY_RE)].length > literal,
    usesRequire: REQUIRE_RE.test(code),
    defaultExport: DEFAULT_EXPORT_RE.test(code),
  };
}

function classify(spec) {
  if (spec.startsWith('./') || spec.startsWith('../')) return 'relative';
  if (spec.startsWith('/')) return 'absolute';
  if (spec.startsWith('node:')) return 'node';
  if (spec.startsWith('npm:') || spec.startsWith('jsr:')) return 'npm';
  if (/^(https?|data|file):/.test(spec)) return 'remote';
  return 'bare';
}

// --- validation (server/internal/cli/validate.go) ----------------------------

export function nodeSyntax() {
  return (p, src) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hoard-check-'));
    try {
      const f = path.join(dir, 'fn.mjs');
      fs.writeFileSync(f, src);
      const r = spawnSync(process.execPath, ['--check', f], { encoding: 'utf8' });
      if (r.status === 0) return null;
      const msg = (r.stderr || '') + (r.stdout || '');
      const line = /:(\d+)\s*\n/.exec(msg)?.[1];
      const err = /^SyntaxError.*$/m.exec(msg)?.[0];
      return `syntax error${line ? ` at line ${line}` : ''}${err ? `: ${err}` : ''}`;
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  };
}

export function validate(entries, { syntax = null } = {}) {
  const r = { errors: [], warnings: [], files: 0, bytes: 0, functions: [], syntaxChecked: false, live: [] };
  const error = (code, p, message) => r.errors.push({ level: 'error', code, path: p, message });
  const warn = (code, p, message) => r.warnings.push({ level: 'warning', code, path: p, message });

  const items = [];
  let declared = 0;
  let files = 0;
  const warnedHidden = new Set();
  for (const e of entries) {
    const segs = pathSegments(e.path);
    if (segs === null) {
      error('unsafe_path', e.path, 'unsafe path (absolute, "..", backslash or NUL); the server rejects the whole bundle. Rename it');
      continue;
    }
    if (segs.length === 0) continue;
    if (e.kind === 'link') {
      error('link', e.path, 'symlinks and hardlinks are refused by the server; replace it with a real file or remove it');
      continue;
    }
    if (e.kind === 'special') {
      error('special_file', e.path, 'devices, fifos and sockets are refused by the server; remove it');
      continue;
    }
    const hi = segs.findIndex(isHiddenSeg);
    if (hi >= 0) {
      const top = segs.slice(0, hi + 1).join('/');
      if (!QUIET_HIDDEN.has(segs[hi]) && !warnedHidden.has(top)) {
        warnedHidden.add(top);
        warn('hidden_skipped', top, 'dotfiles and dot-directories are not deployed (the server drops them); rename it if the app needs it');
      }
      continue;
    }
    if (e.kind === 'file') {
      files++;
      declared += e.size;
    }
    items.push({ entry: e, segs, final: '' });
  }
  if (files > MAX_FILES) error('too_many_files', '.', `${files} files; the server accepts at most ${MAX_FILES} per app`);
  if (declared > MAX_EXTRACT_BYTES) {
    error('too_large', '.', `${fmtBytes(declared)} in total; the server accepts at most ${fmtBytes(MAX_EXTRACT_BYTES)} per app`);
  }
  if (files === 0) {
    if (r.errors.length === 0) error('no_files', '.', 'nothing to deploy: no files (dotfiles are skipped)');
    return finish(r);
  }

  // apps.stripTopDir: drop one shared top-level directory, unless it is
  // reserved (apps.ReservedTopDir: api/ is an API-only app, not a wrapper).
  const top = items[0].segs[0];
  const strip = top !== 'api' && items.every((it) => it.segs[0] === top && !(it.segs.length === 1 && it.entry.kind !== 'dir'));
  for (const it of items) it.final = (strip ? it.segs.slice(1) : it.segs).join('/');
  const conflict = checkShape(items);
  if (conflict) error('file_dir_conflict', conflict, 'used as both a file and a directory; the server rejects the bundle');

  const byPath = new Map();
  for (const it of items) {
    r.live.push(it.entry);
    if (it.entry.kind === 'file') {
      byPath.set(it.final, it);
      r.files++;
      r.bytes += it.entry.size;
    }
  }
  if (!byPath.has('index.html')) {
    warn('no_index', 'index.html', 'no index.html at the app root, so / returns 404; fine for an API-only app, otherwise add one');
  }
  for (const p of byPath.keys()) {
    if (p === 'node_modules' || p.startsWith('node_modules/') || p.includes('/node_modules/')) {
      warn('node_modules', 'node_modules', "node_modules is deployed as public static files and functions can't import packages from it; delete it from the app directory");
      break;
    }
  }
  checkModules(r, byPath, syntax, error, warn);
  return finish(r);
}

function checkShape(items) {
  const kinds = new Map();
  for (const it of items) {
    if (it.final === '') continue;
    const segs = it.final.split('/');
    for (let i = 1; i <= segs.length; i++) {
      const p = segs.slice(0, i).join('/');
      const isDir = i < segs.length || it.entry.kind === 'dir';
      if (kinds.has(p) && kinds.get(p) !== isDir) return p;
      kinds.set(p, isDir);
    }
  }
  return '';
}

// apps.ResolveImport: join like URL resolution does (percent-escapes decoded,
// so "%2e%2e" climbs; query and fragment dropped); null when it leaves the app.
export function resolveImport(from, spec) {
  spec = spec.replace(/[?#].*$/s, '');
  try {
    spec = decodeURIComponent(spec);
  } catch {
    // keep it as written, like url.PathUnescape failing
  }
  const target = path.posix.join(path.posix.dirname(from), spec);
  return target === '..' || target.startsWith('../') || target.startsWith('/') ? null : target;
}

// Returns the in-app target of a loadable relative import, or '' (reported).
export function checkSpecifier(error, p, spec, exists) {
  switch (classify(spec)) {
    case 'node':
      error('node_import', p, `imports "${spec}": node: modules fail to load in hoard functions; use web APIs (fetch, crypto, TextEncoder, URL...) instead`);
      return '';
    case 'npm':
      error('npm_import', p, `imports "${spec}": npm: and jsr: packages can't be fetched by the runtime; copy the code you need into a file in this app`);
      return '';
    case 'remote':
      error('remote_import', p, `imports "${spec}": remote modules are blocked; download the module into this app and import it by relative path`);
      return '';
    case 'bare':
      error('bare_import', p, `imports "${spec}": bare package names don't resolve (no node_modules, no import map); copy the code into this app and import it as "./file.js"`);
      return '';
    case 'absolute':
      error('absolute_import', p, `imports "${spec}": absolute paths point at the server's filesystem, not your app; use a relative path like "./lib.js"`);
      return '';
  }
  const target = resolveImport(p, spec);
  if (target === null) {
    error('import_outside_app', p, `imports "${spec}", which is outside the app; keep imported files inside the app directory`);
    return '';
  }
  if (!exists(target)) {
    error('import_not_found', p, `imports "${spec}" but ${target} is not in the app (paths are case-sensitive and need the extension)`);
    return '';
  }
  return target;
}

const isModule = (p) => p.endsWith('.js') || p.endsWith('.mjs');

function checkModules(r, byPath, syntax, error, warn) {
  const fns = [...byPath.keys()].filter((p) => p.startsWith('api/') && p.endsWith('.js')).sort();
  const queue = [...fns];
  const scanned = new Map();
  const imported = new Set();
  r.syntaxChecked = syntax !== null;
  while (queue.length) {
    const p = queue.shift();
    if (scanned.has(p)) continue;
    let src;
    try {
      src = byPath.get(p).entry.read();
    } catch (e) {
      error('unreadable', p, `cannot read: ${e.message}`);
      scanned.set(p, { specifiers: [] });
      continue;
    }
    const info = scanJS(src.toString('utf8'));
    scanned.set(p, info);
    if (syntax) {
      const msg = syntax(p, src);
      if (msg) error('syntax', p, msg);
    }
    if (info.usesRequire) error('require', p, 'require() does not exist in functions (they are ES modules); use import from a relative path, or inline the code');
    if (info.dynamicUnknown) warn('dynamic_import', p, "import() with a computed specifier can't be checked; only relative paths to files in this app load");
    for (const spec of info.specifiers) {
      const target = checkSpecifier(error, p, spec, (t) => byPath.has(t));
      if (!target) continue;
      if (!imported.has(target) && !target.startsWith('api/')) {
        warn('helper_public', target, 'imported by a function but also served publicly as a static file; move it under api/ (e.g. api/_lib/) to keep server code private');
      }
      imported.add(target);
      if (isModule(target)) queue.push(target);
    }
  }
  for (const p of fns) {
    const info = scanned.get(p);
    if (!info.defaultExport && !imported.has(p)) {
      error('no_default_export', p, 'no default export: write `export default async function (req, env, ctx) {...}` or `export default { async fetch(req, env, ctx) {...} }` (files only imported by other functions are fine)');
      continue;
    }
    if (imported.has(p) && !info.defaultExport) continue;
    r.functions.push(('/' + p.slice(0, -3)).replace(/\/index$/, ''));
  }
  for (const p of byPath.keys()) {
    if (p.startsWith('api/') && !p.endsWith('.js') && !imported.has(p)) {
      warn('api_unreachable', p, 'never served: files under api/ are not static, and only api/**/*.js runs as a function (no .ts). Move it out of api/ or rename it to .js');
    }
  }
  r.functions.sort();
}

function finish(r) {
  const order = (a, b) => (a.path !== b.path ? (a.path < b.path ? -1 : 1) : a.code < b.code ? -1 : a.code > b.code ? 1 : 0);
  r.errors.sort(order);
  r.warnings.sort(order);
  return r;
}

// --- tar writer ----------------------------------------------------------------

const octal = (n, width) => n.toString(8).padStart(width, '0');
const pad512 = (buf) => Buffer.alloc((512 - (buf.length % 512)) % 512);

function paxRecord(key, value) {
  const rest = Buffer.byteLength(` ${key}=${value}\n`);
  let len = rest + 1;
  while (String(len).length + rest !== len) len = String(len).length + rest;
  return Buffer.from(`${len} ${key}=${value}\n`);
}

function ustarHeader({ name, prefix = '', mode, size, type }) {
  const h = Buffer.alloc(512, 0);
  h.write(name, 0, 100, 'utf8');
  h.write(octal(mode, 7), 100, 8, 'ascii');
  h.write(octal(0, 7), 108, 8, 'ascii');
  h.write(octal(0, 7), 116, 8, 'ascii');
  h.write(octal(size, 11), 124, 12, 'ascii');
  h.write(octal(0, 11), 136, 12, 'ascii');
  h.write('        ', 148, 8, 'ascii');
  h.write(type, 156, 1, 'ascii');
  h.write('ustar\u000000', 257, 8, 'ascii');
  h.write(prefix, 345, 155, 'utf8');
  let sum = 0;
  for (const b of h) sum += b;
  h.write(`${octal(sum, 6)}\0 `, 148, 8, 'ascii');
  return h;
}

function splitName(name) {
  if (Buffer.byteLength(name) <= 100) return { name, prefix: '' };
  for (let i = name.length - 1; i > 0; i--) {
    if (name[i] !== '/') continue;
    const prefix = name.slice(0, i);
    const rest = name.slice(i + 1);
    if (rest && Buffer.byteLength(prefix) <= 155 && Buffer.byteLength(rest) <= 100) return { name: rest, prefix };
  }
  return null;
}

// Packs the entries the server keeps, in their original paths (so the
// server's top-directory stripping sees what the validator saw).
export function packTarGz(report) {
  const chunks = [];
  const live = [...report.live].sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  for (const e of live) {
    const isDir = e.kind === 'dir';
    const name = isDir ? `${e.path}/` : e.path;
    const data = isDir ? Buffer.alloc(0) : e.read();
    let short = splitName(name);
    if (!short) {
      const rec = paxRecord('path', name);
      chunks.push(ustarHeader({ name: 'PaxHeader', mode: 0o644, size: rec.length, type: 'x' }), rec, pad512(rec));
      short = { name: name.slice(-100), prefix: '' };
    }
    chunks.push(ustarHeader({ ...short, mode: isDir ? 0o755 : 0o644, size: data.length, type: isDir ? '5' : '0' }), data, pad512(data));
  }
  chunks.push(Buffer.alloc(1024));
  return zlib.gzipSync(Buffer.concat(chunks), { level: 9 });
}

// --- main ----------------------------------------------------------------------

const USAGE = `usage:
  node validate.mjs <app-dir> [--out app.tar.gz] [--json]
  node validate.mjs <bundle.tar.gz> [--json]`;

function main(args) {
  let input;
  let outFile;
  let json = false;
  for (let i = 0; i < args.length; i++) {
    const a = args[i];
    if (a === '-h' || a === '--help') {
      console.log(USAGE);
      return 0;
    }
    if (a === '--json') json = true;
    else if (a === '--out') {
      outFile = args[++i];
      if (!outFile) return usage('--out needs a file name');
    } else if (input === undefined) input = a;
    else return usage('too many arguments');
  }
  if (!input) return usage('missing input');
  let st;
  try {
    st = fs.statSync(input);
  } catch (e) {
    console.error(`cannot read ${input}: ${e.message}`);
    return 2;
  }
  let entries;
  if (st.isDirectory()) {
    const outAbs = outFile ? path.resolve(outFile) : null;
    entries = walkDir(input).filter((e) => path.resolve(input, e.path) !== outAbs);
  } else {
    if (outFile) return usage('--out only applies to a directory input');
    const buf = fs.readFileSync(input);
    if (buf[0] === 0x50 && buf[1] === 0x4b) {
      console.error(`${input}: zip input is not supported here; validate the app directory (or use hoard validate)`);
      return 2;
    }
    try {
      entries = parseTar(buf[0] === 0x1f && buf[1] === 0x8b ? zlib.gunzipSync(buf) : buf);
    } catch (e) {
      console.error(`${input}: not a readable tar.gz: ${e.message}`);
      return 2;
    }
  }
  const r = validate(entries, { syntax: nodeSyntax() });
  const ok = r.errors.length === 0;
  let written = null;
  if (ok && outFile) {
    const gz = packTarGz(r);
    if (gz.length > MAX_UPLOAD_BYTES) {
      r.errors.push({ level: 'error', code: 'too_large', path: '.', message: `bundle is ${fmtBytes(gz.length)} compressed; uploads are limited to ${fmtBytes(MAX_UPLOAD_BYTES)}` });
    } else {
      fs.writeFileSync(outFile, gz);
      written = { file: outFile, bytes: gz.length };
    }
  }
  const { live, ...report } = r;
  if (json) {
    console.log(JSON.stringify({ ok: r.errors.length === 0, validation: report, out: written }, null, 2));
  } else {
    for (const i of r.errors) console.log(`ERROR ${i.path}: ${i.message} [${i.code}]`);
    for (const i of r.warnings) console.log(`WARN  ${i.path}: ${i.message} [${i.code}]`);
    console.log(`${r.errors.length} error(s), ${r.warnings.length} warning(s); ${r.files} files, ${fmtBytes(r.bytes)}`);
    if (r.functions.length) console.log(`functions: ${r.functions.join(' ')}`);
    if (written) console.log(`wrote ${written.file} (${fmtBytes(written.bytes)})`);
    else if (outFile) console.log(`not writing ${outFile}: fix errors first`);
  }
  return r.errors.length ? 3 : 0;
}

function usage(reason) {
  console.error(`${reason}\n${USAGE}`);
  return 2;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (e) {
    console.error(`validate failed: ${e.message}`);
    process.exitCode = 2;
  }
}
