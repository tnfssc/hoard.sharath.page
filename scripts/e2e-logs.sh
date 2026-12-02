#!/usr/bin/env bash
# End-to-end check of function logs: builds hoard with the embedded
# edge-runtime, deploys functions that log at every level, throw, spin past
# the CPU limit, fail to boot and print too much, then asserts what the logs
# API and `hoard logs --json` return, that logs stay off until enabled, and
# that a live tail (`hoard logs --follow`) shows a new line within 2 s. Only
# kills processes it started (edge-runtime dies with hoard via Pdeathsig).
#
#   scripts/e2e-logs.sh            # build + run
#   KEEP=1 scripts/e2e-logs.sh     # leave the work dir for inspection
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$ROOT/.tmp/e2e-logs-$$"
DATA="$WORK/data"
mkdir -p "$WORK/app/api" "$DATA"
HOARD_PID=""
TAIL_PID=""
stop() {
  local pid="$1"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null || return 0
  kill "$pid" 2>/dev/null || true
  for _ in $(seq 50); do kill -0 "$pid" 2>/dev/null || return 0; sleep 0.1; done
  kill -9 "$pid" 2>/dev/null || true
}
cleanup() {
  status=$?
  stop "$TAIL_PID"
  stop "$HOARD_PID"
  if [ "$status" -ne 0 ]; then
    echo "--- hoard log (tail)"; tail -n 40 "$WORK/hoard.log" 2>/dev/null || true
  fi
  if [ -z "${KEEP:-}" ] && [ "$status" -eq 0 ]; then rm -rf "$WORK"; else echo "work dir: $WORK"; fi
}
trap cleanup EXIT

pass=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
die() { echo "FAIL $*" >&2; exit 1; }

echo "--- build"
ls "$ROOT"/server/internal/edge/blob/edge-runtime-linux-*.zst >/dev/null 2>&1 || "$ROOT/scripts/fetch-edge-runtime.sh" >/dev/null
(cd "$ROOT/server" && go build -tags edgeruntime -trimpath -ldflags "-s -w" -o "$WORK/hoard" ./cmd/hoard)

PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')"
APPS_DOMAIN=hoard.localhost
env -i PATH="$PATH" HOME="$WORK" PORT="$PORT" ADDR="127.0.0.1:$PORT" DATA_DIR="$DATA" \
  BASE_URL="http://localhost:$PORT" APPS_DOMAIN="$APPS_DOMAIN" FN_WALL_TIMEOUT=10s \
  "$WORK/hoard" serve >"$WORK/hoard.log" 2>&1 &
HOARD_PID=$!
for _ in $(seq 100); do curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null && break; sleep 0.1; done
curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null || die "hoard did not start"
ok "hoard started on :$PORT (pid $HOARD_PID)"

CTL="http://localhost:$PORT/_hoard/api/v1"
JAR="$WORK/cookies"
sess() { curl -sS -b "$JAR" -c "$JAR" -H 'X-Hoard-CSRF: 1' -H 'Content-Type: application/json' "$@"; }
sess -X POST "$CTL/auth/sign-up" -d '{"name":"E2E","email":"e2e@example.com","password":"correct horse battery"}' >/dev/null
sess -X POST "$CTL/orgs" -d '{"name":"E2E Org","slug":"e2e-org"}' >/dev/null
KEY="$(sess -X POST "$CTL/org/api-keys" -d '{"name":"e2e"}' | jq -r .key)"
case "$KEY" in hrd_*) ;; *) die "create API key: $KEY" ;; esac
API=(curl -sS -H "Authorization: Bearer $KEY")
# The CLI reads the server and key from the environment.
CLI=(env HOARD_URL="http://localhost:$PORT" HOARD_TOKEN="$KEY" HOARD_CONFIG="$WORK/cli.json" "$WORK/hoard")

