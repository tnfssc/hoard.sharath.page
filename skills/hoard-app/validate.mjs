#!/usr/bin/env node
// Validate a hoard app bundle before deploying it. Zero dependencies, Node >= 20.
//
//   node validate.mjs <app-dir>                    validate a directory
//   node validate.mjs <app-dir> --out app.tar.gz   validate; write a tar.gz if no errors
//   node validate.mjs <bundle.tar.gz>              validate an existing tarball
//
// Output: one "ERROR path: msg" / "WARN path: msg" line per issue, then a summary.
// Exit: 0 no errors (warnings allowed), 1 errors found, 2 usage or unreadable input.

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { spawnSync } from 'node:child_process';

const MAX_FILES = 2000;
const WARN_FILE_BYTES = 10 * 1024 * 1024;
const WARN_TOTAL_BYTES = 50 * 1024 * 1024;
const MAX_TAR_FILE_BYTES = 8 ** 11 - 1; // ustar octal size field is 11 digits

const issues = [];
const error = (p, msg) => issues.push({ level: 'ERROR', path: p, msg });
const warn = (p, msg) => issues.push({ level: 'WARN', path: p, msg });

const USAGE = `usage:
  node validate.mjs <app-dir>
  node validate.mjs <app-dir> --out app.tar.gz
  node validate.mjs <bundle.tar.gz>`;

const fmtBytes = (n) =>
  n < 1024 ? `${n} B` : n < 1024 ** 2 ? `${(n / 1024).toFixed(1)} KiB` : `${(n / 1024 ** 2).toFixed(1)} MiB`;

// First path component the server ignores (dotfile, dot-dir, __MACOSX), as a prefix, or null.
function skippedPrefix(rel) {
  const parts = rel.split('/');
  for (let i = 0; i < parts.length; i++) {
    if (parts[i] === '__MACOSX' || parts[i].startsWith('.')) return parts.slice(0, i + 1).join('/');
  }
  return null;
}

function pathProblem(name) {
  if (name.startsWith('/') || /^[A-Za-z]:[\\/]/.test(name)) return 'absolute path';
  if (name.split('/').includes('..')) return 'parent reference ".."';
  return null;
}

// Directory walk. Never follows symlinks, never descends into skipped dirs.
function walkDir(root, outAbs) {
  const out = [];
  const visit = (dir, rel) => {
    for (const d of fs.readdirSync(dir, { withFileTypes: true })) {
      const r = rel ? `${rel}/${d.name}` : d.name;
      const abs = path.join(dir, d.name);
      const skip = skippedPrefix(r) !== null;
      const st = fs.lstatSync(abs);
      const base = { path: r, mode: st.mode & 0o777, mtime: Math.floor(st.mtimeMs / 1000) };
      if (st.isSymbolicLink()) out.push({ ...base, kind: 'link', size: 0 });
      else if (st.isDirectory()) {
        out.push({ ...base, kind: 'dir', size: 0 });
        if (!skip) visit(abs, r);
      } else if (st.isFile()) {
        if (abs === outAbs) continue;
        out.push({ ...base, kind: 'file', size: st.size, read: () => fs.readFileSync(abs) });
      } else out.push({ ...base, kind: 'special', size: 0 });
    }
  };
  visit(root, '');
  return out;
}

// Parse PAX records ("<len> key=value\n") from an extended header block.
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

// Minimal ustar/PAX/GNU tar reader. Returns entries with normalized paths.
function parseTar(buf) {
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
    const meta = 'xLgK'.includes(type); // PAX header, GNU long name, global PAX, GNU long link
    const hdrSize = num(h, 124, 12);
    const size = meta || nextSize === null ? hdrSize : nextSize;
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

    const magic = field(h, 257, 6);
    let name = field(h, 0, 100);
    if (magic.startsWith('ustar')) {
      const prefix = field(h, 345, 155);
      if (prefix) name = `${prefix}/${name}`;
    }
    if (nextName !== null) name = nextName;
    nextName = null;
    nextSize = null;

    let p = name;
    while (p.startsWith('./')) p = p.slice(2);
    p = p.replace(/\/+$/, '');
    if (p === '' || p === '.') continue;

    const kind =
      type === '5' ? 'dir'
        : type === '2' ? 'link'
          : type === '1' ? 'hardlink'
            : type === '0' || type === '7' ? 'file'
              : 'special';
    out.push({ path: p, kind, size: kind === 'file' ? data.length : 0, mode: num(h, 100, 8) & 0o777, read: () => data });
  }
  return out;
}

