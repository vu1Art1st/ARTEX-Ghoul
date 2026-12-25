# BaaRai/ARTEX 吸收计划（函数/包级移植）

> 状态：**草稿，待批准**（第一阶段只读侦察完成；本文件是唯一新增产物，未改动任何业务代码）
> 来源：`https://github.com/BaaRai/ARTEX`，固定 `95c5cea79bcfecdaf46328d8a84e78f73ba9bf49`
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

## 0. 三句话结论

1. **这是 ARTEX 的大型持续二开分支，不是单点小补丁。** 目标提交 `95c5cea` 在 `v0.7.2` 之后 128 个提交（`git describe` = `v0.7.2-128-g95c5cea7`），README/CHANGELOG 覆盖 `0.4.0`–`0.7.2` 的大量能力；与本仓库历史共享到 `ad9f14f`，但本仓库随后已吸收 RuoJi6/ARTEX、ARTEX-main、artex-ld 等多个来源，**必须按能力去重，不能按 merge-base 后整段 diff 移植**。
2. **当前仓库明确缺失且属于非渗透/平台可靠性的能力**：Finding 证明强度（PoE/verification_status/verification_note）、`report_state`/`counterevidence`/`confidence_rationale`；md-zip 离线证据校验命令；HAR 导入导出；流量保留清理；受管代理池（健康检查/激活）；覆盖台账/`record_coverage`；noise governor；untrusted-output boundary；anti-poll/失败循环护栏；任务/意图运行预算增强；多 Provider worker 轮转；Turbo 模式；共享浏览器（默认关闭）。
3. **上游风险高，建议分阶段只取低风险、可回退、非渗透的能力。** 2026-12-20 GitHub API 显示 `open_issues_count=288`（该字段含 PR），近期 issue #1787（worker 容器无法访问 skill 脚本）、#1790（planner worker-completion 交接在重启时可能丢失）、#1792、#1797、#1800 等仍在开放；0.7.2 CHANGELOG 有大量安全/边界修复。**不整体照搬安全加固补丁，只对本次落地的代码路径补对应防护与回归测试**；Android/Ghidra/JEPA/Kubernetes/Landlock/ChatBridge 等重运行时能力建议 Skip 或另行立项。

## 1. 来源与基线

### 1.1 仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源仓库 | `https://github.com/BaaRai/ARTEX` |
| 目标 commit | `95c5cea79bcfecdaf46328d8a84e78f73ba9bf49` |
| 提交日期/标题 | `2026-12-20 01:54:14 +0100`，`fix(traffic,jepa,agent): harden target health, calibrate JEPA holds, and require RaceHTTP (#1785)` |
| 默认分支 | `main`（`origin/HEAD -> origin/main`） |
| 目标是否 main 最新 | 否；`main` 本地 HEAD 为 `56d383ab`（2026-12-20，晚于目标） |
| 许可 | AGPL-3.0；`LICENSE` sha256 与本仓库逐字节相同：`0d96a4ff68ad6d4b6f1f30f713b18d5184912ba8dd389f86aa7710db079abcb0` |
| 版本 | `git describe --tags --always 95c5cea` = `v0.7.2-128-g95c5cea7` |
| 克隆位置 | `.reference/BaaRai-ARTEX`（`.git/info/exclude` 已有 `.reference/` 与 `.cache/`，`git status` 不显示参考目录） |
| 规模 | 目标树 2187 个文件；本仓库 1620 个跟踪文件 |
| 文档面 | `README.md` 1353 行、`CHANGELOG.md` 1559 行；有 `docs/`、`INSTALL.md`、`SECURITY.md`、`CONTRIBUTING*.md`；**无 `README-FORK`** |
| 依赖/工具链 | 模块名仍为 `github.com/Autumn-27/artex`；Go `1.26.11`；`norma v0.4.11`；`go-mitmproxy v1.9.5`；`modernc.org/sqlite v1.64.0`；新增 AWS SDK v2、OpenTelemetry、OTLP 等 |
| 本仓库对照 | 模块 `github.com/Autumn-27/artex`；Go `1.26.3`；本地 `replace ./norma`（v0.4.3）；`go-mitmproxy v1.9.5`；`modernc.org/sqlite v1.52.0` |

### 1.2 fork 点与增量边界（已核验）

- 在参考仓库临时 `git fetch /home/kali/Desktop/Ghoul HEAD` 后：`git merge-base FETCH_HEAD 95c5cea` = **`ad9f14f140eb240d635c896aceb39ef40af4b2dd`**（2026-08-07，`feat: LLM 录制开关、模型列表第三方回退、命令页改为工具执行`）。
- 两侧共享历史；`ad9f14f..95c5cea` 有 **3049** 个提交，`ad9f14f..HEAD` 有 **475** 个提交。
- 本仓库内容基线不是单一上游版本：当前 HEAD 已含 ARTEX-main（0.3.16–0.4.5）、RuoJi6/ARTEX（0.3.16–0.3.39）、artex-ld 等吸收；源仓库的 CHANGELOG 从 `0.3.2` 到 `0.7.2`，`0.4.0` 以后新增/变更集中在证据可信度、沙箱、目标闸门、代理池、覆盖台账、多 Provider 轮转、Torque/Turbo、覆盖图、Android/Ghidra/JEPA 等。
- 因此**不能**用 `git diff ad9f14f 95c5cea` 直接切批次；下文能力清单按 README/CHANGELOG 与符号级探针（当前仓库 `grep` 0 命中）判定缺失，再按共享文件 hook 点设计批次。

### 1.3 依赖差异与适配注意

| 项 | 本仓库 | 源 | 影响 |
| --- | --- | --- | --- |
| Go | 1.26.3 | 1.26.11 | 语法/标准库能力以当前工具链为准 |
| norma | 本地 `./norma` v0.4.3 | 模块 `v0.4.11` | **高风险**：源侧可能依赖 0.4.4–0.4.11 的 harness/tool/agent API；移植时只适配调用面，不改业务语义；不升级 norma 除非单独批准 |
| SQLite | v1.52.0 | v1.64.0 | HAR/流量索引代码需以当前版本 API 编译验证 |
| JWT | v5.3.1 | v5.4.0 | 注意 token claim 校验差异 |
| 新增依赖 | 无 | AWS SDK v2、OTel、OTLP 等 | 非本次范围能力（对象存储/遥测）不引入 |
| 前端 | Next.js 静态导出；`web/src` | 同栈，组件/页面更多 | 仅合并本次能力相关组件，不整页替换 |

### 1.4 证据来源与未验证项

- 已读：目标提交的 `README.md`、`CHANGELOG.md`（0.4.0–0.7.2 及 0.3.15 历史）、目录树、关键源文件与函数名；已核对 LICENSE、`go.mod`、fork 点、当前仓库同名/相近符号。
- 参考目录：`.reference/BaaRai-ARTEX`（只读 clone）；侦察提取文件在 `.reference/tmp/`。
- 未逐函数验证：语义等价性、前端页面级等价性、norma v0.4.11 与实际本地 v0.4.3 的逐 API 差异、issue 中每个 bug 的复现路径。以上在后续批次启动前按需复核，不当作已通过。

## 2. 能力清单与落点

### 2.1 建议纳入本次范围的批次能力

