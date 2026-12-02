---
name: hoard-app
description: Build and deploy a small web app (static HTML/CSS/JS plus JavaScript functions in api/ with per-app key-value storage) to a hoard server, a self-hosted mini Cloudflare Workers + Pages + Access. Each app gets its own hostname. Use when the user asks to build, deploy, host, update, roll back or share a small web app, tool, dashboard, form or JSON API on hoard, or mentions `hoard deploy`.
---

# hoard apps

A hoard app is a directory. Static files are served as they are; `api/**/*.js` files run as functions; each app gets
its own key-value store (`env.KV`). You write the directory, run `hoard validate`, then `hoard deploy`. You get a URL
like `https://todo.acme.apps.example.com/`. Every deploy is kept, so a rollback is one command.

There is no build step on the server. If the user wants React/Vite/etc., build locally and deploy the output
directory (`dist/`), with any functions copied into `dist/api/`.

## Setup

1. **The `hoard` binary.** The server binary is also the CLI. Check `hoard version`. If it's missing:
   - Download the release build for your OS (`linux`/`darwin`, `amd64`/`arm64`) and put it on PATH:
     `curl -fsSL -o ~/.local/bin/hoard https://github.com/tnfssc/hoard.sharath.page/releases/latest/download/hoard-linux-amd64 && chmod +x ~/.local/bin/hoard`
   - Or build it from the repo: `cd server && go build -o ~/.local/bin/hoard ./cmd/hoard` (Go 1.27). That is enough
     for the CLI. To *run a server* from source, build the panels first (`pnpm install && pnpm build`, see the
     README), or the console pages are missing.
   - No binary at all: see [Without the binary](#without-the-binary).
2. **Check for stale `HOARD_*` variables first**, then **log in** with an API key. The user creates the key in the
   hoard console (**API keys** page) and gives you the key (`hrd_...`) and the server URL (the console's address).
   Don't print the key back.
   ```bash
   env | grep -o '^HOARD_[A-Z_]*'                                        # any output? read the next paragraph
   printf '%s\n' "$KEY" | hoard login --url https://hoard.example.com   # token on stdin stays out of shell history
   hoard whoami                                                          # must show this server and the user's org
   ```
   `HOARD_URL` and `HOARD_TOKEN` in the environment **override** the stored login (`~/.config/hoard/config.json`,
   0600); that is for CI. The old hoard file host used the same names (plus `HOARD_TENANT`, ignored now: the org
   comes from the key). `hoard` ignores them, with a `note:` line, when `HOARD_TOKEN` isn't an `hrd_` key and a login
   is stored, so the old values are harmless after `hoard login`. If `HOARD_TOKEN` *is* an `hrd_` key for another
   server, run commands as `env -u HOARD_URL -u HOARD_TOKEN hoard ...`: `unset` in one shell call doesn't carry over
   to the next in most agent shells. An API key belongs to one org and acts with its creator's role there.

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
- **Pretty dynamic URLs** (`/abc123` for a short link, `/u/ana` for a profile) have no server-side route. Options:
  - Put the parameter in a query to a function, which can answer with a real redirect or page:
    `/api/go?c=abc123` → `302`. Best for curl, bots and link previews.
  - Or make `404.html` a tiny page whose script reads `location.pathname` and forwards
    (`location.replace("/api/go?c=" + encodeURIComponent(location.pathname.slice(1)))`). Browsers get pretty
    links; the first response is still a 404, so non-browser clients don't follow it.
- Dotfiles and dot-directories (`.env`, `.well-known/`) are never deployed. `node_modules/` would be deployed as public
  files; keep it out.
- If **every** file is inside one directory other than `api/` (e.g. `site/`), the server strips that directory and
  deploys its contents. An app that is only `api/` keeps it.

### URLs

The app is the whole origin of its own hostname (`<label>.<org>.<apps-domain>`, or `<label>--<org>.<apps-domain>` on
servers set to flat hostnames), so both `/api/todos` and `api/todos` work. `localStorage`, cookies and service
workers belong to this app alone. The control plane's session cookie never reaches your app. Leave `Domain=` off your
cookies: a parent domain would send them to other apps.

### Functions

Each function is an ES module whose default export handles a web-standard `Request` and returns a `Response`:

```js
export default async function (req, env, ctx) {
  const url = new URL(req.url); // the public URL, e.g. https://todo.acme.apps.example.com/api/todos?id=1
  return Response.json({ hello: url.searchParams.get("name") ?? "world" });
}
```

`export default { async fetch(req, env, ctx) { ... } }` works too. `ctx.waitUntil(promise)` keeps work going after
the response, for things nobody waits on (logging, a cache warm-up). **`await` every KV write that the next request
reads** (a counter, a just-created item); a write left to `waitUntil` may land after the browser's next request.

Redirects pass through to the browser, with absolute or relative `Location`:
`return new Response(null, { status: 302, headers: { location: target } })`. `Response.redirect()` needs an absolute
URL (`Response.redirect(new URL("/", req.url), 302)`).

- **Imports:** only relative imports of files in the app (`import { json } from "./_lib/json.js"`, also
  `../` within the app, `import()` with a literal path, and `import data from "./data.json" with { type: "json" }`).
  The server refuses a deploy whose functions import past the app root, by absolute path or `file:` URL; at run
  time a function can only load files from its own deployment. Bare names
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
are no transactions: two requests doing get-then-put on the same key can lose an update. So:

- **One key per item** (`link:<code>`, `todo:<id>`), listed by prefix, never one big JSON array that every write
  rewrites.
- **Counters:** keep them in their own key, separate from the item, and accept that simultaneous hits can drop a
  count (exact counts need one key per event, e.g. `click:<code>:<time>-<random>`, counted with `list`).

```js
// one item, one counter, both awaited
await env.KV.put(`link:${code}`, JSON.stringify({ code, url, created: Date.now() }));
const n = Number((await env.KV.get(`clicks:${code}`)) ?? "0") + 1;
await env.KV.put(`clicks:${code}`, String(n));
```

### Limits

| Limit                       | Value                                                    | When exceeded                           |
| --------------------------- | -------------------------------------------------------- | --------------------------------------- |
| CPU per request             | org quota, default **50 ms** (waiting on fetch/KV is free) | 503 `limit_exceeded`                   |
| Memory per isolate          | 128 MB (server setting)                                  | 503 `limit_exceeded`                    |
| Wall time per request       | 30 s (server setting)                                    | 504 `wall_timeout`                      |
| Function requests per day   | org quota, default 100,000 (UTC day; static files free)  | 429 `quota_exceeded` until 00:00 UTC    |
| Storage                     | org quota, default 1 GiB (active deployments + KV)       | deploy / `KV.put` refused               |
| Apps                        | org quota, default 10                                    | `apps create` refused                   |
| Bundle                      | 100 MB compressed upload, 256 MB unpacked, 5000 files     | deploy refused                          |
| KV                          | key 1-128 bytes, value up to 1 MiB, 10,000 keys per app  | `KV.put` throws                         |
| Rollback history            | last 10 deployments besides the active one               | older ones are pruned                   |

`hoard usage` shows the org's real limits and today's counters. 50 ms of CPU is plenty for JSON APIs over KV, not for
image processing or big loops.

### Access and visitor identity

New apps get the org's default policy (public unless an admin changed it; `hoard access <app>` shows it). An org
admin can restrict an app to org members or an email allowlist:

```bash
hoard access todo org                                              # members of the app's org
hoard access todo allowlist --emails ana@example.com,@example.org  # people / whole domains (add --org-members to include the org)
hoard access todo public
```

On a protected app, visitors sign in with their hoard account first. Without a valid app session:

- GET/HEAD page loads, including a plain `curl` GET, get a `302` to the sign-in flow on the console;
- `fetch()`-style requests (any non-GET method, or `Sec-Fetch-Mode` other than `navigate`) get
  `401 {"error":{"code":"access_required"}}`. The page should reload itself on a 401.

Requests that get through carry the visitor's identity; hoard strips any client-sent copies, so functions can trust
them as-is:

```js
export default async function (req) {
  const email = req.headers.get("hoard-access-authenticated-user-email"); // null on public apps
  return Response.json({ email }); // also: hoard-access-authenticated-user-id, hoard-access-jwt-assertion (signed JWT)
}
```

- Public apps get none of these headers: show "not signed in" rather than failing.
- The page itself can't read request headers, so expose identity through a function (`/api/me`) and fetch it.
- `/.hoard/` paths on the app host are hoard's (e.g. link to `/.hoard/logout` for sign-out); cookies named
  `hoard_*` are hoard's too.
- **Testing a protected app from the shell** needs a hoard *user* sign-in (an API key can't open apps). Only do this
  with an account the user gave you for testing; otherwise ask them to check in their browser:
  ```bash
  CTL=https://hoard.example.com; APP=https://todo.acme.apps.example.com; JAR=$(mktemp)
  curl -fsS -c "$JAR" -b "$JAR" -H 'X-Hoard-CSRF: 1' -H 'content-type: application/json' \
    -d '{"email":"ana@example.com","password":"..."}' "$CTL/_hoard/api/v1/auth/sign-in" -o /dev/null
  curl -fsSL -c "$JAR" -b "$JAR" "$APP/" | head -c 200   # -L follows authorize -> callback -> page (3 redirects)
  curl -fsS -b "$JAR" "$APP/api/me"                       # now carries the app session cookie
  curl -sS -o /dev/null -w '%{http_code}\n' "$APP/"       # anonymous: 302
  ```

Claims, JWT verification (JWKS) and the sign-in flow:
[docs/access.md](https://github.com/tnfssc/hoard.sharath.page/blob/develop/docs/access.md).

### Connectors: calling third-party APIs with stored credentials

Functions have no secrets. To call an API that needs a token (GitHub, Linear, Slack, any REST API), the user (or an
org admin) stores a **connection** in the console, and the app declares it in a `hoard.json` file at the app root
(read by the server on deploy, never served; different from the CLI's `.hoard.json`):

```json
{ "connectors": { "gh": { "connection": "owner:github", "allow": ["GET /user", "GET /repos/"] } } }
```

```js
const res = await env.CONNECTORS.gh.fetch("/user"); // hoard adds the credential; the token never reaches your code
```

Public apps that declare connectors also need `"publicData": true` in `hoard.json`. Deploy errors
(`invalid_manifest`, `connection_not_found`, `public_data_required`) and call errors (`ConnectorError` with a `code`)
are listed in [docs/connectors.md](https://github.com/tnfssc/hoard.sharath.page/blob/develop/docs/connectors.md).
Don't invent connection names: ask the user which connection to use.

**Composio (GitHub, Slack, Gmail… through OAuth accounts).** hoard has no OAuth sign-in of its own. For OAuth APIs
the user brings a [Composio](https://composio.dev) project: an org admin stores its API key as a `composio`
connection, accounts are connected through Composio, and functions run Composio tools. Paths are relative to
Composio's `/api/v3.1`; hoard adds the key and sets Composio's `user_id` itself. With `"as": "viewer"` (protected
apps only) each signed-in visitor acts as themselves and connects their own accounts; without it the app has one
shared identity.

```json
{ "connectors": { "composio": { "connection": "org:composio", "as": "viewer" } } }
```

```js
export default async function (req, env) {
  const c = env.CONNECTORS.composio;
  const run = await c.fetch("/tools/execute/GITHUB_GET_THE_AUTHENTICATED_USER", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ arguments: {} }),
  });
  const out = await run.json(); // { successful, data, error }
  if (out.successful) return Response.json(out.data);
  // Not connected yet: send the visitor to a Composio connect link. auth_config_id ("ac_...") comes from the
  // user's Composio dashboard; ask for it, don't guess.
  const link = await c.fetch("/connected_accounts/link", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ auth_config_id: "ac_...", callback_url: new URL("/", req.url).href }),
  });
  return Response.json({ connect: (await link.json()).redirect_url }, { status: 409 });
}
```

Allowed: `GET /tools`, `GET /tools/{slug}`, `GET /toolkits`, `GET /toolkits/{slug}`, `POST /tools/execute/{slug}`,
`POST /connected_accounts/link`, `GET /connected_accounts`, `GET`/`DELETE /connected_accounts/{id}` (own accounts
only). Anything else, `connected_account_id` in an execute body, or a `viewer` call outside a signed-in visitor's
request throws `ConnectorError` (`not_allowed`, `viewer_required`).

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
- The label becomes the first part of the hostname, in front of the org's slug (`todo.acme.apps.example.com`, or
  `todo--acme.apps.example.com` on flat-hostname servers): 3-40 characters, `a-z`, `0-9`, single hyphens, starting
  with a letter, unique within the org. Flat servers also refuse a label too long to fit one DNS label with the org
  slug (the error says the limit). Without `--app`, `--create` picks a random label.

Verify against the live app before telling the user it works. Use the URL `deploy` printed (also in `.hoard.json`
and `hoard apps list`); don't build it yourself, the scheme, port and apps domain depend on the server:

```bash
URL=https://todo.acme.apps.example.com   # exactly what deploy printed, without the trailing slash
curl -fsS "$URL/" | head -c 200
curl -fsS -X POST "$URL/api/todos" -H 'content-type: application/json' -d '{"text":"try hoard"}'
curl -fsS "$URL/api/todos"
```

A protected app answers these with `302` (GET) or `401 access_required` (POST) instead: test while it is still
public, or sign in as described under [Access](#access-and-visitor-identity).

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

- Argument order is `hoard put <app> <path-in-app> <local-file>`: where it goes, then where it comes from (`-` reads
  stdin).
- `put` checks a function's imports against the deployed files and its syntax first. Edits are live on the next
  request. After several `put`s, run a full `hoard deploy` so the directory and the live app match.
- Rollback switches files and functions instantly; KV data is not rolled back. **Your local directory doesn't
  change**: after a rollback it no longer matches the live app, and the next `hoard deploy` ships the local files
  again. Revert the local edit too (or tell the user) if the rollback is meant to stick.
- Deleting an app and changing access need an org admin; any member can deploy, put and roll back.

## Troubleshooting

| What you see                                                                      | Cause                                                                 | Fix                                                                                   |
| --------------------------------------------------------------------------------- | --------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| `error: not logged in to a hoard server` (exit 4)                                 | No login and no `HOARD_URL`/`HOARD_TOKEN`                             | Ask the user for the URL and an API key, then `hoard login`                           |
| `error: ... API key ...` / `unauthenticated` (exit 4)                             | Key revoked or mistyped                                               | Ask for a new key; don't retry                                                        |
| `unexpected HTTP 404 from ... (not a hoard API response)`                         | URL is an app host or wrong path                                      | Log in with the console's URL                                                         |
| `ERROR ... [bare_import]`, `[node_import]`, `[npm_import]`, `[remote_import]`     | Package import                                                        | Copy the code into `api/_lib/` and import it relatively, or use a web API             |
| `ERROR ... [no_default_export]`                                                   | Function has no `export default`                                      | Add one; helpers must be imported by a function                                       |
| `import_outside_app` on deploy or put, `ERROR ... [import_outside_app]`           | An import leaves the app (`../..` past the root, `/abs`, `file:`)     | Copy the file into the app and import it by relative path                             |
| `no app "x" in this organization` (exit 5)                                        | First deploy                                                          | Add `--create`                                                                        |
| `Your organization already has an app with that label.` (exit 7)                  | Labels are unique per org                                             | Choose another `--app` label                                                          |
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
| `401 {"error":{"code":"access_required"}}` from `/api/...`                        | Protected app, no (or expired) app session                            | Reload the page signed in; for curl, the sign-in recipe under Access                  |
| Identity headers are `null`                                                       | App is public                                                         | `hoard access <app> org` (org admin), or handle "not signed in"                       |
| Deploy `400 invalid_manifest` / `connection_not_found` / `public_data_required`   | `hoard.json` connectors                                               | See docs/connectors.md; ask the user for the right connection                         |
| `ConnectorError` thrown from `env.CONNECTORS.x.fetch`                             | hoard-side connector failure; `err.code` says which                   | See docs/connectors.md                                                                |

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
