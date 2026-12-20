// Zero-dependency Hoard web app with native View Transitions.
const API = "/_hoard/api/v1";
const CSRF = "X-Hoard-CSRF";
const DEFAULT_CHUNK = 50 * 1024 * 1024;
const TTL_PRESETS = [
  { value: "1h", label: "1 hour", ms: 3_600_000 },
  { value: "24h", label: "24 hours", ms: 86_400_000 },
  { value: "3d", label: "3 days", ms: 3 * 86_400_000 },
  { value: "7d", label: "7 days", ms: 7 * 86_400_000 },
  { value: "30d", label: "30 days", ms: 30 * 86_400_000 },
  { value: "never", label: "Never expire", ms: null },
];
const TABS = [
  { id: "files", path: "/", label: "Files", icon: "upload" },
  { id: "keys", path: "/keys", label: "API keys", icon: "key" },
  { id: "settings", path: "/settings", label: "Settings", icon: "sliders" },
];

// Minimal crisp inline SVG icons (Lucide-style 24x24 strokes)
const ICONS = {
  upload: `<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/>`,
  key: `<path d="m15.5 7.5 2.3 2.3a1 1 0 0 0 1.4 0l2.1-2.1a1 1 0 0 0 0-1.4L19 4"/><path d="m21 2-9.6 9.6"/><circle cx="7.5" cy="15.5" r="5.5"/>`,
  sliders: `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`,
  sun: `<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>`,
  moon: `<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`,
  logout: `<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><line x1="21" y1="12" x2="9" y2="12"/>`,
  clock: `<circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>`,
  chevDown: `<polyline points="6 9 12 15 18 9"/>`,
  chevLeft: `<polyline points="15 18 9 12 15 6"/>`,
  chevRight: `<polyline points="9 18 15 12 9 6"/>`,
  search: `<circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/>`,
  copy: `<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`,
  check: `<polyline points="20 6 9 17 4 12"/>`,
  ext: `<path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><polyline points="15 3 21 3 21 9"/><line x1="10" y1="14" x2="21" y2="3"/>`,
  download: `<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/>`,
  trash: `<polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6M14 11v6M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/>`,
  play: `<polygon points="6 3 20 12 6 21 6 3" fill="currentColor"/>`,
  x: `<line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>`,
  file: `<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/>`,
  plus: `<line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/>`,
};

function icon(name, cls = "icon") {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 24 24");
  s.setAttribute("fill", "none");
  s.setAttribute("stroke", "currentColor");
  s.setAttribute("stroke-width", "2");
  s.setAttribute("stroke-linecap", "round");
  s.setAttribute("stroke-linejoin", "round");
  s.setAttribute("aria-hidden", "true");
  s.setAttribute("class", cls);
  s.innerHTML = ICONS[name] || "";
  return s;
}

function el(tag, attrs = {}, ...kids) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") node.className = v;
    else if (k === "style" && typeof v === "object") Object.assign(node.style, v);
    else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === "value") node.value = v;
    else if (k === "checked" || k === "disabled" || k === "required" || k === "muted" || k === "controls" || k === "playsInline" || k === "inert") {
      node[k] = Boolean(v);
    } else node.setAttribute(k, v === true ? "" : String(v));
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    node.append(typeof kid === "string" || typeof kid === "number" ? document.createTextNode(String(kid)) : kid);
  }
  return node;
}

// --- Watchdog-guarded native View Transitions ---
let activeVT = 0;
function withVT(update, dir = "none") {
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  if (!document.startViewTransition || reduced || document.visibilityState !== "visible") {
    update();
    return;
  }
  let done = false;
  const run = () => {
    if (done) return;
    done = true;
    update();
  };
  const root = document.documentElement;
  if (dir !== "none") root.dataset.vtDir = dir;
  activeVT += 1;
  const settle = () => {
    activeVT -= 1;
    if (activeVT === 0) delete root.dataset.vtDir;
  };
  let vt;
  try {
    vt = document.startViewTransition(run);
  } catch {
    settle();
    run();
    return;
  }
  vt.ready.catch(() => {});
  vt.updateCallbackDone.catch(() => {});
  vt.finished.catch(() => {}).finally(settle);
  setTimeout(() => {
    if (done) return;
    vt.skipTransition?.();
    run();
  }, 450);
}