| 能力 | 源落点 | 目标落点 | 移植方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- |
| B1-1 Finding 证明强度与核验元数据：PoE 0–4、verification_status/note、report_state、counterevidence、confidence_rationale；报告/导出显示证明强度 | `db/finding_verification.go`（`ValidVerificationStatus`/`SetFindingVerification`）、`db/findings.go`（字段/扫描/`ValidFindingReportState`/批量状态）、`report/quality.go`（`Quality`/`qualityBullets`）、`report/report.go`、`agent/tools.go`（`report_finding`/`update_finding_report`） | `db/schema.sql`（只追加列）、`db/findings.go`（追加字段/扫描，保留现有 `evidence_grade`/`verification`/`counter_evidence` 语义）、`db/finding_verification.go`、`report/quality.go`（新增）、`report/report.go`/`docx_build.go`（追加证明强度小节）、`server/dto.go`、`web/src/.../findings/detail` | **Replace（合并语义）**：优先保留本仓库现有 `verification` JSONB、`counter_evidence` JSONB、`evidence_grade`；新增 `poe_level`/`verification_status`/`verification_note`/`report_state`/`counterevidence`/`confidence_rationale` 列，旧接口继续可读，写入走统一规范化 | B1 | 新字段默认空/`none`/`unverified`；报告仅在存在值时显示，旧行为不变 | `go build ./db ./agent ./server ./report`；`go vet`；`db` 新用例（字段读写/状态白名单/批量/旧行兼容）；`report` 用例（证明强度文案、缺失不伪造）；隔离库 `ghoul_test_*` 跑 `db`/`server` 相关用例；冒烟 `/api/findings` 旧字段不回归 |
| B1-2 findings `md-zip` 离线校验命令 | `evidence/exportverify/verify.go`（`VerifyFile`/`SnapshotIdentity` 等）、`cmd/artex-evidence-verify/main.go` | `evidence/exportverify/verify.go`（新包，仅标准库）、`cmd/ghoul-evidence-verify/main.go`（新命令，名称按 Ghoul 前缀，保留注释出处）；必要时按当前 `server/finding_traffic_export.go` 的 manifest 兼容调整 | **Port（新文件整体移植，适配命名/import）**：不动现有 md-zip 导出器；先核对当前 manifest 字段与校验器一致，不同则加兼容层不改导出语义 | B1 | 显式命令，无后台默认行为 | `go build ./cmd/ghoul-evidence-verify`；`go test ./evidence/exportverify`；用当前 `md-zip` 导出真实样例验证 pass、缺文件 fail、篡改 body fail、无绑定 traffic 返回 `no-bound-traffic`；`go vet` |
| B2-1 HAR 1.2 流量导入/导出 | `traffic/har.go`（`ImportHAR`/`ExportHAR`、`decodeHARDocument`/`parseHAREntry`）、`server/server.go` 路由 `POST /api/traffic/import/har`、`GET /api/traffic/export/har`、`web/src/app/(main)/function/traffic` | `traffic/har.go`（新文件）、`server/traffic_har.go`（新 handler）、`server/server.go`（只追加路由）、`web/src/.../traffic`（只追加控件/API 类型） | **Port**：新文件保留原逻辑/注释，文件头 `Ported from BaaRai/ARTEX@95c5cea traffic/har.go`；导入不套用 `exchange_rewrites`（与源一致）；导出复用当前 `GET /api/traffic` 过滤语义，限制按源 1000 条/20MiB | B2 | 功能可用，但默认不改变现有捕获/索引配置；上传上限沿用源（32MiB/2000 条）并写清错误 | `go test ./traffic -run TestHAR`；`go build ./server`；接口冒烟：导入样本→列表可查→导出回环，畸形 ZIP/超限返回明确 4xx；隔离库 `ghoul_test_*`；`go vet ./traffic ./server` |
| B2-2 流量保留清理与按任务归属 | `traffic/traffic.go`（`DeleteOlderThan`）、`server/traffic_retention.go`（`trafficRetentionDays`/`trafficRetentionCutoff`/`sweepTrafficRetention`/`runTrafficRetention`/`pruneTrafficRetention`）、`traffic` capture marker 的 `task_id` | `traffic/retention.go`（新文件）+ `traffic/traffic.go` 只加函数、`server/traffic_retention.go`（新文件）、`server/server.go` 设置项/路由追加、任务流量过滤 `task_id` 参数、前端设置页只追加 | **Port + Replace**：`DeleteOlderThan` 复用当前删除/压实路径；设置 `traffic_retention_days` 默认 0（永久保留）确保现状；`task_id` 只做归属/过滤，不改变捕获鉴权 token 语义 | B2 | `traffic_retention_days=0`（默认关闭）；手动 Prune 需要显式调用 | `traffic` 保留边界用例（只删旧行、负值拒绝、legacy 目录安全）；`server` 设置 API 校验；隔离库 `ghoul_test_*`；冒烟打开/关闭 retention、设置 0 不删数据；`go vet` |
| B3-1 受管代理池（列表/新增/编辑/删除/激活/健康检查/出口 IP） | `db/proxy_pool.go`（`CreateProxyPoolEntry`/`UpdateProxyPoolEntry`/`ActivateProxyPoolEntry`/`RecordProxyPoolCheck`/`ActiveProxyPoolEntry`）、`db/migrations/0028_proxy_pool.sql`、`server/proxy_pool.go`（`proxyPoolList`/`Create`/`Update`/`Activate`/`Delete`/`globalProxyView`）、`server/proxy_check.go`、`web/src/.../system/settings` | `db/proxy_pool.go`（新文件，使用当前 secret 存储/加密方式）、`db/schema.sql`（只追加 `proxy_pool` 表与索引）、`server/proxy_pool.go` + `server/proxy_check.go`（新文件）、`server/server.go`（只追加路由/设置联动）、前端系统设置/代理池页（只追加） | **Replace（合并）**：保留当前 `global_proxy` 与 `egress_proxy_pool []string` 读兼容；受管表激活时同步写入当前全局代理并通知 recorder/browser/agents，手动设置全局代理时反激活受管项；检查只探测已存储地址，不接收请求地址 | B3 | 默认无受管项（现状不变）；激活需显式操作；检查请求不自动开启 | `go test ./db -run TestProxyPool`、`go test ./server -run TestProxyPool`；隔离库 `ghoul_test_*`；冒烟 CRUD→激活→设置回显→手动覆盖→取消；`go vet ./db ./server` |
| B4-1 覆盖台账/覆盖前沿/`record_coverage`（含报告覆盖章节） | `agent/coverage_ledger.go`、`agent/coverage.go`、`agent/coverage_input.go`、`agent/coverage_frontier.go`、`agent/tools.go`（`record_coverage`/`list_untested_assets`）、`db/coverage_ledger.go`、`db/migrations/0030/0033/0041`、`server` 覆盖 API | `db/schema.sql`（只追加覆盖表/索引/任务列）、`db/coverage_ledger.go`、`agent/coverage_*.go`、`agent/tools.go`（只追加工具注册）、`server` 路由、前端覆盖图/任务 DTO、报告 `Coverage` | **Replace（默认关闭，与 Pojun 计划去重）**：当前仓库已有覆盖图/规划提示的部分能力，先对齐语义；新增覆盖台账默认 `GHOUL_COVERAGE_LEDGER=off`（关闭时 worker 工具集与 planner 行为保持现状），开启时启用 `record_coverage`/前沿/报告章节。**与 Pojun 计划的覆盖矩阵二选一，建议以本计划覆盖台账为主，Pojun 只取报告渲染** | B4 | `GHOUL_COVERAGE_LEDGER=off`（默认） | 关闭态工具集/提示词字节级不变测试；开启态 `db` 台账聚合/前沿用例；隔离库 `ghoul_test_*`；冒烟任务创建 `coverage_enabled` 开关与 `GET /api/tasks/{id}/coverage`；`go vet ./agent ./db ./server` |
| B5-1 噪声治理（per-host 速率/突发/并发/抖动/退避/短 GET 缓存） | `egress/egress.go`、`egress/pace.go`、`server/noise.go`、`agent/noise_profile.go`、`agent/noise_profile_test.go`、`web/src/.../noise-profile-card.tsx` | `egress/`（新包）、`server/noise.go`、`agent/noise_profile.go`、`server/server.go`（设置/环境读取）、前端设置卡片 | **Port**：新包/文件整体移植，保留源逻辑与注释；环境变量 `GHOUL_NOISE_PROFILE` 优先、`ARTEX_NOISE_PROFILE` 回退；未设置 profile 时所有请求路径保持现状（不 pace、不加扫描器提示） | B5 | 默认未设置（关闭）；`quiet/balanced/aggressive` 才生效 | `go test ./egress`；关闭态请求时序不变测试；开启态 pace/429 退避单测；隔离库 `ghoul_test_*` 设置读写；`go vet ./egress ./agent ./server` |
| B5-2 不可信输出边界（nonce 数据封套） | `agent/data_envelope.go`（`newDataEnvelope`/`wrap`/`intro`）、`agent/chat.go`/`mainagent.go`/`planner.go` 的 `UntrustedOutputBoundary` 选项、`agent/promptcatalog.go` 相关提示 | `agent/data_envelope.go`（新文件）、`agent/*.go` 只加构造选项/开关、`agent/promptcatalog.go` 只追加尾注 | **Port + Replace**：保留当前已有提示词/证据边界，不覆盖；新增选项默认关闭（`GHOUL_UNTRUSTED_BOUNDARY=off`），开启后按源 nonce 封套；不得改动现有工具结果格式 | B5 | 默认关闭（行为与现状一致）；开启需显式配置 | 单测：nonce 随机、伪造标记不能闭合、关闭态输出逐字节不变；`agent` 全量（无 DSN 标注 skip）；`go vet ./agent` |
| B5-3 Anti-poll/失败循环护栏与运行预算增强 | `agent/antipoll.go`、`agent/budget.go`（预算解析/封顶/结束提示）、`server/engine_budget.go`、`agent/antipoll_test.go`、`agent/budget_test.go` | `agent/antipoll.go`（新文件）、`agent/budget.go`（只加函数/挂接，合并当前 taskclock/intent_budget 逻辑）、`server/engine_budget.go`（只加预算核算）、环境变量双前缀 | **Replace**：当前已有 `intent_budget_tokens`/taskclock；只补源侧缺少的 task 级 token/turn/cost 预算、wrap-up 与失败/重复循环判定；默认关闭新预算（未设置 env 时等价于无预算） | B5 | 新预算均为“未设置=不启用”；anti-poll 默认 `GHOUL_ANTIPOLL=off` | `agent` 预算/anti-poll 单测；关闭态现有 `intent_budget` 测试保持通过；隔离库 `ghoul_test_*`；`go vet ./agent ./server` |
| B6-1 多 Provider worker 轮转（`llm_rotate`） | `db/tasks.go`（`llm_rotate` 持久化/替换链）、`server/manager.go`（`LLMRotate`/`ReplaceTaskLLMProfiles`/轮转游标）、`server/server.go`（`POST /api/tasks`、`PUT /api/tasks/{id}/llm`、DTO）、`server/task_llm_rotation_test.go`、前端任务 LLM 配置 | `db/schema.sql`（只追加 `tasks.llm_rotate boolean default false` 或等价存储）、`server/manager.go`（只加字段/方法）、`server/server.go`（只追加 API 字段）、`server/worker_pool.go` 兼容、前端任务弹窗只追加开关 | **Replace（合并）**：当前已有 `worker_pool_profile_ids` 与 task LLM chain；`llm_rotate` 默认为关，关闭时保持现有 ordered failover 语义；轮转按 intent 分配并保留失败回退语义；不重置已有 LLM chain revision 语义 | B6 | `llm_rotate=false` 默认关闭 | 源侧并发/Preview 测试移植；现有 `server/task_llm*`、`worker_pool*` 回归；隔离库 `ghoul_test_*`；冒烟创建任务默认 `llm_rotate:false`、开启后轮转选择；`go vet ./server` |
| B7-1 Turbo 模式（任务级自动接受审批，记录 `decided_by:turbo`） | `db/migrations/0031_task_turbo.sql`、`server/manager.go`/`engine.go`/`orchestration.go`、`server/intercept.go`、`server/server.go`、`db/schema.sql`、前端任务详情/目标闸门 posture | `db/schema.sql`（只追加 `tasks.turbo boolean default false`）、`server/manager.go`/`engine.go`（只加开关）、`server/intercept.go`（`decided_by` 增加 turbo 值）、`server/server.go`（创建/变更 API）、前端 | **Replace（危险能力，默认关闭）**：仅当 `turbo=true` 时自动接受目标审批与拦截审批；拒绝规则/块规则/需要人工确认的持久化变更仍必须人工；无规则创建或豁免；关闭时与现状逐字节一致；增长审计记录（操作者/客户端/前值/后值） | B7 | `turbo=false`（默认关闭） | 关闭态审批流回归全绿；开启态单测：普通 ask 自动通过且 `decided_by=turbo`、deny/可能 deny 仍人工、持久化变更仍人工、关闭后停止自动；隔离库 `ghoul_test_*`；`go vet ./server ./db` |

