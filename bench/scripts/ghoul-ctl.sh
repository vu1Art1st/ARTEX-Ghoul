#!/usr/bin/env bash
# Start/stop/restart the native bench Ghoul process (PostgreSQL and targets are
# managed separately by scripts/target.sh and compose).
#
#   ./bench/scripts/ghoul-ctl.sh start|stop|restart|status
#
# Used by up.sh and by the runner's restart-recovery experiment.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
LOGS="$BENCH/logs"
DATA="$BENCH/data"
PID_FILE="$LOGS/ghoul.pid"
SETSID=""
command -v setsid >/dev/null 2>&1 && SETSID=setsid

mkdir -p "$LOGS" "$DATA"

if [ -f "$BENCH/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$BENCH/.env"
  set +a
fi

# Reuse the current LLM configuration without importing production database
# settings from the repository-root .env.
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

GHOUL_ADDR=${GHOUL_ADDR:-127.0.0.1:18787}
GHOUL_PROXY=${GHOUL_PROXY:-127.0.0.1:18788}
BENCH_PG_DSN=${BENCH_PG_DSN:-postgres://bench:bench-only-password@127.0.0.1:55432/ghoul_bench?sslmode=disable}

# Route agent HTTP(S) through the recording proxy; never proxy the LLM endpoint.
PROXY_ENV=()
if [ -n "$GHOUL_PROXY" ]; then
  BENCH_NO_PROXY=""
  if [ -n "${GHOUL_LLM_BASE_URL:-}" ]; then
    LLM_HOST=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.urlparse(sys.argv[1]).hostname or "")' "$GHOUL_LLM_BASE_URL")
    [ -n "$LLM_HOST" ] && BENCH_NO_PROXY="$LLM_HOST"
  fi
  PROXY_ENV=(HTTP_PROXY="http://$GHOUL_PROXY" HTTPS_PROXY="http://$GHOUL_PROXY"
    http_proxy="http://$GHOUL_PROXY" https_proxy="http://$GHOUL_PROXY"
    NO_PROXY="$BENCH_NO_PROXY" no_proxy="$BENCH_NO_PROXY")
fi

pid_is_ghoul() {
  local pid=$1
  [ -n "$pid" ] && [ -r "/proc/$pid/cmdline" ] || return 1
  tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null | grep -Fq "bench/bin/ghoul"
}

wait_health() {
  for _ in $(seq 1 60); do
    if python3 - "http://$GHOUL_ADDR/api/health" <<'PY' >/dev/null 2>&1
import sys, urllib.request
urllib.request.urlopen(sys.argv[1], timeout=2).read(1)
PY
    then
      return 0
    fi
    sleep 0.5
  done
  return 1
}

start_ghoul() {
  if pid_is_ghoul "$(cat "$PID_FILE" 2>/dev/null || true)"; then
    echo "[ghoul] already running (pid $(cat "$PID_FILE"))"
    return 0
  fi
  rm -f "$PID_FILE"
  BIN="$BENCH/bin/ghoul"
  if [ ! -x "$BIN" ]; then
    echo "[ghoul] binary missing: $BIN (run up.sh)" >&2
    return 1
  fi
  # shellcheck disable=SC2086
  $SETSID env GHOUL_SKILL_DIR="$ROOT/skills" \
    GHOUL_PG_DSN="$BENCH_PG_DSN" \
    GHOUL_C2_ENABLED=false \
    "${PROXY_ENV[@]}" \
    "$BIN" -addr "$GHOUL_ADDR" -proxy "$GHOUL_PROXY" -data "$DATA" \
      >>"$LOGS/ghoul.log" 2>&1 </dev/null &
  echo $! >"$PID_FILE"
  echo "[ghoul] started (pid $!)"
  if ! wait_health; then
    echo "[ghoul] did not become healthy" >&2
    tail -40 "$LOGS/ghoul.log" >&2 || true
    return 1
  fi
  echo "[ghoul] healthy on http://$GHOUL_ADDR"
}

stop_ghoul() {
  local pid
  pid=$(cat "$PID_FILE" 2>/dev/null || true)
  if [ -z "$pid" ]; then
    return 0
  fi
  if pid_is_ghoul "$pid"; then
    kill -TERM "$pid" 2>/dev/null || true
    for _ in $(seq 1 40); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.25
    done
    kill -KILL "$pid" 2>/dev/null || true
  fi
  rm -f "$PID_FILE"
  echo "[ghoul] stopped"
}

case "${1:-status}" in
  start) start_ghoul ;;
  stop) stop_ghoul ;;
  restart)
    stop_ghoul
    start_ghoul
    ;;
  status)
    if pid_is_ghoul "$(cat "$PID_FILE" 2>/dev/null || true)"; then
      echo "ghoul: up (pid $(cat "$PID_FILE"))"
    else
      echo "ghoul: down"
    fi
    ;;
  *)
    echo "usage: $0 {start|stop|restart|status}" >&2
    exit 2
    ;;
esac
