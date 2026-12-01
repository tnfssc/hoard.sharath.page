---
name: hoard-app
description: Build and deploy a small web app (static HTML/CSS/JS plus JavaScript functions in api/ with per-app key-value storage) to a hoard server, a self-hosted mini Cloudflare Workers + Pages + Access. Each app gets its own hostname. Use when the user asks to build, deploy, host, update, roll back or share a small web app, tool, dashboard, form or JSON API on hoard, or mentions `hoard deploy`.
---

# hoard apps

A hoard app is a directory. Static files are served as they are; `api/**/*.js` files run as functions; each app gets
its own key-value store (`env.KV`). You write the directory, run `hoard validate`, then `hoard deploy`. You get a URL
like `https://todo.apps.example.com/`. Every deploy is kept, so a rollback is one command.

There is no build step on the server. If the user wants React/Vite/etc., build locally and deploy the output
directory (`dist/`), with any functions copied into `dist/api/`.

## Setup

1. **The `hoard` binary.** The server binary is also the CLI. Check `hoard version`. If it's missing:
   - Download the release build for your OS (`linux`/`darwin`, `amd64`/`arm64`) and put it on PATH:
     `curl -fsSL -o ~/.local/bin/hoard https://github.com/tnfssc/hoard.sharath.page/releases/latest/download/hoard-linux-amd64 && chmod +x ~/.local/bin/hoard`
   - Or build it from the repo: `cd server && go build -o ~/.local/bin/hoard ./cmd/hoard` (Go 1.27).
   - No binary at all: see [Without the binary](#without-the-binary).
2. **Log in** with an API key. The user creates it in the hoard console (**API keys** page) and gives you the key
   (`hrd_...`) and the server URL (the console's address). Don't print the key back.
   ```bash
   printf '%s\n' "$KEY" | hoard login --url https://hoard.example.com   # token on stdin stays out of shell history
   hoard whoami                                                          # server, user, org
   ```
   The login is stored in `~/.config/hoard/config.json` (0600). `HOARD_URL` and `HOARD_TOKEN` env vars override
   it, which is handy in CI. An API key belongs to one org and acts with its creator's role there.
   - The old hoard file host used the same variable names with non-`hrd_` tokens. If `hoard` reports
     `HOARD_TOKEN in the environment is not a hoard API key`, run commands with them unset:
     `env -u HOARD_URL -u HOARD_TOKEN hoard ...` (or `unset HOARD_URL HOARD_TOKEN` in your shell).

Every command takes `--json` (one JSON document on stdout, errors included). Exit codes: 0 ok, 1 failure, 2 usage,
3 invalid bundle, 4 auth, 5 not found, 6 quota or size limit, 7 label taken.

## Writing an app

### Layout and routing

```
todo/
  index.html            GET /            (directories serve their index.html)
  app.js, style.css     GET /app.js ...  (any file outside api/ is public, as is)
  404.html              optional: served with status 404 for missing static paths
  api/
    todos.js            any method  /api/todos
    stats/index.js      any method  /api/stats
    _lib/json.js        helper module, imported by functions (never served as a file)
```

- A request for `/api/<p>` runs `api/<p>.js`, else `api/<p>/index.js`. There are **no path parameters**:
  `/api/todos/42` looks for `api/todos/42.js`. Use the query string: `/api/todos?id=42`.
- Nothing under `api/` is served as a static file. Only `.js` there runs (no `.ts`).
- Static files answer GET and HEAD only (other methods get 405). They are sent with `Cache-Control: no-cache` and an
  ETag, so a deploy shows up on the next load. There is no SPA fallback: unknown paths get `404.html` or a plain 404.
  Use hash routing (`#/settings`) for client-side routes, or add a real `index.html` per route.
- Dotfiles and dot-directories (`.env`, `.well-known/`) are never deployed. `node_modules/` would be deployed as public
  files; keep it out.
- If **every** file is inside one directory (e.g. only `api/`), the server strips that directory. Keep at least one
  file (normally `index.html`) at the root. The validator catches this.

### URLs

The app is the whole origin of its own hostname (`<label>.<apps-domain>`), so both `/api/todos` and `api/todos`
work. `localStorage`, cookies and service workers belong to this app alone. The control plane's session cookie never
reaches your app.

### Functions

Each function is an ES module whose default export handles a web-standard `Request` and returns a `Response`:

```js
export default async function (req, env, ctx) {
  const url = new URL(req.url); // the public URL, e.g. https://todo.apps.example.com/api/todos?id=1
  return Response.json({ hello: url.searchParams.get("name") ?? "world" });
}
```

`export default { async fetch(req, env, ctx) { ... } }` works too. `ctx.waitUntil(promise)` keeps work going after
the response.

- **Imports:** only relative imports of files in the app (`import { json } from "./_lib/json.js"`, also
  `../`, `import()` with a literal path, and `import data from "./data.json" with { type: "json" }`). Bare names
  (`lodash`), `npm:`, `jsr:`, `node:` and `https://` imports fail at boot. To use a library, copy a self-contained ESM
  build of it into `api/_lib/` and import it relatively. Put helpers under `api/` (they are not served as files);
  helpers elsewhere work but anyone can download them.
- **APIs:** web platform globals: `fetch`, `Request`/`Response`/`Headers`, `URL`, `crypto` (`randomUUID`, `subtle`),
  `TextEncoder`/`TextDecoder`, streams, `setTimeout`, `structuredClone`, `atob`/`btoa`. No filesystem, no
  `Deno.env`/`process.env`, no `Buffer`, no `require`. There are **no secrets or environment variables** yet: don't
  put API keys in code (the files are on the server and helpers outside `api/` are public).
- **Outbound `fetch`** reaches the public internet only. Loopback, private ranges and cloud metadata addresses are
  blocked, as are raw sockets and WebSocket clients.
- Uncaught exceptions become a 500 whose body is `Uncaught exception: <message>`. Returning something that isn't a
  `Response` is a 500 too.
- Module-level variables may survive between requests to a warm isolate, but isolates come and go (idle 60 s, at most
  5 min, every deploy). Keep state in `env.KV`.

### Key-value storage: `env.KV`

Per app, strings in and out, kept across deploys and rollbacks, deleted with the app.

```js
await env.KV.put("todo:1", JSON.stringify(todo)); // value must be a string
const raw = await env.KV.get("todo:1"); // string, or null if missing
await env.KV.delete("todo:1"); // missing keys are fine
const keys = await env.KV.list({ prefix: "todo:" }); // array of key strings, sorted, at most 1000
```

Each call is a round trip (it doesn't use CPU time, but it adds latency); fetch many keys with `Promise.all`. There
are no transactions: two requests updating the same key race, so prefer one key per item over one big array.

### Limits

| Limit                       | Value                                                    | When exceeded                           |
| --------------------------- | -------------------------------------------------------- | --------------------------------------- |
| CPU per request             | org quota, default **10 ms** (waiting on fetch/KV is free) | 503 `limit_exceeded`                   |
| Memory per isolate          | 128 MB (server setting)                                  | 503 `limit_exceeded`                    |
| Wall time per request       | 30 s (server setting)                                    | 504 `wall_timeout`                      |
| Function requests per day   | org quota, default 100,000 (UTC day; static files free)  | 429 `quota_exceeded` until 00:00 UTC    |
| Storage                     | org quota, default 1 GiB (active deployments + KV)       | deploy / `KV.put` refused               |
| Apps                        | org quota, default 10                                    | `apps create` refused                   |
| Bundle                      | 100 MB compressed upload, 256 MB unpacked, 5000 files     | deploy refused                          |
| KV                          | key 1-128 bytes, value up to 1 MiB, 10,000 keys per app  | `KV.put` throws                         |
| Rollback history            | last 10 deployments besides the active one               | older ones are pruned                   |

`hoard usage` shows the org's real limits and today's counters. 10 ms of CPU is plenty for JSON APIs over KV, not for
image processing or big loops.

### Access and visitor identity

New apps are public. An org admin can restrict one to org members or an email allowlist:

```bash
hoard access todo org                                              # members of the app's org
hoard access todo allowlist --emails ana@example.com,@example.org  # people / whole domains (add --org-members to include the org)
hoard access todo public
```

Visitors then sign in with their hoard account before reaching the app, and requests that reach your files and
functions carry a `Hoard-Access-Jwt-Assertion` header: a signed JWT whose payload includes the visitor's `email` and
user id (`sub`). The header exists only on protected apps; hoard removes any copy sent by the client. Read it in a
function like this:

```js
function visitor(req) {
  const jwt = req.headers.get("hoard-access-jwt-assertion");
  if (!jwt) return null; // public app
  const b64 = jwt.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
  return JSON.parse(atob(b64)); // { email, sub, ... }
}
```

Sign-in flow, all claims and signature verification: [docs/access.md](https://github.com/tnfssc/hoard.sharath.page/blob/develop/docs/access.md).

## Worked example: todo list

Copy these files as they are. They pass `hoard validate` and run on a real server.

`todo/index.html`

```html
<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>Todos</title>
    <link rel="stylesheet" href="style.css" />
  </head>
  <body>
    <main>
      <h1>Todos</h1>
      <form id="add">
        <input id="text" placeholder="What needs doing?" required maxlength="200" autocomplete="off" />
        <button>Add</button>
      </form>
      <ul id="list"></ul>
    </main>
    <script src="app.js"></script>
  </body>
</html>
```

`todo/style.css`

```css
body { font: 16px/1.5 system-ui, sans-serif; max-width: 32rem; margin: 3rem auto; padding: 0 1rem; }
form { display: flex; gap: 0.5rem; }
input { flex: 1; padding: 0.4rem; }
li { display: flex; gap: 0.5rem; align-items: center; padding: 0.25rem 0; }
li.done span { text-decoration: line-through; opacity: 0.6; }
li span { flex: 1; }
```

`todo/app.js`

```js
const list = document.querySelector("#list");

async function api(method, query = "", body) {
  const res = await fetch("/api/todos" + query, {
    method,
    headers: body ? { "content-type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) throw new Error(`${method} /api/todos: ${res.status} ${await res.text()}`);
  return res.json();
}

function render(todo) {
  const li = document.createElement("li");
  li.className = todo.done ? "done" : "";
  const box = document.createElement("input");
  box.type = "checkbox";
  box.checked = todo.done;
  box.onchange = () => api("PATCH", `?id=${encodeURIComponent(todo.id)}`, { done: box.checked }).then(load);
  const text = document.createElement("span");
  text.textContent = todo.text;
  const del = document.createElement("button");
  del.textContent = "Delete";
  del.onclick = () => api("DELETE", `?id=${encodeURIComponent(todo.id)}`).then(load);
  li.append(box, text, del);
  return li;
}

async function load() {
  list.replaceChildren(...(await api("GET")).map(render));
}

document.querySelector("#add").addEventListener("submit", async (e) => {
  e.preventDefault();
  const input = document.querySelector("#text");
  const text = input.value.trim();
  if (!text) return;
  await api("POST", "", { text });
  input.value = "";
  load();
});

load();
```

`todo/api/_lib/http.js` (a helper: imported, never served)

```js
export const json = (data, status = 200) => Response.json(data, { status });

export async function readJSON(req) {
  try {
    return await req.json();
  } catch {
    return null;
  }
}
```

`todo/api/todos.js`

```js
// GET lists todos, POST {text} adds one, PATCH ?id= {done} updates one, DELETE ?id= removes one.
// One KV key per todo ("todo:<id>"), so concurrent edits of different todos never clash.
import { json, readJSON } from "./_lib/http.js";

const key = (id) => `todo:${id}`;

export default async function (req, env) {
  const id = new URL(req.url).searchParams.get("id");

  if (req.method === "GET") {
    const keys = await env.KV.list({ prefix: "todo:" });
    const values = await Promise.all(keys.map((k) => env.KV.get(k)));
    const todos = values.filter((v) => v !== null).map((v) => JSON.parse(v));
    return json(todos.sort((a, b) => a.created - b.created));
  }

  if (req.method === "POST") {
    const body = await readJSON(req);
    const text = typeof body?.text === "string" ? body.text.trim().slice(0, 200) : "";
    if (!text) return json({ error: "text is required" }, 400);
    const todo = { id: crypto.randomUUID(), text, done: false, created: Date.now() };
    await env.KV.put(key(todo.id), JSON.stringify(todo));
    return json(todo, 201);
  }

  if (!id || id.length > 64) return json({ error: "?id= is required" }, 400);

  if (req.method === "PATCH") {
    const raw = await env.KV.get(key(id));
    if (raw === null) return json({ error: "no such todo" }, 404);
    const body = await readJSON(req);
    const todo = { ...JSON.parse(raw), done: Boolean(body?.done) };
    await env.KV.put(key(id), JSON.stringify(todo));
    return json(todo);
  }

  if (req.method === "DELETE") {
    await env.KV.delete(key(id));
    return json({ ok: true });
  }

  return json({ error: "method not allowed" }, 405);
}
```

## Validate, deploy, verify

```bash
hoard validate todo                       # same rules as the server; nothing is uploaded
hoard deploy todo --app todo --create     # first deploy: creates the app "todo"
```

- `validate` prints `ERROR path: message [code]` lines (exit 3) and `WARN` lines (advisory). Fix every ERROR. It also
  syntax-checks functions when `node` is on PATH.
- `deploy` validates again, packs the directory, uploads it and switches traffic to it in one step. It prints the
  URL and the function routes. It writes `todo/.hoard.json` (`{"app": "todo"}`, never deployed), so later deploys
  are just `hoard deploy todo`.
- The label becomes the hostname: 3-40 characters, `a-z`, `0-9`, single hyphens, starting with a letter, unique on
  the whole server. Without `--app`, `--create` picks a random label.

Verify against the live app before telling the user it works (`URL` is what deploy printed):

```bash
URL=https://todo.apps.example.com
curl -fsS "$URL/" | head -c 200
curl -fsS -X POST "$URL/api/todos" -H 'content-type: application/json' -d '{"text":"try hoard"}'
curl -fsS "$URL/api/todos"
```

A protected app answers these with a sign-in redirect instead; check it in a signed-in browser, or test while it is
still public.

## Change, roll back, delete

```bash
hoard deploy todo                                   # whole directory: new deployment, KV kept
hoard put todo api/todos.js todo/api/todos.js       # one file: new deployment = previous + this file
hoard rm todo old.html                              # one file removed: new deployment
hoard deployments todo                              # history, * marks the live one
hoard rollback todo                                 # back to the previous deployment
hoard rollback todo dep_...                         # or to a specific one
hoard apps list                                     # all apps in the org, with URLs
hoard apps delete todo --yes                        # gone: files, deployments and KV data
```

- `put` checks a function's imports against the deployed files and its syntax first. Edits are live on the next
  request. After several `put`s, run a full `hoard deploy` so the directory and the live app match.
- Rollback switches files and functions instantly; KV data is not rolled back.
- Deleting an app and changing access need an org admin; any member can deploy, put and roll back.

## Troubleshooting

| What you see                                                                      | Cause                                                                 | Fix                                                                                   |
| --------------------------------------------------------------------------------- | --------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| `error: not logged in to a hoard server` (exit 4)                                 | No login and no `HOARD_URL`/`HOARD_TOKEN`                             | Ask the user for the URL and an API key, then `hoard login`                           |
| `error: ... API key ...` / `unauthenticated` (exit 4)                             | Key revoked or mistyped                                               | Ask for a new key; don't retry                                                        |
| `unexpected HTTP 404 from ... (not a hoard API response)`                         | URL is an app host or wrong path                                      | Log in with the console's URL                                                         |
| `ERROR ... [bare_import]`, `[node_import]`, `[npm_import]`, `[remote_import]`     | Package import                                                        | Copy the code into `api/_lib/` and import it relatively, or use a web API             |
| `ERROR ... [no_default_export]`                                                   | Function has no `export default`                                      | Add one; helpers must be imported by a function                                       |
| `ERROR api [api_stripped]`                                                        | Every file is under `api/`                                            | Add `index.html` (or any file) at the root                                            |
| `no app "x" in this organization` (exit 5)                                        | First deploy                                                          | Add `--create`                                                                        |
| `That label is taken. Pick another.` (exit 7)                                     | Labels are global                                                     | Choose another `--app` label                                                          |
| `quota_exceeded` on deploy or `apps create` (exit 6)                              | Org storage or app count limit                                        | `hoard usage`; delete something or ask the admin                                      |
| Browser: `No site is configured for this hostname.`                               | DNS/proxy sends the name to hoard, but it isn't under the apps domain | Use the URL deploy printed; the admin checks `APPS_DOMAIN`                            |
| `No app is deployed at this address.` / `This app has no deployment yet.`         | Wrong label, deleted app, or never deployed                           | `hoard apps list`; deploy                                                             |
| `{"error":{"code":"not_found","message":"No function at this path..."}}`          | No `api/<p>.js` or `api/<p>/index.js`                                 | Match the file; `/api/todos/42` needs `?id=42` instead                                |
| 500 `boot_error`: `Function failed to start: ...`                                 | Syntax error or failed import, at the first request                   | Read the message (file:line); `hoard validate`                                        |
| 500 `Uncaught exception: <message>`                                               | Your code threw (also `KV.put needs a string key and value`, KV size) | Fix the code; `JSON.stringify` values                                                 |
| 500 `Function did not return a Response.`                                         | Returned a plain object/string                                        | `return Response.json(...)` / `new Response(...)`                                     |
| 503 `limit_exceeded`                                                              | Over CPU ms or memory                                                 | Less work per request; no busy loops                                                  |
| 504 `wall_timeout`                                                                | Slower than the wall limit                                            | Avoid slow outbound calls; split work                                                 |
| 429 `quota_exceeded`                                                              | Org's daily function requests used                                    | Wait for 00:00 UTC or ask the admin                                                   |
| 503 `functions_unavailable`                                                       | Server built without the function runtime (or on macOS)               | Tell the user; static files still work                                                |
| 405 `Static files accept GET and HEAD only`                                       | POST to a static path                                                 | Send writes to `/api/...`                                                             |
| `fetch` to localhost/private IP fails (403 or connect error)                      | Egress is public-internet only                                        | Call public endpoints                                                                 |

## Without the binary

The same checks exist as a zero-dependency Node script next to this file (Node 20+). It can build the tarball:

```bash
node <skill-dir>/validate.mjs todo --out todo.tar.gz     # exit 0 ok, 3 errors
```

Then use the core API with the key (`$HOARD_URL` is the console URL):

```bash
API="$HOARD_URL/_hoard/api/v1"; AUTH="Authorization: Bearer $HOARD_TOKEN"
curl -fsS -H "$AUTH" -H 'content-type: application/json' -d '{"label":"todo"}' "$API/apps"   # -> {"app":{"id":"app_...","url":...}}
curl -fsS -H "$AUTH" --data-binary @todo.tar.gz "$API/apps/<app-id>/deployments"          # deploy (zip works too)
curl -fsS -H "$AUTH" -X PUT --data-binary @todo/api/todos.js "$API/apps/<app-id>/files/api/todos.js"
curl -fsS -H "$AUTH" -X POST "$API/apps/<app-id>/rollback"
```

Errors come back as `{"error":{"code","message"}}`; the troubleshooting table applies.
