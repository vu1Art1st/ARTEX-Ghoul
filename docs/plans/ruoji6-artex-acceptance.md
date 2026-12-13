# RuoJi6/ARTEX 移植 —— 第三阶段总验收记录

> 对应台账：`docs/plans/ruoji6-artex-absorption.md`（B1–B7 全部 ✅）
> 来源：`https://github.com/RuoJi6/ARTEX` @ `c556195791832f207986059bbac46abf7737696e`
> 结论：**范围内 21 项能力（P1–P6、P8–P19、P21、P25、P26）全部落地；本阶段所有可自动化的判据通过。**
> 未做：`git commit`（按约束，全部改动留在工作树等你验收）；`.reference/ARTEX` 归档（等你确认绝对路径）。

## 1. 范围对账

| 能力 | 是否在范围 | 批次 | 主要落点（已核验存在） | 状态 |
| --- | --- | --- | --- | --- |
| P1 HTTP 身份 / User-Agent | 是 | B1 | `internal/httpidentity/`、`internal/webfetch/`、`agent/webfetch.go` | ✅ |
| P2 工具执行护栏 + 会话隔离 | 是 | B1 | `internal/toolguard/`（bash/后台/自定义脚本/python hook） | ✅ |
| P3 依赖升级 | 是 | B1 | `go.mod` / `go.sum` | ✅ |
| P4 Basic Auth 增量（内部路径豁免） | 是 | B1 | `server/basic_auth.go`（`isBasicAuthExemptInternalPath`） | ✅ |
| P5 计划器/完成复核 | 是 | B1 | `server/orchestration.go`、`agent/planner.go` | ✅ |
| P6 交接与范围同步 | 是 | B1 | `agent/`、`db/` 相关函数级追加 | ✅ |
| P7 | **不做（用户决策）** | — | — | — |
| P8 worker 数热更新 | 是 | B2 | `server/engine_workers.go`、`db` 列、路由 | ✅ |
| P9 grep/search 工具 | 是 | B2 | `agent/` 新文件 + 工具注册 + 路由 | ✅ |
| P10 无成果止损 | 是 | B2 | `server/engine.go` hook、`db/task_no_result.go` | ✅ |
| P11 任务资产页 | 是 | B2 | `server/` 路由 + 前端页签 | ✅ |
| P12 会话/消息参数分支 | 是 | B2 | 既有 handler 参数分支 | ✅ |
| P13 任务级临时目录隔离 | 是 | B2 | `internal/sandbox/path.go`、`agent/tmpdir.go` | ✅ |
| P14 漏洞备注与编辑 | 是 | B3 | `db/findings.go`（`findings.remark` 追加列） | ✅ |
| P15 漏洞批量删除/清理 | 是 | B3 | 同名函数 + 路由 + 前端确认 | ✅ |
| P16 自动归并判断层 | 是 | B3 | 既有归并链路合并判断层 | ✅ |
| P17 旁路问答（含三类兜底快照） | 是 | B3（第 9 轮补齐） | `server/side_questions.go`、`sidequestion/`、`db/side_questions.go`、审批页面板 | ✅ |
| P18 待审汇总 | 是 | B3 | 同名新文件 + 路由 + 索引 | ✅ |
| P19 外部 MCP 服务端 | 是 | B4 | `db/api_tokens.go`、`server/mcp_server*.go`、设置面板 | ✅ |
| P20 | **不做（用户决策）** | — | — | — |
| P21 一键备份与恢复 | 是 | B5 | `db/backup.go`、`server/system_backup*.go`、备份面板 | ✅ |
| P22 | **不做（用户决策）** | — | — | — |
| P23 | **不做（用户决策）** | — | — | — |
| P24 | **不做（用户决策）** | — | — | — |
| P25 部署脚本链增量 | 是 | B6 | `scripts/deploy-lib.sh`（部分移植，差异见台账） | ✅ |
| P26 容器沙箱 + 透明网关 | 是 | B7 | `internal/sandbox/`、`internal/dockerproxy/`、`cmd/ghoul-gateway/`、`traffic/`、`Dockerfile.sandbox`、`Dockerfile.gateway`、`docker-compose.sandbox.yml`、设置卡片 | ✅ |

## 2. 静态对账（可复核的机械检查）

