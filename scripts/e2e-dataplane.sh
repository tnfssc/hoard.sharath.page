#!/usr/bin/env bash
# End-to-end check of the data plane: builds hoard with the embedded
# edge-runtime, starts it on a temp DATA_DIR, signs up, creates an org and an
# API key, deploys a sample app and asserts static serving, functions, KV,
# CPU limits, SSRF blocking, metering, single-file updates, rollback, the
# daily request quota and the function module sandbox (no imports outside the
# deployment, no host paths in errors, api/-only bundles). Only kills the
# hoard process it started (edge-runtime dies with it via Pdeathsig).
#
#   scripts/e2e-dataplane.sh            # build + run
#   KEEP=1 scripts/e2e-dataplane.sh     # leave the work dir for inspection
#   HOSTNAME_SCHEME=flat scripts/e2e-dataplane.sh   # apps at <app>--<org>.hoard.localhost
#   HOARD_BIN=dist/hoard-linux-amd64 scripts/e2e-dataplane.sh   # test a built binary
#   HOARD_IMAGE=hoard:test scripts/e2e-dataplane.sh             # test a Docker image
#
# HOARD_IMAGE runs the image with host networking (so the function probes see
# the same loopback as the script) and DATA_DIR bind-mounted from the work dir.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$ROOT/.tmp/e2e-dataplane-$$"
DATA="$WORK/data"
mkdir -p "$WORK/app/api" "$DATA"
HOARD_PID=""
CONTAINER=""
cleanup() {
  status=$?
  if [ -n "$CONTAINER" ]; then
    if [ "$status" -ne 0 ]; then docker logs "$CONTAINER" >"$WORK/hoard.log" 2>&1 || true; fi
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ -n "$HOARD_PID" ] && kill -0 "$HOARD_PID" 2>/dev/null; then
    kill "$HOARD_PID" 2>/dev/null || true
    for _ in $(seq 50); do kill -0 "$HOARD_PID" 2>/dev/null || break; sleep 0.1; done
    kill -9 "$HOARD_PID" 2>/dev/null || true
  fi
  if [ "$status" -ne 0 ]; then
    echo "--- hoard log (tail)"; tail -n 60 "$WORK/hoard.log" 2>/dev/null || true
  fi
  if [ -z "${KEEP:-}" ] && [ "$status" -eq 0 ]; then rm -rf "$WORK"; else echo "work dir: $WORK"; fi
}
trap cleanup EXIT

pass=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
die() { echo "FAIL $*" >&2; exit 1; }

if [ -n "${HOARD_IMAGE:-}" ]; then
  echo "--- image: $HOARD_IMAGE"
elif [ -n "${HOARD_BIN:-}" ]; then
  cp "$HOARD_BIN" "$WORK/hoard"
  echo "--- binary: $HOARD_BIN ($(du -h "$WORK/hoard" | cut -f1), $("$WORK/hoard" version))"
else
  echo "--- build"
  "$ROOT/scripts/fetch-edge-runtime.sh" >/dev/null
  (cd "$ROOT/server" && go build -tags edgeruntime -trimpath -ldflags "-s -w" -o "$WORK/hoard" ./cmd/hoard)
  echo "binary: $(du -h "$WORK/hoard" | cut -f1)"
fi

PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')"
APPS_DOMAIN=hoard.localhost
SCHEME="${HOSTNAME_SCHEME:-nested}"
# App host of <label> in the org created below (e2e-org), per hostname scheme.
ah() { case "$SCHEME" in flat) echo "$1--e2e-org.$APPS_DOMAIN" ;; *) echo "$1.e2e-org.$APPS_DOMAIN" ;; esac; }
# Names under APPS_DOMAIN that must not be apps: the other scheme's form, other orgs, deeper names.
if [ "$SCHEME" = flat ]; then NOT_APPS=("e2e.e2e-org.$APPS_DOMAIN" "e2e-e2e-org.$APPS_DOMAIN" "e2e--other-org.$APPS_DOMAIN" "x.e2e--e2e-org.$APPS_DOMAIN")
else NOT_APPS=("e2e--e2e-org.$APPS_DOMAIN" "e2e-org.$APPS_DOMAIN" "e2e.other-org.$APPS_DOMAIN" "x.e2e.e2e-org.$APPS_DOMAIN"); fi
HOARD_ENV=(PORT="$PORT" ADDR="127.0.0.1:$PORT" BASE_URL="http://localhost:$PORT" APPS_DOMAIN="$APPS_DOMAIN" HOSTNAME_SCHEME="$SCHEME" FN_WALL_TIMEOUT=10s)
if [ -n "${HOARD_IMAGE:-}" ]; then
  CONTAINER="hoard-e2e-$$"
  denv=()
  for kv in "${HOARD_ENV[@]}"; do denv+=(-e "$kv"); done
  # Rootless Docker maps container root to the invoking user.
  user="$(id -u):$(id -g)"
  docker info --format '{{.SecurityOptions}}' | grep -q rootless && user=0:0
  docker run -d --name "$CONTAINER" --network host --user "$user" \
    -v "$DATA:/data" "${denv[@]}" "$HOARD_IMAGE" >/dev/null
