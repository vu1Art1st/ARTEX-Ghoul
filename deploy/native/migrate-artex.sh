#!/usr/bin/env bash
# ARTEX → Ghoul 数据迁移（幂等、带门禁、可复跑）。
#
#   deploy/native/migrate-artex.sh db      逻辑备份 + 恢复到 ghoul-db 容器
#   deploy/native/migrate-artex.sh files   文件面 rsync（root）+ 属主统一为 kali:kali
#   deploy/native/migrate-artex.sh verify  源/目标行数与文件数对账
#
# 说明：
#   * db 段只启动源库的 postgres 服务，不启动 ARTEX 应用；结束后把源库停掉。
#   * dump 用容器内 PG16 的 pg_dump（宿主 psql 18 只用于查询）。
#   * files 段以 root 运行是必需的：源 data 里 5.7 万个文件属主是 nobody、
#     其中数百个 0600，kali 身份读不到。--numeric-ids 保留原权限，最后统一 chown。
#   * 不带 --delete：目标目录里 Ghoul 自带的 skills 不会被源目录抹掉。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SRC=${ARTEX_SRC:-$ROOT/../ARTEX}
BACKUP_DIR="$ROOT/migration-backups"
TARGET_COMPOSE="$ROOT/docker-compose.db.yml"
SOURCE_COMPOSE="$SRC/docker-compose.yml"

SOURCE_USER=${ARTEX_PG_USER:-artex}
SOURCE_DB=${ARTEX_PG_DB:-artex}
TARGET_USER=${POSTGRES_USER:-ghoul}
TARGET_DB=${POSTGRES_DB:-ghoul}

CORE_TABLES="tasks conversations activity conversation_activities exploration_nodes exploration_edges assets findings finding_retests finding_traffic_bindings traffic_evidence_snapshots llm_usage tool_usage server_logs settings agent_prompts tools agents llm_profiles"