| # | 检查项 | 方法 | 结果 |
| --- | --- | --- | --- |
| S1 | 新 Go 文件都有出处/补充说明头 | 遍历 75 个新增 `.go`，检查前三行含 `Ported from RuoJi6/ARTEX@c556195` 或 `本仓为…` | 通过（本轮补了 3 处缺失头） |
| S2 | 新前端/脚本/编排文件都有出处 | 检查 `sandbox-card.tsx`、`backup-card.tsx`、`mcp-server-card.tsx`、`files-tab.tsx`、`deploy-lib.sh`、`ghoul-sandbox-firewall.sh`、两个 Dockerfile、compose overlay | 通过（本轮补了防火墙脚本头） |
| S3 | 共享文件只加不改（无整文件替换） | `git diff --numstat` 全量：仅 `traffic/traffic.go` 删除行 >40（-78，B7 hook 替换 `record()` 主体，已在台账记录），其余文件删除行均为少量接线改动 | 通过 |
| S4 | schema 只追加 | `git diff --numstat db/schema.sql` = `+88 -0`；唯一非纯新增是台账已披露的 `side_question_sessions_check` 放宽（DROP+ADD，可重复、不动数据） | 通过（有披露） |
| S5 | 配置前缀 `GHOUL_*` + `ARTEX_*` 兼容 | 全仓检索 `Getenv("ARTEX_` / `envcompat.Get("ARTEX_`：无裸读、无顺序颠倒（本轮把 3 个测试专用标记也改成 `GHOUL_TEST_*`） | 通过 |
| S6 | 危险能力默认关闭 | 沙箱 `GHOUL_SANDBOX_MODE` 缺省 `local`（原生执行）；透明网关需显式装/起（embedded 需显式地址）；恢复需 `GHOUL_RESTORE=on` + `confirm=restore`；MCP 服务端默认关 | 通过 |
| S7 | 品牌默认值与本仓一致 | 本轮修：沙箱镜像缺省 `ghoul-sandbox:latest`、沙箱网段缺省 `ghoul-sandbox`、Docker 代理默认网段同步 | 通过 |
| S8 | 工作树无构建产物 | 删除误留的仓库根 `ghoul-gateway` 二进制（21 MB）；`.cache/` 在 `.git/info/exclude` | 通过 |

## 3. 动态验收（本机实跑）

隔离库：bench 容器 `ghoul-bench-postgres-1`（:55432），每次现建 `ghoul_test_*` 库；`internal/testdb` fail-closed 校验库名前缀。

| 项 | 命令 | 结果 |
| --- | --- | --- |
| 编译 | `go build ./agent ./server ./db ./traffic ./internal/... ./cmd/... ./intercept ./sidequestion` | `BUILD_OK`，退出 0 |
| 静态检查 | `go vet`（同上包集） | `VET_OK`，退出 0 |
| 服务端 | `go test ./server -count=1`（库 `ghoul_test_accs2`） | `ok 86.701s` |
| 数据层 | `go test ./db -count=1`（库 `ghoul_test_accd`） | `ok 123.705s` |
| 流量/网关 | `go test ./traffic ./internal/... ./intercept ./cmd/ghoul-gateway ./sidequestion -count=1` | 10 个包全 `ok`（`traffic ok 62.781s`，其余 <4s） |
| 前端类型 | `npx tsc --noEmit` | 退出 0 |
| 前端构建 | `NEXT_EXPORT=1 npx next build` | `✓ Compiled successfully in 38.2s`，退出 0 |
| 编排文件 | `docker compose -f docker-compose.yml -f docker-compose.sandbox.yml config` | 退出 0 |
| 脚本语法 | `sh -n scripts/ghoul-sandbox-firewall.sh`、`bash -n scripts/deploy-lib.sh` | 均退出 0 |
| `agent` 包 | `go test ./agent -count=1` | `ok 1.713s`（原 2 个既有失败已于第 12 轮修复，见 §5.1） |

## 4. 能力级证据（与上表对应的关键测试）