# --- functions
cat >"$WORK/app/index.html" <<'EOF'
<!doctype html><title>logs</title>
EOF
cat >"$WORK/app/api/levels.js" <<'EOF'
export default async function (req) {
  const tag = new URL(req.url).searchParams.get("tag") ?? "";
  console.debug("debug line", tag);
  console.log("log line %s", tag, { n: 1 });
  console.info("info line", tag);
  console.warn("warn line", tag);
  await new Promise((r) => setTimeout(r, 5));
  console.error("error line", tag);
  return Response.json({ rid: req.headers.get("hoard-request-id") });
}
EOF
cat >"$WORK/app/api/throws.js" <<'EOF'
export default function () {
  console.log("about to throw");
  throw new Error("kaboom");
}
EOF
cat >"$WORK/app/api/spin.js" <<'EOF'
export default function () {
  console.log("spinning");
  while (true) {}
}
EOF
cat >"$WORK/app/api/boot.js" <<'EOF'
console.log("module top level");
throw new Error("bad module");
export default () => new Response("never");
EOF
echo 'export default function ( {' >"$WORK/app/api/syntax.js"
cat >"$WORK/app/api/chatty.js" <<'EOF'
export default function () {
  for (let i = 0; i < 150; i++) console.log("chatty", i);
  return new Response("ok");
}
EOF
tar -czf "$WORK/app.tar.gz" -C "$WORK" app
APP_ID="$("${API[@]}" -X POST "$CTL/apps" -H 'Content-Type: application/json' -d '{"label":"logs","name":"Logs"}' | jq -r .app.id)"
DEP="$("${API[@]}" -X POST "$CTL/apps/$APP_ID/deployments" --data-binary @"$WORK/app.tar.gz" | jq -r .deployment.id)"
case "$DEP" in dep_*) ;; *) die "deploy: $DEP" ;; esac
ok "deployed $DEP to app $APP_ID"

HOST="logs.e2e-org.$APPS_DOMAIN:$PORT"  # <app>.<org>.<APPS_DOMAIN>
APP=(curl -sS --resolve "$HOST:127.0.0.1")
logs() { "${API[@]}" "$CTL/apps/$APP_ID/logs?limit=1000&$1"; }

# --- off by default
"${APP[@]}" -D "$WORK/h0" -o /dev/null "http://$HOST/api/levels?tag=off"
grep -qi '^hoard-request-id' "$WORK/h0" && die "request id header while logs are off"
sleep 1
[ "$(logs "" | jq '[.logsEnabled, (.entries | length)] | tostring' -r)" = '[false,0]' ] || die "logs recorded while off: $(logs "")"
ok "logs off by default: nothing recorded, no Hoard-Request-Id"

"${API[@]}" -X PATCH "$CTL/apps/$APP_ID" -H 'Content-Type: application/json' -d '{"logsEnabled":true}' >/dev/null
[ "$("${API[@]}" "$CTL/apps/$APP_ID" | jq .app.logsEnabled)" = true ] || die "enable logs"
ok "enabled logs (PATCH logsEnabled)"

# --- traffic
"${APP[@]}" -D "$WORK/h1" -o "$WORK/b1" "http://$HOST/api/levels?tag=one&token=secret"
RID="$(grep -i '^hoard-request-id' "$WORK/h1" | tr -d '\r' | awk '{print $2}')"
[ "${#RID}" = 16 ] || die "request id header: $(cat "$WORK/h1")"
[ "$(jq -r .rid "$WORK/b1")" = "$RID" ] || die "function saw request id $(cat "$WORK/b1"), header $RID"
ok "function and visitor see request id $RID"
# Concurrent requests get separate isolates (--policy per_request), so each
# one's lines carry its own id.
par=()
for t in p1 p2 p3 p4; do "${APP[@]}" -o "$WORK/par-$t" "http://$HOST/api/levels?tag=$t" & par+=($!); done
wait "${par[@]}"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "http://$HOST/api/throws")"; [ "$code" = 500 ] || die "throws: $code"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "http://$HOST/api/spin")"; [ "$code" = 503 ] || die "spin: $code"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "http://$HOST/api/boot")"; [ "$code" = 500 ] || die "boot: $code"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "http://$HOST/api/syntax")"; [ "$code" = 500 ] || die "syntax: $code"
code="$("${APP[@]}" -o /dev/null -w '%{http_code}' "http://$HOST/api/chatty")"; [ "$code" = 200 ] || die "chatty: $code"
sleep 1.5