### 2.2 明确 Skip / 延后项（本轮不移植）

| 能力/模块 | 源落点 | 结论与理由 |
| --- | --- | --- |
| 目标闸门（Target gate）完整栈 | `intercept/target_gate.go`、`server/target_gate_posture.go`、`db/target_gate_posture.go`、`server/target_gate_*` | **Skip（建议另行评估）**：与当前 scope/intercept/审批语义重叠大，需独立安全评审；不在用户点名的报告/非渗透重点内；上游相关 issue 多 |
| 共享浏览器实况/接管 + CDP 代理 + browser extension | `server/sharedbrowser*.go`、`server/browser*`、`web/src/app/(main)/function/browser`、`extension/` | **Defer（默认关闭，需单独立项）**：依赖 Playwright/Chromium、独立进程/网络隔离与操作锁；安全面大，且当前仓库无此基础。若用户要求，作为 B8 仅移植 API/后端骨架并默认关闭 |
| Android/ADB 资产与设备能力 | `android/`、`agent/android_*`、`db/migrations/0037`、`cmd` 相关 | **Skip**：移动端专项，依赖 ADB/设备；非本次非渗透重点；issue 风险与验证成本高 |
| Ghidra 静态分析 sidecar | `ghidra/`、`agent/tools_ghidra.go`、`Dockerfile.ghidra` | **Skip**：外部服务/镜像和工具链依赖；不属于当前仓库重点 |
| JEPA 世界模型/服务 | `jepa/`、`jepa_service/`、`db/jepa.go`、`db/migrations/0039`、compose 文件 | **Skip**：独立服务/模型与大量状态逻辑，和当前双图/规划模型冲突面大；上游近期仍在修（目标 commit 即含 JEPA hold） |
| Kubernetes 沙箱、Landlock、hardening 全量 | `sandbox/`、`landlock/`、`hardening/`、`cmd/artex-exec-wrap`、`deploy` | **Skip/另立项**：当前仓库已有自身沙箱/共享空间方案；直接移植会撞部署拓扑与既有安全不变量 |
| ChatBridge / LLM policy / knowledge / sourceintel / wordlists / telemetry | `chatbridge/`、`llmpolicy/`、`knowledge/`、`sourceintel/`、`wordlists/`、`telemetry/` | **Skip**：大块独立子系统或数据资产；与本轮非渗透重点无直接关系 |
| 0.7.2 CHANGELOG 中面向未移植子系统的安全修复 | 见 `CHANGELOG.md` 0.7.2 `Security` | **不整体移植**：只对本次 B1–B7 触及的路径补对应边界与测试，避免引入与现有实现不匹配的补丁 |
| 通知渠道/清理、Dreamer、Trigger、worktree 等上游 0.7.x 其他能力 | `CHANGELOG.md`、对应目录 | **Skip/后续**：超出本轮范围；当前仓库已有通知/触发器实现，需单独对比 |

### 2.3 共享热点文件与 hook 点

| 热点文件 | 计划 hook 方式 | 风险控制 |
| --- | --- | --- |
| `db/schema.sql` | 只追加 `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` / `CREATE TABLE IF NOT EXISTS`；不改既有列定义 | 旧库幂等；迁移脚本只追加 |
| `db/findings.go` | 只追加字段、扫描列、白名单函数；不改现有 `evidence_grade`/`verification`/`counter_evidence` 语义 | 旧行默认值；不删旧字段 |
| `server/server.go` | 只追加路由、设置项、DTO 字段；已有 handler 不替换 | 新 API 幂等；鉴权复用 `s.handle` |
| `server/manager.go` | 只加任务字段/方法；`Task` 创建/载入路径只追加 | 关闭态与现有一致 |
| `server/intercept.go` | 只扩展 `decided_by` 白名单与 turbo 判定分支 | 保持 human/rule/model/system 原语义 |
| `guard/`、`intercept/` | 不整文件改；如需挂接只在函数级调用新函数 | 不破坏现有审批/自动放行测试 |
| `agent/tools.go` / `tools_insert.go` | 只追加工具注册；不删改现有工具描述（除用户要求） | 关闭覆盖/anti-poll 时不改变工具列表 |
| `traffic/traffic.go` | 只加 `DeleteOlderThan` 等函数，不改索引/录制主流程 | 保留旧调用方 |
| `report/report.go`、`report/docx_build.go` | 只追加 `Quality`/证明强度渲染；不覆盖当前 8 章节报告契约 | 与 Pojun/ARTEX-Pro 计划共享时先到先占；只增字段 |
| `web/src/app/...`、`web/src/lib/types.ts`、`api.ts` | 只加导出/设置/详情片段与类型字段 | 前端类型追加；不整页重写 |
| `.reference/`、`.cache/` | 已有 `.git/info/exclude`；归档前确认绝对路径 | 不将参考目录提交 |

## 3. 冲突纪律（本计划强制执行）

1. **新文件**：整体移植，保留原逻辑与注释；文件头 `Ported from BaaRai/ARTEX@95c5cea <path>`；保留 AGPL 原版权头与出处。
2. **共享文件**：只加函数/类型/字段/hook，不覆盖本仓库现有实现；**禁止三方合并、禁止整文件替换**。
3. **函数级**：复制函数体 + 依赖闭包（类型/常量/工具函数/模板）；依赖版本差异只适配调用面，不改业务语义；无法适配时列偏差并停批确认。
4. **schema 只追加**：`CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS`；不改既有列/约束；新表与既有表共存；语义冲突以本仓库为准并在台账记录偏差。
5. **配置前缀**：新增统一 `GHOUL_*`，旧 `ARTEX_*` 兼容回退（用 `internal/envcompat`）；`GHOUL_*` 优先。
6. **危险能力默认关闭**：Turbo、共享浏览器、写操作/自动执行类工具/anti-poll 强制中止等默认关闭；关闭态必须与当前版本行为一致，并有“关闭态不变”测试。
7. **功能开关**：新能力统一给显式开关或“未配置=现状”的默认值；不得静默改变现有报告/工具输出。
8. **每批完成**：更新台账勾选；`CHANGELOG.md` 新增一条 `[Unreleased]`；记录“改了什么 / 证据 / 偏差”；不自动 git commit，不 revert 用户未提交改动（补写本节时最新提交为 `7a13208`，工作区无未提交代码修改；之前提到的 `agent/goal_review.go` 修改已包含在该提交中）。

