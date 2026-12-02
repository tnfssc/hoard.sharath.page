#!/usr/bin/env bash
# End-to-end check of connectors: builds hoard with the embedded edge-runtime,
# starts a fake upstream API on loopback (it logs whether the expected token
# arrived, never the token), starts hoard with CONNECTORS_ALLOW_PRIVATE=1 so
# the connector proxy may reach it, creates an org connection, deploys an app
# whose function calls env.CONNECTORS.demo.fetch("/me"), and asserts:
#   - the upstream received the credential
#   - the function never saw the token (env, response, error paths)
#   - allow rules, undeclared bindings and missing connections fail clearly
#   - functions still can't reach the loopback upstream directly
#   - hoard.json is not served
# Then a composio connection against a fake Composio (COMPOSIO_BASE_URL) on a
# protected app, called by a signed-in visitor: hoard injects the key, forces
# user_id (per app, or per visitor for "as": "viewer"), refuses other users'
# accounts and endpoints outside the allowlist, and hides the viewer token.
# Only kills the processes it started (edge-runtime dies with hoard).
#
#   scripts/e2e-connectors.sh            # build + run
#   KEEP=1 scripts/e2e-connectors.sh     # leave the work dir for inspection
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$ROOT/.tmp/e2e-connectors-$$"
DATA="$WORK/data"
mkdir -p "$WORK/app/api" "$DATA"
HOARD_PID=""
UP_PID=""
CP_PID=""
stop() {
  local pid="$1"
  [ -n "$pid" ] || return 0
  if kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
    kill -9 "$pid" 2>/dev/null || true
  fi
}
cleanup() {
  status=$?
  stop "$HOARD_PID"
  stop "$UP_PID"
  stop "$CP_PID"
  if [ "$status" -ne 0 ]; then
    echo "--- hoard log (tail)"; tail -n 60 "$WORK/hoard.log" 2>/dev/null || true
    echo "--- upstream log"; cat "$WORK/upstream.log" 2>/dev/null || true
    echo "--- composio log"; cat "$WORK/composio.log" 2>/dev/null || true
  fi
  if [ -z "${KEEP:-}" ] && [ "$status" -eq 0 ]; then rm -rf "$WORK"; else echo "work dir: $WORK"; fi
}
trap cleanup EXIT

pass=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
die() { echo "FAIL $*" >&2; exit 1; }
freeport() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }

echo "--- build"
arch="$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
[ -f "$ROOT/server/internal/edge/blob/edge-runtime-linux-$arch.zst" ] || "$ROOT/scripts/fetch-edge-runtime.sh" >/dev/null
(cd "$ROOT/server" && go build -tags edgeruntime -trimpath -ldflags "-s -w" -o "$WORK/hoard" ./cmd/hoard)

# --- fake upstream API: never echoes the token, only whether it matched.
SECRET="sk_e2e_$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
UP_PORT="$(freeport)"
cat >"$WORK/upstream.mjs" <<'EOF'
import http from "node:http";
import fs from "node:fs";
const [port, logFile] = process.argv.slice(2);
const expected = process.env.EXPECTED_AUTH;
http.createServer((req, res) => {
  const auth = req.headers.authorization ?? "";
  const verdict = auth === "" ? "none" : auth === expected ? "match" : "mismatch";
  fs.appendFileSync(logFile, `${req.method} ${req.url} auth=${verdict} cookie=${req.headers.cookie ? "yes" : "no"}\n`);
  res.setHeader("content-type", "application/json");
  res.setHeader("set-cookie", "upstream=1");
  res.end(JSON.stringify({ user: "demo-user", authPresent: auth !== "", authMatched: verdict === "match" }));
}).listen(Number(port), "127.0.0.1");
EOF
EXPECTED_AUTH="Bearer $SECRET" node "$WORK/upstream.mjs" "$UP_PORT" "$WORK/upstream.log" &
UP_PID=$!
for _ in $(seq 50); do curl -sf "http://127.0.0.1:$UP_PORT/ping" >/dev/null && break; sleep 0.1; done
: >"$WORK/upstream.log"
ok "fake upstream on 127.0.0.1:$UP_PORT (pid $UP_PID)"