// Drop block/line comments, keep string literals (so import specifiers stay visible).
function stripComments(src) {
  let out = '';
  let i = 0;
  const n = src.length;
  while (i < n) {
    const c = src[i];
    const d = src[i + 1];
    if (c === '/' && d === '/') {
      while (i < n && src[i] !== '\n') out += ' ', i++;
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

// Each api/**/*.js must be one self-contained ES module.
function checkFunctionSource(p, text) {
  const code = stripComments(text);
  if (!DEFAULT_EXPORT_RE.test(code)) {
    error(p, 'no default export; use `export default async function (req, env, ctx) {...}` or `export default { async fetch(req, env, ctx) {...} }`');
  }
  for (const re of [IMPORT_RE, REEXPORT_RE]) {
    const m = re.exec(code);
    if (m) error(p, `imports another module (${m[0].trim()}); each function must be one self-contained file, inline the code`);
  }
  if (DYNAMIC_IMPORT_RE.test(code)) error(p, 'dynamic import() loads another module; not available in hoard functions');
  if (REQUIRE_RE.test(code)) error(p, 'require() is not available; functions are ES modules with no imports');
}

// Syntax check each function as an ES module with node --check on a temp .mjs copy.
function syntaxCheck(fns) {
  const problems = [];
  if (fns.length === 0) return problems;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hoard-app-'));
  try {
    fns.forEach((f, i) => {
      const tmp = path.join(dir, `fn${i}.mjs`);
      fs.writeFileSync(tmp, f.text);
      const r = spawnSync(process.execPath, ['--check', tmp], { encoding: 'utf8' });
      if (r.status === 0) return;
      const stderr = r.stderr || '';
      const line = /fn\d+\.mjs:(\d+)/.exec(stderr)?.[1];
      const err = /SyntaxError.*$/m.exec(stderr)?.[0] ?? (stderr.trim().split('\n')[0] || 'syntax check failed');
      problems.push({ path: f.path, msg: `syntax error${line ? ` at line ${line}` : ''}: ${err}` });
    });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
  return problems;
}

const ROOT_URL_PATTERNS = [
  /\b(?:src|href|action|poster)\s*=\s*(["']?)\/(?!\/)/g,
  /\bfetch\(\s*(["'`])\/(?!\/)/g,
  /\burl\(\s*(["']?)\/(?!\/)/g,
  /(["'`])\/api\//g,
];

function checkRootUrls(p, text) {
  const seen = new Set();
  for (const re of ROOT_URL_PATTERNS) {
    for (const m of text.matchAll(re)) {
      const line = (text.slice(0, m.index).match(/\n/g) || []).length + 1;
      const key = `${line}:${m[0]}`;
      if (seen.has(key)) continue;
      seen.add(key);
      warn(p, `line ${line}: root-absolute URL ${m[0].trim()}... ignores the app sub-path; use a relative URL (e.g. "api/todos", "app.js")`);
    }
  }
}

// Apply the server's rules to raw entries. Returns the live (deployable) entries with final paths.
function analyze(raw) {
  const skipped = new Set();
  let live = [];
  for (const e of raw) {
    const bad = pathProblem(e.path);
    if (bad) {
      error(e.path, `${bad}; the server rejects the whole bundle`);
      continue;
    }
    const prefix = skippedPrefix(e.path);
    if (prefix) {
      skipped.add(prefix);
      continue;
    }
    if (e.kind === 'link') error(e.path, 'symlink not allowed');
    else if (e.kind === 'hardlink') error(e.path, 'hardlink not allowed');
    else if (e.kind === 'special') error(e.path, 'device, fifo or socket not allowed');
    else live.push(e);
  }
  for (const p of skipped) warn(p, 'dotfile or __MACOSX entry; the server skips it, so it is not deployed');

  // Strip one shared top-level directory, as the server does.
  const tops = new Set(live.map((e) => e.path.split('/')[0]));
  if (tops.size === 1) {
    const [top] = tops;
    if (live.every((e) => e.path.includes('/') || (e.kind === 'dir' && e.path === top))) {
      for (const e of live) e.path = e.path === top ? '' : e.path.slice(top.length + 1);
    }
  }
  live = live.filter((e) => e.path !== '');

  const seen = new Set();
  for (const e of live) {
    if (seen.has(e.path)) warn(e.path, 'duplicate entry; which copy wins is undefined, keep one');
    seen.add(e.path);
  }

  const files = live.filter((e) => e.kind === 'file');
  if (files.length > MAX_FILES) error('.', `${files.length} files; the server accepts at most ${MAX_FILES}`);
  if (!files.some((f) => f.path === 'index.html')) {
    error('index.html', 'missing at the root; the entry point must be index.html at the top of the bundle');
  }

  let total = 0;
  for (const f of files) {
    total += f.size;
    if (f.size > WARN_FILE_BYTES) warn(f.path, `${fmtBytes(f.size)}; keep files under 10 MB`);
  }
  if (total > WARN_TOTAL_BYTES) warn('.', `total ${fmtBytes(total)}; keep apps under 50 MB`);

  const fns = [];
  for (const f of files) {
    if (f.path.startsWith('api/')) {
      if (!f.path.endsWith('.js')) {
        warn(f.path, 'not served; only api/**/*.js become functions, so this file is unreachable');
        continue;
      }
      const text = f.read().toString('utf8');
      checkFunctionSource(f.path, text);
      fns.push({ path: f.path, text });
    } else if (/\.(html?|js|css)$/i.test(f.path)) {
      checkRootUrls(f.path, f.read().toString('utf8'));
    }
  }
  for (const { path: p, msg } of syntaxCheck(fns)) error(p, msg);

  return { live, files, total };
}

// --- tar writer -----------------------------------------------------------

const octal = (n, width) => n.toString(8).padStart(width, '0');
const pad512 = (buf) => Buffer.alloc((512 - (buf.length % 512)) % 512);

function paxRecord(key, value) {
  const rest = Buffer.byteLength(` ${key}=${value}\n`);
  let len = rest + 1;
  while (String(len).length + rest !== len) len = String(len).length + rest;
  return Buffer.from(`${len} ${key}=${value}\n`);
}

function ustarHeader({ name, prefix = '', mode, size, mtime, type }) {
  const h = Buffer.alloc(512, 0);
  h.write(name, 0, 100, 'utf8');
  h.write(octal(mode, 7), 100, 8, 'ascii');
  h.write(octal(0, 7), 108, 8, 'ascii');
  h.write(octal(0, 7), 116, 8, 'ascii');
  h.write(octal(size, 11), 124, 12, 'ascii');
  h.write(octal(mtime, 11), 136, 12, 'ascii');
  h.write('        ', 148, 8, 'ascii');
  h.write(type, 156, 1, 'ascii');
  h.write('ustar\u000000', 257, 8, 'ascii');
  h.write(prefix, 345, 155, 'utf8');
  let sum = 0;
  for (const b of h) sum += b;
  h.write(`${octal(sum, 6)}\0 `, 148, 8, 'ascii');
  return h;
}

// Split a long name into ustar name+prefix, or null when it needs a PAX header.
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

function tarEntry(name, type, data, mode, mtime) {
  const parts = [];
  let short = splitName(name);
  if (!short) {
    const rec = paxRecord('path', name);
    parts.push(
      ustarHeader({ name: `PaxHeaders/${path.posix.basename(name)}`, mode: 0o644, size: rec.length, mtime: 0, type: 'x' }),
      rec,
      pad512(rec),
    );
    short = { name: name, prefix: '' };
  }
  parts.push(ustarHeader({ ...short, mode, size: data.length, mtime, type }), data, pad512(data));
  return parts;
}

function buildTar(entries) {
  const chunks = [];
  for (const e of entries) {
    const isDir = e.kind === 'dir';
    const data = isDir ? Buffer.alloc(0) : e.read();
    if (data.length > MAX_TAR_FILE_BYTES) throw new Error(`${e.path} too large for tar`);
    chunks.push(...tarEntry(isDir ? `${e.path}/` : e.path, isDir ? '5' : '0', data, e.mode ?? (isDir ? 0o755 : 0o644), e.mtime ?? 0));
  }
  chunks.push(Buffer.alloc(1024));
  return Buffer.concat(chunks);
}

// --- main -----------------------------------------------------------------

function main() {
  const args = process.argv.slice(2);
  let input;
  let outFile;
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '-h' || args[i] === '--help') {
      console.log(USAGE);
      return 0;
    }
    if (args[i] === '--out') outFile = args[++i];
    else if (input === undefined) input = args[i];
    else return usage('too many arguments');
  }
  if (!input) return usage('missing input');
  if (args.includes('--out') && !outFile) return usage('--out needs a file name');

  let st;
  try {
    st = fs.statSync(input);
  } catch (e) {
    console.error(`cannot read ${input}: ${e.message}`);
    return 2;
  }

  const outAbs = outFile ? path.resolve(outFile) : null;
  let raw;
  if (st.isDirectory()) {
    raw = walkDir(input, outAbs);
  } else {
    if (outFile) return usage('--out only applies to a directory input');
    const buf = fs.readFileSync(input);
    if ((buf[0] === 0x50 && buf[1] === 0x4b) || input.toLowerCase().endsWith('.zip')) {
      console.log(`ERROR ${input}: zip input is not supported; use --out to build a tar.gz from the app directory`);
      return 1;
    }
    try {
      const tar = buf[0] === 0x1f && buf[1] === 0x8b ? zlib.gunzipSync(buf) : buf;
      raw = parseTar(tar);
    } catch (e) {
      console.log(`ERROR ${input}: not a readable gzipped tar: ${e.message}`);
      return 1;
    }
  }

  const { live, files, total } = analyze(raw);
  for (const i of issues) console.log(`${i.level} ${i.path}: ${i.msg}`);
  const errors = issues.filter((i) => i.level === 'ERROR').length;
  const warnings = issues.length - errors;
  console.log(`${errors} error(s), ${warnings} warning(s); ${files.length} files, ${fmtBytes(total)}`);

  if (outFile) {
    if (errors) {
      console.log(`not writing ${outFile}: fix errors first`);
      return 1;
    }
    const tar = buildTar(live.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0)));
    fs.writeFileSync(outFile, zlib.gzipSync(tar, { level: 9 }));
    console.log(`wrote ${outFile}: ${files.length} files, ${fmtBytes(total)} (gzip ${fmtBytes(fs.statSync(outFile).size)})`);
  }
  return errors ? 1 : 0;
}

function usage(reason) {
  console.error(`${reason}\n${USAGE}`);
  return 2;
}

try {
  process.exitCode = main();
} catch (e) {
  console.error(`validate failed: ${e.message}`);
  process.exitCode = 2;
}
