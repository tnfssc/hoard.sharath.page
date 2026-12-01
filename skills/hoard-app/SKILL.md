---
name: hoard-app
description: Build and deploy a small web app on hoard.sharath.page, a private file host that also runs apps. An app is a static HTML/CSS/JS front end plus backend functions in api/ with per-app key-value storage, served from a link that expires (TTL up to 7 days). Use when the user asks to build, deploy, host or share a small web app, dashboard, tool, form or API on hoard, and a HOARD_TOKEN is available.
---

# hoard apps

A hoard app is a directory: static files (plain HTML/CSS/JS, no build step) plus backend functions in `api/`, plus per-app key-value storage. You validate it locally, upload it in one request, and get a public URL. The app is gone when its TTL expires.

Apps share hoard's origin; browser storage is visible to other apps on it.

## When to use

- The user wants a small interactive page, dashboard, tool, form, or JSON API shared by link.
- Not for plain files (use `hoard-upload`), anything needing a real database or long-running jobs, or anything needing secrets.

## Setup

Same environment as `hoard-upload`:

- `HOARD_URL`: base URL, e.g. `https://hoard.sharath.page`
- `HOARD_TENANT`: tenant namespace
- `HOARD_TOKEN`: bearer token for that tenant

Check they are set without printing the token: `[ -n "$HOARD_URL" ] && [ -n "$HOARD_TENANT" ] && [ -n "$HOARD_TOKEN" ] && echo ok`. If one is missing, ask the user. Do not mint tokens or fall back to anonymous.

## Writing an app

### Layout

```
myapp/
  index.html        required: entry point, served at the app root
  app.js            static file: plain JS, loaded by index.html
  style.css         static file
  api/
    todos.js        function: GET|POST|DELETE  <app>/api/todos
    stats/index.js  function: any method       <app>/api/stats
```

- Only `index.html` is required. Directories serve their own `index.html`.
- Static files are served with GET/HEAD only and `Cache-Control: no-cache`. Writes go through `api/`.
- Only `api/**/*.js` runs as code. Everything else under `api/` is unreachable.
- Skip `node_modules`, `.git`, and build output. Dotfiles and `__MACOSX` are dropped by the server anyway.

### Relative URLs only

The app lives under a sub-path (`/t/<tenant>/a/<id>/`), so every URL in HTML, CSS and JS must be relative:

```html
<script src="app.js"></script>        <!-- right -->
<script src="/app.js"></script>       <!-- wrong: points at hoard's root -->
```

```js
fetch("api/todos")       // right: resolves to <app>/api/todos
fetch("/api/todos")      // wrong: resolves to hoard's root, not your app
```

Users must open the app URL with its trailing slash (`.../a/<id>/`). Without it, relative URLs resolve one level too high. Give the link with the slash.

### Functions

A request to `api/<p>` runs `api/<p>.js`, or else `api/<p>/index.js`. Any HTTP method reaches it. Use the query string for parameters:

- `api/todos/42` does NOT reach `api/todos.js`. Use `api/todos?id=42`.

Each function file is one self-contained ES module:

```js
export default async function (req, env, ctx) {
  return new Response("hello");
}
```

or equivalently:

```js
export default {
  async fetch(req, env, ctx) {
    return new Response("hello");
  },
};
```

Rules, and why:

- **No `import`, no `require()`, no dynamic `import()`, no npm packages, no other local files.** Each function is loaded alone; put helpers in the same file.
- **Web-standard APIs only.** Functions run in a Cloudflare Workers-style runtime (workerd). Use `fetch`, `Request`, `Response`, `URL`, `URLSearchParams`, `crypto` (`randomUUID()`, `subtle`), `TextEncoder`/`TextDecoder`, streams, `JSON`. There is no filesystem and no `process.env`. Functions have no secrets; only `env.KV` is available.
- `req.url` is the public URL of the request. Use it to read query parameters.
- Outbound `fetch` reaches the public internet only. Localhost and private IP ranges are blocked.
- A function must finish in about 30 seconds. An uncaught exception becomes a 500 response containing the message. Infinite loops get killed and briefly disrupt every app on the host, so bound every loop.

### Key-value storage (`env.KV`)

Per-app, strings only. Store objects with `JSON.stringify` and `JSON.parse`.

```js
await env.KV.put("counter", "5");                       // write a string
const v = await env.KV.get("counter");                  // string | null
await env.KV.delete("counter");
const keys = await env.KV.list({ prefix: "todo:" });    // array of key strings
```