# --- fake Composio (hoard reaches it through COMPOSIO_BASE_URL): logs whether
# x-api-key matched and the user_id it was asked to act as; echoes user ids.
CP_KEY="ak_e2e_$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
CP_PORT="$(freeport)"
cat >"$WORK/composio.mjs" <<'EOF'
import http from "node:http";
import fs from "node:fs";
const [port, logFile, ownersFile] = process.argv.slice(2);
const expected = process.env.EXPECTED_KEY;
http.createServer((req, res) => {
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", () => {
    const key = req.headers["x-api-key"] ?? "";
    const verdict = key === "" ? "none" : key === expected ? "match" : "mismatch";
    let body = {};
    try { body = raw ? JSON.parse(raw) : {}; } catch { body = { invalid: true }; }
    const url = new URL(req.url, "http://x");
    fs.appendFileSync(logFile, `${req.method} ${url.pathname} key=${verdict} userkey=${req.headers["x-user-api-key"] ? "yes" : "no"} user=${body.user_id ?? url.searchParams.get("user_ids") ?? ""}\n`);
    const send = (status, obj) => { res.writeHead(status, { "content-type": "application/json" }); res.end(JSON.stringify(obj)); };
    if (verdict !== "match") return send(401, { error: { message: "invalid api key", status: 401 } });
    const p = url.pathname.replace(/^\/api\/v3\.1/, "");
    if (req.method === "POST" && p.startsWith("/tools/execute/")) {
      return send(200, { successful: true, error: null, data: { userId: body.user_id, tool: p.split("/").pop() } });
    }
    if (req.method === "POST" && p === "/connected_accounts/link") {
      return send(201, { link_token: "lk_1", redirect_url: "https://connect.composio.test/link/lk_1", expires_at: "2026-12-02T00:10:00Z", connected_account_id: "ca_new" });
    }
    if (req.method === "GET" && p === "/connected_accounts") {
      return send(200, { items: [], userIds: url.searchParams.get("user_ids"), total_pages: 1, current_page: 1, total_items: 0 });
    }
    const m = /^\/connected_accounts\/([^/]+)$/.exec(p);
    if (m) {
      let owners = {};
      try { owners = JSON.parse(fs.readFileSync(ownersFile, "utf8")); } catch {}
      if (!owners[m[1]]) return send(404, { error: { message: "not found", status: 404 } });
      return send(200, { id: m[1], user_id: owners[m[1]], status: "ACTIVE", toolkit: { slug: "github" } });
    }
    send(200, { items: [], total_pages: 1, current_page: 1, total_items: 0 });
  });
}).listen(Number(port), "127.0.0.1");
EOF
EXPECTED_KEY="$CP_KEY" node "$WORK/composio.mjs" "$CP_PORT" "$WORK/composio.log" "$WORK/owners.json" &
CP_PID=$!
for _ in $(seq 50); do curl -s -o /dev/null "http://127.0.0.1:$CP_PORT/ping" && break; sleep 0.1; done
: >"$WORK/composio.log"
ok "fake Composio on 127.0.0.1:$CP_PORT (pid $CP_PID)"

PORT="$(freeport)"
APPS_DOMAIN=hoard.localhost
env -i PATH="$PATH" HOME="$WORK" PORT="$PORT" ADDR="127.0.0.1:$PORT" DATA_DIR="$DATA" \
  BASE_URL="http://localhost:$PORT" APPS_DOMAIN="$APPS_DOMAIN" FN_WALL_TIMEOUT=10s CONNECTORS_ALLOW_PRIVATE=1 DEFAULT_QUOTA_CPU_MS_PER_REQUEST=200 DB_DRIVER="${DB_DRIVER:-sqlite}" \
  COMPOSIO_BASE_URL="http://127.0.0.1:$CP_PORT" \
  "$WORK/hoard" serve >"$WORK/hoard.log" 2>&1 &
HOARD_PID=$!
for _ in $(seq 100); do curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null && break; sleep 0.1; done
curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null || die "hoard did not start"
[ "$(stat -c %a "$DATA/hoard.secret")" = 600 ] || die "hoard.secret should be 0600"
ok "hoard started on :$PORT (pid $HOARD_PID), DATA_DIR/hoard.secret created 0600"

