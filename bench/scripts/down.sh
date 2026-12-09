#!/usr/bin/env bash
# Stop the local bench. Keeps PostgreSQL's volume unless --purge is given.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
COMPOSE=(docker compose -f "$BENCH/compose.yml")

"$BENCH/scripts/ghoul-ctl.sh" stop || true
"$BENCH/scripts/target.sh" stop all || true

if [ "${1:-}" = "--purge" ]; then
  echo "[bench] removing PostgreSQL volume and runtime data"
  "${COMPOSE[@]}" down -v
  case "$BENCH/data" in
    "$ROOT"/bench/data) rm -rf -- "$BENCH/data" ;;
    *) echo "[bench] refusing to remove unexpected path: $BENCH/data" >&2; exit 1 ;;
  esac
  rm -f -- "$BENCH/bin/jwt.key"
  rm -f -- "$BENCH/targets/juice-shop/data/juiceshop.sqlite" \
    "$BENCH/targets/juice-shop/data/juiceshop.sqlite-wal" \
    "$BENCH/targets/juice-shop/data/juiceshop.sqlite-shm"
else
  "${COMPOSE[@]}" down
fi

echo "[bench] stopped"