# --- API assertions
ALL="$(logs "")"
echo "$ALL" >"$WORK/all.json"
lines="$(echo "$ALL" | jq -r --arg r "$RID" '[.entries[] | select(.requestId == $r and .kind == "log") | .level + ":" + .message] | join("|")')"
for want in "debug:debug line one" "info:log line one { n: 1 }" "info:info line one" "warn:warn line one" "error:error line one"; do
  case "|$lines|" in *"|$want|"*) ;; *) die "missing '$want' in: $lines" ;; esac
done
ok "console lines at every level, tagged with the request id, no ANSI"
for t in p1 p2 p3 p4; do
  prid="$(jq -r .rid "$WORK/par-$t")"
  got="$(echo "$ALL" | jq -r --arg r "$prid" --arg t "$t" '[.entries[] | select(.requestId == $r and .kind == "log") | .message] | [length, all(contains($t))] | tostring')"
  [ "$got" = "[5,true]" ] || die "parallel request $t ($prid): $got"
done
ok "4 parallel requests: every line attributed to its own request"
req="$(echo "$ALL" | jq -c --arg r "$RID" '.entries[] | select(.requestId == $r and .kind == "request")')"
[ "$(echo "$req" | jq -r '[.method, .path, .status, .outcome, .level, .deploymentId] | join(" ")')" = "GET /api/levels 200 ok info $DEP" ] ||
  die "levels request record: $req"
ok "request record: GET /api/levels 200 ok (query string dropped)"
outcome() { echo "$ALL" | jq -r --arg p "$1" '[.entries[] | select(.kind == "request" and .path == $p)][0] | .outcome + " " + (.status | tostring) + " " + .message'; }
case "$(outcome /api/throws)" in "exception 500 Uncaught exception: kaboom"*) ;; *) die "throws: $(outcome /api/throws)" ;; esac
case "$(outcome /api/spin)" in "limit_exceeded 503 "*) ;; *) die "spin: $(outcome /api/spin)" ;; esac
# A throw while the module evaluates kills the isolate's event loop: an
# uncaught exception. A module that doesn't parse never boots.
case "$(outcome /api/boot)" in "exception 500 Uncaught exception: Error: bad module"*"api/boot.js:2"*) ;; *) die "boot: $(outcome /api/boot)" ;; esac
case "$(outcome /api/syntax)" in "boot_error 500 Function failed to start: "*) ;; *) die "syntax: $(outcome /api/syntax)" ;; esac
if echo "$ALL" | grep -q -e "sb-compile-edge-runtime" -e "$DATA"; then die "server paths leak into logs"; fi
ok "outcomes: exception (throw, module throw), limit_exceeded, boot_error; no server paths"
TRID="$(echo "$ALL" | jq -r '[.entries[] | select(.kind == "request" and .path == "/api/throws")][0].requestId')"
echo "$ALL" | jq -e --arg r "$TRID" '[.entries[] | select(.requestId == $r and .kind == "log")] | map(.message) | (any(. == "about to throw") and any(startswith("Uncaught Error: kaboom")))' >/dev/null ||
  die "throws lines: $(echo "$ALL" | jq -c --arg r "$TRID" '[.entries[] | select(.requestId == $r)]')"