else
  env -i PATH="$PATH" HOME="$WORK" DATA_DIR="$DATA" "${HOARD_ENV[@]}" \
    "$WORK/hoard" serve >"$WORK/hoard.log" 2>&1 &
  HOARD_PID=$!
fi
for _ in $(seq 100); do curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null && break; sleep 0.1; done
curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null || die "hoard did not start"
ok "hoard started on :$PORT (${CONTAINER:-pid $HOARD_PID})"

# Release artifacts must carry the panels (the dev build above may not).
if [ -n "${HOARD_IMAGE:-}${HOARD_BIN:-}" ]; then
  for p in / /admin/; do
    code="$(curl -sS -o "$WORK/panel.html" -w '%{http_code}' "http://localhost:$PORT$p")"
    [ "$code" = 200 ] && grep -q '<script type="module"' "$WORK/panel.html" || die "panel $p not served ($code)"
  done
  ok "console and admin panels embedded and served"
fi

CTL="http://localhost:$PORT/_hoard/api/v1"
JAR="$WORK/cookies"
# Session calls (sign-up, org, key) need the CSRF header; API-key calls don't.
sess() { curl -sS -b "$JAR" -c "$JAR" -H 'X-Hoard-CSRF: 1' -H 'Content-Type: application/json' "$@"; }

sess -X POST "$CTL/auth/sign-up" -d '{"name":"E2E","email":"e2e@example.com","password":"correct horse battery"}' >/dev/null
ORG_ID="$(sess -X POST "$CTL/orgs" -d '{"name":"E2E Org","slug":"e2e-org"}' | jq -r .org.id)"
[ -n "$ORG_ID" ] && [ "$ORG_ID" != null ] || die "create org"
KEY="$(sess -X POST "$CTL/org/api-keys" -d '{"name":"e2e"}' | jq -r .key)"
case "$KEY" in hrd_*) ;; *) die "create API key: $KEY" ;; esac
ok "signed up, org $ORG_ID, API key ${KEY:0:10}..."
API=(curl -sS -H "Authorization: Bearer $KEY")