// --- Formatters ---
function formatBytes(n) {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0, v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v >= 10 || i === 0 ? Math.round(v) : v.toFixed(1)} ${u[i]}`;
}
function relativeTime(ms) {
  if (ms === null || ms === undefined) return "Never";
  const s = Math.round((Date.now() - ms) / 1000);
  if (s < 45) return "just now";
  const m = Math.round(s / 60);
  if (m < 45) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 36) return `${h}h ago`;
  const d = Math.round(h / 24);
  return d < 30 ? `${d}d ago` : new Date(ms).toLocaleDateString();
}
function expiryLabel(exp) {
  if (exp === null || exp === undefined) return "Never expires";
  const diff = exp - Date.now();
  if (diff <= 0) return "Expired";
  const m = Math.ceil(diff / 60_000);
  if (m < 60) return `Expires in ${m}m`;
  const h = Math.round(diff / 3_600_000);
  return h < 48 ? `Expires in ${h}h` : `Expires in ${Math.round(diff / 86_400_000)}d`;
}
function parseTtlMs(spec) {
  const m = /^(\d+)([smhd])$/.exec((spec || "").trim().toLowerCase());
  if (!m) return null;
  return Number(m[1]) * ({ s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 }[m[2]] || 0);
}
function ttlOptions(cfg) {
  const maxMs = parseTtlMs(cfg?.maxFileTtl);
  const allowNever = cfg?.allowNeverExpire ?? true;
  return TTL_PRESETS.filter((o) => (o.value === "never" ? allowNever : maxMs === null || o.ms <= maxMs));
}
function ttlLabel(spec) {
  const s = (spec || "").trim().toLowerCase();
  return TTL_PRESETS.find((o) => o.value === s)?.label || s || "3 days";
}
function mediaKind(ct) {
  const c = (ct || "").toLowerCase();
  if (c.startsWith("image/") && !c.includes("svg")) return "image";
  if (c.startsWith("video/")) return "video";
  if (c.startsWith("audio/")) return "audio";
  return "other";
}
function fileExt(name) {
  const d = name.lastIndexOf(".");
  return d > 0 && d < name.length - 1 ? name.slice(d + 1, d + 7).toUpperCase() : "FILE";
}

// --- API & Chunked XHR Upload ---
async function apiReq(method, path, body) {
  const headers = {};
  if (method !== "GET" && method !== "HEAD") headers[CSRF] = "1";
  let payload;
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const res = await fetch(API + path, { method, headers, body: payload, credentials: "same-origin" });
  const text = await res.text();
  if (!res.ok) {
    let msg = `Request failed (${res.status})`;
    try { msg = JSON.parse(text)?.error?.message || msg; } catch {}
    const err = new Error(msg);
    err.status = res.status;
    throw err;
  }
  return text ? JSON.parse(text) : null;
}

function xhrPut(path, blob, ctype, onProg, signal) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(new DOMException("Aborted", "AbortError"));
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", API + path, true);
    xhr.withCredentials = true;
    xhr.setRequestHeader(CSRF, "1");
    xhr.setRequestHeader("Content-Type", ctype);
    const abort = () => xhr.abort();
    signal?.addEventListener("abort", abort, { once: true });
    const done = () => signal?.removeEventListener("abort", abort);
    if (onProg) xhr.upload.onprogress = (e) => onProg(e.loaded, e.lengthComputable ? e.total : blob.size);
    xhr.onabort = () => { done(); reject(new DOMException("Aborted", "AbortError")); };
    xhr.onerror = () => { done(); const e = new Error("Network error while uploading."); e.status = 0; reject(e); };
    xhr.onload = () => {
      done();
      if (xhr.status >= 200 && xhr.status < 300) return resolve(xhr.responseText ? JSON.parse(xhr.responseText) : null);
      let msg = `Upload failed (${xhr.status})`;
      try { msg = JSON.parse(xhr.responseText)?.error?.message || msg; } catch {}
      const e = new Error(msg);
      e.status = xhr.status;
      reject(e);
    };
    xhr.send(blob);
  });
}

async function uploadFile(file, { ttl, chunkSizeBytes, signal, onProgress }) {
  const limit = chunkSizeBytes || DEFAULT_CHUNK;
  const ctype = file.type || "application/octet-stream";
  if (file.size <= limit) {
    const q = ttl ? `?ttl=${encodeURIComponent(ttl)}` : "";
    return xhrPut(`/files/upload/${encodeURIComponent(file.name || "file")}${q}`, file, ctype, (l, t) => onProgress?.(l, t), signal);
  }
  const init = await apiReq("POST", "/files/uploads", { filename: file.name || "file", size: file.size, contentType: ctype, ttl: ttl || "" });
  const cs = Math.max(1, init.chunkSize || limit);
  const totalChunks = Math.ceil(file.size / cs);
  try {
    let uploaded = 0;
    for (let i = 0; i < totalChunks; i++) {
      const slice = file.slice(i * cs, Math.min(file.size, (i + 1) * cs));
      for (let attempt = 0; ; attempt++) {
        try {
          await xhrPut(`/files/uploads/${encodeURIComponent(init.uploadId)}/chunks/${i}`, slice, "application/octet-stream",
            (l) => onProgress?.(Math.min(file.size, uploaded + l), file.size, i, totalChunks), signal);
          break;
        } catch (err) {
          if (!((err.status === 0 || err.status >= 500) && attempt < 2 && !signal?.aborted)) throw err;
          await new Promise((r) => setTimeout(r, 400 * (attempt + 1)));
        }
      }
      uploaded += slice.size;
      onProgress?.(uploaded, file.size, i + 1, totalChunks);
    }
    return await apiReq("POST", `/files/uploads/${encodeURIComponent(init.uploadId)}/complete`, { chunks: totalChunks });
  } catch (err) {
    apiReq("DELETE", `/files/uploads/${encodeURIComponent(init.uploadId)}`).catch(() => {});
    throw err;
  }
}

// --- Toasts ---
function toast(msg, { err = false, action } = {}) {
  const box = document.getElementById("toasts");
  const t = el("div", { class: `toast${err ? " err" : ""}` }, el("span", { style: { flex: "1" } }, msg));
  if (action) {
    t.append(el("button", { type: "button", class: "btn btn-outline", style: { height: "26px", padding: "0 10px", fontSize: "12px" }, onClick: action.onClick }, action.label));
  }
  box.append(t);
  setTimeout(() => t.remove(), 4200);
}

// --- App State ---
const state = {
  config: null,
  user: null,
  tab: tabFromPath(location.pathname),
  authMode: "sign-in",
  authErr: "",
  files: [],
  filesLoaded: false,
  storageBytes: 0,
  limitBytes: 0,
  uploads: [],
  ttlChoice: "__default__",
  dragging: false,
  dragDepth: 0,
  filter: "all",
  search: "",
  previewId: null,
  morphId: null,
  freshId: null,
  keys: [],
  keysLoaded: false,
  revealedKey: null,
};

function tabFromPath(p) {
  if (p.startsWith("/keys")) return "keys";
  if (p.startsWith("/settings")) return "settings";
  return "files";
}

function visibleFiles() {
  const now = Date.now();
  const q = state.search.trim().toLowerCase();
  return state.files.filter((f) => {
    if (f.expiresAt !== null && f.expiresAt <= now) return false;
    const k = mediaKind(f.contentType);
    if (state.filter === "video" && k !== "video") return false;
    if (state.filter === "image" && k !== "image") return false;
    if (state.filter === "other" && (k === "video" || k === "image")) return false;
    return !q || f.filename.toLowerCase().includes(q) || f.contentType.toLowerCase().includes(q);
  });
}

function activeFiles() {
  const now = Date.now();
  return state.files.filter((f) => f.expiresAt === null || f.expiresAt > now);
}

// --- Actions ---
async function boot() {
  try {
    const [cfg, me] = await Promise.all([apiReq("GET", "/config"), apiReq("GET", "/me")]);
    state.config = cfg;
    state.user = me.user;
    state.authMode = cfg.needsBootstrap ? "sign-up" : "sign-in";
    state.limitBytes = cfg.maxStorageBytes || 0;
    render();
    if (state.user) loadTabData(state.tab);
  } catch (err) {
    document.getElementById("app").replaceChildren(
      el("div", { class: "auth-wrap" }, el("div", { class: "stack", style: { alignItems: "center" } },
        el("img", { src: "/logo.svg", alt: "", class: "brand-mark", style: { width: "40px", height: "40px" } }),
        el("p", { class: "alert-err" }, err.message || "Could not reach Hoard."),
        el("button", { type: "button", class: "btn btn-outline", onClick: boot }, "Retry"),
      )),
    );
  }
}

async function loadTabData(tab) {
  if (tab === "files") {
    try {
      const res = await apiReq("GET", "/files");
      state.files = res.files;
      state.storageBytes = res.storageBytes;
      state.limitBytes = res.limitBytes;
      state.filesLoaded = true;
      render();
    } catch (err) { toast(err.message, { err: true }); }
  } else if (tab === "keys") {
    try {
      const res = await apiReq("GET", "/api-keys");
      state.keys = res.apiKeys;
      state.keysLoaded = true;
      render();
    } catch (err) { toast(err.message, { err: true }); }
  }
}

function goTab(next) {
  if (next === state.tab) return;
  const from = TABS.findIndex((t) => t.id === state.tab);
  const to = TABS.findIndex((t) => t.id === next);
  history.pushState(null, "", TABS[to]?.path || "/");
  withVT(() => { state.tab = next; render(); }, to > from ? "forward" : "back");
  loadTabData(next);
}

function startUploads(incoming) {
  const ttl = state.ttlChoice === "__default__" ? undefined : state.ttlChoice;
  const maxBytes = state.config?.maxFileUploadBytes || 5 * 1024 * 1024 * 1024;
  const batch = [];
  for (const file of incoming) {
    if (file.size > maxBytes) { toast(`${file.name} exceeds ${formatBytes(maxBytes)}.`, { err: true }); continue; }
    const k = mediaKind(file.type);
    batch.push({
      file,
      entry: {
        id: `up-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
        filename: file.name || "pasted-file",
        contentType: file.type || "application/octet-stream",
        previewUrl: k === "image" || k === "video" ? URL.createObjectURL(file) : null,
        size: file.size, loaded: 0, chunkIndex: 0, totalChunks: 0, error: "",
        controller: new AbortController(),
      },
    });
  }
  if (!batch.length) return;
  withVT(() => {
    state.uploads = [...batch.map((b) => b.entry), ...state.uploads];
    render();
  });

  for (const { file, entry } of batch) {
    uploadFile(file, {
      ttl,
      chunkSizeBytes: state.config?.chunkSizeBytes,
      signal: entry.controller.signal,
      onProgress(loaded, _total, chunkIndex, totalChunks) {
        entry.loaded = loaded;
        entry.chunkIndex = chunkIndex;
        entry.totalChunks = totalChunks;
        const pct = entry.size > 0 ? Math.min(100, Math.round((loaded / entry.size) * 100)) : 100;
        const card = document.querySelector(`[data-upload-id="${entry.id}"]`);
        if (card) {
          card.querySelector(".upload-pct").textContent = `${pct}%`;
          card.querySelector(".upload-fill").style.width = `${pct}%`;
          card.querySelector(".upload-sub").textContent =
            `${formatBytes(loaded)} / ${formatBytes(entry.size)}` +
            (totalChunks > 1 ? ` · chunk ${Math.min((chunkIndex || 0) + 1, totalChunks)}/${totalChunks}` : "");
        }
      },
    })
      .then((res) => {
        if (entry.previewUrl) URL.revokeObjectURL(entry.previewUrl);
        withVT(() => {
          state.uploads = state.uploads.filter((u) => u.id !== entry.id);
          state.files = [res.file, ...state.files.filter((f) => f.id !== res.file.id)];
          state.storageBytes += res.file.size;
          state.freshId = res.file.id;
          render();
        });
        setTimeout(() => { if (state.freshId === res.file.id) { state.freshId = null; render(); } }, 2200);
        toast(`Uploaded ${res.file.filename}`, {
          action: { label: "Copy link", onClick: () => navigator.clipboard.writeText(res.file.url).catch(() => toast("Copy failed.", { err: true })) },
        });
      })
      .catch((err) => {
        if (entry.controller.signal.aborted) {
          if (entry.previewUrl) URL.revokeObjectURL(entry.previewUrl);
          withVT(() => { state.uploads = state.uploads.filter((u) => u.id !== entry.id); render(); });
          return;
        }
        entry.error = err.message || "Upload failed.";
        render();
      });
  }
}

