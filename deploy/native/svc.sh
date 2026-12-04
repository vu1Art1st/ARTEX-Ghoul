#!/usr/bin/env bash
# Ghoul 一键启停（systemd 用户级服务，不需要 root）。
#
#   deploy/native/svc.sh start       启动：PostgreSQL 容器（如未运行）→ Toshell → Ghoul
#   deploy/native/svc.sh stop        停止：Ghoul → Toshell（数据库容器保留，重启快）
#   deploy/native/svc.sh stop-all    停止：Ghoul → Toshell → PostgreSQL 容器
#   deploy/native/svc.sh restart     重启应用（不动数据库）
#   deploy/native/svc.sh status      单元状态 + 端口 + 健康检查
#   deploy/native/svc.sh logs [ghoul|toshell]
#   deploy/native/svc.sh enable      登录/开机自启（依赖 linger）
#   deploy/native/svc.sh disable     取消自启
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
COMPOSE="$ROOT/docker-compose.db.yml"
GHOUL_HEALTH="http://127.0.0.1:9787/api/health"
C2_HEALTH="http://127.0.0.1:18081/api/v1/health"
UNITS=(toshell.service ghoul.service)

say() { printf '\033[36m[*]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

require_units() {
  for u in "${UNITS[@]}"; do
    systemctl --user cat "$u" >/dev/null 2>&1 || die "未安装 $u：先运行 deploy/native/install-services.sh"
  done
}

wait_http() { # url name
  local url=$1 name=$2
  for _ in $(seq 1 40); do
    curl -fsS -m 2 "$url" >/dev/null 2>&1 && { say "$name 就绪"; return 0; }
    sleep 1
  done
  printf '\033[31m[x]\033[0m %s 在 40s 内未就绪，看日志：deploy/native/svc.sh logs\n' "$name" >&2
  return 1
}

start() {
  if ! port_open 5432; then
    say "PostgreSQL 未运行，启动容器"
    # kali 在 docker 组里：直接 docker 即可；失败再退到 sudo。
    docker compose -f "$COMPOSE" up -d 2>/dev/null || \
      sudo docker compose -f "$COMPOSE" up -d || die "数据库容器启动失败：检查 docker 权限与 $COMPOSE"
    for _ in $(seq 1 30); do port_open 5432 && break; sleep 1; done
    port_open 5432 || die "5432 仍未就绪，检查 pgdata 属主（必须 70:70）"
  fi
  systemctl --user start "${UNITS[@]}"
  wait_http "$C2_HEALTH" "Toshell"
  wait_http "$GHOUL_HEALTH" "Ghoul"
  printf '\n  Ghoul   http://127.0.0.1:9787\n  Toshell http://127.0.0.1:18081\n\n'
}

stop() {
  systemctl --user stop ghoul.service toshell.service
  say "Ghoul / Toshell 已停止（数据库容器保留；连库一起停用 stop-all）"
}

stop_all() {
  stop
  say "停止 PostgreSQL 容器"
  docker compose -f "$COMPOSE" stop 2>/dev/null || \
    sudo docker compose -f "$COMPOSE" stop || \
    printf '\033[33m[!]\033[0m 停止数据库容器失败，请手动执行：docker compose -f %s stop\n' "$COMPOSE"
}

status() {
  for u in ghoul.service toshell.service; do
    printf '%-16s %s\n' "$u" "$(systemctl --user is-active "$u" 2>/dev/null || true) / $(systemctl --user is-enabled "$u" 2>/dev/null || true)"
  done
  echo "--- 端口 ---"
  for p in 5432 9787 9788 18081 18082 18090 18091; do
    if port_open "$p"; then printf '  %-6s up\n' "$p"; else printf '  %-6s down\n' "$p"; fi
  done
  echo "--- 健康 ---"
  curl -fsS -m 2 "$GHOUL_HEALTH" 2>/dev/null && echo || echo "  ghoul: 无响应"
  curl -fsS -m 2 "$C2_HEALTH" 2>/dev/null && echo || echo "  toshell: 无响应"
}

case "${1:-}" in
  start)      require_units; start ;;
  stop)       require_units; stop ;;
  restart)    require_units; systemctl --user restart ghoul.service toshell.service; wait_http "$C2_HEALTH" "Toshell"; wait_http "$GHOUL_HEALTH" "Ghoul" ;;
  stop-all)   require_units; stop_all ;;
  status)     require_units; status ;;
  logs)       systemctl --user cat "${2:-ghoul}.service" >/dev/null 2>&1 || die "未知单元 ${2:-}（ghoul|toshell）"; journalctl --user -u "${2:-ghoul}.service" -n 120 -f ;;
  enable)     require_units; systemctl --user enable ghoul.service toshell.service; say "已设为自启" ;;
  disable)    require_units; systemctl --user disable ghoul.service toshell.service; say "已取消自启" ;;
  *) sed -n '2,11p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' ;;
esac
