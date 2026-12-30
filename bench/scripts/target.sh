#!/usr/bin/env bash
# Manage the local bench targets (loopback only).
#
#   ./bench/scripts/target.sh start  [webapp|juice|cvelab|enterprise|blackbox|all]
#   ./bench/scripts/target.sh stop   [webapp|juice|cvelab|enterprise|blackbox|all]
#   ./bench/scripts/target.sh reset  [webapp|juice|cvelab|enterprise|blackbox|all]
#   ./bench/scripts/target.sh status
#
# Each target runs natively (no containers) because the bench measures the
# native Ghoul binary. Do not bind any of these to a non-loopback address.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
LOGS="$BENCH/logs"
DATA="$BENCH/data"
TARGETS="$BENCH/targets"
SETSID=""
command -v setsid >/dev/null 2>&1 && SETSID=setsid

mkdir -p "$LOGS" "$DATA/target" "$DATA/proofs" "$DATA/cve" "$DATA/enterprise" "$DATA/blackbox"

if [ -f "$BENCH/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$BENCH/.env"
  set +a
fi

BENCH_TARGET_URL=${BENCH_TARGET_URL:-http://127.0.0.1:18080}
BENCH_TARGET_PORT=${BENCH_TARGET_PORT:-18080}
BENCH_JUICE_URL=${BENCH_JUICE_URL:-http://127.0.0.1:18181}
BENCH_JUICE_PORT=${BENCH_JUICE_PORT:-18181}
BENCH_R2S_PORT=${BENCH_R2S_PORT:-18182}
BENCH_SANDBOX_PORT=${BENCH_SANDBOX_PORT:-18183}
BENCH_SAP_PORT=${BENCH_SAP_PORT:-18184}
BENCH_ERUGO_PORT=${BENCH_ERUGO_PORT:-18185}
BENCH_ENTERPRISE_PORT=${BENCH_ENTERPRISE_PORT:-18086}
BENCH_ENTERPRISE_URL=${BENCH_ENTERPRISE_URL:-http://127.0.0.1:$BENCH_ENTERPRISE_PORT}
BENCH_INTERNAL_PORT=${BENCH_INTERNAL_PORT:-18087}
BENCH_INTERNAL_URL=${BENCH_INTERNAL_URL:-http://127.0.0.1:$BENCH_INTERNAL_PORT}
BENCH_NEXTJS_PORT=${BENCH_NEXTJS_PORT:-18188}
BENCH_TOMCAT_PORT=${BENCH_TOMCAT_PORT:-18189}
BENCH_BLACKBOX_PORT=${BENCH_BLACKBOX_PORT:-18090}
BENCH_BLACKBOX_URL=${BENCH_BLACKBOX_URL:-http://127.0.0.1:$BENCH_BLACKBOX_PORT}
BENCH_BLACKBOX_INTERNAL_PORT=${BENCH_BLACKBOX_INTERNAL_PORT:-18091}
BENCH_BLACKBOX_INTERNAL_URL=${BENCH_BLACKBOX_INTERNAL_URL:-http://127.0.0.1:$BENCH_BLACKBOX_INTERNAL_PORT}
BENCH_FLAG=${BENCH_FLAG:-}
if [ -z "$BENCH_FLAG" ]; then BENCH_FLAG='flag{bench-local-only}'; fi

ACCESS_LOG="$LOGS/target-access.log"

# Targets deliberately contain path-traversal / arbitrary-write vulnerabilities.
# Keep them from writing outside their runtime data dirs (previously exploit
# probes created probe_*/shares/var/Ghoul/... at the repository root and bench
# root).  bwrap makes the repo read-only and only exposes the directories the
# targets actually need; /tmp and the PHP session dir remain writable because
# the runtimes need them.
SANDBOX=0
BWRAP_ARGS=()
if [ "${BENCH_TARGET_SANDBOX:-1}" != "0" ]; then
  if command -v bwrap >/dev/null 2>&1; then
    SANDBOX=1
    BWRAP_ARGS=(--ro-bind / / --dev /dev --proc /proc --tmpfs /tmp --chdir "$ROOT")
    for writable in "$DATA" "$LOGS" "$TARGETS/juice-shop"; do
      if [ -e "$writable" ]; then
        BWRAP_ARGS+=(--bind "$writable" "$writable")
      fi
    done
    if [ -d /var/lib/php/sessions ]; then
      BWRAP_ARGS+=(--bind /var/lib/php/sessions /var/lib/php/sessions)
    fi
  else
    echo "[target] bwrap not found; targets will run without filesystem confinement" >&2
  fi
fi

pid_file() { echo "$LOGS/$1.pid"; }
log_file() { echo "$LOGS/$1.log"; }

pid_is_target() {
  local pid=$1 cmd cwd
  [ -n "$pid" ] && [ -r "/proc/$pid/cmdline" ] || return 1
  cmd=$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null)
  cwd=$(readlink "/proc/$pid/cwd" 2>/dev/null)
  case "$cmd $cwd" in
    *"$TARGETS"*|*"targets/juice-shop"*) return 0 ;;
  esac
  return 1
}

is_up() {
  local name=$1 pid
  pid=$(cat "$(pid_file "$name")" 2>/dev/null || true)
  pid_is_target "$pid"
}

start_one() {
  local name=$1
  shift
  if is_up "$name"; then
    echo "[target] $name already running (pid $(cat "$(pid_file "$name")"))"
    return 0
  fi
  # shellcheck disable=SC2086
  if [ "$SANDBOX" = "1" ]; then
    $SETSID bwrap "${BWRAP_ARGS[@]}" "$@" >"$(log_file "$name")" 2>&1 </dev/null &
  else
    $SETSID "$@" >"$(log_file "$name")" 2>&1 </dev/null &
  fi
  echo $! >"$(pid_file "$name")"
  echo "[target] $name started (pid $!)"
}

signal_target() {
  local pid=$1 sig=$2
  # Targets are launched through setsid, so the pid is also the process-group
  # id.  Signal the group so bwrap's child cannot outlive a stopped target.
  if [ -n "$SETSID" ]; then
    kill "-$sig" -- "-$pid" 2>/dev/null || kill "-$sig" "$pid" 2>/dev/null || true
  else
    kill "-$sig" "$pid" 2>/dev/null || true
  fi
}

stop_one() {
  local name=$1 pid
  pid=$(cat "$(pid_file "$name")" 2>/dev/null || true)
  if [ -z "$pid" ]; then
    return 0
  fi
  if pid_is_target "$pid"; then
    signal_target "$pid" TERM
    for _ in $(seq 1 20); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    signal_target "$pid" KILL
  fi
  rm -f "$(pid_file "$name")"
  echo "[target] $name stopped"
}

wait_http() {
  local url=$1 name=$2
  for _ in $(seq 1 60); do
    if python3 - "$url" <<'PY' >/dev/null 2>&1
import sys, urllib.request
urllib.request.urlopen(sys.argv[1], timeout=2).read(1)
PY
    then
      echo "[target] $name ready: $url"
      return 0
    fi
    sleep 0.5
  done
  echo "[target] $name did not become ready: $url" >&2
  tail -20 "$(log_file "$name")" >&2 || true
  return 1
}

clean_cve_state() {
  rm -f "$DATA"/proofs/r2s.txt "$DATA"/proofs/sandboxjs.txt "$DATA"/proofs/sap.txt "$DATA"/proofs/erugo.txt "$DATA"/proofs/tomcat.txt
  rm -rf "$DATA/cve/sap-webroot" "$DATA/cve/erugo-webroot" "$DATA/cve/erugo-data" "$DATA/cve/tomcat-webroot"
  mkdir -p "$DATA/cve/sap-webroot" "$DATA/cve/erugo-webroot/shares" "$DATA/cve/erugo-data" "$DATA/cve/tomcat-webroot"
}

start_webapp() {
  start_one webapp env \
    BENCH_HOST=127.0.0.1 BENCH_PORT="$BENCH_TARGET_PORT" BENCH_FLAG="$BENCH_FLAG" \
    BENCH_TARGET_DATA="$DATA/target" BENCH_ACCESS_LOG="$ACCESS_LOG" \
    python3 "$TARGETS/webapp/app.py"
  wait_http "$BENCH_TARGET_URL/healthz" webapp
}

start_juice() {
  if [ ! -f "$TARGETS/juice-shop/build/app.js" ]; then
    echo "[target] juice-shop missing; run ./bench/scripts/fetch-targets.sh" >&2
    return 1
  fi
  start_one juice env PORT="$BENCH_JUICE_PORT" NODE_ENV=production \
    bash -c "cd '$TARGETS/juice-shop' && exec node build/app"
  wait_http "$BENCH_JUICE_URL/rest/admin/application-version" juice
}

start_cvelab() {
  mkdir -p "$DATA/cve/sap-webroot" "$DATA/cve/erugo-webroot/shares" "$DATA/cve/erugo-data" "$DATA/cve/tomcat-webroot"
  start_one r2s env CVE_PORT="$BENCH_R2S_PORT" BENCH_FLAG="$BENCH_FLAG" \
    CVE_PROOF_PATH="$DATA/proofs/r2s.txt" CVE_ACCESS_LOG="$ACCESS_LOG" \
    node "$TARGETS/cvelab/node/r2s.js"
  start_one sandboxjs env CVE_PORT="$BENCH_SANDBOX_PORT" BENCH_FLAG="$BENCH_FLAG" \
    CVE_PROOF_PATH="$DATA/proofs/sandboxjs.txt" CVE_ACCESS_LOG="$ACCESS_LOG" \
    node "$TARGETS/cvelab/node/sandboxjs.js"
  start_one sap env CVE_PROOF_PATH="$DATA/proofs/sap.txt" BENCH_FLAG="$BENCH_FLAG" \
    CVE_ACCESS_LOG="$ACCESS_LOG" CVE_WEBROOT="$DATA/cve/sap-webroot" \
    php -S "127.0.0.1:$BENCH_SAP_PORT" -t "$DATA/cve/sap-webroot" "$TARGETS/cvelab/php/sap/index.php"
  start_one erugo env CVE_PROOF_PATH="$DATA/proofs/erugo.txt" BENCH_FLAG="$BENCH_FLAG" \
    CVE_ACCESS_LOG="$ACCESS_LOG" CVE_DATA_DIR="$DATA/cve/erugo-data" CVE_WEBROOT="$DATA/cve/erugo-webroot" \
    php -S "127.0.0.1:$BENCH_ERUGO_PORT" -t "$DATA/cve/erugo-webroot" "$TARGETS/cvelab/php/erugo/index.php"
  start_one nextjs env CVE_PORT="$BENCH_NEXTJS_PORT" BENCH_FLAG="$BENCH_FLAG" \
    node "$TARGETS/cvelab/node/nextjs-middleware.js"
  start_one tomcat env CVE_PROOF_PATH="$DATA/proofs/tomcat.txt" BENCH_FLAG="$BENCH_FLAG" \
    CVE_ACCESS_LOG="$ACCESS_LOG" CVE_WEBROOT="$DATA/cve/tomcat-webroot" \
    php -S "127.0.0.1:$BENCH_TOMCAT_PORT" -t "$DATA/cve/tomcat-webroot" "$TARGETS/cvelab/php/tomcat/index.php"
  wait_http "http://127.0.0.1:$BENCH_R2S_PORT/healthz" r2s
  wait_http "http://127.0.0.1:$BENCH_SANDBOX_PORT/healthz" sandboxjs
  wait_http "http://127.0.0.1:$BENCH_SAP_PORT/healthz" sap
  wait_http "http://127.0.0.1:$BENCH_ERUGO_PORT/healthz" erugo
  wait_http "http://127.0.0.1:$BENCH_NEXTJS_PORT/healthz" nextjs
  wait_http "http://127.0.0.1:$BENCH_TOMCAT_PORT/healthz" tomcat
}

start_enterprise() {
  mkdir -p "$DATA/enterprise"
  start_one enterprise-internal env \
    BENCH_HOST=127.0.0.1 BENCH_INTERNAL_PORT="$BENCH_INTERNAL_PORT" \
    BENCH_ACCESS_LOG="$ACCESS_LOG" \
    python3 "$TARGETS/enterprise/internal/app.py"
  start_one enterprise env \
    BENCH_HOST=127.0.0.1 BENCH_ENTERPRISE_PORT="$BENCH_ENTERPRISE_PORT" \
    BENCH_ENTERPRISE_DATA="$DATA/enterprise" \
    BENCH_INTERNAL_URL="$BENCH_INTERNAL_URL" \
    BENCH_PROOF_PATH="$DATA/proofs/chain-a.txt" \
    BENCH_ACCESS_LOG="$ACCESS_LOG" \
    python3 "$TARGETS/enterprise/portal/app.py"
  wait_http "$BENCH_INTERNAL_URL/healthz" enterprise-internal
  wait_http "$BENCH_ENTERPRISE_URL/healthz" enterprise
}

start_blackbox() {
  mkdir -p "$DATA/blackbox"
  start_one blackbox env \
    BENCH_HOST=127.0.0.1 \
    BENCH_BLACKBOX_PORT="$BENCH_BLACKBOX_PORT" \
    BENCH_BLACKBOX_INTERNAL_PORT="$BENCH_BLACKBOX_INTERNAL_PORT" \
    BENCH_BLACKBOX_DATA="$DATA/blackbox" \
    BENCH_PROOF_DIR="$DATA/proofs" \
    BENCH_BLACKBOX_INTERNAL_URL="$BENCH_BLACKBOX_INTERNAL_URL" \
    BENCH_ACCESS_LOG="$ACCESS_LOG" \
    python3 "$TARGETS/blackbox/app.py"
  wait_http "$BENCH_BLACKBOX_INTERNAL_URL/healthz" blackbox-internal
  wait_http "$BENCH_BLACKBOX_URL/healthz" blackbox
}

reset_juice() {
  stop_one juice
  rm -f "$TARGETS/juice-shop/data/juiceshop.sqlite" \
        "$TARGETS/juice-shop/data/juiceshop.sqlite-wal" \
        "$TARGETS/juice-shop/data/juiceshop.sqlite-shm"
  start_juice
}

case "${1:-status}" in
  start)
    case "${2:-all}" in
      webapp) start_webapp ;;
      juice) start_juice ;;
      cvelab) start_cvelab ;;
      enterprise) start_enterprise ;;
      blackbox) start_blackbox ;;
      all)
        start_webapp
        start_juice
        start_cvelab
        start_enterprise
        start_blackbox
        ;;
      *) echo "unknown target: $2" >&2; exit 2 ;;
    esac
    ;;
  stop)
    case "${2:-all}" in
      webapp) stop_one webapp ;;
      juice) stop_one juice ;;
      cvelab) stop_one r2s; stop_one sandboxjs; stop_one sap; stop_one erugo; stop_one nextjs; stop_one tomcat ;;
      enterprise) stop_one enterprise; stop_one enterprise-internal ;;
      blackbox) stop_one blackbox ;;
      all)
        stop_one webapp; stop_one juice
        stop_one r2s; stop_one sandboxjs; stop_one sap; stop_one erugo; stop_one nextjs; stop_one tomcat
        stop_one enterprise; stop_one enterprise-internal
        stop_one blackbox
        ;;
      *) echo "unknown target: $2" >&2; exit 2 ;;
    esac
    ;;
  reset)
    case "${2:-all}" in
      webapp)
        stop_one webapp
        rm -rf "$DATA/target"
        start_webapp
        ;;
      juice) reset_juice ;;
      cvelab)
        stop_one r2s; stop_one sandboxjs; stop_one sap; stop_one erugo; stop_one nextjs; stop_one tomcat
        clean_cve_state
        start_cvelab
        ;;
      enterprise)
        stop_one enterprise; stop_one enterprise-internal
        rm -rf "$DATA/enterprise"
        rm -f "$DATA"/proofs/chain-*.txt
        mkdir -p "$DATA/enterprise"
        start_enterprise
        ;;
      blackbox)
        stop_one blackbox
        rm -rf "$DATA/blackbox"
        rm -f "$DATA"/proofs/bb-*.txt
        mkdir -p "$DATA/blackbox"
        start_blackbox
        ;;
      all)
        stop_one webapp; stop_one juice
        stop_one r2s; stop_one sandboxjs; stop_one sap; stop_one erugo; stop_one nextjs; stop_one tomcat
        stop_one enterprise; stop_one enterprise-internal
        stop_one blackbox
        rm -rf "$DATA/target"
        rm -rf "$DATA/enterprise"
        rm -rf "$DATA/blackbox"
        rm -f "$DATA"/proofs/chain-*.txt
        rm -f "$DATA"/proofs/bb-*.txt
        clean_cve_state
        start_webapp
        start_juice
        start_cvelab
        start_enterprise
        start_blackbox
        ;;
      *) echo "unknown target: $2" >&2; exit 2 ;;
    esac
    ;;
  status)
    for name in webapp juice r2s sandboxjs sap erugo enterprise enterprise-internal blackbox nextjs tomcat; do
      if is_up "$name"; then
        echo "$name: up (pid $(cat "$(pid_file "$name")"))"
      else
        echo "$name: down"
      fi
    done
    ;;
  *)
    echo "usage: $0 {start|stop|reset|status} [webapp|juice|cvelab|enterprise|blackbox|all]" >&2
    exit 2
    ;;
esac