CTL="http://localhost:$PORT/_hoard/api/v1"
JAR="$WORK/cookies"
sess() { curl -sS -b "$JAR" -c "$JAR" -H 'X-Hoard-CSRF: 1' -H 'Content-Type: application/json' "$@"; }
sess -X POST "$CTL/auth/sign-up" -d '{"name":"E2E","email":"e2e@example.com","password":"correct horse battery"}' >/dev/null
ORG_ID="$(sess -X POST "$CTL/orgs" -d '{"name":"E2E Org","slug":"e2e-org"}' | jq -r .org.id)"
KEY="$(sess -X POST "$CTL/org/api-keys" -d '{"name":"e2e"}' | jq -r .key)"
case "$KEY" in hrd_*) ;; *) die "create API key: $KEY" ;; esac
API=(curl -sS -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json')
ok "signed up, org $ORG_ID, API key"

# --- connection
CONN="$("${API[@]}" -X POST "$CTL/connectors/connections" \
  -d "{\"name\":\"demo\",\"scope\":\"org\",\"kind\":\"secret\",\"baseUrl\":\"http://127.0.0.1:$UP_PORT/v1\",\"secret\":\"$SECRET\"}")"
[ "$(echo "$CONN" | jq -r .connection.ref)" = "org:demo" ] || die "create connection: $CONN"
CONN_ID="$(echo "$CONN" | jq -r .connection.id)"
echo "$CONN" | grep -q "$SECRET" && die "create response echoed the secret"
"${API[@]}" "$CTL/connectors/connections" | grep -q "$SECRET" && die "list echoed the secret"
grep -rqa "$SECRET" "$DATA" && die "secret stored in plaintext under DATA_DIR"
test_res="$("${API[@]}" -X POST "$CTL/connectors/connections/$CONN_ID/test" -d '{"path":"/me"}')"
[ "$(echo "$test_res" | jq -r .ok)" = true ] || die "test connection: $test_res"
ok "org connection org:demo created; secret never echoed, encrypted at rest; test → $(echo "$test_res" | jq -r .status)"
: >"$WORK/upstream.log"

# --- app
cat >"$WORK/app/index.html" <<'EOF'
<!doctype html><title>connectors</title>
EOF
cat >"$WORK/app/hoard.json" <<'EOF'
{
  "publicData": true,
  "connectors": {
    "demo": { "connection": "org:demo", "allow": ["GET /me"], "readOnly": true }
  }
}
EOF
cat >"$WORK/app/api/me.js" <<EOF
export default async function (req, env) {
  const res = await env.CONNECTORS.demo.fetch("/me", { headers: { authorization: "Bearer forged", cookie: "a=b" } });
  const upstream = await res.json();
  const probes = {};
  for (const [label, path, init] of [["denied", "/admin"], ["post", "/me", { method: "POST", body: "{}" }], ["escape", "//evil.example/x"]]) {
    try { await env.CONNECTORS.demo.fetch(path, init); probes[label] = "allowed"; }
    catch (e) { probes[label] = e.name + ":" + (e.code ?? "") + ":" + e.message; }
  }
  try { await env.CONNECTORS.nope.fetch("/me"); } catch (e) { probes.undeclared = e.code + ":" + e.message; }
  try { const r = await fetch("http://127.0.0.1:$UP_PORT/v1/me"); probes.direct = "status " + r.status; }
  catch (e) { probes.direct = "blocked: " + e.message; }
  const envVars = Object.fromEntries(["HOARD_APP", "HOARD_KV_TOKEN", "HOARD_CONNECTORS_TOKEN"].map((k) => [k, Deno.env.get(k)]));
  return Response.json({
    status: res.status,
    setCookie: res.headers.get("set-cookie"),
    upstream,
    probes,
    envVars,
    keys: Object.keys(env),
  });
}
EOF
tar -czf "$WORK/app.tar.gz" -C "$WORK" app
APP_ID="$("${API[@]}" -X POST "$CTL/apps" -d '{"label":"conn"}' | jq -r .app.id)"
DEP="$(curl -sS -H "Authorization: Bearer $KEY" -X POST "$CTL/apps/$APP_ID/deployments" --data-binary @"$WORK/app.tar.gz")"
case "$(echo "$DEP" | jq -r .deployment.id)" in dep_*) ;; *) die "deploy: $DEP" ;; esac
ok "deployed app with hoard.json binding demo → org:demo"