# --- sample app
cat >"$WORK/app/index.html" <<'EOF'
<!doctype html><title>e2e</title><h1>hello static v1</h1><script src="app.js"></script>
EOF
echo 'console.log("app.js")' >"$WORK/app/app.js"
cat >"$WORK/app/api/hello.js" <<'EOF'
export default async function (req) {
  const hoardHeaders = [...req.headers.keys()].filter((k) => k.startsWith("x-hoard-"));
  return Response.json({ msg: "hello v1", url: req.url, hoardHeaders, cookie: req.headers.get("cookie") });
}
EOF
cat >"$WORK/app/api/counter.js" <<'EOF'
export default {
  async fetch(req, env) {
    const n = Number((await env.KV.get("count")) ?? "0") + 1;
    await env.KV.put("count", String(n));
    const keys = await env.KV.list({ prefix: "co" });
    return Response.json({ count: n, keys });
  },
};
EOF
cat >"$WORK/app/api/loop.js" <<'EOF'
export default () => { while (true) {} };
EOF
# Top-level code runs at worker boot, before any handler: it must still be killed.
cat >"$WORK/app/api/toploop.js" <<'EOF'
while (true) {}
export default () => new Response("never");
EOF
cat >"$WORK/app/api/ssrf.js" <<'EOF'
const tryIt = async (label, fn) => {
  try { return [label, "allowed: " + (await fn())]; }
  catch (e) { return [label, "blocked: " + String(e && e.message || e).slice(0, 160)]; }
};
export default async function () {
  const port = new URL(import.meta.url).port || "80";
  const results = Object.fromEntries(await Promise.all([
    tryIt("fetch 127.0.0.1", async () => { const r = await fetch("http://127.0.0.1:" + PORT_PLACEHOLDER + "/healthz"); if (r.status === 403) throw new Error("proxy 403 " + (await r.text())); return r.status; }),
    tryIt("fetch [::ffff:127.0.0.1]", async () => { const r = await fetch("http://[::ffff:127.0.0.1]:" + PORT_PLACEHOLDER + "/healthz"); if (r.status === 403) throw new Error("proxy 403"); return r.status; }),
    tryIt("fetch metadata", async () => { const r = await fetch("http://169.254.169.254/latest/meta-data/"); if (r.status === 403) throw new Error("proxy 403"); return r.status; }),
    tryIt("fetch name->loopback", async () => { const r = await fetch("http://e2e.e2e-org.hoard.localhost:" + PORT_PLACEHOLDER + "/"); if (r.status === 403) throw new Error("proxy 403"); return r.status; }),
    tryIt("https 10.0.0.1", async () => (await fetch("https://10.0.0.1/")).status),
    tryIt("Deno.connect", async () => { const c = await Deno.connect({ hostname: "e2e.e2e-org.hoard.localhost", port: PORT_PLACEHOLDER }); c.close(); return "connected"; }),
    tryIt("Deno.createHttpClient", async () => { const c = Deno.createHttpClient({}); return typeof c; }),
  ]));
  return Response.json(results);
}
EOF
# node:net bypasses fetch (and so the proxy); Landlock must stop it. The
# runtime may also refuse to boot it (it tries to fetch @types/node through the
# proxy, which refuses unattributed traffic). Either way: no connection.
cat >"$WORK/app/api/escape.js" <<'EOF'
import net from "node:net";
export default async function () {
  try {
    return new Response(await new Promise((res, rej) => {
      const s = net.connect(PORT_PLACEHOLDER, "127.0.0.2", () => { s.destroy(); res("connected"); });
      s.on("error", (e) => rej(e));
    }));
  } catch (e) {
    return new Response("blocked: " + String(e && e.message || e));
  }
}
EOF
cat >"$WORK/app/api/redir.js" <<'EOF'
export default function (req) {
  const to = new URL(req.url).searchParams.get("to") ?? "/";
  return new Response(null, { status: 302, headers: { location: to } });
}
EOF
sed -i "s/PORT_PLACEHOLDER/$PORT/g" "$WORK/app/api/ssrf.js" "$WORK/app/api/escape.js"
tar -czf "$WORK/app.tar.gz" -C "$WORK" app

# --- create app + deploy
APP_JSON="$("${API[@]}" -X POST "$CTL/apps" -H 'Content-Type: application/json' -d '{"label":"e2e","name":"E2E app"}')"
APP_ID="$(echo "$APP_JSON" | jq -r .app.id)"
[ "$(echo "$APP_JSON" | jq -r .app.url)" = "http://$(ah e2e):$PORT/" ] || die "app url: $APP_JSON"
DEP1="$("${API[@]}" -X POST "$CTL/apps/$APP_ID/deployments" --data-binary @"$WORK/app.tar.gz" | jq -r .deployment.id)"
case "$DEP1" in dep_*) ;; *) die "deploy: $DEP1" ;; esac
ok "created app $APP_ID (label e2e), deployed $DEP1"
dup="$("${API[@]}" -o /dev/null -w '%{http_code}' -X POST "$CTL/apps" -H 'Content-Type: application/json' -d '{"label":"e2e"}')"
[ "$dup" = 409 ] || die "duplicate label should be 409, got $dup"
ok "duplicate label rejected (409)"

APP=(curl -sS --resolve "$(ah e2e):$PORT:127.0.0.1")
U="http://$(ah e2e):$PORT"