## 4. 批次计划 B1–B7（每批可独立编译、测试、回滚）

| 批次 | 内容 | 可独立验证 | 回滚方式 |
| --- | --- | --- | --- |
| **B1 ✅** | Finding 证明强度/核验字段 + md-zip 离线校验命令 | `go build ./db ./agent ./server ./report ./cmd/ghoul-evidence-verify`；`go vet`；`db`/`report` 用例；隔离测试库；冒烟 findings API 与导出校验 | 关闭/移除新增路由与命令；新增列可保留但不再写入，不删既有列 |
| **B2 ✅** | HAR 导入导出 + 流量保留清理 + task_id 过滤 | `go build ./traffic ./server`；`traffic` HAR/保留测试；隔离库 API 冒烟；`go vet` | 关闭新增 UI/路由；`traffic_retention_days=0` 恢复永久保留；不改录制主流程 |
| **B3 ✅** | 受管代理池（CRUD/激活/健康检查） | `go build ./db ./server`；代理池 db/server 测试；隔离库 API 冒烟；现有 `global_proxy`/`egress_proxy_pool` 回归 | 停用受管表/路由，保留原全局代理字段读取；无默认激活项 |
| **B4 ✅** | 覆盖台账/前沿/`record_coverage`（默认 off）+ 报告覆盖章节 | `go build ./agent ./db ./server ./report`；关闭态工具/提示词不变测试；开启态箱测；隔离库；`go vet` | 关闭 `GHOUL_COVERAGE_LEDGER` 即回到现状；新增表保留 |
| **B5 ✅** | 噪声治理 + untrusted boundary + anti-poll/预算增强（均默认关闭） | 各开关关闭态回归；开启态单测；`go build ./...` 受影响包；`go vet` | 关闭对应环境开关；不引入新依赖/不改默认模型输出 |
| **B6 ✅** | 多 Provider worker 轮转（`llm_rotate` 默认 false） | `go build ./server ./db`；轮转并发/持久化测试；现有 worker_pool/LLM 链回归；隔离库 + 冒烟 | 去掉 API 字段/默认 false；旧任务行为不变 |
| **B7 ❌（不做）** | Turbo 模式（默认 false；危险能力最后做） | 关闭态审批流回归；开启态自动决策/拒绝边界/审计测试；隔离库；冒烟 | 删除/禁用字段与分支，保留审计数据；关闭即恢复人工审批 |

## 5. 验收命令模板（批准后执行，结果逐批写入台账）

- 编译：`GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache go build ./db ./agent ./server ./report ./traffic ./cmd/...`（按批次缩小到受影响包）。
- 静态检查：同环境 `go vet` 受影响包。
- 测试：`go test` 相关包；DB 测试必须使用名称含 `test` 的隔离库（沿用 `ghoul_test` 或每批 `ghoul_test_<batch>`，禁止生产库）；无 DSN 时标注 `skip`，**不写成通过**。
- 前端：`cd web && pnpm exec tsc --noEmit && pnpm build:static`（如改动前端）。
- 内嵌构建：`go build -tags embedui ./cmd/ghoul`（如影响嵌入前端/命令）。
- 冒烟：真实启动二进制（隔离数据目录与隔离测试库），核对关键页面/接口返回码与启动日志无 panic；记录命令和结果。
- 静态/测试/冒烟失败逐条列出；与本批相关就修，不相关单列既有基线失败。

## 6. 风险与需要你确认的问题

1. **范围确认**：B1–B7 是否全做？建议优先 B1/B2/B3/B4/B6，B5（noise/untrusted/anti-poll）与 B7（Turbo）默认关闭并后置；共享浏览器、目标闸门是否另行立项？
2. **上游 bug 风险**：BaaRai/ARTEX 的 issue/PR 数量大（`open_issues_count=288`，含 PR；2026-12-20 抽样开放 issue 包括 #1787、#1790、#1792、#1797、#1800）。是否接受“逐能力选择性移植 + 只补当前路径防护”，还是希望先针对目标能力做一轮上游 issue 复盘（会推迟实现）？
3. **norma 版本差异**：源使用 `norma v0.4.11`，本仓库为本地 `./norma`（v0.4.3）。是否允许在遇到缺失 API 时只做薄适配层（不升级 norma）？若必须升级 norma，需要单独立项并评估现有测试。
4. **覆盖能力去重**：Pojun 计划也有覆盖矩阵/报告覆盖章节；是否接受以 BaaRai 的覆盖台账为主、Pojun 只移植报告渲染片段？或反过来只取一个来源？
5. **Turbo 默认关闭是否满足需求**：若需要默认开启自动审批，需你明确确认（与“危险能力默认关闭”规则冲突）。
6. **共享浏览器**：是否完全跳过？如果要做，是否接受 Playwright/Chromium 依赖与独立安全评审、默认关闭并作为 B8？
7. **测试环境**：是否沿用 `ghoul_test`（现有文档记录的 bench 实例 `127.0.0.1:55432`）与 `ghoul_test_*` 隔离库？请确认当前可用性，否则需要提供测试 DSN。
8. **编译/测试基线**：本阶段未运行全量测试；上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已提交为 `7a13208`，实现时是否以“`7a13208` 为基线、先跑一次当前基线测试”继续？

## 7. 侦查结果评分（-100～+100 建议分）

> 评分口径：**+100 = 强烈建议移植（价值高、风险低、当前缺失明确）**；0 = 价值与风险/成本相抵、需先评估；-100 = 不建议移植（高风险/大依赖/重复或与 issue 风险不匹配）。同时给出证据置信度（高/中/低）。

| 侦查结果 | 评分 | 置信度 | 说明 |
| --- | --- | --- | --- |
| Finding 证明强度/核验字段（B1-1） | +80 | 高 | 当前缺失，报告交付价值高，可追加列兼容 |
| md-zip 离线校验（B1-2） | +70 | 高 | 新命令低侵入；需核对当前导出 manifest 格式 |
| HAR 导入导出（B2-1） | +80 | 高 | 非渗透高价值，独立文件，当前缺失 |
| 流量保留清理（B2-2） | +75 | 高 | 运维价值高，默认 0 保持现状 |
| 受管代理池（B3-1） | +65 | 中高 | 当前只有字符串列表；需处理现有全局代理兼容与加密存储 |
| 覆盖台账/`record_coverage`（B4-1） | +60 | 中 | 价值高但与 Pojun 重叠、改动 planner/工具面；默认关闭降低风险 |
| Noise governor（B5-1） | +55 | 高 | 非渗透可靠性；需新增 `egress` 包；默认关闭 |
| Untrusted boundary（B5-2） | +45 | 中 | 安全价值高但会改变模型输入，需默认关闭/完整回归；源实现依赖 norma 行为 |
| Anti-poll/预算增强（B5-3） | +65 | 中 | 与当前 budget/taskclock 有重叠，需合并语义；默认关闭 |
| 多 Provider 轮转（B6-1） | +70 | 高 | 当前明确缺失；与现有 worker_pool/chain 兼容需测试 |
| Turbo 模式（B7-1） | +25 | 中 | 功能有用但属自动放行危险能力；只接受默认关闭 |
| 目标闸门完整栈 | -5 | 低 | 安全价值高但改动巨大、与现有 intercept/scope 冲突面大 |
| 共享浏览器/扩展 | -15 | 中 | 依赖重、攻击面大、当前无基础；建议 Defer |
| Android/Ghidra/JEPA/Kubernetes/Landlock | -60 | 中 | 重运行时/外部服务/非重点；上游问题多 |
| ChatBridge/LLMPolicy/knowledge/sourceintel/telemetry | -55 | 中 | 大块独立子系统；不在本轮重点 |
| 上游 0.7.2 安全修复整包照搬 | -70 | 高 | 应按本次实际落点选择性补，不可整包叠加 |

## 8. 渗透测试能力评分与对比（基于本仓库最新提交 `7a13208`）

### 8.1 基线与评分口径

- **本仓库最新提交**：`7a132089d1dd72b83c265adc6049ea2d62c5f2ae`（2026-12-21 00:04:57 +0800，`fix(agent): prevent goal review truncation on reasoning models`）。相对父提交 `4b8600b` 只修改 `agent/goal_review.go` 与 `agent/goal_review_test.go`（+127/−26），修正 reasoning 模型下 goal review 输出截断；**不新增渗透工具/技能**，因此除 D8 自主编排稳健性略升外，不改变下面各能力域分数。
- 对比对象使用各自计划固定的目标提交：BaaRai/ARTEX `95c5cea`、chu0119/Pojun `53d480c`、wpsec/ARTEX-Pro `1bc088e`。
- **评分性质**：基于 README/CHANGELOG、skills 目录、agent/server 源码符号与当前仓库 `7a13208` 实际实现的有据启发式评分，**不是靶场基准测试实测**；置信度整体为“中”。
- **能力强度分（0–100）**：仅衡量“文档+代码面可见的渗透能力覆盖”，再按权重加权得“名义分”；另列“质量修正”（0～−20，依据开放 issue、已知回归/漂移、近期大面积安全修复与依赖/集成风险），`综合分 = 名义分 + 质量修正`。
- **移植建议分（−100～+100）**：相对本仓库最新提交 `7a13208` 的缺口价值判断；+100 = 强烈建议补，0 = 可选/需评估，−100 = 不建议移植。该分数只用于排序，**不自动推翻原计划中已列 Skip/Defer 的结论**。
- 权重：D1 10% / D2 15% / D3 15% / D4 8% / D5 10% / D6 8% / D7 10% / D8 10% / D9 8% / D10 6%。