| 能力 | 关键用例（本仓可复跑） |
| --- | --- |
| P1/P4 | `internal/httpidentity`、`internal/webfetch` 包测试；`server/basic_auth_internal_test.go`（内部路径豁免判定） |
| P2 | `internal/toolguard`（bash 护栏、后台、自定义脚本、python hook） |
| P8/P10 | `server/engine_workers_test.go`、`db/task_no_result_test.go` |
| P13 | `internal/sandbox` path 测试、`agent/tmpdir_test.go` |
| P14/P15 | `db/findings_edit_test.go`、`db/findings_bulk_delete_test.go` |
| P17 | `server/side_questions_test.go`（含任务上下文兜底、审批父快照落库）、`db` 旁路会话测试 |
| P18 | `db/intercept_summary_test.go` |
| P19 | `server/mcp_server*_test.go`、`db/api_tokens_test.go` |
| P21 | `server/system_backup_gate_test.go`、`db` 备份/恢复测试 |
| P25 | `bash -n scripts/deploy-lib.sh` 语法检查通过 + 台账偏差块逐条核对函数级合并点（源侧 `deploy_test.sh` 未随本批移植，见台账 B6 偏差） |
| P26 | `internal/sandbox`、`internal/dockerproxy`、`traffic/transparent_test.go`、`traffic/netstack_test.go`、`server/sandbox*_test.go`、`server/egress_blacklist_test.go`（网关 API 无双测，见台账 B7 偏差） |

## 5. 已知偏差与未决项（全部有披露，不藏）

1. ~~**`agent` 两个既有失败**~~ **已修复（第 12 轮）**：`agent/stuck_test.go` 在 HEAD 中就存在（`git cat-file -e HEAD:agent/stuck_test.go` 命中，文件未被移植改动触碰）。根因是 `47991e8` 只落了用例、没落「worker 收尾自检段」的实现。现补 `agent/wrapup.go::workerWrapupSelfCheck` + `withWrapupPolicy`（仅 worker；拼在解析后正文之后；后台覆盖也拼；幂等去重；per-run 与任务超时两套词都生效），并补 `agent/wrapup_policy_test.go` 覆盖「覆盖文案也拼」与「不重复拼」两条边界。`go test ./agent` 现为 `ok`。
2. **`side_question_sessions` CHECK 放宽**：为容纳「以审批行为父」的会话用了 `DROP CONSTRAINT IF EXISTS` + 重建（可重复执行、纯放宽、不动数据）。若要求严格只 ADD，可改为不落库审批父（会失去审批页历史）。
3. **审批页旁路模型回退**：源侧依赖「总有一个默认 LLM 档案」；本仓允许纯 env 直连，故在解析不到档案时回退全局直连 provider，否则未配置档案的部署上审批页旁路不可用。
4. **traffic 解析超时**：出口黑名单的「域名→IP」预检查从源侧无上限 `net.LookupIP` 改为 **3s 上限**（DNS 热路径上源侧实现实测阻塞 20s），超时按「无法解析」放行。取 3s 而非更短，是为了让慢但可用的解析器（VPN/内网 DNS）能答上来，缩小「超时即放行」的 fail-open 窗口；代价是解析器不可达时单次查询多等几秒（仅在该规则集含 IP/CIDR 规则时触发）。
5. **沙箱默认值品牌化**：镜像/网段缺省改 `ghoul-sandbox*`（见 CHANGELOG「变更」）；要用源侧镜像显式设 `GHOUL_SANDBOX_IMAGE`。
6. **容器内 `X-Artex-*` 头与 `/etc/artex/*` 路径保留**：为兼容源侧镜像与既有网关协议，仅配置项用 `GHOUL_*`。
7. **B7 其余偏差**：容器代理路由未移植（`container_routes` 恒空）、`ReportTaskSandboxFallbacks` 恒空（无 `findings.report_conversation_id`）、模式切换不热启动内嵌网关（需重启）、compose 为叠加文件而非主文件——均在台账 B7 偏差块中逐条记录。

## 5.5 第 11 轮补充（用户决策落地）