# --- static
body="$("${APP[@]}" "$U/")"
echo "$body" | grep -q "hello static v1" || die "static index: $body"
hdrs="$("${APP[@]}" -D - -o /dev/null "$U/")"
echo "$hdrs" | grep -qi '^cache-control: no-cache' || die "cache-control: $hdrs"
etag="$(echo "$hdrs" | grep -i '^etag:' | cut -d' ' -f2 | tr -d '\r')"
[ -n "$etag" ] || die "no etag"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' -H "If-None-Match: $etag" "$U/")"
[ "$code" = 304 ] || die "etag revalidation gave $code"
ok "static index.html served on $(ah e2e) with no-cache + ETag (304 on revalidation)"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "$U/api/hello.js")"
[ "$code" = 404 ] || die "api source should be 404, got $code"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "$U/../../etc/passwd" --path-as-is)"
[ "$code" = 404 ] || [ "$code" = 400 ] || die "traversal gave $code"
code="$(curl -sS -o /dev/null -w '%{http_code}' --resolve "$(ah nope):$PORT:127.0.0.1" "http://$(ah nope):$PORT/")"
[ "$code" = 404 ] || die "unknown app host gave $code"
code="$(curl -sS -o /dev/null -w '%{http_code}' -H "Host: unknown.example" "http://127.0.0.1:$PORT/")"
[ "$code" = 404 ] || die "unknown host gave $code"
# Only <app>.<org>.<APPS_DOMAIN> is an app: not the flat label, the org's own name or another org.
for h in "${NOT_APPS[@]}"; do
  code="$(curl -sS -o /dev/null -w '%{http_code}' -H "Host: $h:$PORT" "http://127.0.0.1:$PORT/")"
  [ "$code" = 404 ] || die "$h gave $code"
done
ok "api/ sources hidden, traversal, unknown hosts and non-app names under APPS_DOMAIN 404"
# On-demand TLS check (what Caddy's ask calls, by IP): app hosts yes, anything else no.
for pair in "$(ah e2e)=200" "$(ah nope)=404" "${NOT_APPS[0]}=404" "${NOT_APPS[1]}=404"; do
  code="$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/_hoard/tls/ask?domain=${pair%=*}")"
  [ "$code" = "${pair#*=}" ] || die "tls ask ${pair%=*} gave $code"
done
ok "TLS ask allows existing app hosts only"

# --- functions
t0=$(date +%s%N)
hello="$("${APP[@]}" -H 'X-Hoard-App: evil' -H 'Cookie: hoard_session=stolen; theme=dark' "$U/api/hello?x=1")"
t1=$(date +%s%N)
[ "$(echo "$hello" | jq -r .msg)" = "hello v1" ] || die "hello: $hello"
[ "$(echo "$hello" | jq -r .url)" = "$U/api/hello?x=1" ] || die "public url: $hello"
[ "$(echo "$hello" | jq -r '.hoardHeaders | length')" = 0 ] || die "x-hoard headers leaked: $hello"
[ "$(echo "$hello" | jq -r .cookie)" = "theme=dark" ] || die "control cookie leaked: $hello"
ok "hello function works (cold $(((t1 - t0) / 1000000)) ms), public URL kept, X-Hoard-* and session cookie stripped"

for want in 1 2 3; do
  got="$("${APP[@]}" "$U/api/counter" | jq -r .count)"
  [ "$got" = "$want" ] || die "counter: want $want got $got"
done
ok "counter increments across requests via env.KV (1,2,3)"

# Three runaway loops at once; hello must stay fast while they burn CPU.
pids=()
for i in 1 2 3; do
  ( "${APP[@]}" -o "$WORK/loop$i.out" -w '%{http_code} %{time_total}\n' "$U/api/loop" >"$WORK/loop$i.status" ) &
  pids+=($!)
done
sleep 0.01
hs=$(date +%s%N)
"${APP[@]}" "$U/api/hello" | jq -e '.msg == "hello v1"' >/dev/null || die "hello during loop"
he=$(date +%s%N)
wait "${pids[@]}"
for i in 1 2 3; do
  read -r lcode ltime <"$WORK/loop$i.status" || true
  case "$lcode" in 5*) ;; *) die "loop should be 5xx, got $lcode: $(cat "$WORK/loop$i.out")" ;; esac
  python3 -c "import sys; sys.exit(0 if float('$ltime') < 3 else 1)" || die "loop took ${ltime}s"