echo "$ALL" | jq -e '[.entries[] | select(.message == "spinning")] | length == 1' >/dev/null || die "line before the CPU kill missing"
echo "$ALL" | jq -e '[.entries[] | select(.message == "module top level" and .requestId == null)] | length >= 1' >/dev/null ||
  die "boot-time line missing: $(echo "$ALL" | jq -c '[.entries[] | select(.kind == "log" and (.requestId == null))]')"
ok "exception stack, line before CPU kill, module top-level line"
CRID="$(echo "$ALL" | jq -r '[.entries[] | select(.kind == "request" and .path == "/api/chatty")][0].requestId')"
chatty="$(echo "$ALL" | jq --arg r "$CRID" '[.entries[] | select(.requestId == $r and .kind == "log")]')"
[ "$(echo "$chatty" | jq 'length')" = 101 ] || die "chatty lines: $(echo "$chatty" | jq length)"
echo "$chatty" | jq -e '.[-1].message | test("50 more log lines .* dropped")' >/dev/null || die "drop notice: $(echo "$chatty" | jq '.[-1]')"
ok "100 lines per request, then one notice"
[ "$(logs "level=error&kind=request" | jq '[.entries[].outcome] | sort | join(",")' -r)" = "boot_error,exception,exception,limit_exceeded" ] ||
  die "level=error&kind=request: $(logs "level=error&kind=request")"
ok "filters: level=error&kind=request"

# --- CLI
"${CLI[@]}" logs logs --json --request "$RID" >"$WORK/cli.json.out" || die "hoard logs --json failed: $(cat "$WORK/cli.json.out")"
[ "$(jq -r '[.entries[] | .kind] | sort | join(",")' "$WORK/cli.json.out")" = "log,log,log,log,log,request" ] || die "cli --request: $(cat "$WORK/cli.json.out")"
"${CLI[@]}" logs logs --json --level error --since 10m >"$WORK/cli.err.out"
jq -e '(.entries | length) >= 5 and ([.entries[] | select(.level != "error")] | length) == 0' "$WORK/cli.err.out" >/dev/null || die "cli --level error: $(cat "$WORK/cli.err.out")"
"${CLI[@]}" logs logs --level warn >"$WORK/cli.txt"
grep -q "warn line one" "$WORK/cli.txt" && grep -q "GET /api/throws 500 exception" "$WORK/cli.txt" || die "cli text: $(cat "$WORK/cli.txt")"
ok "hoard logs --json (--request, --level, --since) and text output"

# --- live tail
"${CLI[@]}" logs logs --follow --json >"$WORK/tail.out" 2>"$WORK/tail.err" &
TAIL_PID=$!
for _ in $(seq 50); do grep -q '"ready"' "$WORK/tail.out" 2>/dev/null && break; sleep 0.1; done
grep -q '"ready"' "$WORK/tail.out" || die "tail never got ready: $(cat "$WORK/tail.out" "$WORK/tail.err")"
t0="$(date +%s%N)"
"${APP[@]}" -o /dev/null "http://$HOST/api/levels?tag=live"
seen=""
for _ in $(seq 40); do
  if grep -q 'error line live' "$WORK/tail.out"; then seen=1; break; fi
  sleep 0.05
done
ms=$(( ($(date +%s%N) - t0) / 1000000 ))
[ -n "$seen" ] || die "tail did not show the new line within 2s: $(tail -n 5 "$WORK/tail.out")"
[ "$ms" -le 2000 ] || die "tail took ${ms}ms"
ok "hoard logs --follow streamed the new line in ${ms}ms"
stop "$TAIL_PID"; TAIL_PID=""

# --- clear
[ "$("${API[@]}" -X DELETE "$CTL/apps/$APP_ID/logs" | jq '.deleted > 0')" = true ] || die "clear"
[ "$(logs "" | jq '.entries | length')" = 0 ] || die "entries after clear"
ok "DELETE /apps/{id}/logs clears"

echo "--- $pass checks passed"