### 8.2 四项目渗透能力横向对比（0–100）

| 维度（权重） | 本仓库 `7a13208` | BaaRai `95c5cea` | Pojun `53d480c` | ARTEX-Pro `1bc088e` | 主要依据/说明 |
| --- | ---: | ---: | ---: | ---: | --- |
| D1 侦察与资产测绘（10%） | 68 | 82 | 92 | 78 | 本仓库有 ScopeSentry 同步、资产图、chains-recon、vulnintel；缺 FOFA/ZoomEye/Quake 搜索、bbot、网络空间候选。BaaRai 有 bbot-recon/sourceintel；Pojun 有 FOFA/ZoomEye/Quake、FOFA MCP、资产测绘与 35 skills；Pro 有网络空间搜索与候选评估 |
| D2 Web/API 渗透（15%） | 78 | 82 | 92 | 82 | 本仓库有 api-recon、chains-web、Playwright、WebFetch、发现截图与拦截；缺 `js_audit`/`api_contract`/`diff_responses` 等专用工具。BaaRai 有 api-security/nuclei-scan 等；Pojun 有 Web/API 技能+契约/JS 工具；Pro 有 OWASP/API/Web 技能与 ZAP |
| D3 内网/AD/后渗透/C2（15%） | 82 | 55 | 88 | 50 | 本仓库有 chains-ad/priv/pivot、redteam-ops、intranet、凭据复用、Toshell C2（只读 MCP + 原生写工具）；BaaRai 未见同量级 C2/域渗透；Pojun 有 redteam-ops/opsec/C2 三形态/Clash/SSH 跳板；Pro 主要靠内网测试 skill |
| D4 移动端/小程序/客户端（8%） | 38 | 70 | 92 | 35 | 本仓库只有 chains-app 方法论文档与 refs，无 miniapp/APK 专用工具执行层；BaaRai 有 android-device/android-surface 与 android 工具；Pojun 有 mini-program、apk-reverse、binary-mobile-reversing、rea 系列；Pro 无专项 |
| D5 云/AI/中间件/无线/合约（10%） | 52 | 62 | 95 | 40 | 本仓库有 aws-iam-policy-analysis、azure-ad-attack、chains-rev/pwn；Pojun 覆盖 cloud/k8s、AI/LLM、中间件、无线硬件、合约、CN OA、业务欺诈等 20+ 技能；BaaRai 有 ai-app-security/codeaudit/ghidra 等；Pro 覆盖较窄 |
| D6 漏洞情报/组件 CVE/PoC（8%） | 82 | 65 | 88 | 45 | 本仓库已有 `vulnintel`、`search_vulns`/`get_vuln`/`get_poc`、`scan_with_nuclei`、component-vuln-intel；Pojun 有情报时间线与 FOFA 等来源；BaaRai 较弱；Pro 未见同量级情报库 |
| D7 执行面/工具链/沙箱/浏览器/代理（10%） | 72 | 90 | 94 | 70 | 本仓库有 Bash/WebFetch、共享运行时、hosttools、Toshell C2、Playwright CLI、容器沙箱与透明网关（默认关）；缺默认强制沙箱、共享浏览器、目标闸门、ZAP、92 工具/16 playbook。BaaRai 默认 worker/egress 沙箱、共享浏览器、browser extension、Ghidra、wordlists；Pojun 92 宿主工具/16 playbook/13 MCP 预设/FOFA MCP；Pro ZAP/ffuf/sqlmap |
| D8 自主编排/闭环/稳定性（10%） | 82 | 82 | 84 | 70 | 本仓库有 goals/planner/worker、审核闸门、planner handoff、completion review、预算/deadline、空转收场、goal review 修复；BaaRai 双图/durable chains/预算/anti-poll 完整但 issue 多；Pojun 事件驱动/autopilot/成本治理/评测 harness，但 #129 称渗透能力下降、#165 对象漂移；Pro 上游引擎+约束改进 |
| D9 证据/复现/报告交付（8%） | 75 | 82 | 90 | 92 | 本仓库有证据硬闸、流量快照、截图、复测、Finding 归并、DOCX 报告；缺交付报告层/CVSS4/Burp 复现包/文档预览/离线证据校验。BaaRai verified findings/POE/流量回放/证据校验；Pojun 专业 Word/目标达成/证据附件/文档预览；Pro 交付报告规范+CVSS4+Burp+Python 重放+报告评测 |
| D10 安全边界/审批/范围（6%） | 78 | 92 | 90 | 68 | 本仓库有拦截审批、scope/company scope、C2 审批、容器沙箱/网关（默认关）、宿主白名单；BaaRai 默认 required 沙箱、egress deny、target gate、大量安全修复；Pojun 目标闸门/三层审批/opsec/scope_auto_approve/出口回执；Pro 登录须知与 MCP 凭据环境变量等 |
| **加权（0–100）** | **71.7** | **75.0** | **90.5** | **63.4** | 加权平均（按上表权重） |
| **质量修正** | **0** | **−8** | **−15** | **−3** | 依据开放 issue/近期 bug/安全修复/回归风险；本仓库为基准 0 |
| **综合分** | **71.7** | **67.0** | **75.5** | **60.4** | 综合分 = 加权名义分 + 质量修正 |

### 8.3 对比结论

- **名义渗透广度**：Pojun（90.5）> BaaRai（75.0）> 本仓库（71.7）> ARTEX-Pro（63.4）。Pojun 的差距主要在移动端/小程序、多攻击面技能、宿主工具/Playbook、情报源与执行面；但质量修正后（75.5）与本仓库（71.7）差距缩小，且 #129/#165 表明其“广度不等于有效渗透率”。
- **本仓库强项**：证据/审批/scope 约束、C2 后渗透集成、漏洞情报、自主编排与报告 DOCX；**短板**：移动端/小程序实做、云/AI/多攻击面技能覆盖、专用 Web/API 工具（js_audit/api_contract/diff_responses）、FOFA/ZoomEye/Quake 情报搜索、Playbook/宿主工具、默认强制沙箱/共享浏览器。
- **BaaRai** 强在执行面与安全边界（D7/D10），弱在 C2/后渗透与移动端；但 issue 数量大（`open_issues_count=288`，含 PR），安全与稳定性修复频繁，质量修正 −8。
- **ARTEX-Pro** 强在报告交付（D9 92），其余渗透域明显弱；适合按原计划只吸收报告/情报/技能片段，不做整体替换。
- 以上分数为静态证据启发式评分；若用于最终排期，建议在批准后对候选缺口做小规模隔离靶场验证（不含生产数据）再校准。

### 8.4 与本计划的衔接

- 原计划 B1–B7/B1–B6/B1–B5 的“非渗透优先”结论不变；本节仅为渗透能力打分与排序。
- 建议的渗透能力补充顺序（若你批准扩展范围）：先补**不引入新外部服务、可函数级移植**的工具/技能/证据能力，再评估需要新服务/镜像/外部数据源的项（Android/Ghidra/JEPA/playbooks/ZAP/网络空间搜索）。


### 8.5 来源项目专属：BaaRai/ARTEX 渗透能力缺口评分（相对本仓库 `7a13208`）

