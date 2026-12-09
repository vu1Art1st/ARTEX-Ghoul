#!/usr/bin/env bash
# 一键更新 Ghoul：拉取代码 → 重建（内嵌前端）→ 原子替换二进制 → 重启 → 健康检查 → 失败自动回滚。
#
#   deploy/native/update-ghoul.sh            拉取 origin 更新并重建重启（默认）
#   deploy/native/update-ghoul.sh --no-pull  不拉代码，只用当前工作区重建（自改代码/离线）
#   deploy/native/update-ghoul.sh --backup   更新前先 pg_dump 一份到 migration-backups/
#   deploy/native/update-ghoul.sh --dry-run  只显示将要拉取的提交与计划，不做改动
#   deploy/native/update-ghoul.sh --force    版本相同也强制重建
#
# 数据库 schema 由新二进制启动时幂等升级；回滚只需换回 ghoul.prev（新增表对旧版无影响）。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

BIN="$ROOT/ghoul"
NEW="$ROOT/.ghoul.new"
PREV="$ROOT/ghoul.prev"
VER_FILE="$ROOT/ghoul.version"
COMPOSE="$ROOT/docker-compose.db.yml"
GHOUL_HEALTH="http://127.0.0.1:9787/api/health"

PULL=1 BACKUP=0 DRY=0 FORCE=0
for arg in "$@"; do
  case "$arg" in
    --no-pull) PULL=0 ;;
    --backup)  BACKUP=1 ;;
    --dry-run) DRY=1 ;;
    --force)   FORCE=1 ;;
    -h|--help) sed -n '2,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "未知参数：$arg（--help 查看用法）" >&2; exit 2 ;;
  esac
done

say()  { printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok()   { printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

health_version() {
  curl -fsS -m 2 "$GHOUL_HEALTH" 2>/dev/null | python3 -c 'import json,sys;print(json.load(sys.stdin).get("version",""))' 2>/dev/null || true
}

wait_healthy() { # 期望版本（空=只要求 ok）
  local want=${1:-} i v
  for i in $(seq 1 45); do
    v=$(health_version)
    if [ -n "$v" ] && { [ -z "$want" ] || [ "$v" = "$want" ]; }; then return 0; fi
    sleep 1
  done
  return 1
}

# ---------- 1. 代码 ----------
OLD_VER=$(health_version || true)
CUR_HEAD=$(git rev-parse --short HEAD)
[ -n "$OLD_VER" ] || OLD_VER="unknown(未运行)"

if [ "$PULL" = 1 ]; then
  # 未跟踪文件（本脚本、ghoul.prev 等）不影响拉取；已跟踪文件有改动时先提示，
  # 仍尝试 --ff-only（git 只在更新会覆盖这些文件时才拒绝，不会破坏本地改动）。
  dirty=$(git status --porcelain | grep -v '^??' || true)
  if [ -n "$dirty" ]; then warn "工作区有未提交改动（若与上游冲突 git 会拒绝拉取）："; printf '%s\n' "$dirty" >&2; fi
  git rev-parse --abbrev-ref '@{u}' >/dev/null 2>&1 || die "当前分支没有 upstream，无法拉取"
  say "检查远端更新"
  git fetch --quiet origin
  behind=$(git rev-list --count 'HEAD..@{u}')
  ahead=$(git rev-list --count '@{u}..HEAD')
  if [ "$ahead" -gt 0 ] && [ "$behind" -gt 0 ]; then
    die "本地与远端已分叉（ahead=$ahead behind=$behind），请先手动 rebase/merge"
  fi
  if [ "$behind" -gt 0 ]; then
    say "将拉取 $behind 个提交："
    git log --oneline "HEAD..@{u}" | sed 's/^/    /'
    if [ "$DRY" = 1 ]; then ok "dry-run：到此为止"; exit 0; fi
    git pull --ff-only --quiet || die "拉取失败：本地改动与更新冲突，先 commit/stash（或用 --no-pull 只重建）"
    ok "已更新到 $(git rev-parse --short HEAD)"
  else
    say "代码已是最新（$CUR_HEAD）"
    [ "$DRY" = 1 ] && { ok "dry-run：没有可拉取的提交"; exit 0; }
  fi
else
  [ "$DRY" = 1 ] && { ok "dry-run：--no-pull 模式将直接重建当前代码"; exit 0; }
fi

NEW_VER=$(git describe --tags --always 2>/dev/null || git rev-parse --short HEAD)
NEW_VER=${NEW_VER#v}

if [ "$FORCE" = 0 ] && [ "$OLD_VER" = "$NEW_VER" ] && [ -f "$BIN" ]; then
  ok "已在运行最新版本 $NEW_VER，无需重建（--force 可强制重建）"
  exit 0
fi

# ---------- 2. 备份 ----------
if [ "$BACKUP" = 1 ]; then
  ts=$(date +%Y%m%d-%H%M%S)
  out="$ROOT/migration-backups/update-$ts.dump"
  say "备份数据库 → $out"
  docker compose -f "$COMPOSE" exec -T postgres \
    pg_dump -U ghoul -d ghoul -Fc -Z6 > "$out" || die "数据库备份失败，已中止"
  ok "备份完成（$(du -h "$out" | cut -f1)）"
fi

# ---------- 3. 构建 ----------
say "构建 $NEW_VER（内嵌前端，可能需要 1–3 分钟）"
rm -f "$NEW"
if ! GHOUL_OUTPUT="$NEW" GHOUL_BUILD_VERSION="$NEW_VER" ./build.sh; then
  rm -f "$NEW"
  die "构建失败，现有二进制未改动"
fi
[ -s "$NEW" ] || die "构建产物为空"

# ---------- 4. 替换 + 重启 ----------
cp -p "$BIN" "$PREV" 2>/dev/null || true
say "停止 Ghoul"
systemctl --user stop ghoul.service
mv -f "$NEW" "$BIN"
chmod 0755 "$BIN"
printf '%s\n' "$NEW_VER" > "$VER_FILE"
say "启动 Ghoul"
if ./deploy/native/svc.sh start >/tmp/ghoul-update-start.log 2>&1 && wait_healthy "$NEW_VER"; then
  ok "更新完成：$OLD_VER → $NEW_VER（head $(git rev-parse --short HEAD)）"
  printf '\n  Ghoul   http://127.0.0.1:9787\n\n'
  echo "  如需回滚：cp $PREV $BIN && deploy/native/svc.sh restart"
  exit 0
fi

# ---------- 5. 回滚 ----------
warn "新版本未在 45s 内就绪，回滚到上一版"
tail -20 /tmp/ghoul-update-start.log >&2 || true
systemctl --user stop ghoul.service
if [ -f "$PREV" ]; then
  cp -p "$PREV" "$BIN"
  systemctl --user start ghoul.service
  wait_healthy "" && warn "已回滚并恢复服务（版本 $(health_version)）" || warn "回滚后仍未就绪，请查 journalctl --user -u ghoul -n 100"
else
  warn "没有 ghoul.prev，无法自动回滚"
fi
exit 1
