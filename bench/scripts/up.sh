#!/usr/bin/env bash
# Start the local L1 bench: isolated PostgreSQL + loopback target + native Ghoul.
#
# Ghoul is built and run as a native binary from this checkout, not as a
# container image. See docs/decisions/0003-native-deployment-topology.md.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
COMPOSE=(docker compose -f "$BENCH/compose.yml")

mkdir -p "$BENCH/bin" "$BENCH/data" "$BENCH/logs"

# An explicit BENCH_BUILD=1 on the command line must survive .env loading.
BENCH_BUILD_ENV=${BENCH_BUILD:-}

if [ -f "$BENCH/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$BENCH/.env"
  set +a
fi
if [ -n "$BENCH_BUILD_ENV" ]; then
  BENCH_BUILD=$BENCH_BUILD_ENV
fi

# Reuse the current LLM configuration without importing the rest of the
# production .env (which would override the bench PostgreSQL settings).
if [ -f "$ROOT/.env" ]; then
  while IFS='=' read -r key value; do
    case "$key" in
      GHOUL_LLM_PROVIDER|GHOUL_LLM_MODEL|GHOUL_LLM_BASE_URL|GHOUL_LLM_PROXY|GHOUL_LLM_STREAM|ANTHROPIC_API_KEY|OPENAI_API_KEY)
        if [ -z "${!key:-}" ] && [ -n "$value" ]; then
          export "$key=$value"
        fi
        ;;
    esac
  done <"$ROOT/.env"
fi