- Limits: key at most 128 bytes, value at most 1 MiB, at most 10,000 keys per app.
- Data belongs to one app and is deleted with it. A redeploy starts with an empty KV.

### Worked example: todo list

This example is valid as written. It is tested by the validator, so copy it verbatim.

#### `myapp/index.html`

```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Todos</title>
</head>
<body>
  <main>
    <h1>Todos</h1>
    <form id="add">
      <input id="text" placeholder="What needs doing?" required maxlength="200">
      <button>Add</button>
    </form>
    <ul id="list"></ul>
  </main>
  <script src="app.js"></script>
</body>
</html>
```

#### `myapp/app.js`

```js
const list = document.querySelector("#list");

async function load() {
  const res = await fetch("api/todos");
  const todos = await res.json();
  list.replaceChildren(...todos.map(render));
}

function render(todo) {
  const li = document.createElement("li");
  li.textContent = todo.text + " ";
  const del = document.createElement("button");
  del.textContent = "x";
  del.onclick = async () => {
    await fetch(`api/todos?id=${encodeURIComponent(todo.id)}`, { method: "DELETE" });
    load();
  };
  li.append(del);
  return li;
}

document.querySelector("#add").addEventListener("submit", async (e) => {
  e.preventDefault();
  const text = document.querySelector("#text").value.trim();
  if (!text) return;
  await fetch("api/todos", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ text }),
  });
  e.target.reset();
  load();
});

load();
```

#### `myapp/api/todos.js`

```js
// GET lists todos, POST adds one, DELETE ?id=... removes one.
// Each todo is stored in env.KV under "todo:<id>".
export default async function (req, env) {
  const json = (data, status = 200) =>
    new Response(JSON.stringify(data), { status, headers: { "content-type": "application/json" } });

  if (req.method === "GET") {
    const keys = await env.KV.list({ prefix: "todo:" });
    const todos = [];
    for (const key of keys) {
      const value = await env.KV.get(key);
      if (value !== null) todos.push(JSON.parse(value));
    }
    todos.sort((a, b) => a.created - b.created);
    return json(todos);
  }

  if (req.method === "POST") {
    const { text } = await req.json();
    if (typeof text !== "string" || !text.trim()) return json({ error: "text required" }, 400);
    const todo = { id: crypto.randomUUID(), text: text.trim().slice(0, 200), created: Date.now() };
    await env.KV.put(`todo:${todo.id}`, JSON.stringify(todo));
    return json(todo, 201);
  }

  if (req.method === "DELETE") {
    const id = new URL(req.url).searchParams.get("id");
    if (!id || id.length > 64) return json({ error: "id required" }, 400);
    await env.KV.delete(`todo:${id}`);
    return json({ ok: true });
  }

  return json({ error: "method not allowed" }, 405);
}
```

## Validate

Run the bundled validator. It applies the server's bundle rules and checks that each function is a valid standalone module. It can also build the tarball:

```bash
node skills/hoard-app/validate.mjs myapp --out .tmp/myapp.tar.gz
```

(`skills/hoard-app/` is the path inside this repo. Use wherever the skill is installed.)

- Exit 0: no errors. Warnings are advisory. Read them, then deploy.
- Exit 1: errors. Each line says `ERROR <path>: <what to fix>`. Fix and rerun. The tarball is written only when there are no errors.
- `node validate.mjs <bundle.tar.gz>` validates an existing tarball. Zip input is rejected; build a tar.gz with `--out` instead.

What it checks: `index.html` at the root (after stripping a single shared top-level directory); no absolute paths, `..`, symlinks, hardlinks or devices; at most 2000 files; each `api/**/*.js` has an `export default`, no imports or `require()`, and passes `node --check`; warnings for root-absolute URLs (`src="/`, `fetch("/`, `url(/`, `"/api/`), skipped dotfiles, non-JS files under `api/`, files over 10 MB, and totals over 50 MB.

## Deploy

```bash
curl -fsS -T .tmp/myapp.tar.gz \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "$HOARD_URL/t/$HOARD_TENANT/apps?ttl=7d"
```