APP=(curl -sS --resolve "conn.e2e-org.$APPS_DOMAIN:$PORT:127.0.0.1")  # <app>.<org>.<APPS_DOMAIN>
U="http://conn.e2e-org.$APPS_DOMAIN:$PORT"
out="$("${APP[@]}" "$U/api/me")"
echo "$out" | jq -e . >/dev/null || die "function: $out"
[ "$(echo "$out" | jq -r .status)" = 200 ] || die "status: $out"
[ "$(echo "$out" | jq -r .upstream.authMatched)" = true ] || die "upstream did not get the credential: $out"
grep -q "^GET /v1/me auth=match cookie=no$" "$WORK/upstream.log" || die "upstream log: $(cat "$WORK/upstream.log")"
grep -q "mismatch" "$WORK/upstream.log" && die "a forged Authorization reached upstream"
echo "$out" | grep -q "$SECRET" && die "function saw the secret: $out"
[ "$(echo "$out" | jq -r .setCookie)" = null ] || die "set-cookie leaked: $out"
ok "env.CONNECTORS.demo.fetch(\"/me\"): upstream saw the credential (forged header dropped), function never saw it"

p() { echo "$out" | jq -r ".probes.$1"; }
case "$(p denied)" in ConnectorError:not_allowed:*) ;; *) die "allow rule: $(p denied)" ;; esac
case "$(p post)" in ConnectorError:not_allowed:*) ;; *) die "readOnly: $(p post)" ;; esac
case "$(p escape)" in TypeError:*) ;; *) die "host escape: $(p escape)" ;; esac
case "$(p undeclared)" in connector_not_declared:*) ;; *) die "undeclared: $(p undeclared)" ;; esac
case "$(p direct)" in blocked:*|"status 403") ;; *) die "direct loopback fetch: $(p direct)" ;; esac
[ "$(grep -c . "$WORK/upstream.log")" = 1 ] || die "denied calls reached upstream: $(cat "$WORK/upstream.log")"
ok "allow rules, readOnly, path escapes and undeclared bindings throw ConnectorError; direct fetch blocked"

code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "$U/hoard.json")"
[ "$code" = 404 ] || die "hoard.json served: $code"
ok "hoard.json is not served ($code)"

# --- deploy-time checks
sed -i 's/org:demo/owner:missing/' "$WORK/app/hoard.json"
tar -czf "$WORK/bad.tar.gz" -C "$WORK" app
bad="$(curl -sS -H "Authorization: Bearer $KEY" -X POST "$CTL/apps/$APP_ID/deployments" --data-binary @"$WORK/bad.tar.gz")"
[ "$(echo "$bad" | jq -r .error.code)" = connection_not_found ] || die "missing connection deploy: $bad"
printf '{"connectors":{"demo":{"connection":"org:demo"}}}' >"$WORK/app/hoard.json"
tar -czf "$WORK/bad.tar.gz" -C "$WORK" app
bad="$(curl -sS -H "Authorization: Bearer $KEY" -X POST "$CTL/apps/$APP_ID/deployments" --data-binary @"$WORK/bad.tar.gz")"
[ "$(echo "$bad" | jq -r .error.code)" = public_data_required ] || die "public ack: $bad"
ok "deploys fail clearly: connection_not_found, public_data_required"

# Each connector call that reaches upstream counts as one subrequest (denied
# calls fail before; the direct 127.0.0.1 fetch is refused inside the runtime).
usage="$("${API[@]}" "$CTL/apps/$APP_ID/usage?days=1")"
sub="$(echo "$usage" | jq -r .total.subrequests)"
[ "$sub" = 1 ] || die "subrequests not metered: $usage"
ok "connector calls metered: $sub subrequests, $(echo "$usage" | jq -r .total.egressBytes) bytes"