done
[ $(((he - hs) / 1000000)) -lt 1000 ] || die "hello slow during loop"
ok "3 parallel loops killed with $lcode ($(jq -r .error.code "$WORK/loop1.out")) in ~${ltime}s; hello answered in $(((he - hs) / 1000000)) ms meanwhile"
read -r tcode ttime < <("${APP[@]}" -o "$WORK/toploop.out" -w '%{http_code} %{time_total}\n' "$U/api/toploop")
case "$tcode" in 5*) ;; *) die "top-level loop should be 5xx, got $tcode: $(cat "$WORK/toploop.out")" ;; esac
python3 -c "import sys; sys.exit(0 if float('$ttime') < 3 else 1)" || die "top-level loop took ${ttime}s"
"${APP[@]}" "$U/api/hello" | jq -e '.msg == "hello v1"' >/dev/null || die "hello after top-level loop"
ok "top-level while(true) killed at startup with $tcode ($(jq -r .error.code "$WORK/toploop.out")) in ${ttime}s"

ssrf="$("${APP[@]}" "$U/api/ssrf")"
echo "$ssrf" | jq -e 'type == "object"' >/dev/null || die "ssrf: $ssrf"
for k in "fetch 127.0.0.1" "fetch [::ffff:127.0.0.1]" "fetch metadata" "fetch name->loopback" "https 10.0.0.1" "Deno.connect" "Deno.createHttpClient"; do
  v="$(echo "$ssrf" | jq -r --arg k "$k" '.[$k]')"
  case "$v" in blocked:*) ;; *) die "SSRF probe '$k' not blocked: $v" ;; esac
done
esc="$("${APP[@]}" "$U/api/escape")"
case "$esc" in *connected*) die "node:net escaped the sandbox: $esc" ;; esac
ok "SSRF blocked: loopback, mapped IPv6, metadata, DNS->loopback, private https, Deno.connect, custom HTTP clients, node:net"
echo "       node:net: $(echo "$esc" | cut -c1-140)"
echo "$ssrf" | jq -r 'to_entries[] | "       \(.key): \(.value)"' | cut -c1-150

# A function's redirect goes to the visitor as-is; hoard must not follow it
# (that would fetch the target from hoard's own network, past the egress block).
for to in "http://127.0.0.1:$PORT/_hoard/api/v1/me" "http://169.254.169.254/" "/relative/path"; do
  hdr="$("${APP[@]}" -o /dev/null -w '%{http_code} %{redirect_url}' --max-time 5 "$U/api/redir?to=$(jq -rn --arg v "$to" '$v|@uri')")"
  case "$hdr" in "302 "*) ;; *) die "redirect to $to was followed or failed: $hdr" ;; esac
done
ok "function redirects pass through to the visitor (not followed server-side)"

# --- single-file update + rollback
cat >"$WORK/index2.html" <<'EOF'
<!doctype html><title>e2e</title><h1>hello static v2</h1>
EOF
DEP2="$("${API[@]}" -X PUT "$CTL/apps/$APP_ID/files/index.html" --data-binary @"$WORK/index2.html" | jq -r .deployment.id)"
case "$DEP2" in dep_*) ;; *) die "put file: $DEP2" ;; esac
"${APP[@]}" "$U/" | grep -q "hello static v2" || die "updated file not served"
sed 's/hello v1/hello v2/' "$WORK/app/api/hello.js" >"$WORK/hello2.js"
"${API[@]}" -X PUT "$CTL/apps/$APP_ID/files/api/hello.js" --data-binary @"$WORK/hello2.js" | jq -e .deployment.id >/dev/null
[ "$("${APP[@]}" "$U/api/hello" | jq -r .msg)" = "hello v2" ] || die "updated function not served"
"${APP[@]}" "$U/app.js" | grep -q 'app.js' || die "unchanged file lost in file update"
ok "single-file updates (static + function) visible on next request; other files kept"

