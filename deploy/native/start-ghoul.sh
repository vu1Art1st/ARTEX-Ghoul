#!/usr/bin/env bash
# 前台启动原生 Ghoul：加载 .env → 派生 GHOUL_PG_DSN 与 C2 环境 → 交给 start.sh 看护。
#
# 端口（刻意避开 ARTEX 的 8787/8788 与 CyberStrikeAI 的 8080/8081）：
#   9787  UI/API      可覆盖：GHOUL_ADDR
#   9788  录制代理     可覆盖：GHOUL_PROXY（置空可关闭录制）
#
# 前置：docker compose -f docker-compose.db.yml up -d（PG16，127.0.0.1:5432）
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

ADDR=${GHOUL_ADDR:-127.0.0.1:9787}
PROXY=${GHOUL_PROXY:-127.0.0.1:9788}

if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a
fi

: "${POSTGRES_USER:?.env 缺少 POSTGRES_USER}"
: "${POSTGRES_PASSWORD:?.env 缺少 POSTGRES_PASSWORD}"
: "${POSTGRES_DB:?.env 缺少 POSTGRES_DB}"

# 开机时数据库容器可能还在初始化：最多等 45s，避免 systemd 因"连不上库"反复重启。
if ! (exec 3<>/dev/tcp/127.0.0.1/5432) 2>/dev/null; then
  echo "[ghoul] 等待 PostgreSQL 127.0.0.1:5432 就绪（最多 45s）…"
  ready=0
  for _ in $(seq 1 45); do
    if (exec 3<>/dev/tcp/127.0.0.1/5432) 2>/dev/null; then ready=1; break; fi
    sleep 1
  done
  if [ "$ready" = 0 ]; then
    echo "[ghoul] 5432 未监听：请先执行 docker compose -f docker-compose.db.yml up -d" >&2
    exit 1
  fi
fi

if [ -z "${GHOUL_PG_DSN:-}" ]; then
  GHOUL_PG_DSN=$(python3 - "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$POSTGRES_DB" <<'PY'
import sys, urllib.parse
user, password, db = sys.argv[1:4]
print("postgres://%s:%s@127.0.0.1:5432/%s?sslmode=disable" % (
    urllib.parse.quote(user, safe=""),
    urllib.parse.quote(password, safe=""),
    urllib.parse.quote(db, safe=""),
))
PY
)
fi
export GHOUL_PG_DSN

TOSHELL_DIR="$ROOT/toshell"
export GHOUL_C2_ENABLED=${GHOUL_C2_ENABLED:-true}
export GHOUL_C2_PROVIDER=${GHOUL_C2_PROVIDER:-toshell}
export GHOUL_C2_BASE_URL=${GHOUL_C2_BASE_URL:-http://127.0.0.1:18081}
export GHOUL_C2_CONSOLE_URL=${GHOUL_C2_CONSOLE_URL:-http://127.0.0.1:18081}
export GHOUL_C2_API_KEY_REF=${GHOUL_C2_API_KEY_REF:-file:$TOSHELL_DIR/secrets/toshell_api_key}
export GHOUL_C2_ALLOWED_HOSTS=${GHOUL_C2_ALLOWED_HOSTS:-127.0.0.1,localhost}
export GHOUL_C2_ALLOW_INSECURE_HTTP=${GHOUL_C2_ALLOW_INSECURE_HTTP:-true}
export GHOUL_C2_ALLOW_CONFIRM=${GHOUL_C2_ALLOW_CONFIRM:-false}
export GHOUL_C2_ALLOW_DANGER=${GHOUL_C2_ALLOW_DANGER:-false}
export GHOUL_C2_ALLOW_TUNNEL=${GHOUL_C2_ALLOW_TUNNEL:-false}
export GHOUL_C2_MCP_URL=${GHOUL_C2_MCP_URL:-http://127.0.0.1:18082/mcp}
export GHOUL_C2_MCP_TOKEN_REF=${GHOUL_C2_MCP_TOKEN_REF:-file:$TOSHELL_DIR/secrets/toshell_mcp_token}
export TOSHELL_VERSION=${TOSHELL_VERSION:-v1.4.3}
export TOSHELL_COMMIT=${TOSHELL_COMMIT:-8bf4643c1affbe109993123475422f6d26897903}

exec ./start.sh -addr "$ADDR" -proxy "$PROXY" "$@"