function openPreview(id) {
  state.morphId = id;
  render();
  requestAnimationFrame(() => withVT(() => { state.previewId = id; render(); }));
}
function closePreview() {
  if (!state.previewId) return;
  const id = state.previewId;
  state.morphId = id;
  withVT(() => { state.previewId = null; render(); });
  setTimeout(() => { if (state.morphId === id && !state.previewId) { state.morphId = null; render(); } }, 450);
}
function stepPreview(delta) {
  const vis = visibleFiles();
  const idx = vis.findIndex((f) => f.id === state.previewId);
  if (idx < 0 || vis.length <= 1) return;
  const next = vis[(idx + delta + vis.length) % vis.length];
  state.morphId = next.id;
  withVT(() => { state.previewId = next.id; render(); });
}

async function changeExpiry(id, ttl) {
  try {
    const res = await apiReq("PATCH", `/files/${encodeURIComponent(id)}`, { ttl });
    state.files = state.files.map((f) => (f.id === res.file.id ? res.file : f));
    toast("Expiry updated.");
    render();
  } catch (err) { toast(err.message, { err: true }); }
}

async function deleteFile(id) {
  const prev = state.files;
  const prevBytes = state.storageBytes;
  const hit = state.files.find((f) => f.id === id);
  if (state.previewId === id) { state.previewId = null; state.morphId = null; }
  withVT(() => {
    state.files = state.files.filter((f) => f.id !== id);
    if (hit) state.storageBytes = Math.max(0, state.storageBytes - hit.size);
    render();
  });
  try {
    await apiReq("DELETE", `/files/${encodeURIComponent(id)}`);
  } catch (err) {
    state.files = prev;
    state.storageBytes = prevBytes;
    toast(err.message, { err: true });
    render();
  }
}