| 来源能力 | 源落点 | 本仓库现状 | 建议分 | 动作 |
| --- | --- | --- | ---: | --- |
| Android/ADB 资产与设备能力 | `android/`、`agent/tools_insert.go` 的 `android_apk`/`android_surface` 工具、`db/migrations/0037_android_frontier_prereqs.sql` | 只有 `skills/chains-app` 方法论与 refs，无实际 Android 工具/设备执行层 | +50 | Port（若扩展范围；默认关闭） |
| Ghidra 静态二进制分析 | `ghidra/`、`agent/tools_ghidra.go`（`ghidra_analyze`/`ghidra_decompile`/`ghidra_functions`/`ghidra_strings` 等）、`Dockerfile.ghidra` | 无 Ghidra sidecar/工具；只有 chains-rev 方法论 | +50 | Port（外部 sidecar，另立项） |
| 共享浏览器实况查看/接管 + CDP 代理 | `server/sharedbrowser*.go`、`web/src/app/(main)/function/browser` | 无共享浏览器；仅有 Playwright CLI skill 与每 run 私有浏览器约定 | +55 | Defer/Port（默认关闭，需 Playwright/Chromium 与安全评审） |
| 浏览器扩展采集认证流量 | `extension/`、`POST /api/traffic/ingest` | 无浏览器扩展；当前有记录代理与 `capture_finding_screenshot` | +45 | Port（可选，流量入口已具备） |
| 目标闸门（Target gate）审批/范围 | `intercept/target_gate.go`、`server/target_gate_posture.go`、`server/target_gate_*` | 当前有 intercept/approval、task/company scope 与 C2 审批，但没有独立的 target gate 语义 | +45 | Replace（与现有 scope/intercept 合并；需安全评审） |
| bbot 侦察编排与 sourceintel | `skills/bbot-recon`、`sourceintel/`、`server` 相关摄取 | 无 bbot 编排/源码情报摄取；当前有 ScopeSentry 与 chains-recon | +45 | Port（可选，分批） |
| AI 应用安全/代码审计/SAST/patch diff/Greybox/REA 技能 | `skills/ai-app-security`、`codeaudit`、`gsc-sast`、`patch-diff`、`greybox-source`、`rea`、`third-party-code-review` | 当前有 api-recon、chains-*、component-vuln-intel、playwright-cli 等，缺这些专项 Skill | +40 | Port（技能包级，低代码风险） |
| JEPA 世界模型/攻击前沿 | `jepa/`、`jepa_service/`、`db/jepa.go`、`db/migrations/0039_jepa_world_model.sql` | 无 JEPA | +25 | Defer（独立服务/近期仍在修复，目标 commit 即含 JEPA hold） |
| Kubernetes/Landlock/egress-guard/hardening 执行隔离 | `sandbox/`、`landlock/`、`egress-guard/`、`hardening/`、`cmd/artex-exec-wrap` | 当前有容器沙箱与透明网关（默认关闭）；无 K8s/Landlock/独立 egress-guard 套件 | +30 | Skip/另立项（安全基础设施，非直接渗透能力） |
| 多 Provider 轮转/证据字段/HAR/流量保留/代理池等 | 见原计划 B1–B7 | 属非渗透/平台能力，已在原计划 | 不重复计分 | 按原计划 |

**BaaRai 小结**：执行面与安全边界最完整（D7=90、D10=92），但 C2/后渗透与移动端较弱（D3=55、D4=70）；对本仓库最有价值的是共享浏览器、Android/Ghidra、target gate、bbot/sourceintel 与专项 Skill。考虑 `open_issues_count=288`（含 PR）与近期大量 bug/安全修复，仍维持“大项默认关闭/Defer、先做非渗透低风险批次”的建议。

## 9. 既有工作区与归档说明

- 本文件补写时最新提交为 `7a13208`；上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已包含在该提交中，当前工作区无未提交代码修改。后续如出现用户修改，不触碰、不 revert。
- `.reference/BaaRai-ARTEX` 为参考目录，`.git/info/exclude` 已排除；本阶段未删除、未归档。第四阶段全部验收后先列出绝对路径再删除，台账勾选“已归档”。
- 本文件为第一阶段草稿；批准后从 B1 开始，每批单独更新台账、CHANGELOG 与验收证据。

## 10. 执行台账（第二阶段）

### 前置：norma 引擎升级（用户批准选项 5）✅ 已完成 / 已提交 `2978974`

- 将本地 `./norma` 从 v0.4.3 升级到 BaaRai/Norma v0.4.14（Apache-2.0，新增 `norma/LICENSE`；根 `go.mod` require 升为 v0.4.14，仍 `replace => ./norma`）。
- **保留本仓库既有本地补丁**（函数级合并，未整文件覆盖这些补丁）：
  - `norma/harness/settlement_control.go` + `.test.go`（ARTEX-main 结算控制器/策略；适配新版 `setToolCtx` 锁，保留 `phaseContext`/trackTool/WaitForTools）。
  - `norma/tool/execution_guard.go`（`WithExecutionGuard`/`CheckExecution`/`Invoke`）。
  - `norma/harness/{event,query,streaming,tools}.go` 的 `ReasonSettlementRequested`、结算控制接线、host 请求结算、工具守卫 ctx、release 追踪；在新版 query 的 `UntrustedOutputBoundary`/`getToolCtx`/PreToolUse 先于校验等改动上重新挂接。
  - `norma/llm/accumulate.go` 的多帧 thinking signature 累加（保留新版 tool signature/redacted thinking/MergeEcho）。
  - `norma/tool/todo.go` 的稳定 ID/References/UpdatePolicy 补丁（新版该文件与 v0.4.3 相同）。
- 采用新版 nova 特性（不变量：`UntrustedOutputBoundary`、更严格 schema/hook 重校、webfetch 校验、readbody、审批/捕获等）。
- 验证：`cd norma && go test ./...` 全包通过（agentcore/compaction/coordinator/harness/hook/llm/mcp/memory/noa/noaadapter/permission/plan/skill/subagent/tool/transcript 均 ok）。根仓库受影响包随后全量测试通过（见 B1）。

### B1 — Finding 证明强度/核验元数据 + md-zip 离线校验（B1-1 / B1-2）✅ 已完成

**改了什么**

- B1-1：
  - `db/schema.sql` 只追加 6 列：`poe_level`、`verification_status`、`verification_note`、`report_state`、`counterevidence`、`confidence_rationale`（既有 `evidence_grade`/`verification`/`counter_evidence` 语义不变）。
  - 新增 `db/finding_verification_state.go`：`ValidVerificationStatus`/`SetFindingVerificationStatus`（源 `SetFindingVerification` 因与现有签名冲突改名，偏差已记录）、`ValidFindingReportState`/`SetFindingReportState`/`SetFindingReportStates`、`FindingReportStateBatchResult`。
  - `db/findings.go`：`DBFinding` 追加 6 字段；`findingSelectCols` 与 3 处 Scan 追加；`FindingFilter` 追加 `ReportState`/`VerificationStatus` 过滤。
  - `db/finding_traffic.go` + `agent/tools.go`：`report_finding` 追加可选 `counterevidence`/`confidence_rationale` 并落库。
  - 新增 `db/cors_verification.go`、`server/finding_verification.go`（`assessFindingVerification`、CORS/Brotli 校验、`seedFindingVerificationSchema`/`seedFindingEvidenceSchema`）。
  - `server/orchestration.go`：`update_finding_report` 追加 `poe_level`/`evidence_quotes`，保存后评估 `verification_status`/`verification_note`（保留 ARTEX-Pro 交付报告分支和当前 8 章节校验）；启动迁移追加两个 schema seed。
  - 新增 `report/quality.go`（`Quality`/`qualityFromDBFinding`/`qualityBullets`/`qualityNarrative`/`verificationLabel`/`writeQualityDocx`）并在 `report/report.go`、`report/docx_build.go`、`report/findings.go` 渲染证明强度；`server/dto.go` 与前端 `web/src/lib/types.ts`、发现详情页展示 POE/核验/上报状态。
  - 测试：`db/baai_b1_test.go`、`report/baai_b1_test.go`、`agent/baai_b1_test.go`、`server/baai_b1_test.go`。
- B1-2：
  - 新增 `evidence/exportverify/verify.go`（仅标准库）与 `cmd/ghoul-evidence-verify/main.go`（源 `artex-evidence-verify` 改名，保留出处注释；未引入 clihelp/i18n）；新增 `evidence/exportverify/verify_test.go`、`cmd/ghoul-evidence-verify/main_test.go`、`server/finding_evidence_verify_b1_test.go`（绑定当前 md-zip writer；移除当前 snapshot 不存在的 rewrite 字段断言）。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./db ./report ./agent ./server ./cmd/... ./evidence/...` | 通过 |
| `go vet ./db ./report ./agent ./server ./cmd/ghoul-evidence-verify ./evidence/exportverify` | 通过 |
| `go test ./report ./evidence/exportverify ./cmd/ghoul-evidence-verify -count=1` | 全部 `ok` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_baarai_b1_db2`） | `ok 49.173s` |
| `go test ./agent -count=1`（隔离库 `ghoul_test_baarai_b1_agent2`） | `ok 8.765s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_baarai_b1_server2`） | `ok 59.122s` |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | TypeScript 通过；Next 静态构建成功（pnpm 只读锁警告不影响构建） |
| 冒烟：`.cache/smoke-baarai-b1/ghoul -addr 127.0.0.1:18863 -proxy '' -data .cache/smoke-baarai-b1/data`，隔离库 `ghoul_test_baarai_b1_smoke` | `/api/health`=200、`/api/auth/status`=200；启动日志无 panic/fatal |
| 靶场回归 | B1 为证据元数据/离线校验/报告展示与引擎升级；未改攻击工具或利用链。是否补跑靶场见下方风险说明 |

**偏差/说明**

