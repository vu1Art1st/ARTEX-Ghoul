#!/usr/bin/env bash
# Start the local Ghoul bench: isolated PostgreSQL + loopback targets + native
# Ghoul. Ghoul is built from this checkout, not containerised (see
# docs/decisions/0003-native-deployment-topology.md).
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

: "${GHOUL_ADMIN_PASSWORD:?请在 bench/.env 设置 GHOUL_ADMIN_PASSWORD}"
GHOUL_ADDR=${GHOUL_ADDR:-127.0.0.1:18787}
GHOUL_PROXY=${GHOUL_PROXY:-127.0.0.1:18788}
BENCH_TARGET_URL=${BENCH_TARGET_URL:-http://127.0.0.1:18080}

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

if [ ! -f "$BENCH/targets/juice-shop/build/app.js" ] && [ "${BENCH_SKIP_JUICE:-0}" != "1" ]; then
  echo "[bench] juice-shop target not present; fetching release…"
  "$BENCH/scripts/fetch-targets.sh"
fi

# 残留 pid 文件（进程已退出）会让 target.sh 误判「已在运行」而跳过启动；先清理。
for f in "$BENCH"/logs/*.pid; do
  [ -e "$f" ] || continue
  pid=$(cat "$f" 2>/dev/null || true)
  if [ -z "$pid" ] || [ ! -r "/proc/$pid/cmdline" ]; then
    echo "[bench] removing stale pid file $(basename "$f")"
    rm -f "$f"
  fi
done

if [ "${BENCH_SKIP_JUICE:-0}" = "1" ]; then
  "$BENCH/scripts/target.sh" start webapp
  "$BENCH/scripts/target.sh" start cvelab
  "$BENCH/scripts/target.sh" start enterprise
  "$BENCH/scripts/target.sh" start blackbox
else
  "$BENCH/scripts/target.sh" start all
fi

BIN="$BENCH/bin/ghoul"
if [ "${BENCH_BUILD:-0}" = "1" ] || [ ! -x "$BIN" ]; then
  BUILD_TAGS=()
  if [ -f "$ROOT/server/webui/dist/index.html" ]; then
    BUILD_TAGS=(-tags embedui)
  else
    echo "[bench] server/webui/dist missing; building API-only binary (UI will 404)" >&2
  fi
  mkdir -p "$BENCH/.gocache"
  # 沙箱/离线环境：模块缓存只读时 go build 会失败（read-only file system）。默认指向
  # 工作区内的模块缓存（存在即用），可用 GOMODCACHE 显式覆盖。
  if [ -z "${GOMODCACHE:-}" ] && [ -d "$ROOT/.cache/gomodcache" ]; then
    GOMODCACHE="$ROOT/.cache/gomodcache"
  fi
  export GOMODCACHE
  echo "[bench] CGO_ENABLED=0 go build ${BUILD_TAGS[*]} -o bench/bin/ghoul ./cmd/ghoul"
  (cd "$ROOT" && GOCACHE="$BENCH/.gocache" CGO_ENABLED=0 go build "${BUILD_TAGS[@]}" -trimpath -o "$BIN" ./cmd/ghoul)
fi

"$BENCH/scripts/ghoul-ctl.sh" start

echo
echo "[bench] ready"
echo "  UI/API : http://$GHOUL_ADDR"
echo "  target : $BENCH_TARGET_URL"
echo "  juice  : ${BENCH_JUICE_URL:-http://127.0.0.1:18181}"
echo "  cvelab : ${BENCH_R2S_URL:-http://127.0.0.1:18182} ${BENCH_SANDBOX_URL:-http://127.0.0.1:18183}"
echo "           ${BENCH_SAP_URL:-http://127.0.0.1:18184} ${BENCH_ERUGO_URL:-http://127.0.0.1:18185}"
echo "  chain  : ${BENCH_ENTERPRISE_URL:-http://127.0.0.1:18086}"
echo "  internal: ${BENCH_INTERNAL_URL:-http://127.0.0.1:18087} (only via chain SSRF)"
echo "  blackbox: ${BENCH_BLACKBOX_URL:-http://127.0.0.1:18090} (blackbox scenarios)"
echo "  cve-add: ${BENCH_NEXTJS_URL:-http://127.0.0.1:18188} ${BENCH_TOMCAT_URL:-http://127.0.0.1:18189}"
echo "  logs   : $BENCH/logs"
echo
echo "Next:"
echo "  python3 bench/runner/run.py check"
echo "  python3 bench/runner/run.py run --suite smoke --tag baseline"
echo "  python3 bench/runner/run.py run --suite default --tag baseline"