// --- Shared Widgets ---
function copyBtn(text, label = "Copy link", primary = false, extraCls = "") {
  const b = el("button", { type: "button", class: `btn ${primary ? "btn-primary" : "btn-outline"} ${extraCls}` },
    icon("copy", "icon-sm"), el("span", {}, label));
  b.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(text);
      b.classList.add("btn-copied");
      b.replaceChildren(icon("check", "icon-sm"), el("span", {}, "Copied"));
      setTimeout(() => {
        b.classList.remove("btn-copied");
        b.replaceChildren(icon("copy", "icon-sm"), el("span", {}, label));
      }, 1800);
    } catch { toast("Copy failed.", { err: true }); }
  });
  return b;
}

function inlineConfirm({ label, aria, triggerBuilder, onConfirm }) {
  const wrap = el("span", { class: "confirm-row" });
  let timer;
  const showIdle = () => {
    clearTimeout(timer);
    wrap.replaceChildren(triggerBuilder(() => {
      withVT(() => {
        wrap.replaceChildren(
          el("button", { type: "button", class: "btn btn-danger", style: { height: "32px", padding: "0 10px", fontSize: "12px" }, "aria-label": aria, onClick: () => { clearTimeout(timer); onConfirm(); } }, label),
          el("button", { type: "button", class: "btn btn-ghost", style: { height: "32px", padding: "0 8px", fontSize: "12px" }, onClick: () => withVT(showIdle) }, "Cancel"),
        );
      });
      timer = setTimeout(() => { if (wrap.isConnected) withVT(showIdle); }, 5000);
    }));
  };
  showIdle();
  return wrap;
}

function expirySelect(file, pill) {
  const opts = ttlOptions(state.config);
  const sel = el("select", {
    "aria-label": pill ? "Change expiry" : `Expiry for ${file.filename}: ${expiryLabel(file.expiresAt)}`,
    onChange: (e) => { if (e.target.value) changeExpiry(file.id, e.target.value); },
  },
    el("option", { value: "", disabled: true, selected: true }, pill ? "Change expiry" : expiryLabel(file.expiresAt)),
    ...opts.map((o) => el("option", { value: o.value }, o.label)),
  );
  sel.value = "";
  return el("span", { class: pill ? "pill-select" : `inline-select${file.expiresAt === null ? " never" : ""}` },
    sel, icon("chevDown", "icon-sm chev"));
}

// --- Views ---
function renderAuth() {
  const canSignUp = state.config.needsBootstrap || state.config.signupMode === "open";
  const isUp = state.authMode === "sign-up";
  const nameIn = el("input", { id: "auth-name", class: "input", type: "text", required: true, autocomplete: "name", placeholder: "Sharath" });
  const emailIn = el("input", { id: "auth-email", class: "input", type: "email", required: true, autocomplete: "email", placeholder: "you@example.com" });
  const pwIn = el("input", { id: "auth-password", class: "input", type: "password", required: true, minlength: isUp ? 8 : null, autocomplete: isUp ? "new-password" : "current-password", placeholder: isUp ? "At least 8 characters" : "••••••••" });
  const submit = el("button", { type: "submit", class: "btn btn-primary btn-lg", style: { width: "100%" } }, isUp ? "Create account" : "Sign in");

  const form = el("form", {
    class: "panel form-stack",
    onSubmit: async (e) => {
      e.preventDefault();
      state.authErr = "";
      submit.disabled = true;
      submit.textContent = "Working…";
      try {
        if (isUp) await apiReq("POST", "/auth/sign-up", { name: nameIn.value, email: emailIn.value, password: pwIn.value });
        else await apiReq("POST", "/auth/sign-in", { email: emailIn.value, password: pwIn.value });
        const [cfg, me] = await Promise.all([apiReq("GET", "/config"), apiReq("GET", "/me")]);
        withVT(() => {
          state.config = cfg;
          state.user = me.user;
          state.tab = "files";
          state.filesLoaded = false;
          render();
        });
        history.replaceState(null, "", "/");
        loadTabData("files");
      } catch (err) {
        state.authErr = err.message || "Authentication failed.";
        render();
      }
    },
  },
    state.authErr && el("div", { class: "alert-err", role: "alert" }, state.authErr),
    isUp && el("div", { class: "field" }, el("label", { for: "auth-name" }, "Name"), nameIn),
    el("div", { class: "field" }, el("label", { for: "auth-email" }, "Email"), emailIn),
    el("div", { class: "field" }, el("label", { for: "auth-password" }, "Password"), pwIn),
    submit,
    canSignUp && !state.config.needsBootstrap && el("p", { class: "muted", style: { textAlign: "center", fontSize: "12px", margin: "4px 0 0" } },
      isUp ? "Already have an account? " : "Need an account? ",
      el("button", {
        type: "button",
        style: { border: 0, background: "none", color: "var(--primary)", fontWeight: 600, padding: 0 },
        onClick: () => withVT(() => { state.authErr = ""; state.authMode = isUp ? "sign-in" : "sign-up"; render(); }),
      }, isUp ? "Sign in" : "Create one"),
    ),
  );

  return el("div", { class: "auth-wrap" }, el("div", { class: "auth-box" },
    el("div", { class: "auth-head" },
      el("img", { src: "/logo.svg", alt: "", class: "brand-mark", style: { width: "44px", height: "44px", borderRadius: "10px" } }),
      el("h1", {}, state.config.needsBootstrap ? "Set up your Hoard" : isUp ? "Create an account" : "Sign in to Hoard"),
      el("p", {}, state.config.needsBootstrap ? "Create your account to start dropping videos, photos, and files." : "Private file host with instant shareable links."),
    ),
    form,
  ));
}