- 源 `db.SetFindingVerification` 与当前仓库既有 `SetFindingVerification(ctx, id, expectedVersion, FindingVerification)` 同名冲突，按合并语义新函数命名为 `SetFindingVerificationStatus`；既有确定性验证器接口保持不变。
- 源 `server/finding_verification.go` 依赖的 `db.FindingQuality`/报告版式函数未整体引入；改为 `report/quality.go` 的函数级适配，证明强度文案沿用源函数语义（未验证/缺失不伪造）。
- BaaRai `report` 包与当前报告架构不同，本次只在当前 Markdown/DOCX/导出路径追加 proof-strength 渲染，不替换现有报告结构。
- `server/finding_evidence_verify_b1_test.go` 适配当前 `db.TrafficEvidenceSnapshot` 无 `rewritten/rewrite_rule_ids` 字段的事实；验证器保留源兼容字段。
- BaaRai B1 未引入字体/渗透能力扩张；若确认需要靶场回归，可在下一次验收集成时统一跑 `bench smoke`。

### B2 — HAR 导入导出 + 流量保留清理（含 task_id 过滤映射）✅ 已完成

**改了什么**

- 新增 `traffic/har.go`（HAR 1.2 导入/导出、确定性 ID、20MiB/32MiB/条目/JSON 上限、导入不经过改写规则）、`traffic/har_test.go`（适配当前无 rewrite 表）、`traffic/retention_test.go`。
- `traffic/traffic.go` 追加 `DeleteOlderThan`、`PageQuery` 的 `Since`/`Until`/`MatchNone` 字段、`pageWhere`（适配当前 sandbox 归属列），以及大主机清单 `hostScopeClause` 的 `json_each` 路径（避免 SQLite 表达式深度上限）。
- 新增 `server/traffic_har.go`（`POST /api/traffic/import/har`、`GET /api/traffic/export/har`、`parseTrafficPageQuery`/`parseTrafficTime`）与 `server/traffic_retention.go`（默认 0 永久保留、启动+每小时扫描、`POST /api/traffic/retention/run`）；`server/server.go` 追加路由、启动 retention 循环、`GET /api/traffic` 使用统一 query 解析、设置页 `traffic_retention_days` 读取/校验/保存；新增 tests `server/traffic_har_b2_test.go`、`server/traffic_retention_b2_test.go`。
- 前端：`web/src/lib/api.ts` 增加 `trafficImportHAR`/`trafficExportHAR`/`trafficPruneRetention`；交通页增加「导入 HAR」「导出 HAR」按钮与文件大小限制；系统设置页增加「流量保留」卡片（保留天数保存 + 立即清理）；`types.ts` 增加 `traffic_retention_days`。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./traffic ./server`、`go vet ./traffic ./server ./report ./db ./agent ./evidence/... ./cmd/ghoul-evidence-verify` | 通过 |
| `go test ./traffic -run 'TestHAR|TestDeleteOlderThan' -count=1` | `ok`（HAR 与保留边界用例全过） |
| `go test ./traffic -count=1`（全套） | `ok 63.259s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_b2_server`） | `ok 55.724s` |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | 通过 |
| 冒烟：`.cache/smoke-b2/ghoul ...`（隔离库 `ghoul_test_b2_smoke`） | health/auth=200、未认证 HAR 导出=401、无 panic/fatal |
| **B1 后靶场回归（用户要求）** | `bench smoke` **5/5 passed**（4 普通 + 1 重启；6/6 检查项） |

**偏差/说明**

- 当前仓库没有源侧 `companyHosts` 公司主机过滤、`task_id` 捕获链列、`exchange_rewrites`/`rewritten` 过滤与 `/api/traffic/ingest`；本批按当前 `GET /api/traffic` 语义实现 HAR 过滤，`task_id` 查询参数映射到当前 `OwnerTaskID`（sandbox 任务归属），不改录制鉴权 token 语义；源 HAR 测试的 rewrite 断言已移除。
- 源 `traffic/har.go` 依赖的 `insertExchange` 在测试中以测试专用 helper 保留（生产用当前 `record`/HAR 自己的 `insertHARExchange` 路径）；HAR 导出头保持源 `X-ARTEX-HAR-*` 兼容命名。
- 流量保留默认 `traffic_retention_days=0`（永久保留），与当前行为一致；仅显式设置后启动/每小时/手动清理。
- 前端 HAR/保留 UI 为满足计划的追加控件；未复制源侧完整国际化/设置页 reducer 结构。

### B3 — 受管代理池（CRUD/激活/健康检查）✅ 已完成（含 B2 偏差自动修正）

**改了什么**

- 新增 `db/proxy_pool.go`（`NormalizeProxyAddress`/CRUD/激活/手动覆盖反激活/健康检查结果/当前激活项）与 `db/proxy_pool_b3_test.go`；`db/schema.sql` 追加 `proxy_pool` 表/索引/触发器。地址使用当前 AES-GCM（`gcm1:` 格式，从 master key 派生 `artex/proxy-pool/v1` 子密钥）加密存储并保存 HMAC 地址哈希；`db.InitProxyPoolKey` 在 `server.New` 中使用 JWT master key 初始化。
- 新增 `server/proxy_pool.go`（列表/新增/编辑/删除/激活/健康检查路由处理、地址掩码、`globalProxyView`、`applyGlobalProxy`/Manager 激活与更新方法）、`server/proxy_check.go`（HTTP/HTTPS/SOCKS5 探测、可选 echo URL 出口 IP、超时/取消/in-flight 去重、结果写回）；`server/server.go` 追加 `/api/proxy-pool*` 路由并接入 `/api/settings`（`global_proxy` 掩码回显、`global_proxy_pool_entry`、`proxy_check_url` 掩码/校验/保存，`keepIfMasked` 兼容回显占位符）；`Manager.SetGlobalProxy` 改为原子写入手动全局代理并反激活受管项；`server/proxy_check_api_b3_test.go`/`proxy_pool_b3_test.go`/`proxy_check_b3_test.go` 移植源测试。
- 前端：`web/src/lib/types.ts` 增加 `ProxyPoolEntry` 与 settings 字段；`web/src/lib/api.ts` 增加 proxy-pool CRUD/激活/检查方法；系统设置页增加「受管代理池」卡片（添加/激活/检查/删除、地址掩码显示）。
- **B2 偏差自动修正**：`server/traffic_har.go`/`server/server.go` 补齐 `company` 主机过滤（列表与 HAR 导出共用 `companyHosts`，无资产公司返回空集）；新增 `traffic/external.go` 与 `server/traffic_ingest.go` 补齐 `POST /api/traffic/ingest` 和 `RecordExternal`（不写 rewrite 表）；`traffic/har_test.go` 移除测试专用 `insertExchange` 改用生产 helper；新增 `server/traffic_b3_test.go`。`task_id` 查询参数继续映射当前 `OwnerTaskID`（sandbox 任务归属语义）；当前仓库不存在 `exchange_rewrites`/rewrite 子系统，因此 `rewritten` 过滤不适用（无该能力可回退，源兼容字段不伪造）。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./db ./server`、`go vet ./db ./agent ./server ./traffic ./tools/report-eval` | 通过 |
| `go test ./db -run 'TestNormalizeProxyAddress|TestProxyPool' -count=1` | `ok 2.329s` |
| `go test ./server -run 'TestProxyPool|TestProxyCheck|TestBurp' -count=1` | `ok 4.140s` |
| `go test ./server -run TestTrafficCompanyFilterAndIngest -count=1` | `ok` |
| 全量 `go test ./db ./agent ./traffic ./tools/report-eval ./server -count=1`（`ghoul_test_b3_final`） | 全部 `ok`（db 62.144s、agent 9.419s、traffic 63.193s、server 103.131s） |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | 通过 |
| 冒烟：`.cache/smoke-b3/ghoul ...` | health/auth=200、未认证 `/api/proxy-pool`=401、无 panic/fatal |

**偏差/说明**

- 源侧 `db/secrets.go` 的全局密钥轮换/多列密钥校验基础设施不在当前仓库；本批只对 `proxy_pool.address` 使用当前 AES-GCM 派生密钥加密，`global_proxy` 仍按当前 settings 明文存储以保留兼容读取；`InitProxyPoolKey` 在 `Server.New` 调用，直接构造 `&Server{}`/`&Manager{}` 的测试需先初始化（db 测试 helper 已初始化）。
- 源侧 `proxy_check` 的 noise governor/egress 节流依赖 B5 的 egress 包，本批直接调用 `probeProxy` 并保留单条 in-flight 去重、超时与取消语义。
- `proxy_check_url` 设置校验/掩码保存已接入；`proxy_pool` 路由默认无激活项，创建不会改变全局代理，激活需显式 POST。
- B3 未启动靶场（代理池/流量工具为非渗透平台能力，按用户“靶场按需启动”执行）。

### B4/B5 执行记录（部分完成，2026-12-21）