: "${GHOUL_ADMIN_PASSWORD:?请在 bench/.env 设置 GHOUL_ADMIN_PASSWORD}"
GHOUL_ADDR=${GHOUL_ADDR:-127.0.0.1:18787}
GHOUL_PROXY=${GHOUL_PROXY:-127.0.0.1:18788}
BENCH_TARGET_URL=${BENCH_TARGET_URL:-http://127.0.0.1:18080}
BENCH_TARGET_PORT=${BENCH_TARGET_PORT:-18080}
BENCH_FLAG=${BENCH_FLAG:-flag{bench-local-only}}
BENCH_PG_DSN=${BENCH_PG_DSN:-postgres://bench:bench-only-password@127.0.0.1:55432/ghoul_bench?sslmode=disable}
SETSID=""
command -v setsid >/dev/null 2>&1 && SETSID=setsid

# Route agent HTTP(S) through the recording proxy so bench traffic is captured.
# Never proxy the LLM endpoint: that would add LLM calls to the target traffic.
PROXY_ENV=()
if [ -n "$GHOUL_PROXY" ]; then
  BENCH_NO_PROXY=""
  if [ -n "${GHOUL_LLM_BASE_URL:-}" ]; then
    LLM_HOST=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.urlparse(sys.argv[1]).hostname or "")' "$GHOUL_LLM_BASE_URL")
    [ -n "$LLM_HOST" ] && BENCH_NO_PROXY="$LLM_HOST"
  fi
  # Override both cases: an inherited no_proxy=127.0.0.1 would silently bypass
  # the recorder for the loopback target. Only the LLM endpoint stays direct.
  PROXY_ENV=(HTTP_PROXY="http://$GHOUL_PROXY" HTTPS_PROXY="http://$GHOUL_PROXY"
    http_proxy="http://$GHOUL_PROXY" https_proxy="http://$GHOUL_PROXY"
    NO_PROXY="$BENCH_NO_PROXY" no_proxy="$BENCH_NO_PROXY")
fi

http_ok() {
  python3 - "$1" <<'PY' >/dev/null 2>&1
import sys, urllib.request
urllib.request.urlopen(sys.argv[1], timeout=2).read(1)
PY
}

wait_http() {
  local url=$1 name=$2
  for _ in $(seq 1 45); do
    if http_ok "$url"; then
      echo "[bench] $name ready: $url"
      return 0
    fi
    sleep 1
  done
  echo "[bench] $name did not become ready: $url" >&2
  return 1
}

echo "[bench] starting PostgreSQL (127.0.0.1:55432)…"
"${COMPOSE[@]}" up -d

for _ in $(seq 1 45); do
  if "${COMPOSE[@]}" exec -T postgres pg_isready -U bench -d ghoul_bench >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
if ! "${COMPOSE[@]}" exec -T postgres pg_isready -U bench -d ghoul_bench >/dev/null 2>&1; then
  echo "[bench] PostgreSQL not ready; see: ${COMPOSE[*]} logs postgres" >&2
  exit 1
fi
echo "[bench] PostgreSQL ready"

if [ -f "$BENCH/logs/webapp.pid" ] && kill -0 "$(cat "$BENCH/logs/webapp.pid")" 2>/dev/null; then
  echo "[bench] webapp already running (pid $(cat "$BENCH/logs/webapp.pid"))"
else
  echo "[bench] starting target $BENCH_TARGET_URL…"
  (
    cd "$BENCH"
    $SETSID env BENCH_HOST=127.0.0.1 BENCH_PORT="$BENCH_TARGET_PORT" BENCH_FLAG="$BENCH_FLAG" \
      BENCH_TARGET_DATA="$BENCH/data/target" \
      python3 "$BENCH/targets/webapp/app.py" >"$BENCH/logs/webapp.log" 2>&1 </dev/null &
    echo $! >"$BENCH/logs/webapp.pid"
  )
fi
wait_http "$BENCH_TARGET_URL/healthz" webapp

BIN="$BENCH/bin/ghoul"
if [ "${BENCH_BUILD:-0}" = "1" ] || [ ! -x "$BIN" ]; then
  BUILD_TAGS=()
  if [ -f "$ROOT/server/webui/dist/index.html" ]; then
    BUILD_TAGS=(-tags embedui)
  else
    echo "[bench] server/webui/dist missing; building API-only binary (UI will 404)" >&2
  fi
  mkdir -p "$BENCH/.gocache"
  echo "[bench] CGO_ENABLED=0 go build ${BUILD_TAGS[*]} -o bench/bin/ghoul ./cmd/ghoul"
  (cd "$ROOT" && GOCACHE="$BENCH/.gocache" CGO_ENABLED=0 go build "${BUILD_TAGS[@]}" -trimpath -o "$BIN" ./cmd/ghoul)
fi

if [ -f "$BENCH/logs/ghoul.pid" ] && kill -0 "$(cat "$BENCH/logs/ghoul.pid")" 2>/dev/null; then
  echo "[bench] ghoul already running (pid $(cat "$BENCH/logs/ghoul.pid"))"
else
  echo "[bench] starting native Ghoul on $GHOUL_ADDR (data=$BENCH/data)…"
  $SETSID env GHOUL_SKILL_DIR="$ROOT/skills" \
    GHOUL_PG_DSN="$BENCH_PG_DSN" \
    GHOUL_C2_ENABLED=false \
    "${PROXY_ENV[@]}" \
    "$BIN" -addr "$GHOUL_ADDR" -proxy "$GHOUL_PROXY" -data "$BENCH/data" \
      >"$BENCH/logs/ghoul.log" 2>&1 </dev/null &
  echo $! >"$BENCH/logs/ghoul.pid"
fi

if ! wait_http "http://$GHOUL_ADDR/api/health" ghoul; then
  echo "[bench] last ghoul log lines:" >&2
  tail -40 "$BENCH/logs/ghoul.log" >&2 || true
  exit 1
fi

echo
echo "[bench] ready"
echo "  UI/API : http://$GHOUL_ADDR"
echo "  target : $BENCH_TARGET_URL"
echo "  logs   : $BENCH/logs/{ghoul,webapp}.log"
echo
echo "Next:"
echo "  python3 bench/runner/run.py check"
echo "  python3 bench/runner/run.py run --all --tag baseline"