function renderFiles() {
  const all = activeFiles();
  const vis = visibleFiles();
  const counts = { all: all.length, video: 0, image: 0, other: 0 };
  for (const f of all) {
    const k = mediaKind(f.contentType);
    if (k === "video") counts.video++;
    else if (k === "image") counts.image++;
    else counts.other++;
  }
  const hasItems = all.length > 0 || state.uploads.length > 0;
  const compact = hasItems && !state.dragging;
  const defLabel = ttlLabel(state.user.defaultFileTtl || state.config.defaultFileTtl);
  const opts = ttlOptions(state.config);

  const fileInput = el("input", {
    type: "file", multiple: true, class: "sr-only", tabindex: "-1", "aria-hidden": "true",
    onChange: (e) => { const list = Array.from(e.target.files || []); e.target.value = ""; startUploads(list); },
  });

  const ttlSel = el("select", { "aria-label": "File expiry", onChange: (e) => { state.ttlChoice = e.target.value; } },
    el("option", { value: "__default__" }, `Default (${defLabel})`),
    ...opts.map((o) => el("option", { value: o.value }, o.label)),
  );
  ttlSel.value = state.ttlChoice;
  const expiryPicker = el("div", { class: "pill-select" }, icon("clock", "icon-sm"), ttlSel, icon("chevDown", "icon-sm chev"));
  expiryPicker.firstChild.style.color = "var(--primary)";

  const chooseBtn = (lg) => el("button", {
    type: "button", class: `btn btn-primary${lg ? " btn-lg" : ""}`,
    onClick: () => fileInput.click(),
  }, icon("upload", "icon-sm"), "Choose files");

  const pct = state.limitBytes > 0 ? Math.min(100, Math.round((state.storageBytes / state.limitBytes) * 100)) : 0;

  const dropzone = el("div", { class: `dropzone${compact ? " compact" : ""}`, "data-dragging": state.dragging ? "true" : "false" },
    compact
      ? el("div", { class: "dz-compact" },
          el("div", { class: "dz-compact-left" },
            el("span", { class: "dz-compact-icon" }, icon("upload")),
            el("div", {},
              el("p", { style: { fontSize: "14px", fontWeight: 500 } }, "Drop files anywhere or paste from clipboard"),
              el("p", { class: "muted", style: { fontSize: "12px" } }, `Auto-chunks large videos up to ${formatBytes(state.config.maxFileUploadBytes)}.`),
            ),
          ),
          el("div", { class: "dz-actions" }, expiryPicker, chooseBtn(false)),
        )
      : el("div", { class: "dz-hero" },
          el("div", { class: "dz-icon" }, icon("upload", "icon-lg")),
          el("div", {},
            el("h2", {}, state.dragging ? "Release to upload right here" : "Drop videos, photos, or any file"),
            el("p", { style: { marginTop: "6px" } }, "Paste screenshots with ", el("kbd", { class: "kbd" }, "⌘V"), ". Large videos stream in chunks automatically."),
          ),
          el("div", { class: "dz-actions" }, chooseBtn(true), expiryPicker),
        ),
  );

  const searchIn = el("input", {
    type: "search", class: "input", value: state.search, placeholder: "Search files…", "aria-label": "Search files",
    onInput: (e) => { state.search = e.target.value; renderGridOnly(); },
  });

  const gridHost = el("div", { id: "grid-host" }, buildGrid(all, vis, hasItems));

  const root = el("div", {
    class: "stack",
    onDragenter: (e) => { e.preventDefault(); if (++state.dragDepth === 1) withVT(() => { state.dragging = true; render(); }); },
    onDragover: (e) => e.preventDefault(),
    onDragleave: (e) => { e.preventDefault(); state.dragDepth = Math.max(0, state.dragDepth - 1); if (state.dragDepth === 0) withVT(() => { state.dragging = false; render(); }); },
    onDrop: (e) => { e.preventDefault(); state.dragDepth = 0; state.dragging = false; startUploads(Array.from(e.dataTransfer?.files || [])); render(); },
  },
    el("header", { class: "page-head" },
      el("div", {},
        el("div", { class: "page-title" }, el("h1", {}, "Files"), all.length > 0 && el("span", { class: "count-pill mono" }, all.length)),
        el("p", { class: "page-sub" }, "Drop, pick, or paste media for instant shareable links."),
      ),
      state.limitBytes > 0 && el("div", { class: "meter-pill" },
        el("span", { class: "mono" }, el("strong", {}, formatBytes(state.storageBytes)), ` / ${formatBytes(state.limitBytes)}`),
        el("span", { class: "meter-bar", role: "meter", "aria-label": "Storage used", "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": pct },
          el("span", { class: `meter-fill${pct >= 90 ? " danger" : ""}`, style: { width: `${pct}%` } }),
        ),
      ),
    ),
    fileInput,
    dropzone,
    all.length > 0 && el("div", { class: "toolbar" },
      el("div", { class: "filter-bar", role: "group", "aria-label": "Filter by type" },
        ...[["all", "All", counts.all], ["video", "Videos", counts.video], ["image", "Images", counts.image], ["other", "Other", counts.other]].map(([k, lbl, c]) => {
          const active = state.filter === k;
          return el("button", {
            type: "button", class: "filter-btn", "aria-pressed": active ? "true" : "false",
            onClick: () => { if (k !== state.filter) withVT(() => { state.filter = k; render(); }); },
          }, active && el("span", { class: "filter-pill", "aria-hidden": "true" }), el("span", { class: "lbl" }, lbl), el("span", { class: "cnt mono" }, c));
        }),
      ),
      el("div", { class: "search-wrap" }, icon("search"), searchIn),
    ),
    gridHost,
  );
  return root;
}

function renderGridOnly() {
  const host = document.getElementById("grid-host");
  if (!host) return;
  const all = activeFiles();
  host.replaceChildren(buildGrid(all, visibleFiles(), all.length > 0 || state.uploads.length > 0));
}