# --- composio: org Composio key, an app-identity and a viewer-identity binding
# on a protected app, called by a signed-in visitor through the Access
# handshake. The fake Composio only says whether the key matched.
CP_CONN="$("${API[@]}" -X POST "$CTL/connectors/connections" \
  -d "{\"name\":\"composio\",\"scope\":\"org\",\"kind\":\"composio\",\"secret\":\"$CP_KEY\"}")"
[ "$(echo "$CP_CONN" | jq -r .connection.baseUrl)" = "http://127.0.0.1:$CP_PORT/api/v3.1" ] || die "composio connection: $CP_CONN"
echo "$CP_CONN" | grep -q "$CP_KEY" && die "create response echoed the Composio key"
grep -rqa "$CP_KEY" "$DATA" && die "Composio key stored in plaintext under DATA_DIR"
cp_test="$("${API[@]}" -X POST "$CTL/connectors/connections/$(echo "$CP_CONN" | jq -r .connection.id)/test")"
[ "$(echo "$cp_test" | jq -r .ok)" = true ] || die "composio test: $cp_test"
ok "org:composio created (pinned to COMPOSIO_BASE_URL, key never echoed, encrypted at rest); test → $(echo "$cp_test" | jq -r .status)"

mkdir -p "$WORK/cp/api"
cat >"$WORK/cp/index.html" <<'EOF'
<!doctype html><title>composio</title>
EOF
cat >"$WORK/cp/hoard.json" <<'EOF'
{
  "connectors": {
    "composio": { "connection": "org:composio" },
    "me": { "connection": "org:composio", "as": "viewer" }
  }
}
EOF
cat >"$WORK/cp/api/cp.js" <<'EOF'
const json = { "content-type": "application/json", "x-api-key": "forged", "x-user-api-key": "forged" };
const run = (c, slug, body) => c.fetch("/tools/execute/" + slug, { method: "POST", headers: json, body: JSON.stringify(body) });
export default async function (req, env) {
  const out = {};
  out.shared = await (await run(env.CONNECTORS.composio, "GITHUB_GET_THE_AUTHENTICATED_USER", { arguments: {}, user_id: "someone-else" })).json();
  out.viewer = await (await run(env.CONNECTORS.me, "GITHUB_GET_THE_AUTHENTICATED_USER", { arguments: {} })).json();
  const link = await env.CONNECTORS.me.fetch("/connected_accounts/link", { method: "POST", headers: json, body: JSON.stringify({ auth_config_id: "ac_github" }) });
  out.link = { status: link.status, ...(await link.json()) };
  out.accounts = await (await env.CONNECTORS.me.fetch("/connected_accounts?user_ids=someone-else&toolkit_slugs=github")).json();
  out.probes = {};
  for (const [label, path, init] of [
    ["otherAccount", "/connected_accounts/ca_other", { method: "DELETE" }],
    ["authConfigs", "/auth_configs"],
    ["pickAccount", "/tools/execute/X", { method: "POST", body: JSON.stringify({ connected_account_id: "ca_other" }) }],
  ]) {
    try { await env.CONNECTORS.me.fetch(path, init); out.probes[label] = "allowed"; }
    catch (e) { out.probes[label] = e.code; }
  }
  out.viewerToken = req.headers.get("x-hoard-viewer-token");
  out.identity = req.headers.get("hoard-access-authenticated-user-id");
  return Response.json(out);
}
EOF
tar -czf "$WORK/cp.tar.gz" -C "$WORK" cp
CP_APP="$("${API[@]}" -X POST "$CTL/apps" -d '{"label":"compo"}' | jq -r .app.id)"
case "$CP_APP" in app_*) ;; *) die "create composio app: $CP_APP" ;; esac
pol="$("${API[@]}" -X PUT "$CTL/apps/$CP_APP/access" -d '{"mode":"org"}')"
[ "$(echo "$pol" | jq -r .accessPolicy.mode)" = org ] || die "set access policy: $pol"
CP_DEP="$(curl -sS -H "Authorization: Bearer $KEY" -X POST "$CTL/apps/$CP_APP/deployments" --data-binary @"$WORK/cp.tar.gz")"
case "$(echo "$CP_DEP" | jq -r .deployment.id)" in dep_*) ;; *) die "deploy composio app: $CP_DEP" ;; esac
USER_ID="$(sess "$CTL/me" | jq -r .user.id)"
APP_USER="hoard:app:$CP_APP"
VIEWER_USER="hoard:app:$CP_APP:user:$USER_ID"
printf '{"ca_other":"hoard:app:%s:user:usr_someone"}' "$CP_APP" >"$WORK/owners.json"
ok "protected app $CP_APP deployed with composio (as app) and me (as viewer)"