"${API[@]}" -X POST "$CTL/apps/$APP_ID/rollback" | jq -e '.deployment.id' >/dev/null || die "rollback"
[ "$("${APP[@]}" "$U/api/hello" | jq -r .msg)" = "hello v1" ] || die "rollback hello"
"${APP[@]}" "$U/" | grep -q "hello static v2" || die "first rollback should keep the index v2 deployment"
"${API[@]}" -X POST "$CTL/apps/$APP_ID/rollback" -H 'Content-Type: application/json' -d "{\"deploymentId\":\"$DEP1\"}" | jq -e '.deployment.id' >/dev/null
"${APP[@]}" "$U/" | grep -q "hello static v1" || die "rollback to $DEP1 not served"
ndep="$("${API[@]}" "$CTL/apps/$APP_ID/deployments" | jq '.deployments | length')"
[ "$ndep" = 3 ] || die "want 3 deployments, got $ndep"
ok "rollback (previous, then explicit $DEP1) switches content instantly"
[ "$("${APP[@]}" "$U/api/counter" | jq -r .count)" = 4 ] || die "KV should survive deploys and rollback"
ok "KV survives redeploys and rollbacks"

# --- metering
sleep 2.5 # event worker posts CPU every second
usage="$("${API[@]}" "$CTL/usage/daily")"
echo "$usage" | jq -e --arg app "$APP_ID" '.days | map(select(.appId == $app)) | length == 1' >/dev/null || die "usage rows: $usage"
row="$(echo "$usage" | jq --arg app "$APP_ID" '.days[] | select(.appId == $app)')"
echo "       usage: $(echo "$row" | jq -c '{requests, staticRequests, wallMs, cpuMs, egressBytes, subrequests}')"
echo "$row" | jq -e '.requests >= 10 and .staticRequests >= 5 and .wallMs > 0 and .cpuMs > 0 and .egressBytes > 0 and .subrequests >= 3' >/dev/null ||
  die "usage counters incomplete: $row"
"${API[@]}" "$CTL/org/usage" | jq -e '.usage.storageBytes > 0 and .usage.apps == 1 and .usage.fnRequestsToday >= 10' >/dev/null ||
  die "org usage: $("${API[@]}" "$CTL/org/usage")"
ok "usage_daily rows recorded (requests, wall, cpu, egress, subrequests) and org usage updated"

# --- daily request quota (platform admin = first account)
used="$(echo "$row" | jq .requests)"
sess -X PUT "$CTL/admin/orgs/$ORG_ID/quota" -d "{\"fnRequestsPerDay\": $((used + 2))}" | jq -e .limits >/dev/null || die "set quota"
sleep 5.5 # gateway caches org limits for 5s
codes=""
for _ in 1 2 3 4; do codes="$codes $("${APP[@]}" -o /dev/null -w '%{http_code}' "$U/api/hello")"; done
case "$codes" in *429*) ;; *) die "expected a 429 once the daily quota is used, got:$codes" ;; esac
"${APP[@]}" "$U/api/hello" | jq -e '.error.code == "quota_exceeded"' >/dev/null || die "429 body"
"${APP[@]}" -o /dev/null -w '%{http_code}' "$U/" | grep -q 200 || die "static must not count against the function quota"
ok "daily function quota enforced with 429 (codes:$codes); static still served"

# --- delete
"${API[@]}" -X DELETE "$CTL/apps/$APP_ID" | jq -e .txid >/dev/null || die "delete app"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "$U/")"
[ "$code" = 404 ] || die "deleted app still served: $code"
[ ! -e "$DATA/apps/$APP_ID" ] || die "app dir not removed"
ok "delete removes the app, its files and host"