function buildGrid(all, vis, hasItems) {
  if (!state.filesLoaded) {
    return el("div", { class: "grid", "aria-busy": "true" }, el("div", { class: "skeleton" }), el("div", { class: "skeleton" }), el("div", { class: "skeleton" }));
  }
  if (!hasItems) {
    return el("div", { class: "empty-box" },
      el("p", { style: { fontWeight: 600 } }, "Your hoard is empty"),
      el("p", { class: "muted", style: { fontSize: "13px", maxWidth: "360px" } }, "Every file you drop above appears right here with instant preview and a copyable link."),
    );
  }
  if (!vis.length && !state.uploads.length) {
    return el("div", { class: "empty-box" },
      el("p", { style: { fontWeight: 600 } }, "No matching files"),
      el("p", { class: "muted", style: { fontSize: "13px" } }, "Try switching filters or clearing your search."),
    );
  }

  return el("div", { class: "grid" },
    ...state.uploads.map((u) => {
      const k = mediaKind(u.contentType);
      const pct = u.size > 0 ? Math.min(100, Math.round((u.loaded / u.size) * 100)) : 100;
      return el("article", { class: `card ${u.error ? "failed" : "uploading"}`, "data-upload-id": u.id, style: { viewTransitionName: `file-card-${u.id}` } },
        el("div", { class: "thumb" },
          u.previewUrl && k === "image" && el("img", { src: u.previewUrl, alt: u.filename, style: { opacity: 0.55 } }),
          u.previewUrl && k === "video" && el("video", { src: u.previewUrl, muted: true, playsInline: true, preload: "metadata", style: { opacity: 0.55 } }),
          el("div", { class: "upload-overlay" },
            u.error
              ? el("p", { style: { color: "var(--danger)", fontSize: "12px", textAlign: "center", margin: 0 } }, u.error)
              : [
                  el("span", { class: "upload-pct mono" }, `${pct}%`),
                  el("div", { class: "upload-bar" }, el("div", { class: "upload-fill", style: { width: `${pct}%` } })),
                  el("span", { class: "upload-sub muted mono", style: { fontSize: "11px" } }, `${formatBytes(u.loaded)} / ${formatBytes(u.size)}`),
                ],
          ),
        ),
        el("div", { class: "card-body", style: { flexDirection: "row", alignItems: "center", justifyContent: "space-between" } },
          el("div", { style: { minWidth: 0 } },
            el("div", { class: "truncate", style: { fontSize: "14px", fontWeight: 500 } }, u.filename),
            el("div", { class: "muted", style: { fontSize: "12px" } }, u.error ? "Upload failed" : "Uploading…"),
          ),
          el("button", {
            type: "button", class: "btn btn-ghost btn-icon", "aria-label": u.error ? `Dismiss ${u.filename}` : `Cancel ${u.filename}`,
            onClick: () => (u.error ? withVT(() => { if (u.previewUrl) URL.revokeObjectURL(u.previewUrl); state.uploads = state.uploads.filter((x) => x.id !== u.id); render(); }) : u.controller.abort()),
          }, icon("x")),
        ),
      );
    }),
    ...vis.map((f) => {
      const k = mediaKind(f.contentType);
      const isMorph = state.morphId === f.id && state.previewId !== f.id;
      const isFresh = state.freshId === f.id;
      return el("article", {
        class: `card${isFresh ? " fresh" : ""}${state.previewId === f.id ? " hidden-stage" : ""}`,
        style: isMorph ? {} : { viewTransitionName: `file-card-${f.id}` },
      },
        el("button", {
          type: "button", class: "thumb", "aria-label": `Preview ${f.filename}`,
          style: isMorph ? { viewTransitionName: "active-file-media" } : {},
          onClick: () => openPreview(f.id),
        },
          k === "image"
            ? el("img", { src: f.url, alt: f.filename, loading: "lazy" })
            : k === "video"
              ? [el("video", { src: f.url, preload: "metadata", muted: true, playsInline: true }), el("span", { class: "play-badge" }, icon("play"))]
              : el("div", { class: "fallback-glyph" }, icon("file", "icon-lg"), el("span", { class: "ext-chip mono" }, fileExt(f.filename))),
          el("div", { class: "thumb-badges" },
            (k === "video" || k === "image") && el("span", { class: "badge-chip mono" }, k === "video" ? "Video" : "Photo"),
            isFresh && el("span", { class: "badge-chip badge-live" }, "Live"),
          ),
        ),
        el("div", { class: "card-body" },
          el("div", {},
            el("div", { class: "card-top" },
              el("button", { type: "button", class: "card-name", title: f.filename, onClick: () => openPreview(f.id) }, f.filename),
              el("span", { class: "muted mono", style: { fontSize: "11px", flex: "none" } }, formatBytes(f.size)),
            ),
            el("div", { class: "card-meta" }, el("span", {}, relativeTime(f.createdAt)), el("span", { "aria-hidden": "true" }, "·"), expirySelect(f, false)),
          ),
          el("div", { class: "card-actions" },
            copyBtn(f.url, "Copy link", false, "copy-main"),
            el("a", { class: "btn btn-outline btn-icon", href: f.url, target: "_blank", rel: "noreferrer", title: "Open in new tab", "aria-label": `Open ${f.filename} in new tab` }, icon("ext", "icon-sm")),
            inlineConfirm({
              label: "Delete", aria: `Confirm delete ${f.filename}`, onConfirm: () => deleteFile(f.id),
              triggerBuilder: (arm) => el("button", { type: "button", class: "btn btn-ghost btn-danger-ghost btn-icon", "aria-label": `Delete ${f.filename}`, title: "Delete file", onClick: arm }, icon("trash", "icon-sm")),
            }),
          ),
        ),
      );
    }),
  );
}

