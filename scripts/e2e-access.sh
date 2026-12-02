#!/usr/bin/env bash
# End-to-end check of the access gateway: builds hoard (with the edge-runtime
# when its blob is present), starts it on a temp DATA_DIR with the control
# plane at hoard.localhost and apps at <app>.<org>.hoard.localhost (or the flat
# <app>--<org>.hoard.localhost), then drives the
# handshake with curl cookie jars:
#   anonymous → authorize → sign-in; A (org member) completes the flow and the
#   function sees the identity header; B (outsider) gets the deny page; A's
#   control-plane sign-out kills the app session; switching to public opens it.
# Only kills the hoard process it started.
#
#   scripts/e2e-access.sh            # build + run
#   KEEP=1 scripts/e2e-access.sh     # leave the work dir (and print its path)
#   HOSTNAME_SCHEME=flat scripts/e2e-access.sh   # apps at todo--acme.hoard.localhost
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$ROOT/.tmp/e2e-access-$$"
DATA="$WORK/data"
mkdir -p "$WORK/app/api" "$DATA"
HOARD_PID=""
cleanup() {
  status=$?
  if [ -n "$HOARD_PID" ] && kill -0 "$HOARD_PID" 2>/dev/null; then
    kill "$HOARD_PID" 2>/dev/null || true
    for _ in $(seq 50); do kill -0 "$HOARD_PID" 2>/dev/null || break; sleep 0.1; done
    kill -9 "$HOARD_PID" 2>/dev/null || true
  fi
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
TAGS=()
if ls "$ROOT"/server/internal/edge/blob/*.zst >/dev/null 2>&1; then TAGS=(-tags edgeruntime); fi
(cd "$ROOT/server" && go build "${TAGS[@]}" -trimpath -o "$WORK/hoard" ./cmd/hoard)
FUNCTIONS=$([ ${#TAGS[@]} -gt 0 ] && echo yes || echo no)
echo "functions: $FUNCTIONS"

PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')"
CTL_HOST=hoard.localhost
SCHEME="${HOSTNAME_SCHEME:-nested}"
case "$SCHEME" in
  nested) APP_HOST=todo.acme.hoard.localhost ;;  # <app>.<org>.<APPS_DOMAIN>
  flat) APP_HOST=todo--acme.hoard.localhost ;;   # <app>--<org>.<APPS_DOMAIN>
  *) die "HOSTNAME_SCHEME must be nested or flat" ;;
esac
echo "hostname scheme: $SCHEME ($APP_HOST)"
env -i PATH="$PATH" HOME="$WORK" PORT="$PORT" ADDR="127.0.0.1:$PORT" DATA_DIR="$DATA" HOSTNAME_SCHEME="$SCHEME" \
  BASE_URL="http://$CTL_HOST:$PORT" APPS_DOMAIN=hoard.localhost FN_WALL_TIMEOUT=10s \
  "$WORK/hoard" serve >"$WORK/hoard.log" 2>&1 &
HOARD_PID=$!
for _ in $(seq 100); do curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null && break; sleep 0.1; done
curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null || die "hoard did not start"
ok "hoard started on :$PORT (pid $HOARD_PID)"
[ "$(stat -c %a "$DATA/hoard.secret")" = 600 ] || die "hoard.secret should be 0600"
ok "secret auto-generated in DATA_DIR (0600)"

C=(curl -sS --resolve "$CTL_HOST:$PORT:127.0.0.1" --resolve "$APP_HOST:$PORT:127.0.0.1")
CTL="http://$CTL_HOST:$PORT"
API="$CTL/_hoard/api/v1"
APP="http://$APP_HOST:$PORT"
JAR_A="$WORK/a.jar" JAR_B="$WORK/b.jar" JAR_ANON="$WORK/anon.jar"
sess() { local jar=$1; shift; "${C[@]}" -b "$jar" -c "$jar" -H 'X-Hoard-CSRF: 1' -H 'Content-Type: application/json' "$@"; }

sess "$JAR_A" -X POST "$API/auth/sign-up" -d '{"name":"Ana","email":"ana@acme.test","password":"correct horse battery"}' >/dev/null
ORG_ID="$(sess "$JAR_A" -X POST "$API/orgs" -d '{"name":"Acme","slug":"acme"}' | jq -r .org.id)"
KEY="$(sess "$JAR_A" -X POST "$API/org/api-keys" -d '{"name":"e2e"}' | jq -r .key)"
sess "$JAR_B" -X POST "$API/auth/sign-up" -d '{"name":"Bob","email":"bob@partner.test","password":"correct horse battery"}' >/dev/null
[ -n "$ORG_ID" ] && [ "$ORG_ID" != null ] || die "create org"
ok "A (ana@acme.test, org $ORG_ID) and B (bob@partner.test, no org) signed up"
K=("${C[@]}" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json')

# --- org default policy, app, deploy
[ "$("${K[@]}" -X PUT "$API/org/access-policy" -d '{"mode":"org"}' | jq -r .accessPolicy.mode)" = org ] || die "org default"
bad="$("${K[@]}" -o /dev/null -w '%{http_code}' -X PUT "$API/org/access-policy" -d '{"mode":"allowlist","emails":["nope"]}')"
[ "$bad" = 400 ] || die "invalid policy should be 400, got $bad"
ok "org default policy = org; invalid policy rejected (400)"

cat >"$WORK/app/index.html" <<'EOF'
<!doctype html><title>todo</title><h1>secret todo list</h1>
EOF
cat >"$WORK/app/api/whoami.js" <<'EOF'
export default async function (req) {
  const h = Object.fromEntries([...req.headers].filter(([k]) => k.startsWith("hoard-") || k.startsWith("x-hoard-")));
  return Response.json({ headers: h, cookie: req.headers.get("cookie") });
}
EOF
tar -czf "$WORK/app.tar.gz" -C "$WORK" app
APP_JSON="$("${K[@]}" -X POST "$API/apps" -d '{"label":"todo","name":"Todo"}')"
APP_ID="$(echo "$APP_JSON" | jq -r .app.id)"
[ "$(echo "$APP_JSON" | jq -r .app.accessPolicy.mode)" = org ] || die "new app should inherit org default: $APP_JSON"
"${K[@]}" -X POST "$API/apps/$APP_ID/deployments" --data-binary @"$WORK/app.tar.gz" | jq -e .deployment.id >/dev/null || die deploy
ok "app $APP_ID created with inherited policy org, deployed"

# --- anonymous: redirect chain ends at console sign-in
loc="$("${C[@]}" -c "$JAR_ANON" -o /dev/null -w '%{redirect_url}' "$APP/notes?x=1")"
case "$loc" in "$CTL/_hoard/access/authorize?host=$APP_HOST&state="*) ;; *) die "anon redirect: $loc" ;; esac
grep -q "$APP_HOST.*hoard_state_" "$JAR_ANON" || die "state cookie not set on app host"
grep -E "^#HttpOnly_$APP_HOST|^$APP_HOST" "$JAR_ANON" | awk '{print $2}' | grep -qx FALSE || die "state cookie must be host-only"
loc2="$("${C[@]}" -b "$JAR_ANON" -o /dev/null -w '%{redirect_url}' "$loc")"
case "$loc2" in "$CTL/sign-in?redirect=%2F_hoard%2Faccess%2Fauthorize%3F"*) ;; *) die "anon authorize: $loc2" ;; esac
api_anon="$("${C[@]}" -o /dev/null -w '%{http_code}' -H 'Sec-Fetch-Mode: cors' "$APP/api/whoami")"
[ "$api_anon" = 401 ] || die "fetch without session should be 401, got $api_anon"
ok "anonymous: app → authorize (host-only state cookie) → /sign-in?redirect=authorize; fetch gets 401"

# --- A: full handshake
out="$("${C[@]}" -L -b "$JAR_A" -c "$JAR_A" -w '\n%{url_effective} %{http_code} %{num_redirects}' "$APP/notes/?x=1")"
last="$(echo "$out" | tail -n1)"
[ "$last" = "$APP/notes/?x=1 404 3" ] || die "A flow ended at: $last"
body="$("${C[@]}" -b "$JAR_A" "$APP/")"
echo "$body" | grep -q "secret todo list" || die "A content: $body"
grep -q "^#HttpOnly_$APP_HOST	FALSE	/	FALSE	[0-9]*	hoard_app	" "$JAR_A" || die "app cookie should be host-only HttpOnly hoard_app: $(grep hoard_app "$JAR_A")"
! grep -q "hoard_state_" "$JAR_A" || die "state cookie not cleared after callback"
ok "A: app → authorize → callback → back to /notes/?x=1 (3 redirects); content served; host-only HttpOnly app cookie"

if [ "$FUNCTIONS" = yes ]; then
  who="$("${C[@]}" -b "$JAR_A" -H 'Hoard-Access-Authenticated-User-Email: evil@spoof.test' -H 'X-Hoard-Org: org_evil' "$APP/api/whoami")"
  [ "$(echo "$who" | jq -r '.headers["hoard-access-authenticated-user-email"]')" = ana@acme.test ] || die "identity header: $who"
  [ "$(echo "$who" | jq -r .cookie)" = null ] || die "hoard cookies reached the function: $who"
  JWT="$(echo "$who" | jq -r '.headers["hoard-access-jwt-assertion"]')"
  # Verify the Ed25519 signature against the JWKS with openssl.
  b64d() { local s="${1//-/+}"; s="${s//_//}"; while [ $(( ${#s} % 4 )) -ne 0 ]; do s="$s="; done; echo "$s" | base64 -d; }
  X="$("${C[@]}" "$CTL/_hoard/access/certs" | jq -r '.keys[0].x')"
  { printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; b64d "$X"; } >"$WORK/pub.der"
  openssl pkey -pubin -inform DER -in "$WORK/pub.der" -out "$WORK/pub.pem" 2>/dev/null
  printf '%s' "${JWT%.*}" >"$WORK/jwt.data"
  b64d "${JWT##*.}" >"$WORK/jwt.sig"
  openssl pkeyutl -verify -pubin -inkey "$WORK/pub.pem" -rawin -in "$WORK/jwt.data" -sigfile "$WORK/jwt.sig" >/dev/null ||
    die "JWT signature does not verify against /_hoard/access/certs"
  claims="$(b64d "$(echo "$JWT" | cut -d. -f2)")"
  [ "$(echo "$claims" | jq -r '.email + " " + .org + " " + .app + " " + .role')" = "ana@acme.test $ORG_ID $APP_ID admin" ] ||
    die "claims: $claims"
  ok "function sees Hoard-Access-* identity (spoofed header replaced, no hoard cookies); JWT verifies against JWKS"
else
  echo "skip function identity checks (no edge-runtime blob)"
fi

sessions="$(sess "$JAR_A" "$API/access/sessions")"
[ "$(echo "$sessions" | jq -r '.sessions | length')" = 1 ] && [ "$(echo "$sessions" | jq -r '.sessions[0].appHost')" = "$APP_HOST" ] ||
  die "sessions list: $sessions"
ok "GET /access/sessions lists A's app session"

# --- B: deny page
out="$("${C[@]}" -L -b "$JAR_B" -c "$JAR_B" -w '\n%{http_code}' "$APP/")"
[ "$(echo "$out" | tail -n1)" = 403 ] || die "B should get 403, got $(echo "$out" | tail -n1)"
echo "$out" | grep -q "bob@partner.test" && echo "$out" | grep -q "Sign in as someone else" || die "deny page: $out"
! grep -q hoard_app "$JAR_B" || die "B got an app session"
ok "B (outsider): deny page with sign-in-as-someone-else"

# allowlist B's domain → B gets in
"${K[@]}" -X PUT "$API/apps/$APP_ID/access" -d '{"mode":"allowlist","emails":["@partner.test"],"orgMembers":true}' | jq -e .txid >/dev/null
"${C[@]}" -L -b "$JAR_B" -c "$JAR_B" "$APP/" | grep -q "secret todo list" || die "B allowlisted by domain"
"${C[@]}" -b "$JAR_A" "$APP/" | grep -q "secret todo list" || die "A as org member on allowlist"
ok "allowlist @partner.test + orgMembers: B and A both in"
"${K[@]}" -X PUT "$API/apps/$APP_ID/access" -d '{"mode":"org"}' >/dev/null
code="$("${C[@]}" -b "$JAR_B" -o /dev/null -w '%{http_code}' "$APP/")"
[ "$code" = 302 ] || die "B after policy back to org: $code"
ok "policy edit to org: B's existing app session stops working immediately (302)"

# --- app logout
loc="$("${C[@]}" -b "$JAR_B" -c "$JAR_B" -o /dev/null -w '%{redirect_url}' "$APP/.hoard/logout")"
case "$loc" in "$CTL/_hoard/access/signed-out?host=$APP_HOST") ;; *) die "app logout: $loc" ;; esac
! grep -q hoard_app "$JAR_B" || die "app cookie not cleared on logout"
ok "/.hoard/logout clears the app session and lands on the control host's signed-out page"

# --- A signs out of the control plane → app session dead
sess "$JAR_A" -X POST "$API/auth/sign-out" >/dev/null
grep -q hoard_app "$JAR_A" || die "precondition: A still has the app cookie"
code="$("${C[@]}" -b "$JAR_A" -o /dev/null -w '%{http_code}' "$APP/")"
[ "$code" = 302 ] || die "A after control-plane sign-out should be redirected, got $code"
ok "A's control-plane sign-out revoked the app session (still-held cookie → 302)"

# --- public opens it
"${K[@]}" -X PUT "$API/apps/$APP_ID/access" -d '{"mode":"public"}' >/dev/null
"${C[@]}" "$APP/" | grep -q "secret todo list" || die "public app"
ok "policy public: anonymous gets content"

# --- reserved paths, unknown hosts
code="$("${C[@]}" -o /dev/null -w '%{http_code}' "$CTL/_hoard/access/authorize?host=evil.example&state=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")"
[ "$code" = 400 ] || die "authorize unknown host: $code"
code="$("${C[@]}" -o /dev/null -w '%{http_code}' "$APP/.hoard/nope")"
[ "$code" = 404 ] || die "reserved path: $code"
ok "authorize refuses unknown hosts (400); /.hoard/* never reaches the app"

if ! grep -q '"level":"ERROR"\|level=ERROR' "$WORK/hoard.log"; then ok "no errors in hoard log"; else die "errors in log"; fi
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