CPU="http://compo.e2e-org.$APPS_DOMAIN:$PORT"
out="$(curl -sS -L -b "$JAR" -c "$JAR" --resolve "compo.e2e-org.$APPS_DOMAIN:$PORT:127.0.0.1" "$CPU/api/cp")"
echo "$out" | jq -e . >/dev/null || die "composio function: $out"
[ "$(echo "$out" | jq -r .identity)" = "$USER_ID" ] || die "visitor identity: $out"
[ "$(echo "$out" | jq -r .shared.data.userId)" = "$APP_USER" ] || die "app identity user_id: $out"
[ "$(echo "$out" | jq -r .viewer.data.userId)" = "$VIEWER_USER" ] || die "viewer user_id: $out"
[ "$(echo "$out" | jq -r .link.status)" = 201 ] || die "connect link: $out"
[ "$(echo "$out" | jq -r .link.redirect_url)" = "https://connect.composio.test/link/lk_1" ] || die "connect link url: $out"
[ "$(echo "$out" | jq -r .accounts.userIds)" = "$VIEWER_USER" ] || die "list forced to the viewer: $out"
[ "$(echo "$out" | jq -r .viewerToken)" = null ] || die "function saw the viewer token: $out"
echo "$out" | grep -q "$CP_KEY" && die "function saw the Composio key: $out"
grep -q "key=mismatch\|key=none\|userkey=yes" "$WORK/composio.log" && die "forged or missing key reached Composio: $(cat "$WORK/composio.log")"
grep -q "^POST /api/v3.1/connected_accounts/link key=match userkey=no user=$VIEWER_USER$" "$WORK/composio.log" \
  || die "composio log: $(cat "$WORK/composio.log")"
ok "composio: user_id forced to app ($APP_USER) and visitor ($VIEWER_USER); connect link; key injected, never seen; viewer token hidden"

q() { echo "$out" | jq -r ".probes.$1"; }
[ "$(q otherAccount)" = not_found ] || die "other user's account: $(q otherAccount)"
[ "$(q authConfigs)" = not_allowed ] || die "auth_configs: $(q authConfigs)"
[ "$(q pickAccount)" = not_allowed ] || die "connected_account_id: $(q pickAccount)"
grep -q "^DELETE " "$WORK/composio.log" && die "a DELETE reached Composio: $(cat "$WORK/composio.log")"
ok "composio: another user's account, auth_configs and connected_account_id are refused"

code="$(curl -sS -o /dev/null -w '%{http_code}' -H 'Sec-Fetch-Mode: cors' --resolve "compo.e2e-org.$APPS_DOMAIN:$PORT:127.0.0.1" "$CPU/api/cp")"
[ "$code" = 401 ] || die "anonymous composio call: $code"
ok "composio app: anonymous fetch → 401 before the function runs"

# SIGTERM must end hoard cleanly: drained, exit 0, no crash on the way down.
kill -TERM "$HOARD_PID"
for _ in $(seq 150); do kill -0 "$HOARD_PID" 2>/dev/null || break; sleep 0.1; done
kill -0 "$HOARD_PID" 2>/dev/null && die "hoard still running 15s after SIGTERM"
code=0
wait "$HOARD_PID" 2>/dev/null || code=$?
HOARD_PID=""
[ "$code" = 0 ] || die "hoard exited with status $code on SIGTERM (139 = segfault)"
ok "SIGTERM: hoard shut down cleanly (exit 0)"

echo "--- $pass checks passed"