function renderStage() {
  const vis = visibleFiles();
  const idx = vis.findIndex((f) => f.id === state.previewId);
  if (idx < 0) return null;
  const f = vis[idx];
  const k = mediaKind(f.contentType);
  const dl = `${f.url}${f.url.includes("?") ? "&" : "?"}download=1`;

  return el("div", { class: "stage", role: "dialog", "aria-modal": "true", "aria-label": f.filename },
    el("div", { class: "stage-bg", "aria-hidden": "true", onClick: closePreview }),
    el("div", { class: "stage-head" },
      el("div", { style: { minWidth: 0 } },
        el("h2", { class: "truncate" }, f.filename),
        el("p", { class: "mono" }, `${formatBytes(f.size)} · ${f.contentType} · ${expiryLabel(f.expiresAt)}${vis.length > 1 ? ` · ${idx + 1} / ${vis.length}` : ""}`),
      ),
      el("button", { type: "button", class: "btn btn-outline btn-icon", "aria-label": "Close", onClick: closePreview }, icon("x")),
    ),
    el("div", { class: "stage-mid" },
      vis.length > 1 && el("button", { type: "button", class: "btn btn-outline btn-icon hide-sm", "aria-label": "Previous file", onClick: () => stepPreview(-1) }, icon("chevLeft")),
      el("div", { class: "stage-media" },
        k === "image"
          ? el("img", { src: f.url, alt: f.filename })
          : k === "video"
            ? el("video", { src: f.url, controls: true, playsInline: true })
            : k === "audio"
              ? el("div", { class: "stage-audio" }, icon("file", "icon-lg"), el("audio", { src: f.url, controls: true }))
              : el("div", { class: "stage-fallback muted" }, icon("file", "icon-lg"), el("p", {}, "Open or download to view this file.")),
      ),
      vis.length > 1 && el("button", { type: "button", class: "btn btn-outline btn-icon hide-sm", "aria-label": "Next file", onClick: () => stepPreview(1) }, icon("chevRight")),
    ),
    el("div", { class: "stage-bar" },
      el("div", { class: "stage-bar-group" },
        copyBtn(f.url, "Copy link", true),
        el("a", { class: "btn btn-outline", href: f.url, target: "_blank", rel: "noreferrer" }, icon("ext", "icon-sm"), "Open"),
        el("a", { class: "btn btn-outline", href: dl }, icon("download", "icon-sm"), "Download"),
      ),
      el("div", { class: "stage-bar-group" },
        expirySelect(f, true),
        inlineConfirm({
          label: "Delete", aria: `Confirm delete ${f.filename}`, onConfirm: () => deleteFile(f.id),
          triggerBuilder: (arm) => el("button", { type: "button", class: "btn btn-ghost btn-danger-ghost btn-icon", "aria-label": `Delete ${f.filename}`, onClick: arm }, icon("trash", "icon-sm")),
        }),
      ),
    ),
  );
}

