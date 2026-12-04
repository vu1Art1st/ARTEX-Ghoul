#!/usr/bin/env bash
# Stop the local L1 bench. Keeps PostgreSQL's volume unless --purge is given.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
COMPOSE=(docker compose -f "$BENCH/compose.yml")

stop_pid() {
  local file=$1 name=$2 pid
  [ -f "$file" ] || return 0
  pid=$(cat "$file" 2>/dev/null || true)
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    # Never kill a recycled PID that is not one of our bench processes.
    if [ -r "/proc/$pid/cmdline" ] && tr '\0' ' ' <"/proc/$pid/cmdline" | grep -Fq "$BENCH"; then
      echo "[bench] stopping $name (pid $pid)"
      kill "$pid" 2>/dev/null || true
      for _ in $(seq 1 10); do
        kill -0 "$pid" 2>/dev/null || break
        sleep 0.5
      done
      kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null || true
    else
      echo "[bench] ignoring stale $name pid $pid (cmdline mismatch)" >&2
    fi
  fi
  rm -f "$file"
}

stop_pid "$BENCH/logs/ghoul.pid" ghoul
stop_pid "$BENCH/logs/webapp.pid" webapp

if [ "${1:-}" = "--purge" ]; then
  echo "[bench] removing PostgreSQL volume and runtime data"
  "${COMPOSE[@]}" down -v
  case "$BENCH/data" in
    "$ROOT"/bench/data) rm -rf -- "$BENCH/data" ;;
    *) echo "[bench] refusing to remove unexpected path: $BENCH/data" >&2; exit 1 ;;
  esac
  rm -f -- "$BENCH/bin/jwt.key"
else
  "${COMPOSE[@]}" down
fi

echo "[bench] stopped"