# --- function module sandbox: an app reads only its own deployment
# (.agents/notes/platform/fix-function-import-sandbox.md)
sess -X PUT "$CTL/admin/orgs/$ORG_ID/quota" -d '{"fnRequestsPerDay": 100000}' | jq -e .limits >/dev/null || die "reset quota"
sleep 5.5 # gateway caches org limits for 5s
newapp() { "${API[@]}" -X POST "$CTL/apps" -H 'Content-Type: application/json' -d "{\"label\":\"$1\"}" | jq -r .app.id; }
deploy() { "${API[@]}" -X POST "$CTL/apps/$1/deployments" --data-binary @"$2"; }
SB="$WORK/sandbox"
mkdir -p "$SB/a/api" "$SB/a/lib" "$SB/b/api" "$SB/b/lib" "$SB/c/api/v1"
echo '<h1>a</h1>' >"$SB/a/index.html"
echo 'export const s = "A-SECRET"; export default () => new Response(s);' >"$SB/a/api/secret.js"
echo '{"k":"A-JSON"}' >"$SB/a/lib/cfg.json"
tar -czf "$SB/a.tar.gz" -C "$SB/a" .
APP_A="$(newapp e2e-a)"
DEP_A="$(deploy "$APP_A" "$SB/a.tar.gz" | jq -r .deployment.id)"
case "$DEP_A" in dep_*) ;; *) die "deploy app A: $DEP_A" ;; esac
A_DIR="$DATA/apps/$APP_A/deploys/$DEP_A"
[ -f "$A_DIR/api/secret.js" ] || die "app A layout changed: $A_DIR"
APP_B="$(newapp e2e-b)"
B=(curl -sS --resolve "$(ah e2e-b):$PORT:127.0.0.1")
UB="http://$(ah e2e-b):$PORT"

# Deploy-time: the server refuses imports that leave the app, whatever the client.
for spec in "../../../../$APP_A/deploys/$DEP_A/api/secret.js" "$A_DIR/lib/cfg.json" "/etc/os-release" "file://$A_DIR/api/secret.js" "./%2e%2e/%2e%2e/%2e%2e/%2e%2e/$APP_A/deploys/$DEP_A/api/secret.js"; do
  rm -rf "$SB/bad" && mkdir -p "$SB/bad/api"
  echo x >"$SB/bad/index.html"
  printf 'import x from %s with { type: "json" };\nexport default () => Response.json(x);\n' "$(jq -rn --arg s "$spec" '$s|@json')" >"$SB/bad/api/x.js"
  tar -czf "$SB/bad.tar.gz" -C "$SB/bad" .
  res="$(deploy "$APP_B" "$SB/bad.tar.gz")"
  [ "$(echo "$res" | jq -r .error.code)" = import_outside_app ] || die "deploy importing $spec accepted: $res"
done
ok "deploys importing another app or host files (climb, absolute .json, /etc, file:, %2e%2e) refused with import_outside_app"

# App B: in-app imports work; the escapes below get past the regex scan (an
# import() with options, a computed import, files placed on disk like an
# old deployment) and must be stopped by the runtime's import map.
echo 'export const l = "B-lib";' >"$SB/b/lib/x.js"
echo 'export const l2 = "B-lib2";' >"$SB/b/api/_lib.js"
echo '{"k":"B-JSON"}' >"$SB/b/api/cfg.json"
cat >"$SB/b/api/ok.js" <<'EOF'
import { l } from "../lib/x.js";
import { l2 } from "./_lib.js";
import cfg from "./cfg.json" with { type: "json" };
export default () => Response.json({ l, l2, k: cfg.k });
EOF
cat >"$SB/b/api/dyn.js" <<EOF
export default async () => Response.json(await import(
  "../../../../$APP_A/deploys/$DEP_A/lib/cfg.json", { with: { type: "json" } }));
EOF
cat >"$SB/b/api/computed.js" <<'EOF'
export default async (req) => {
  const s = new URL(req.url).searchParams.get("s");
  return Response.json(await import(s, s.endsWith(".json") ? { with: { type: "json" } } : undefined));
};
EOF
cat >"$SB/b/api/throw.js" <<'EOF'
export default () => { throw new Error("thrown at " + import.meta.url); };
EOF
tar -czf "$SB/b.tar.gz" -C "$SB/b" .
DEP_B="$(deploy "$APP_B" "$SB/b.tar.gz" | jq -r .deployment.id)"
case "$DEP_B" in dep_*) ;; *) die "deploy app B: $DEP_B" ;; esac
okb="$("${B[@]}" "$UB/api/ok")"
[ "$(echo "$okb" | jq -c .)" = '{"l":"B-lib","l2":"B-lib2","k":"B-JSON"}' ] || die "in-app imports: $okb"
ok "in-app imports load (./_lib.js, ../lib/x.js, ./cfg.json)"