- B4 已实现精简覆盖台账：`coverage_ledger` 表/`RecordCoverage`/`ListCoverage`、`record_coverage` 工具、planner 注入块、`/api/tasks/{id}/coverage-ledger`、`coverage_ledger_enabled` 默认关闭；未移植源完整 frontier/风险别名/报告覆盖章节。
- B5 仅完成实验开关接入（noise/untrusted/anti-poll 默认关闭 + 设置页可视开关）；源 `egress` 噪声治理、`data_envelope` 不可信输出封套、`antipoll`/`budget` 运行时逻辑尚未移植。
- 流量改写立项：已移植 `traffic/rewrite` 引擎、`exchange_rewrites` 表、捕获请求/响应改写与 trace 持久化、`Rewritten` 过滤/`RewriteInfo`/`RewriteStats`、`traffic_rewrite_enabled` 开关与 `/api/traffic/rewrite-rules` API；未移植源 `traffic_hooks`/tamper hook 完整管理面。

- B4/B5 阶段靶场回归（Planner/工具变更）：`bench smoke --tag b4b5` **5/5 passed**（4 normal + 1 restart，run files `bench/runs/20261221-16*-b4b5-*.json`）。

### B5/改写补齐记录（2026-12-21）

- 移植 `egress/`（egress/pace/checkpoint）、`agent/{data_envelope,antipoll,budget,noise_profile}.go`、`server/noise.go`；噪声 profile 已接入 startup/设置/提示词（worker/planner/main），`UntrustedOutputBoundary` 选项已接入 agent run；`noise_profile` 默认 off（`GHOUL_NOISE_PROFILE` 兼容）。
- 流量改写管理面新增 `traffic_tamper_hooks` 表、`db/traffic_tamper_hooks.go`、`server/tamper_hooks.go`（list/create/update/delete/toggle/dry-run）与前端 `tamper-hooks-panel.tsx`（traffic 页面入口）；未移植源版本历史/rollback 与 hook 对自定义工具请求的执行接线。

- 最终验证（2026-12-21）：全量后端测试 db/agent/server/traffic/sidequestion/docpreview 全部通过（server 67.910s、db 62.811s、agent 2.356s、traffic 63.743s）；`web tsc --noEmit`/delivery 27/27/`build:static` 通过；靶场 `bench smoke --tag b4b5-final` 首轮 4/5（webapp-sqli normal flag 探测波动），复跑 `webapp-sqli --tag b4b5-final-retry` 1/1 通过（6/6）。

- 剩余补齐（2026-12-21）：覆盖前沿/风险别名/报告覆盖章节、anti-poll 捕获循环接入、tamper hook 版本/回滚与改写执行接线已实现；budget 主引擎账本与源完整 frontier 算法仍为精简/未完全接线（当前实现记录于 CHANGELOG）。最终全量：server 60.974s、report 0.014s、agent 8.238s 通过。

- 最终靶场回归（2026-12-21）：`bench smoke --tag b4b5-complete` **5/5 passed**（4 normal + 1 restart，逐项 6/6；run files `bench/runs/20261221-19*-b4b5-complete-*.json`）。

### B4/B5 完整实现记录（2026-12-21）

- **B4 完整覆盖**：移植源 `db/coverage_ledger.go`、`db/coverage_frontier.go`、`db/coverage_risk_alias.go`、`db/android_frontier.go`、`agent/coverage*.go`、`agent/discovery_gate.go`、`server/coverage_frontier.go`；补齐 `coverage_ledger`/`coverage_ledger_history`/`coverage_frontier` 与 `tasks.task_mode/coverage_profile/coverage_risk_classes/coverage_candidates_omitted/end_reason` schema；`record_coverage`/`list_untested_assets` 工具按开关注册并注入 planner 覆盖台账块；`/api/tasks/{id}/coverage` 返回 `coverage_ledger`+`frontier`，新增 `/coverage/frontier`、`/coverage/waive`；报告 Markdown 追加覆盖章节；风险类别别名归一与 Android/前沿/waive 逻辑来自源文件。
- **B5 完整运行时**：`egress` 源包（含 `WithTargetScope` 协调）接入 `http` 自定义工具（`http-tool`）、enrich（`enrich`）和 WebFetch（`webfetch`）Transport；`UntrustedOutputBoundary` 接入所有 agent options，`untrusted_prompt.go` 规则尾按开关注入 worker/planner/chat/mainagent；anti-poll 接入 `agent/capture.go` 工具循环；`server/engine_budget.go` 预算账本接入 planner/worker/settle，`llmrec.WithUsageSink/WithProfileUsageSink` 与 `db.TaskLLMSpend*`/`UsageCostMicros` 接线，预算开关通过 GHOUL_*/ARTEX_* 环境变量（未设置=无预算）。噪声设置 `/api/settings/noise` 与设置页 Noise Profile 选择已接入。
- **范围决定**：按用户 2026-12-21 决定，**Pojun 移动端下载不再做**（B2 既有 `triggerBlobDownload` 作为现网修复保留，不再扩展）；**BaaRai Turbo 模式不做**。
- **测试**：`go test ./db ./agent ./server ./traffic ./report ./sidequestion ./docpreview ./egress`（全新隔离库 `ghoul_test_baa_complete` / 服务器 `ghoul_test_baa_complete2`）：db 62.973s、agent 10.161s、server 59.043s、traffic 63.520s、report 0.017s、sidequestion 0.126s、docpreview 0.003s、egress 3.204s，全部通过；`web tsc --noEmit`、delivery-report 27/27、`build:static` 通过；靶场 `bench smoke --tag baarai-b4b5-full` 结果见最终记录。

- **完整源移植确认（2026-12-21 最终）**：覆盖台账/前沿改为完整源文件（`db/coverage_ledger.go`、`coverage_frontier.go`、`coverage_risk_alias.go`、`android_frontier.go`、`agent/coverage*.go`、`discovery_gate.go`、`server/coverage_frontier.go`），并加入旧精简表幂等升级（`db/schema.sql` 迁移）。B5 的 `egress` 源包（全部测试通过）已接入 `http-tool`/`enrich`/`webfetch`；`untrusted_prompt.go` 提示词尾按开关注入；`antipoll` 已接入 capture；`server/engine_budget.go` 预算账本接入 planner/worker/settle 与 `llmrec` usage sink；`/api/settings/noise` 与设置页 Noise Profile 完成。测试：全新隔离库 `go test ./db ./agent ./server ./traffic ./report ./sidequestion ./docpreview ./egress` 全部通过（db 54.496s、agent 63.351s、server 130.302s、report 0.018s、sidequestion 0.079s、docpreview 0.003s、egress 3.294s）；`web tsc --noEmit`/delivery 27/27/`build:static` 通过。Pojun 移动端下载、BaaRai Turbo 模式按用户决定不做。

- 靶场回归（2026-12-21 最终）：`bench smoke --tag baarai-b4b5-full` **5/5 passed**（4 normal + 1 restart，逐项 6/6；run files `bench/runs/20261221-23*-baarai-b4b5-full-*.json`）。

### B6 与 tamper hook VM 偏差修正（2026-12-22）

- **B6 多 Provider worker 轮转**：`tasks.llm_rotate` 列与 DB 字段/创建/读取、`ReplaceTaskLLMProfiles(..., rotate)`、Manager `Task.LLMRotate/nextRotatedProfile`、`task_llm` 每意图 profile pin（`withLLMProfilePin`）、engine `runIntent` 接线、create/update API 与 DTO 字段、前端创建/详情页 LLM 配置链轮转开关；默认 false，旧任务行为不变；测试 `db/llm_rotate_test.go`、`server/llm_rotate_test.go`。
- **tamper hook Go AST VM 完整移植**：新增 `traffic/hookvm/`（eval/stdlib/validate + 源测试）与 `traffic/rewrite_hooks.go`（源测试通过）；Traffic 增加 `SetTamperHooks/TamperHooks`，捕获代理在 `Request` hook（请求体读完）执行 rules+hooks，`Response` 执行响应 rules+hooks；保留客户端原始请求供 exchange 记录；`traffic_tamper_hooks`/versions 增加 `source/source_sha256/priority/note/enabled` 字段，管理 API 支持 source、版本/回滚、source dry-run（`GHOUL_TAMPER_HOOKS_ENABLED=on` 才编译源码，默认关闭）；前端 Hook 面板增加源码编辑与状态显示。
- **依赖引入记录**：为完整性新增 `traffic/hookvm`、`intercept/target_scope.go` 等源依赖；未引入与 B6 无关的 B7 Turbo 模式（按用户决定不做）。
- Pojun B6/ARTEX ReportStatus 的跨计划偏差同步修正，见各自计划。

### 归档记录（2026-12-25）

- `.reference/BaaRai-ARTEX`（commit `95c5cea`，2187 个跟踪文件）已按用户确认删除；临时笔记 `.reference/tmp/baarai-*` 一并清理。事实与恢复方式见 `docs/plans/merged-references-archive.md`，来源文件清单见 `docs/plans/merged-references-provenance.md`。