log() { printf '\033[36m[*]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

psql_src() { docker compose -f "$SOURCE_COMPOSE" exec -T postgres psql -U "$SOURCE_USER" -d "$SOURCE_DB" -X -qAt "$@"; }
psql_dst() { docker compose -f "$TARGET_COMPOSE" exec -T postgres psql -U "$TARGET_USER" -d "$TARGET_DB" -X -qAt "$@"; }

counts_sql() {
  local first=1 sql=""
  for t in $CORE_TABLES; do
    [ "$first" = 1 ] && first=0 || sql+=" UNION ALL "
    sql+="SELECT '$t', count(*) FROM $t"
  done
  printf '%s' "$sql"
}

cmd_db() {
  mkdir -p "$BACKUP_DIR"
  TS=${TS:-$(date +%Y%m%d-%H%M%S)}

  log "启动源库（只起 postgres）"
  docker compose -f "$SOURCE_COMPOSE" up -d postgres >/dev/null
  for _ in $(seq 1 30); do
    docker compose -f "$SOURCE_COMPOSE" exec -T postgres pg_isready -U "$SOURCE_USER" -d "$SOURCE_DB" >/dev/null 2>&1 && break
    sleep 2
  done

  log "门禁 A：源库非空"
  local n_tasks n_activity
  n_tasks=$(psql_src -c "select count(*) from tasks")
  n_activity=$(psql_src -c "select count(*) from activity")
  [ "${n_tasks:-0}" -gt 0 ] || die "源库 tasks 为 0，拒绝把空库当成'迁移完成'"
  log "  tasks=$n_tasks activity=$n_activity"
  psql_src -c "$(counts_sql)" > "$BACKUP_DIR/source-counts-$TS.txt"
  psql_src -c "select key||','||length(value) from settings order by key" >> "$BACKUP_DIR/source-counts-$TS.txt"

  log "导出（容器内 pg_dump 16，-Fc -Z6）"
  docker compose -f "$SOURCE_COMPOSE" exec -T postgres \
    pg_dump -U "$SOURCE_USER" -d "$SOURCE_DB" -Fc -Z6 --no-owner --no-privileges \
    > "$BACKUP_DIR/artex-$TS.dump"
  sha256sum "$BACKUP_DIR/artex-$TS.dump" | tee "$BACKUP_DIR/artex-$TS.dump.sha256"

  log "门禁 B：目标库为空"
  local dst_tables
  dst_tables=$(psql_dst -c "select count(*) from pg_tables where schemaname='public'")
  if [ "${dst_tables:-0}" -ne 0 ]; then
    local dst_tasks
    dst_tasks=$(psql_dst -c "select count(*) from tasks" 2>/dev/null || echo 0)
    [ "${dst_tasks:-0}" -eq 0 ] || die "目标库已有 $dst_tasks 条 tasks，拒绝覆盖（如需重来：docker compose -f docker-compose.db.yml down -v）"
  fi

  log "恢复（--single-transaction：失败即整体回滚）"
  docker compose -f "$TARGET_COMPOSE" exec -T postgres \
    pg_restore -U "$TARGET_USER" -d "$TARGET_DB" --no-owner --no-privileges \
    --exit-on-error --single-transaction < "$BACKUP_DIR/artex-$TS.dump"

  log "行数对账"
  psql_dst -c "$(counts_sql)" > "$BACKUP_DIR/target-counts-$TS.txt"
  diff -u "$BACKUP_DIR/source-counts-$TS.txt" "$BACKUP_DIR/target-counts-$TS.txt" \
    && log "行数一致" || die "行数不一致（见上方 diff）"

  log "停源库（卷 artex_pgdata 原样保留）"
  docker compose -f "$SOURCE_COMPOSE" stop postgres >/dev/null
  log "完成：$BACKUP_DIR/artex-$TS.dump"
}

cmd_files() {
  [ -d "$SRC/data" ] || die "找不到源目录 $SRC/data"
  log "预检：目标 data 现有内容"
  du -sh "$ROOT/data" 2>/dev/null || true
  psql_dst -c "select count(*) from tasks" >/dev/null 2>&1 || true

  log "复制 data（root rsync，保留权限/属主/时间/xattr）"
  rsync -aHAX --numeric-ids --stats \
    --exclude '.delete-staging/' --exclude 'traffic/_delete_staging/' \
    --exclude '__pycache__/' --exclude 'core.*' \
    "$SRC/data/" "$ROOT/data/"

  log "合并 skills（不带 --delete，保留 Ghoul 内置技能）"
  rsync -aHAX --numeric-ids --stats "$SRC/skills/" "$ROOT/skills/"

  log "属主统一为 kali:kali（原生进程以 kali 运行，否则 0600 nobody 文件读不到）"
  chown -R kali:kali "$ROOT/data" "$ROOT/skills"

  log "文件数"
  for d in data/tasks data/sessions data/transcripts data/traffic data/noa skills; do
    printf '    %-18s %s\n' "$d" "$(find "$ROOT/$d" -type f 2>/dev/null | wc -l)"
  done
}

cmd_verify() {
  TS=${TS:-$(ls -1t "$BACKUP_DIR"/source-counts-*.txt 2>/dev/null | head -1 | sed 's/.*source-counts-//; s/\.txt$//')}
  [ -n "$TS" ] || die "找不到基线文件，先跑 db 段"
  log "行数：源 vs 目标"
  psql_src -c "$(counts_sql)" > "/tmp/verify-src-$TS.txt" || die "源库未运行（verify 需要临时启动源 postgres）"
  psql_dst -c "$(counts_sql)" > "/tmp/verify-dst-$TS.txt"
  diff -u "/tmp/verify-src-$TS.txt" "/tmp/verify-dst-$TS.txt" && log "行数一致" || die "行数不一致"
  log "文件数"
  for d in data/tasks data/sessions data/transcripts data/traffic data/noa skills; do
    printf '    %-18s src=%-7s dst=%s\n' "$d" \
      "$(find "$SRC/$d" -type f 2>/dev/null | wc -l)" \
      "$(find "$ROOT/$d" -type f 2>/dev/null | wc -l)"
  done
  log "流量索引核对"
  local idx_src="$SRC/data/traffic/_index/index.sqlite" idx_dst="$ROOT/data/traffic/_index/index.sqlite"
  for f in "$idx_src" "$idx_dst"; do
    printf '    %s  exchanges=%s bodies=%s blobs=%s\n' "$(basename "$(dirname "$(dirname "$f")")")" \
      "$(sqlite3 "file:$f?mode=ro&immutable=1" 'select count(*) from exchanges' 2>/dev/null)" \
      "$(sqlite3 "file:$f?mode=ro&immutable=1" 'select count(*) from exchange_bodies' 2>/dev/null)" \
      "$(sqlite3 "file:$f?mode=ro&immutable=1" 'select count(*) from blob_refs' 2>/dev/null)"
  done
}

case "${1:-}" in
  db) cmd_db ;;
  files) cmd_files ;;
  verify) cmd_verify ;;
  *) echo "用法：$0 {db|files|verify}" >&2; exit 2 ;;
esac
