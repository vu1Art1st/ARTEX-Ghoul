#!/usr/bin/env bash
# 前台启动原生 Toshell（崩溃自动退避重启；Ctrl-C 正常退出）。
#
# 工作目录固定为 toshell/：toshell 的 plugins 目录是相对 cwd 解析的，
# 这样用户上传的插件落在 toshell/plugins（可备份、不随版本升级被替换），
# 而 implant/ 模板与 upx 仍由 exe 同级目录（toshell/runtime/）解析。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TS_ROOT="$ROOT/toshell"
BIN="$TS_ROOT/runtime/toserver"
CFG="$TS_ROOT/configs/server.yaml"

[ -x "$BIN" ] || { echo "缺少 $BIN，请先运行 deploy/native/install-toshell.sh" >&2; exit 1; }
[ -s "$CFG" ] || { echo "缺少 $CFG，请先运行 deploy/native/install-toshell.sh" >&2; exit 1; }

mkdir -p "$TS_ROOT"/{data,implants,plugins,logs}
chmod 700 "$TS_ROOT/secrets" "$TS_ROOT/data" 2>/dev/null || true
chmod 600 "$CFG" 2>/dev/null || true

cd "$TS_ROOT"

child=0
stopping=0
forward() {
  stopping=1
  [ "$child" -ne 0 ] && kill -TERM "$child" 2>/dev/null || true
}
trap forward INT TERM

delay=1
while :; do
  "$BIN" -config "$CFG" "$@" &
  child=$!
  # 注意：set -e 下裸 wait 收到 SIGTERM(143) 会直接退出脚本，systemd 会记成 failed。
  code=0
  wait "$child" || code=$?
  if [ "$code" -gt 128 ]; then
    wait "$child" || true
  fi
  child=0
  [ "$stopping" -eq 1 ] && { echo "[toshell] 已停止"; exit 0; }
  if [ "$code" -eq 0 ]; then
    echo "[toshell] 正常退出"
    exit 0
  fi
  echo "[toshell] 异常退出 (code=$code)，${delay}s 后重启" >&2
  sleep "$delay"
  delay=$(( delay * 2 ))
  [ "$delay" -gt 60 ] && delay=60
done
