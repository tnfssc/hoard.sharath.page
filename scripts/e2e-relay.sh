#!/usr/bin/env bash
# End-to-end check of TLS passthrough through `hoard relay`:
#   public client → relay :PUB (SNI peek, no TLS termination) → relay stream
#   → hoard serve (TLS_MODE=acme, HTTPS over the relay stream, certs from ACME).
# ACME is a local Pebble CA (github.com/letsencrypt/pebble) with
# pebble-challtestsrv for DNS, so certificates are really issued through
# TLS-ALPN-01 via the relay. Let's Encrypt staging is not used (no network in CI).
#
# Needs: go, openssl, jq, python3, and the Pebble binaries. Point PEBBLE_BIN_DIR at
# a directory holding `pebble` and `pebble-challtestsrv`, or install them with:
#   GOBIN=$HOME/.cache/hoard-e2e go install github.com/letsencrypt/pebble/v2/cmd/pebble@latest
#   GOBIN=$HOME/.cache/hoard-e2e go install github.com/letsencrypt/pebble/v2/cmd/pebble-challtestsrv@latest
#
#   scripts/e2e-relay.sh            # build + run
#   KEEP=1 scripts/e2e-relay.sh     # keep the work dir and its logs
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$ROOT/.tmp/e2e-relay-$$"
DATA="$WORK/data"
BIN_DIR="${PEBBLE_BIN_DIR:-$HOME/.cache/hoard-e2e}"
mkdir -p "$WORK/app/api" "$DATA"
PIDS=()
cleanup() {
  status=$?
  for pid in "${PIDS[@]}"; do
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      for _ in $(seq 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
      kill -9 "$pid" 2>/dev/null || true
    fi
  done
  if [ "$status" -ne 0 ]; then
    for f in relay hoard pebble challtestsrv; do
      [ -f "$WORK/$f.log" ] && { echo "--- $f log (tail)"; tail -n 30 "$WORK/$f.log"; }
    done
  fi
  if [ -z "${KEEP:-}" ] && [ "$status" -eq 0 ]; then rm -rf "$WORK"; else echo "work dir: $WORK"; fi
}
trap cleanup EXIT

pass=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
die() { echo "FAIL $*" >&2; exit 1; }
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }
wait_port() { for _ in $(seq 100); do (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null && return 0; sleep 0.1; done; return 1; }

for b in pebble pebble-challtestsrv; do
  [ -x "$BIN_DIR/$b" ] || die "missing $BIN_DIR/$b (see the header of this script)"
done

echo "--- build"
TAGS=()
if ls "$ROOT"/server/internal/edge/blob/*.zst >/dev/null 2>&1; then TAGS=(-tags edgeruntime); fi
(cd "$ROOT/server" && go build "${TAGS[@]}" -trimpath -o "$WORK/hoard" ./cmd/hoard)
FUNCTIONS=$([ ${#TAGS[@]} -gt 0 ] && echo yes || echo no)
echo "functions: $FUNCTIONS"

# --- test PKI: Pebble's HTTPS listener and the relay's static control cert.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 \
  -keyout "$WORK/pebble.key" -out "$WORK/pebble.crt" -subj "/CN=localhost" \
  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" 2>/dev/null
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 \
  -keyout "$WORK/relay.key" -out "$WORK/relay.crt" -subj "/CN=relay.test" \
  -addext "subjectAltName=DNS:relay.test,IP:127.0.0.1" 2>/dev/null
TOKEN="$(openssl rand -hex 16)"

# --- ports
PUB="$(free_port)"; CTL="$(free_port)"; HOME_HTTP="$(free_port)"
ACME="$(free_port)"; ACME_MGMT="$(free_port)"; DNS="$(free_port)"; CHALL_MGMT="$(free_port)"

# --- DNS: every name resolves to 127.0.0.1 (pebble-challtestsrv)
"$BIN_DIR/pebble-challtestsrv" -dnsserver "127.0.0.1:$DNS" -management "127.0.0.1:$CHALL_MGMT" \
  -defaultIPv6 "" -http01 "" -https01 "" -tlsalpn01 "" -doh "" >"$WORK/challtestsrv.log" 2>&1 &
PIDS+=($!)
wait_port "$CHALL_MGMT" || die "challtestsrv did not start"

# --- ACME CA. TLS-ALPN-01 validation dials tlsPort, which is the relay's public port.
cat >"$WORK/pebble-config.json" <<EOF
{"pebble": {
  "listenAddress": "127.0.0.1:$ACME",
  "managementListenAddress": "127.0.0.1:$ACME_MGMT",
  "certificate": "$WORK/pebble.crt",
  "privateKey": "$WORK/pebble.key",
  "httpPort": $(free_port),
  "tlsPort": $PUB,
  "ocspResponderURL": "",
  "externalAccountBindingRequired": false
}}
EOF
PEBBLE_VA_NOSLEEP=1 "$BIN_DIR/pebble" -config "$WORK/pebble-config.json" -dnsserver "127.0.0.1:$DNS" \
  >"$WORK/pebble.log" 2>&1 &
PIDS+=($!)
wait_port "$ACME" || die "pebble did not start"
curl -sk "https://127.0.0.1:$ACME_MGMT/roots/0" -o "$WORK/root.pem"
[ -s "$WORK/root.pem" ] || die "pebble root not served"
ok "ACME CA (pebble) and DNS (challtestsrv) up"

# --- relay: public :PUB, control :CTL with the static cert, no HTTP listener
env -i PATH="$PATH" HOME="$WORK" RELAY_LISTEN="127.0.0.1:$PUB" RELAY_CONTROL_LISTEN="127.0.0.1:$CTL" \
  RELAY_HTTP_LISTEN=off RELAY_TLS_CERT="$WORK/relay.crt" RELAY_TLS_KEY="$WORK/relay.key" \
  RELAY_TOKENS="$TOKEN=hoard.test" \
  "$WORK/hoard" relay >"$WORK/relay.log" 2>&1 &
PIDS+=($!)
wait_port "$CTL" || die "relay control did not start"
ok "relay up (public :$PUB, control :$CTL)"

# --- home hoard: no direct HTTPS, everything arrives over the relay. Certs come
# from Pebble through TLS-ALPN-01 on the relay path. SSL_CERT_FILE makes Go trust
# Pebble's HTTPS listener for ACME.
env -i PATH="$PATH" HOME="$WORK" DATA_DIR="$DATA" TLS_MODE=acme HTTPS_ADDR=off \
  HTTP_ADDR="127.0.0.1:$HOME_HTTP" ACME_CA="https://127.0.0.1:$ACME/dir" ACME_EMAIL=e2e@hoard.test \
  RELAY_URL="127.0.0.1:$CTL" RELAY_TOKEN="$TOKEN" RELAY_CA_FILE="$WORK/relay.crt" \
  BASE_URL="https://hoard.test:$PUB" APPS_DOMAIN=hoard.test FN_WALL_TIMEOUT=10s \
  SSL_CERT_FILE="$WORK/pebble.crt" \
  "$WORK/hoard" serve >"$WORK/hoard.log" 2>&1 &
PIDS+=($!)
wait_port "$HOME_HTTP" || die "hoard did not start"
for _ in $(seq 100); do grep -q "connected to relay" "$WORK/hoard.log" && break; sleep 0.1; done
grep -q "connected to relay" "$WORK/hoard.log" || die "hoard did not join the relay"
for _ in $(seq 100); do grep -q "agent connected" "$WORK/relay.log" && break; sleep 0.1; done
ok "hoard joined the relay over the control link"

R=(curl -sS --cacert "$WORK/root.pem" --resolve "hoard.test:$PUB:127.0.0.1" --resolve "todo.acme.hoard.test:$PUB:127.0.0.1")
CTL_URL="https://hoard.test:$PUB"
API="$CTL_URL/_hoard/api/v1"
APP="https://todo.acme.hoard.test:$PUB"

# The first handshake for a name triggers issuance. Retry while Pebble validates.
for _ in $(seq 60); do "${R[@]}" -o /dev/null "$CTL_URL/healthz" 2>/dev/null && break; sleep 0.5; done
"${R[@]}" -fsS "$CTL_URL/healthz" >/dev/null || die "control plane not reachable through the relay"
ok "control plane answers through the relay with a Pebble-issued certificate"

# Unknown names: the relay closes; hoard never gets asked for a cert.
if curl -sS --max-time 5 --cacert "$WORK/root.pem" --resolve "evil.test:$PUB:127.0.0.1" "https://evil.test:$PUB/" >/dev/null 2>&1; then
  die "unknown host answered"
fi
grep -q "evil.test" "$WORK/hoard.log" && die "hoard was asked about evil.test"
ok "unknown SNI closed by the relay"

# --- account, org, app, static deploy (same API as e2e-access.sh)
sess() { "${R[@]}" -c "$WORK/a.jar" -b "$WORK/a.jar" -H 'X-Hoard-CSRF: 1' -H 'Content-Type: application/json' "$@"; }
sess -X POST "$API/auth/sign-up" -d '{"name":"Ana","email":"ana@acme.test","password":"correct horse battery"}' >/dev/null
sess -X POST "$API/orgs" -d '{"name":"Acme","slug":"acme"}' >/dev/null
KEY="$(sess -X POST "$API/org/api-keys" -d '{"name":"e2e"}' | jq -r .key)"
[ -n "$KEY" ] && [ "$KEY" != null ] || die "api key"
K=("${R[@]}" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json')

cat >"$WORK/app/index.html" <<'EOF'
<!doctype html><title>todo</title><h1>secret todo list</h1>
EOF
cat >"$WORK/app/api/whoami.js" <<'EOF'
export default async function () { return Response.json({ ok: true }); }
EOF
tar -czf "$WORK/app.tar.gz" -C "$WORK" app
APP_ID="$("${K[@]}" -X POST "$API/apps" -d '{"label":"todo","name":"Todo"}' | jq -r .app.id)"
[ -n "$APP_ID" ] && [ "$APP_ID" != null ] || die "create app"
"${K[@]}" -X POST "$API/apps/$APP_ID/deployments" --data-binary @"$WORK/app.tar.gz" | jq -e .deployment.id >/dev/null || die "deploy"
ok "app todo deployed"

# --- static page through the relay (public app, anonymous client)
"${K[@]}" -X PUT "$API/apps/$APP_ID/access" -d '{"mode":"public"}' >/dev/null
for _ in $(seq 60); do "${R[@]}" -o /dev/null "$APP/" 2>/dev/null && break; sleep 0.5; done
body="$("${R[@]}" "$APP/")"
echo "$body" | grep -q "secret todo list" || die "static page: $body"
ok "static page served through the relay to an anonymous client"

if [ "$FUNCTIONS" = yes ]; then
  code="$("${R[@]}" -o "$WORK/fn.json" -w '%{http_code}' "$APP/api/whoami")"
  [ "$code" = 200 ] && jq -e .ok "$WORK/fn.json" >/dev/null || die "function: $code $(cat "$WORK/fn.json")"
  ok "function api/whoami answers through the relay"
else
  echo "skip function check (built without the edge-runtime blob)"
fi

# --- Access: private app redirects anonymous visitors to the control plane sign-in flow.
"${K[@]}" -X PUT "$API/apps/$APP_ID/access" -d '{"mode":"org"}' >/dev/null
loc="$("${R[@]}" -o /dev/null -w '%{redirect_url}' "$APP/notes")"
case "$loc" in
  "$CTL_URL/_hoard/access/authorize?host=todo.acme.hoard.test&state="*) ok "private app redirects anonymous visitors to the Access handshake" ;;
  *) die "access redirect: $loc" ;;
esac

echo "all $pass checks passed"