- Success is `201` with JSON: `{"id", "url", "expires_at", "file_count", "size"}`.
- Save the `id` in a `.hoard-app` file next to the app directory, e.g. `echo '{"id":"<id>","url":"<url>"}' > myapp/.hoard-app`. You need it to update or delete the app later. Dotfiles are skipped from bundles, so it is not deployed. The validator prints a `WARN` for it; that is expected.
- `ttl` works like file uploads. Use `7d` or less. Values above the tenant's max are rejected. Omitting it uses the tenant default.
- The bundle is sent as the raw body. Do not use `-F`.

## Verify

Check the front end and one API route against the live app. Use the `url` from the response, which ends in `/`:

```bash
URL="<url from the deploy response>"
curl -fsS "$URL" | head -c 300
curl -fsS "${URL}api/todos"
```

Expect the HTML from `index.html`, and `[]` from the API for a fresh app. If the API returns an error, check the troubleshooting table below before changing anything.

## Changing an app

Updates keep the same `id` and URL, and KV data is kept. Use the `id` from `.hoard-app`.

Whole bundle (use after validating, for larger changes). Replaces all files:

```bash
node skills/hoard-app/validate.mjs myapp --out .tmp/myapp.tar.gz
curl -fsS -X PUT -T .tmp/myapp.tar.gz \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "$HOARD_URL/t/$HOARD_TENANT/apps/<id>"
```

Add `?ttl=7d` to set a new expiry. Without it the expiry is unchanged. Success is `200` with the same JSON as create.

Single file (quick edits). Create or replace one file, or remove one:

```bash
node --check myapp/api/todos.js   # catch syntax errors before upload, for edited api/*.js files
curl -fsS -X PUT -T myapp/api/todos.js \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "$HOARD_URL/t/$HOARD_TENANT/apps/<id>/files/api/todos.js"
curl -fsS -X DELETE -H "Authorization: Bearer $HOARD_TOKEN" \
  "$HOARD_URL/t/$HOARD_TENANT/apps/<id>/files/old.html"
```

- Path rules match bundles: no `..`, no absolute paths, and `api/` files must still pass the validator's function checks.
- The next request runs the new code. Run `node --check` and the validator on edited `api/*.js` files before PUT; a broken function returns 500 for everyone using it.
- Prefer a whole-bundle PUT after several edits, so the local directory and the deployed app match.

Delete the app when the user wants it gone:

```bash
curl -fsS -X DELETE -H "Authorization: Bearer $HOARD_TOKEN" \
  "$HOARD_URL/t/$HOARD_TENANT/apps/<id>"
```

Deleting removes the app's KV data too. If the user needs that data, export it first.

## List apps

```bash
curl -fsS -H "Authorization: Bearer $HOARD_TOKEN" "$HOARD_URL/t/$HOARD_TENANT/apps"
```

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| Validator: `ERROR index.html: missing` | Entry point not at bundle root, or wrapped in an extra folder with other entries | Put `index.html` at the top of the app directory |
| Validator: `ERROR ...: imports another module` or `require()` | Function is not standalone | Inline the helper into the same `api/*.js` file |
| Validator: `syntax error at line N` | Invalid JS in a function | Fix the line; `node --check` on the file reproduces it |
| Deploy `400` (path, symlink, hardlink, file count) | Bundle rule broken | Run the validator on the directory and rebuild with `--out` |
| Deploy `400` about TTL | `ttl` is above the tenant max | Use a shorter `ttl` such as `ttl=3d` |
| Deploy `413` | Over the tenant upload limit | Shrink the app; the user can raise the tenant limit |
| Deploy `401` (`missing bearer token` or invalid) | Missing or wrong `HOARD_TOKEN` | Ask the user for a valid token; do not retry |
| Page loads blank; console shows 404 for `/app.js` or `/api/...` | Absolute URLs | Make them relative: `app.js`, `api/todos` |
| Page 404 or wrong content | URL missing the trailing slash, or wrong `id` | Open `.../a/<id>/` with the slash |
| API returns 404 | No `api/<p>.js` or `api/<p>/index.js` matches | Match the file path; `api/todos/42` needs `api/todos.js` |
| API returns 500 with a message | Uncaught exception in the function | Read the message, fix, redeploy |
| API times out | Over ~30 seconds | Remove long loops; split large work; avoid slow outbound calls |
| `fetch` to `localhost` or a private IP fails | Outbound calls are public internet only | Call public endpoints only |
| `KV.put` fails | Key over 128 bytes, value over 1 MiB, or 10,000 keys | Shorten keys, split large values, or prune |
| Non-GET to a static file is rejected | Static files are GET/HEAD only | Route writes through `api/` |
