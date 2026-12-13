#!/usr/bin/env bash
# 部署脚本公共函数（P25 增量）。
#
# 出处：RuoJi6/ARTEX@c556195 scripts/deploy-lib.sh —— **部分移植**：只搬本仓库部署
# 形态用得到的函数（摘要跳过拉取、健康检查认 401、脚本自更新重执行），
# 源侧的快照/回滚/沙箱/网关编排函数依赖三镜像 topology，随 B7（P26）再评估。
#
# 用法：在 install.sh / update.sh 里 `. scripts/deploy-lib.sh`。
# 变量一律 GHOUL_*，并兼容旧 ARTEX_* 前缀。

# 当前 Docker 服务端平台（linux/amd64 等），用于从多平台清单里挑对应摘要。
docker_target_platform(){
  local plat arch
  plat="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}' 2>/dev/null || true)"
  case "$plat" in
    ""|"/"|*"<no value>"*) ;;
    */*) printf '%s\n' "$plat"; return 0 ;;
  esac
  arch="$(uname -m 2>/dev/null || true)"
  case "$arch" in
    x86_64|amd64)  printf 'linux/amd64\n' ;;
    aarch64|arm64) printf 'linux/arm64\n' ;;
    armv7l)        printf 'linux/arm/v7\n' ;;
    *)             printf 'linux/%s\n' "$arch" ;;
  esac
}

# 本机镜像 RepoDigests 里的 sha256 摘要（每行一个）；镜像不存在时返回非零。
local_image_repo_digests(){
  local img="$1" raw
  raw="$(docker image inspect --format '{{range .RepoDigests}}{{.}}{{"\n"}}{{end}}' "$img" 2>/dev/null)" || return 1
  printf '%s\n' "$raw" | awk -F'@' 'NF>=2 && $2 ~ /^sha256:[0-9a-fA-F]+$/ { print tolower($2) }' | awk '!seen[$0]++'
}

# 远端清单摘要（不拉层）：输出 manifest:<digest> / config:<digest>。
remote_image_digests(){
  local img="$1" platform out parsed
  platform="$(docker_target_platform)"

  if out="$(docker buildx imagetools inspect "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      /^Digest:[[:space:]]*sha256:[0-9a-fA-F]+/ {
        print "manifest:" tolower($2)
        next
      }
      /^[[:space:]]*$/ { cur = ""; next }
      /^[[:space:]]+Name:[[:space:]]*.*@sha256:[0-9a-fA-F]+/ {
        cur = $0
        sub(/^.*@/, "", cur)
        sub(/[[:space:]].*$/, "", cur)
        cur = tolower(cur)
        next
      }
      /^[[:space:]]+Platform:[[:space:]]*/ && cur != "" {
        p = $2
        if (p == target || (target == "linux/arm64" && p == "linux/arm64/v8")) {
          print "manifest:" cur
        }
        cur = ""
        next
      }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi

  if out="$(DOCKER_CLI_EXPERIMENTAL=enabled docker manifest inspect -v "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      function emit() {
        if (desc == "" && cfg == "") return
        if ((os == "" && arch == "") || (os "/" arch) == target) {
          if (desc != "") print "manifest:" tolower(desc)
          if (cfg != "")  print "config:" tolower(cfg)
        }
      }
      /"Ref":[[:space:]]*"/ {
        emit(); desc=""; cfg=""; os=""; arch=""; sec=""; next
      }
      /"Descriptor":[[:space:]]*\{/ { sec="desc"; next }
      /"platform":[[:space:]]*\{/   { sec="plat"; next }
      /"config":[[:space:]]*\{/     { sec="cfg";  next }
      /"layers":[[:space:]]*\[/     { sec="other"; next }
      /"digest":[[:space:]]*"sha256:[0-9a-fA-F]+"/ {
        val = $0
        sub(/^.*"digest":[[:space:]]*"/, "", val)
        sub(/".*$/, "", val)
        if (sec == "desc" && desc == "") desc = val
        else if (sec == "cfg" && cfg == "") cfg = val
        next
      }
      sec == "plat" && /"os":[[:space:]]*"/ {
        val = $0; sub(/^.*"os":[[:space:]]*"/, "", val); sub(/".*$/, "", val); os = val; next
      }
      sec == "plat" && /"architecture":[[:space:]]*"/ {
        val = $0; sub(/^.*"architecture":[[:space:]]*"/, "", val); sub(/".*$/, "", val); arch = val; next
      }
      END { emit() }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi
  return 1
}

# 本机镜像与远端清单是否一致：一致返回 0（可跳过拉取）。
image_is_up_to_date(){
  local img="$1" local_digests local_id remote_entries entry kind val
  local_digests="$(local_image_repo_digests "$img")" || return 1
  [ -n "$local_digests" ] || return 1
  local_id="$(docker image inspect --format '{{.Id}}' "$img" 2>/dev/null | tr '[:upper:]' '[:lower:]' || true)"
  remote_entries="$(remote_image_digests "$img")" || return 1
  [ -n "$remote_entries" ] || return 1

  while IFS= read -r entry; do
    [ -n "$entry" ] || continue
    kind="${entry%%:*}"
    val="${entry#*:}"
    case "$kind" in
      manifest)
        if printf '%s\n' "$local_digests" | grep -Fqx "$val"; then return 0; fi ;;
      config)
        if [ -n "$local_id" ] && [ "$local_id" = "$val" ]; then return 0; fi ;;
    esac
  done <<EOF
$remote_entries
EOF
  return 1
}

# 摘要未变则跳过拉取，省一次无谓的多百 MB 下载。
pull_image_if_changed(){
  local img="$1"
  if [ "${GHOUL_FORCE_PULL:-${ARTEX_FORCE_PULL:-0}}" != "1" ] && image_is_up_to_date "$img"; then
    info "镜像摘要未变，跳过拉取：${img}"
    return 0
  fi
  info "拉取镜像：${img} …"
  docker pull "$img"
}

# 等 HTTP 服务就绪。Docker 部署里 HTTP Basic Auth（B1 起默认开启）会让
# /api/health 直接返回 401——进程已经在正常监听，这是健康而不是故障；
# 403/5xx/连不上仍然算未就绪。容器提前退出则立刻失败，不空等超时。
wait_for_health(){
  local timeout_s="${1:-${HEALTH_CHECK_TIMEOUT:-120}}" url="${2:-${HEALTH_CHECK_URL:-http://127.0.0.1:8787/api/health}}"
  local start_ts now_ts elapsed=0 cid="" state="" http_code=""
  if [ "${GHOUL_SKIP_HEALTH:-${ARTEX_SKIP_HEALTH:-0}}" = "1" ]; then
    return 0
  fi
  if ! command -v curl >/dev/null 2>&1; then
    warn "未检测到 curl，跳过健康检查"
    return 0
  fi
  start_ts="$(date +%s)"
  info "等待服务就绪（${url}，超时 ${timeout_s}s）…"
  while [ "$elapsed" -lt "$timeout_s" ]; do
    # --noproxy '*'：宿主机常配 http_proxy，不绕过会把 127.0.0.1 探测发到远端代理。
    http_code="$(curl --noproxy '*' -sS --max-time 3 -o /dev/null -w '%{http_code}' "$url" 2>/dev/null || true)"
    case "$http_code" in
      2??)  ok "健康检查通过：${url}"; return 0 ;;
      401)  ok "健康检查通过（已启用认证，HTTP 401）：${url}"; return 0 ;;
    esac
    if command -v docker >/dev/null 2>&1; then
      cid="$(docker compose ps -q ghoul 2>/dev/null | head -n1 || true)"
      if [ -n "$cid" ]; then
        state="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
        if [ "$state" = "exited" ] || [ "$state" = "dead" ]; then
          warn "ghoul 容器异常退出（state=${state}）"
          return 1
        fi
      fi
    fi
    sleep 2
    now_ts="$(date +%s)"
    elapsed=$((now_ts - start_ts))
  done
  warn "等待 ${url} 就绪超时（${timeout_s}s）"
  return 1
}

# 脚本自更新：git pull 之后如果部署脚本本身变了，用新版脚本重新执行一次，
# 免得这次升级仍跑旧逻辑。只重执行一次（GHOUL_UPDATE_REEXEC=1 防循环）。
# 参数：$1=旧 commit（空则跳过）$2=新 commit，其余参数原样透传给新脚本。
reexec_if_scripts_changed(){
  local before="$1" after="$2" script="${3:-./update.sh}"
  shift 3 || true
  [ -n "$before" ] && [ "$before" != "$after" ] || return 0
  [ "${GHOUL_UPDATE_REEXEC:-${ARTEX_UPDATE_REEXEC:-0}}" != "1" ] || return 0
  command -v git >/dev/null 2>&1 || return 0
  git diff --quiet "$before" "$after" -- update.sh install.sh scripts/deploy-lib.sh 2>/dev/null && return 0
  info "部署脚本已更新，使用新版本重新执行…"
  GHOUL_UPDATE_REEXEC=1 "$script" "$@"
  exit $?
}
