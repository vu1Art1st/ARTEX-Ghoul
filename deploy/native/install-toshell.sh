#!/usr/bin/env bash
# 安装/升级原生 Toshell（默认 v1.4.3，官方 release 二进制，SHA-256 校验）。
#
# 做的事：
#   1) 下载并校验 release 资产
#   2) 解包到 toshell/.cache/extract，再原子替换 toshell/runtime（保留上一份为 runtime.prev）
#   3) 首次生成 toshell/secrets/*（已存在则跳过，--force-secrets 才重生成）
#   4) 首次渲染 toshell/configs/server.yaml（已存在则跳过，--force-config 才重渲染）
#
# 用法：
#   deploy/native/install-toshell.sh [--force-config] [--force-secrets]
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TS_ROOT="$ROOT/toshell"
VERSION=${TOSHELL_VERSION:-v1.4.3}

case "$(uname -m)" in
  x86_64)  ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "不支持的架构：$(uname -m)（仅内置 amd64 校验值，可用 TOSHELL_SHA256 覆盖）" >&2; exit 1 ;;
esac

# 官方 release 的 SHA-256（与 GitHub API 的 asset digest、release checksums.txt 双源一致）
declare -A SHA256=(
  [amd64]=b621a92987473d6806ae643df33da232dbee4e266a2c622a41f68a1f5cc26a1e
  [arm64]=""
)
SHA=${TOSHELL_SHA256:-${SHA256[$ARCH]:-}}
if [ -z "$SHA" ]; then
  echo "缺少 ${ARCH} 的校验值；请设置 TOSHELL_SHA256=<官方 checksums.txt 中的值>" >&2
  exit 1
fi

FORCE_CONFIG=0
FORCE_SECRETS=0
for arg in "$@"; do
  case "$arg" in
    --force-config) FORCE_CONFIG=1 ;;
    --force-secrets) FORCE_SECRETS=1 ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

ASSET="toshell-server-linux-${ARCH}.zip"
CACHE="$TS_ROOT/.cache"
BASE=${TOSHELL_RELEASE_BASE:-https://github.com/iQingshan/Toshell/releases/download}

mkdir -p "$CACHE" "$TS_ROOT"/{configs,secrets,data,implants,plugins,logs}

if [ ! -s "$CACHE/$ASSET" ]; then
  echo "[*] 下载 $VERSION/$ASSET"
  curl -fSL --retry 3 --connect-timeout 20 -o "$CACHE/$ASSET.part" "$BASE/$VERSION/$ASSET"
  mv "$CACHE/$ASSET.part" "$CACHE/$ASSET"
fi
echo "[*] 校验 SHA-256"
printf '%s  %s\n' "$SHA" "$CACHE/$ASSET" | sha256sum -c -

echo "[*] 解包"
rm -rf "$CACHE/extract"
mkdir -p "$CACHE/extract"
unzip -q -o "$CACHE/$ASSET" -d "$CACHE/extract"
if [ ! -x "$CACHE/extract/toserver" ]; then
  [ -f "$CACHE/extract/toserver" ] || { echo "release 里没有 toserver" >&2; exit 1; }
  chmod +x "$CACHE/extract/toserver"
fi

echo "[*] 生成 secret（已存在则保留）"
umask 077
gen_secret() {
  local name=$1 path="$TS_ROOT/secrets/$1"
  if [ "$FORCE_SECRETS" = 1 ] || [ ! -s "$path" ]; then
    head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$path"
  fi
  chmod 600 "$path"
  printf '    %-28s %s\n' "$name" "$(wc -c < "$path") bytes"
}
gen_secret toshell_api_key
gen_secret toshell_mcp_token
gen_secret toshell_admin_password

if [ "$FORCE_CONFIG" = 1 ] || [ ! -s "$TS_ROOT/configs/server.yaml" ]; then
  echo "[*] 渲染 toshell/configs/server.yaml"
  TOSHELL_ROOT="$TS_ROOT" \
  TOSHELL_API_KEY="$(cat "$TS_ROOT/secrets/toshell_api_key")" \
  TOSHELL_MCP_TOKEN="$(cat "$TS_ROOT/secrets/toshell_mcp_token")" \
  TOSHELL_ADMIN_PASSWORD="$(cat "$TS_ROOT/secrets/toshell_admin_password")" \
  TOSHELL_ADMIN_USERNAME="${TOSHELL_ADMIN_USERNAME:-admin}" \
  TOSHELL_PUBLIC_HOST="${TOSHELL_PUBLIC_HOST:-127.0.0.1}" \
  TOSHELL_LISTENER_HOST="${TOSHELL_LISTENER_HOST:-127.0.0.1}" \
  TOSHELL_LISTENER_PORT="${TOSHELL_LISTENER_PORT:-18090}" \
  TOSHELL_PAYLOAD_PORT="${TOSHELL_PAYLOAD_PORT:-18091}" \
  TOSHELL_API_HOST="${TOSHELL_API_HOST:-127.0.0.1}" \
  TOSHELL_API_PORT="${TOSHELL_API_PORT:-18081}" \
  TOSHELL_MCP_BIND="${TOSHELL_MCP_BIND:-127.0.0.1:18082}" \
  python3 - "$ROOT/deploy/native/toshell.server.yaml.template" "$TS_ROOT/configs/server.yaml" <<'PY'
import os, string, sys, pathlib
tpl, out = sys.argv[1], sys.argv[2]
text = pathlib.Path(tpl).read_text(encoding="utf-8")
rendered = string.Template(text).substitute(os.environ)
tmp = out + ".tmp"
pathlib.Path(tmp).write_text(rendered, encoding="utf-8")
os.chmod(tmp, 0o600)
os.replace(tmp, out)
PY
  chmod 600 "$TS_ROOT/configs/server.yaml"
else
  echo "[*] 已存在 toshell/configs/server.yaml，保留（--force-config 可重渲染）"
fi

echo "[*] 原子替换 toshell/runtime"
rm -rf "$TS_ROOT/runtime.prev"
if [ -d "$TS_ROOT/runtime" ]; then
  mv "$TS_ROOT/runtime" "$TS_ROOT/runtime.prev"
fi
mv "$CACHE/extract" "$TS_ROOT/runtime"
chmod +x "$TS_ROOT/runtime/toserver"

echo "[*] 版本：$("$TS_ROOT/runtime/toserver" -version 2>&1 | head -3 | tr '\n' ' ')"
echo "[+] 完成。启动：deploy/native/start-toshell.sh"