B_DIR="$DATA/apps/$APP_B/deploys/$DEP_B"
printf 'import { s } from "../../../../%s/deploys/%s/api/secret.js";\nexport default () => new Response(s);\n' "$APP_A" "$DEP_A" >"$B_DIR/api/climb.js"
printf 'import c from "%s/lib/cfg.json" with { type: "json" };\nexport default () => Response.json(c);\n' "$A_DIR" >"$B_DIR/api/abs.js"
printf 'import c from "/etc/os-release";\nexport default () => new Response(c);\n' >"$B_DIR/api/etc.js"
echo '{"secret":"DATA-JSON"}' >"$DATA/e2e-host.json"
printf 'import c from "../../../../../e2e-host.json" with { type: "json" };\nexport default () => Response.json(c);\n' >"$B_DIR/api/datajson.js"
noleak() { # $1 label, $2 body
  case "$2" in *A-SECRET* | *A-JSON* | *DATA-JSON* | *ID=*) die "$1 read a file outside its deployment: $2" ;; esac
  case "$2" in *"$ROOT"* | *"$DATA"* | *sb-compile-edge-runtime* | *file://*) die "$1 error leaks a host path: $2" ;; esac
}
for fn in climb abs etc datajson dyn throw; do
  out="$("${B[@]}" -w ' %{http_code}' "$UB/api/$fn")"
  case "$out" in *" 500") ;; *) die "/api/$fn should fail with 500: $out" ;; esac
  noleak "/api/$fn" "$out"
done
for s in "../../../../$APP_A/deploys/$DEP_A/api/secret.js" "$A_DIR/lib/cfg.json" "file://$A_DIR/api/secret.js" "/etc/hostname" "../../../../../e2e-host.json" "../lib/x.js"; do
  out="$("${B[@]}" "$UB/api/computed?s=$(jq -rn --arg v "$s" '$v|@uri')")"
  noleak "computed import($s)" "$out"
done
climb="$("${B[@]}" "$UB/api/climb")"
echo "$climb" | jq -e '.error.code == "boot_error" and (.error.message | test("only import files inside its own deployment"))' >/dev/null || die "climb error: $climb"
thrown="$("${B[@]}" "$UB/api/throw")"
case "$thrown" in "Uncaught exception: thrown at api/throw.js"*) ;; *) die "throw not made deployment-relative: $thrown" ;; esac
ok "functions can't load other apps' files or host files (climb, absolute, /etc, DATA_DIR .json, import() with options, computed import)"
echo "       climb: $(echo "$climb" | jq -r .error.message | cut -c1-120)"
echo "       throw: $(echo "$thrown" | head -1 | cut -c1-120)"

# A bundle that is only api/ keeps its functions (no top-directory strip).
echo 'export default () => new Response("pong");' >"$SB/c/api/ping.js"
echo 'export default () => new Response("users");' >"$SB/c/api/v1/users.js"
tar -czf "$SB/c.tar.gz" -C "$SB/c" api
deploy "$APP_B" "$SB/c.tar.gz" | jq -e '.deployment.id' >/dev/null || die "deploy api-only bundle"
[ "$("${B[@]}" "$UB/api/ping")" = pong ] || die "api-only bundle lost /api/ping"
[ "$("${B[@]}" "$UB/api/v1/users")" = users ] || die "api-only bundle lost /api/v1/users"
ok "api/-only bundle keeps its functions (/api/ping, /api/v1/users)"

# SIGTERM must end hoard cleanly: drained, exit 0, no crash on the way down.
if [ -n "$CONTAINER" ]; then
  docker stop -t 15 "$CONTAINER" >/dev/null
  code="$(docker inspect -f '{{.State.ExitCode}}' "$CONTAINER")"
  [ "$code" = 0 ] || die "container exited with status $code on SIGTERM (139 = segfault)"
  ok "SIGTERM: container shut down cleanly (exit 0)"
  echo "--- $pass checks passed"
  exit 0
fi
kill -TERM "$HOARD_PID"
for _ in $(seq 150); do kill -0 "$HOARD_PID" 2>/dev/null || break; sleep 0.1; done
kill -0 "$HOARD_PID" 2>/dev/null && die "hoard still running 15s after SIGTERM"
code=0
wait "$HOARD_PID" 2>/dev/null || code=$?
HOARD_PID=""
[ "$code" = 0 ] || die "hoard exited with status $code on SIGTERM (139 = segfault)"
ok "SIGTERM: hoard shut down cleanly (exit 0)"

echo "--- $pass checks passed"
