#!/usr/bin/env bash
# 把 Ghoul / Toshell 注册成 systemd 用户级服务（不需要 root）。
#
#   deploy/native/install-services.sh            安装 + reload（不启用）
#   deploy/native/install-services.sh --enable   安装并设为登录/开机自启
#
# 之后用 deploy/native/svc.sh {start|stop|restart|status|logs} 日常操作。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
DEST="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
ENABLE=0
[ "${1:-}" = "--enable" ] && ENABLE=1

mkdir -p "$DEST"
install -m 0644 "$ROOT/deploy/native/systemd/ghoul.service"  "$DEST/ghoul.service"
install -m 0644 "$ROOT/deploy/native/systemd/toshell.service" "$DEST/toshell.service"
systemctl --user daemon-reload

echo "[+] 已安装到 $DEST"
systemctl --user list-unit-files --no-pager | grep -E '^(ghoul|toshell)\.service' || true

if [ "$ENABLE" = 1 ]; then
  systemctl --user enable ghoul.service toshell.service
  echo "[+] 已启用自启（linger=$(loginctl show-user "$USER" 2>/dev/null | grep -c 'Linger=yes' || true)）"
else
  echo "[i] 未启用自启；需要开机/登录后自动运行：$0 --enable"
fi