function renderKeys() {
  const nameIn = el("input", { class: "input", type: "text", placeholder: "Key name (e.g. laptop CLI, agent)", "aria-label": "New API key name" });
  const createBtn = el("button", { type: "submit", class: "btn btn-primary" }, icon("plus", "icon-sm"), "Create key");
  const form = el("form", {
    class: "panel key-form",
    onSubmit: async (e) => {
      e.preventDefault();
      const name = nameIn.value.trim();
      if (!name) return;
      createBtn.disabled = true;
      try {
        const res = await apiReq("POST", "/api-keys", { name });
        withVT(() => {
          state.revealedKey = res.key;
          state.keys = [res.apiKey, ...state.keys];
          render();
        });
        toast("API key created.");
      } catch (err) { toast(err.message, { err: true }); createBtn.disabled = false; }
    },
  }, nameIn, createBtn);

  return el("div", { class: "stack" },
    el("header", {},
      el("div", { class: "page-title" }, el("h1", {}, "API keys")),
      el("p", { class: "page-sub" }, "Use keys with ", el("code", { class: "mono" }, "hoard upload"), ", scripts, or AI agents."),
    ),
    form,
    state.revealedKey && el("div", { class: "secret-box" },
      el("div", { style: { display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
        el("div", {}, el("strong", { style: { fontSize: "14px" } }, "Copy your new API key now"), el("p", { class: "muted", style: { fontSize: "12px", margin: "2px 0 0" } }, "This secret is shown only once.")),
        el("button", { type: "button", class: "btn btn-ghost btn-icon", "aria-label": "Dismiss key", onClick: () => withVT(() => { state.revealedKey = null; render(); }) }, icon("x", "icon-sm")),
      ),
      el("div", { style: { display: "flex", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
        el("code", { class: "secret-code mono", id: "revealed-key" }, state.revealedKey),
        copyBtn(state.revealedKey, "Copy key", true),
      ),
      el("pre", { class: "secret-pre mono" }, `hoard login --url ${location.origin} --token ${state.revealedKey}\nhoard upload video.mp4`),
    ),
    !state.keysLoaded
      ? el("div", { class: "skeleton", style: { height: "72px" } })
      : state.keys.length === 0
        ? el("div", { class: "empty-box" }, el("p", { style: { fontWeight: 600 } }, "No API keys yet"), el("p", { class: "muted", style: { fontSize: "13px" } }, "Create one above to upload from the terminal or agents."))
        : el("div", { class: "key-list" }, ...state.keys.map((k) =>
            el("div", { class: "key-row" },
              el("div", {},
                el("div", { style: { display: "flex", alignItems: "center", gap: "8px" } },
                  el("strong", { style: { fontSize: "14px" } }, k.name),
                  el("code", { class: "mono muted", style: { fontSize: "11px", background: "var(--muted)", padding: "2px 6px", borderRadius: "6px" } }, `${k.prefix}…`),
                ),
                el("p", { class: "muted", style: { fontSize: "12px", margin: "4px 0 0" } }, `Created ${relativeTime(k.createdAt)} · Last used ${relativeTime(k.lastUsedAt)}`),
              ),
              inlineConfirm({
                label: "Revoke", aria: `Confirm revoke ${k.name}`,
                onConfirm: async () => {
                  const prev = state.keys;
                  withVT(() => { state.keys = state.keys.filter((x) => x.id !== k.id); render(); });
                  try { await apiReq("DELETE", `/api-keys/${encodeURIComponent(k.id)}`); toast("API key revoked."); }
                  catch (err) { state.keys = prev; toast(err.message, { err: true }); render(); }
                },
                triggerBuilder: (arm) => el("button", { type: "button", class: "btn btn-outline btn-danger-ghost", "aria-label": `Revoke ${k.name}`, onClick: arm }, icon("trash", "icon-sm"), "Revoke"),
              }),
            ),
          )),
  );
}

function renderSettings() {
  const opts = ttlOptions(state.config);
  const sel = el("select", { id: "default-ttl", class: "select-box", style: { maxWidth: "260px" } },
    el("option", { value: "" }, `Server default (${ttlLabel(state.config.defaultFileTtl)})`),
    ...opts.map((o) => el("option", { value: o.value }, o.label)),
  );
  sel.value = state.user.defaultFileTtl || "";
  const saveBtn = el("button", { type: "submit", class: "btn btn-primary", style: { alignSelf: "flex-start" } }, "Save");

  return el("div", { class: "stack" },
    el("header", {},
      el("div", { class: "page-title" }, el("h1", {}, "Settings")),
      el("p", { class: "page-sub" }, "Configure default file lifetime for your uploads."),
    ),
    el("form", {
      class: "panel form-stack", style: { maxWidth: "520px" },
      onSubmit: async (e) => {
        e.preventDefault();
        saveBtn.disabled = true;
        try {
          const res = await apiReq("PATCH", "/me/settings", { defaultFileTtl: sel.value });
          state.user.defaultFileTtl = res.defaultFileTtl;
          toast("Default expiry saved.");
        } catch (err) { toast(err.message, { err: true }); }
        finally { saveBtn.disabled = false; }
      },
    },
      el("div", { class: "field" },
        el("label", { for: "default-ttl", style: { color: "var(--fg)", fontSize: "14px" } }, "Default file expiry"),
        el("p", { class: "muted", style: { fontSize: "12px", margin: "0 0 6px" } }, "Applied to web and CLI uploads unless you pick a different expiry per file."),
        sel,
      ),
      saveBtn,
    ),
  );
}

// --- Render Root ---
function render() {
  const app = document.getElementById("app");
  if (!state.config) return;
  if (!state.user) {
    app.replaceChildren(renderAuth());
    return;
  }
  const dark = document.documentElement.classList.contains("dark");
  const stage = state.previewId ? renderStage() : null;

  const shell = el("div", { class: "shell", inert: Boolean(stage) },
    el("header", { class: "topbar" },
      el("button", { type: "button", class: "brand-btn", onClick: () => goTab("files") },
        el("img", { src: "/logo.svg", alt: "", class: "brand-mark" }), el("span", { class: "hide-sm" }, "Hoard"),
      ),
      el("nav", { class: "nav", "aria-label": "Primary navigation" },
        ...TABS.map((t) => {
          const active = state.tab === t.id;
          return el("button", { type: "button", class: "nav-btn", "aria-current": active ? "page" : null, onClick: () => goTab(t.id) },
            icon(t.icon), el("span", { class: "hide-sm" }, t.label), active && el("span", { class: "nav-pill", "aria-hidden": "true" }),
          );
        }),
      ),
      el("div", { class: "topbar-right" },
        el("button", {
          type: "button", class: "btn btn-ghost btn-icon", "aria-label": dark ? "Switch to light mode" : "Switch to dark mode",
          onClick: () => {
            const next = !document.documentElement.classList.contains("dark");
            document.documentElement.classList.toggle("dark", next);
            document.documentElement.style.colorScheme = next ? "dark" : "light";
            try { localStorage.setItem("hoard-theme", next ? "dark" : "light"); } catch {}
            render();
          },
        }, icon(dark ? "sun" : "moon")),
        el("span", { class: "user-chip hide-sm" },
          el("span", { class: "avatar" }, state.user.name.slice(0, 1).toUpperCase()),
          el("span", { class: "truncate", style: { maxWidth: "110px" } }, state.user.name),
        ),
        el("button", {
          type: "button", class: "btn btn-ghost btn-icon", "aria-label": "Sign out", title: "Sign out",
          onClick: async () => {
            await apiReq("POST", "/auth/sign-out").catch(() => {});
            const cfg = await apiReq("GET", "/config");
            withVT(() => {
              state.config = cfg;
              state.user = null;
              state.files = [];
              state.keys = [];
              state.previewId = null;
              state.authMode = cfg.needsBootstrap ? "sign-up" : "sign-in";
              render();
            });
            history.replaceState(null, "", "/");
          },
        }, icon("logout")),
      ),
    ),
    el("main", { class: "main" }, state.tab === "files" ? renderFiles() : state.tab === "keys" ? renderKeys() : renderSettings()),
  );

  app.replaceChildren(shell, ...(stage ? [stage] : []));
}

// --- Global Paste, Keyboard, History ---
window.addEventListener("paste", (e) => {
  if (!state.user || state.tab !== "files") return;
  const tag = e.target?.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || e.target?.isContentEditable) return;
  const items = Array.from(e.clipboardData?.files || []);
  if (!items.length) return;
  e.preventDefault();
  const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
  startUploads(items.map((f, i) => {
    if (f.name && f.name !== "image.png") return f;
    const ext = f.type.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "bin";
    return new File([f], `paste-${stamp}${items.length > 1 ? `-${i + 1}` : ""}.${ext}`, { type: f.type });
  }));
});

window.addEventListener("keydown", (e) => {
  if (!state.previewId) return;
  if (e.key === "Escape") closePreview();
  else if (e.key === "ArrowLeft") stepPreview(-1);
  else if (e.key === "ArrowRight") stepPreview(1);
});

window.addEventListener("popstate", () => {
  withVT(() => { state.tab = tabFromPath(location.pathname); render(); });
  if (state.user) loadTabData(state.tab);
});

setInterval(() => { if (state.user && state.tab === "files" && !state.previewId) renderGridOnly(); }, 60_000);
boot();