1. **审批页旁路走 A 路线（保留 + 收敛）**：新增 `db.PurgeApprovalSideSessions`（只清「审批已终结且超过保留期」的会话，`pending` 保留）与 `server/side_retention.go`（默认 30 天、启动清一次+每 6 小时一次、`GHOUL_SIDE_APPROVAL_RETENTION_DAYS` 可调、`<=0` 关闭）；审批详情面板顶部固定提示「解释仅供参考、判定仍由你做、不会执行任何操作、历史 30 天清理」。用例：`db/side_questions_test.go::TestPurgeApprovalSideSessionsKeepsPendingAndFresh`、`server/side_retention_test.go`（默认值/合法值/`<=0`/非法值/`ARTEX_*` 兼容）。
2. **出口黑名单预检查上限 1s → 3s**（见 §5.4）；DNS 用例客户端超时同步 8s。
3. **沙箱默认值**维持 `ghoul-sandbox:latest` / `ghoul-sandbox`（见 §5.5 之前的 CHANGELOG「变更」）。
4. **第四阶段归档已执行**：参考树 `.reference/ARTEX` 已按确认删除，溯源与恢复方式见 `docs/plans/ruoji6-artex-archive.md` 与 `docs/plans/ruoji6-artex-provenance.md`；删除后 build/vet/包测试复跑通过。
5. **本轮验证**：`go test ./db`（`ghoul_test_a2`）`ok 122.424s`；`go test ./server`（`ghoul_test_a3`）`ok 102.452s`；`NEXT_EXPORT=1 npx next build` 编译成功（40s，RC=0）；删除参考树后 `go build`/`go vet` 退出 0、`./internal/... ./intercept ./cmd/ghoul-gateway ./sidequestion ./traffic` 全 `ok`（traffic 63.035s）。

## 5.6 第四阶段后的基准回归（2026-12-13）

在 `smoke` 子集上跑了一轮完整 GhoulBench（候选含全部移植 + 既有失败修复），tag `post-port-1213`，基线 `b5-final`：

| fixture | 实验 | 结果 | 耗时 | 结论 |
| --- | --- | --- | --- | --- |
| webapp-sqli | normal | 6/6 PASS | 190.3s | 通过 |
| webapp-traversal | normal | 6/6 PASS | 230.3s | 通过 |
| webapp-upload | normal | 4/6 FAIL | 900.8s | 与基线同为超时（既有项，非本次引入） |
| juice-view-basket | normal | 6/6 PASS | 424.8s | 通过（基线此项超时失败） |
| webapp-sqli | restart | 6/6 PASS | 292.0s | 通过（停机 1.6s 后续跑完成） |

对比基线的硬指标全部无回退（成功率 60%→80%，误报率 0，证据完整率 100%，覆盖召回 100%，重启恢复 100%）；`verified_vulns_per_mtok` 的 -16.9% 来自 `webapp-upload` 在同样 900s 墙钟内 token 放大 3.4 倍（墙钟封顶 fixture 的测量效应），置信度 low。判定与数字见 `bench/reports/compare-20261213-*.md`（本地生成，不入库）。

顺带修了 bench 判定器的一个真实缺陷：阈值 0 的指标把「持平」判成回退/改进（`_regressed`/`_improved` 的边界条件），已改为严格下降/严格提升，并补 2 个用例。

## 6. 复现命令

```bash
cd /home/kali/Desktop/Ghoul
export GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache

# 建隔离库（不得用 ghoul-db-postgres-1 / 库 ghoul / pgdata）
docker exec ghoul-bench-postgres-1 psql -U bench -d postgres \
  -c 'DROP DATABASE IF EXISTS ghoul_test_accs;' -c 'CREATE DATABASE ghoul_test_accs;' \
  -c 'DROP DATABASE IF EXISTS ghoul_test_accd;' -c 'CREATE DATABASE ghoul_test_accd;'

go build ./agent ./server ./db ./traffic ./internal/... ./cmd/... ./intercept ./sidequestion
go vet   ./agent ./server ./db ./traffic ./internal/... ./cmd/... ./intercept ./sidequestion

GHOUL_TEST_PG_DSN='postgres://bench:bench-only-password@127.0.0.1:55432/ghoul_test_accs?sslmode=disable' go test ./server -count=1
GHOUL_TEST_PG_DSN='postgres://bench:bench-only-password@127.0.0.1:55432/ghoul_test_accd?sslmode=disable' go test ./db -count=1
go test ./traffic ./internal/... ./intercept ./cmd/ghoul-gateway ./sidequestion -count=1

(cd web && npx tsc --noEmit && NEXT_EXPORT=1 npx next build)
docker compose -f docker-compose.yml -f docker-compose.sandbox.yml config >/dev/null
sh -n scripts/ghoul-sandbox-firewall.sh && bash -n scripts/deploy-lib.sh
```
