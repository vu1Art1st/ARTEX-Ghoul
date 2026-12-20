# artex-ld 吸收计划（函数/包级移植）

> 状态：**最终计划，待批准**。第一阶段只读侦察 + 5 篇开发团队文章研读已完成；本文件是唯一新增产物，未改动任何业务代码。
> 来源：`https://github.com/IcebergN2026/artex-ld`，固定 `f89a374ec899eb2f06c3c83087493a760c1d465e`
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

---

## 0.0 决策记录（2026-12-18，用户已拍板）

| 项 | 结论 |
| --- | --- |
| Q1 范围 | **0.1.8 特性不整体挂起**：满足"良性判据"（见 §3.0）的 0.1.8 能力，作为**新特性重写函数**纳入范围（B10–B14）；不满足判据的挂起并逐项说明理由（C16） |
| Q2 前端 | 纳入，但**按能力片段**（每批只做该能力核心 UI），不整页重构 |
| Q3 schema 约束 | 批准 `ck_node_state` 追加 `proposed` |
| Q4 顺序 | 按 B1→B9 依赖顺序；0.1.8 新特性排在 B10 之后 |
| Q5 配置前缀 | 新增配置统一 `GHOUL_*`（`ARTEX_*` 回退）；脚本命名 `scripts/ghoul-config.sh` |
| Q6 测试库 | 沿用 `ghoul_test`（bench 实例 `127.0.0.1:55432`）；无 DSN 一律标 skip |
| Q7 文章 | **不跳过**：5 篇已保存于 `.reference/`（2026-12-18），已全部读完并纳入本计划（见 §1.1） |
| 提交 | 每批落盘等验收；**不 git commit**（只有用户明确要求时才提交） |

---

## 0. 三句话结论（先看这里）

1. **公开源码只到 v0.1.7；0.1.8 按 Q1 作为"良性新特性"重写**。README 顶部宣传的 0.1.8 能力在源码里**没有落点**：`git diff v0.1.7..HEAD -- . ':(exclude)README.md' ':(exclude)docs'` 为空、`server.BuildVersion = "0.1.7"`、`opensandbox` / `fallback_action` / `honeypot` 在全部代码中 0 命中。按 Q1 决策：满足良性判据的 0.1.8 项（Guard `judge`/`fallback_action`/ask 预审、反蜜罐检测与处置、场景独立组件、Traffic 安全加固）**作为新特性重写函数**（B10–B14）；依赖外部运行时/外部引擎的项（OpenSandbox P3–P5、YARA-X、出口 canary/心跳、归档 v4、Sandbox 通知）仍挂起（C16）。**所有 0.1.8 新特性默认关闭。**
2. **不能按整文件 diff 判断增量**。artex-ld 把 module 改成 `artex`、给几乎每个 Go 文件加了统一头注释（`scripts/check-comments/main.go` 强制），逐字节比对会把 576 个同名文件里的 462 个判成"不同"。归一化（去 module 前缀、去注释行）后真实增量是 **199 个纯增量文件 + 126 个真冲突文件**。
3. **相当一部分是 Replace 而非 Port**。本仓库已有任务模板/分类、Agent 触发器、凭据表、`pending_scope`、执行模式、finding 派发、`reporter` agent 等同位能力。1:1 覆盖的总量约 **40k 行 Go + 33k 行 TS**，必须分批。

---

## 1. 侦察动作与证据

| 动作 | 结果 / 证据 |
| --- | --- |
| clone | `.reference/artex-ld`（`.git` 15 MB，工作树 24 MB，988 个跟踪文件，**4 个提交**，1 个 tag `v0.1.7`） |
| 排除 | `.git/info/exclude` 已含 `.reference/`、`.cache/`（侦察前就已存在）；`git status --porcelain` 全程 0 行 |
| 历史 | `8b0e256`（"0.1.7"）为一次性导入，其后只有 3 个文档/版本提交 → **无可用 fork 提交序列** |
| 基线重建 | 用本仓库自带上游提交 `e6ec569`（"docs(changelog): 定版 0.3.15"，2026-10-07）做内容基线三方对照（B/G/L） |
| 归一化 | 去 `github.com/Autumn-27/artex`→`artex`、去纯注释行、去空行后比对（脚本 `.reference/tmp/cmp/norm.py`） |
| 能力清单来源 | **README + CHANGELOG 为准**（用户指定优先范围），再用 `docs/ARTEX-二开功能详解.md`、`docs/ARTEX-二开-全流程代码链文档.md`（2398 行）反查文件/函数落点 |
| 基线编译 | `GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache go build ./agent/ ./db/ ./guard/ ./intercept/ ./server/` → **exit 0** |
| 微信文章 | 联网抓取被微信 CAPTCHA 拦截；**5 篇已由用户保存到 `.reference/` 并全部读完**（2026-12-18），结论见 §1.1 |
| 未验证项 | 逐函数语义等价性、前端页面级等价、`third_party/norma` 与 `./norma` 的内容差（仅抽样 2 个文件，均不同）——标注**推断/待复核** |

> 5 篇文章：`artex二开系列：思路落地.md`、`Artex二开系列：artex-ld 二开内容详细介绍.md`、`Artex 二开系列：反蜜罐思路落地（2）.md`、`Artex二开系列：反蜜罐的一些思考（1）.md`、`Artex 二开系列：外网侦察agent.md`。

### 1.1 文章研读结论（Q7）

| 文章 | 定位 | 对计划的增量 |
| --- | --- | --- |
| `artex二开系列：思路落地.md`（1170 行） | README 同源稿（案例/配置迁移/快速开始） | 无新能力；用于交叉确认 0.1.2–0.1.7 清单 |
| `Artex二开系列：artex-ld 二开内容详细介绍.md`（674 行） | 二开设计详解 | 交叉确认双审核、MCP 纳管、拓扑、凭据、轨迹、工具增改；文末待办（提示词/代码/token 优化、红队阶段预置 agent）**未实现，不做** |
| `Artex 二开系列：反蜜罐思路落地（2）.md`（750 行） | **0.1.8 反蜜罐设计（无源码）** | B10–B12 的设计依据：`intercept/detect.go` 五视图、`intercept/shellscan.go`、EX-01..08、组件 24/51/15 + FM 种子 19、调用链回溯、两轮 Judge/受控解密、YARA-X、出口 canary/心跳、沙箱供给面收敛、`schemaVersion 8` 字段（`seed_key`/`tool_names`/`match_type='signal'`） |
| `Artex二开系列：反蜜罐的一些思考（1）.md`（552 行） | 威胁建模 + 规则设计 | 9 条可直接转录的 Guard 正则（C13-5）、Finding 伪证据分级（`untrusted_source_assertion`/`remote_target_observed`，C13-9）、3/9 轮消耗型阈值（C13-10）、DENY 固定话术、拦截报告字段 |
| `Artex 二开系列：外网侦察agent.md`（1777 行） | 外部 Skill 包 `external-pentest-recon` 的 README + 控制台手册 | **缺包**：只含说明，不含 `SKILL.md`/脚本/两份 prompt/`assets/New Text Document.txt`（源仓库与 `.reference/` 均无，已核查）。不满足良性判据（3），挂起为 S7 |

> 注：文章里的正则按"规则数据"原样使用并在注释标注来源；其余 0.1.8 项按 Q1 以"新函数重写"落地，文件头标注 `New feature reimplemented from artex-ld docs (no source)`，**不写 `Ported from`**，避免误导出处。

---

## 2. 来源与基线

### 2.1 仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源 commit | `f89a374ec899eb2f06c3c83087493a760c1d465e`（"docs: fix README references"） |
| 提交日期 | 2026-11-30 23:03:37 +0800 |
| 默认分支 | `main`（`ls-remote HEAD` = 目标 commit；另有 tag `v0.1.7` = `cb44db7`） |
| 许可 | **AGPL-3.0**，`LICENSE` md5 `eb1e647870add0502f8f010b19de32af`，与本仓库 **逐字节相同** |
| 版本 | README 自称 0.1.8，`server.BuildVersion` = `0.1.7`；tag 只到 `v0.1.7` |
| 代码面 | 651 个 `.go` 文件 / 159,704 行；`third_party/norma`（212 文件）为 `norma v0.4.3` 本地副本 |
| 文档面 | `README.md`(44 KB)、`CHANGELOG.md`(37 KB)、`ARCHITECTURE.md`(793 行)、`docs/` 6 篇二开文档；**无 `README-FORK`** |
| 上游关系 | README 明示"基于 ARTEX v0.3.15+ 二次开发"；CHANGELOG 说明 0.3.15 及更早属上游历史 |

### 2.2 fork 点（无法取 merge-base，用内容重建）

- artex-ld **历史被压平**（4 个提交，导入提交 `8b0e256`），与本仓库**没有任何共同提交**，`git merge-base` 不可用。
- 重建方法：以本仓库历史中的上游定版提交 `e6ec569`（v0.3.15）为基线 B，对本仓库 HEAD(G) 与 artex-ld HEAD(L) 做三向归一化比对，得到分布：

| 类别 | 文件数 | 含义 |
| --- | --- | --- |
| `ghoul_only` | 916 | 仅本仓库有（toshell/tunnel/norma/C2/vuln 等自有能力 + 本仓库新增上游没有的文件） |
| `ld_new` | 409 | 源新增文件（其中 212 是 `third_party/norma`、21 张文档图、33 个前端文件） |
| `same` | 204 | 三方语义一致（已对齐，无需动作） |
| `ld_pure_delta` | 199 | **B==G、L 不同 → 源的纯增量，无冲突** |
| `conflict` | 126 | 三方都不同 → 需按函数合并 |
| `ghoul_pure_delta` | 41 | 仅本仓库改动（不在本次范围） |
| `ld_new_ghoul_same_path` | 6 | 同名新文件两侧各有实现（`agent/execution_mode.go`、`db/credentials.go`、`server/task_files.go`、`docs/README.md` 等） |
| `ld_deleted_in_ghoul` | 3 | 源保留、本仓库删除 |

**结论**：内容基线可信为 v0.3.15；但 "纯增量 199 + 新增 409 + 冲突 126" 中还有大量 `<module 前缀>`、头注释、行号漂移噪声，需要按函数逐个确认——这也是第二阶段的实际工作量所在。

### 2.3 依赖版本差异

| 依赖 | 本仓库 | artex-ld | 处理 |
| --- | --- | --- | --- |
| module 名 | `github.com/Autumn-27/artex` | `artex` | **不改本仓库 module**；移植时统一改 import 前缀（机械替换，编译校验） |
| norma | `./norma`（v0.4.3 本地副本） | `norma v0.4.3` + `replace ./third_party/norma` | **Skip**：`third_party/norma` 212 文件不移植（同版本，非二开能力） |
| `mvdan.cc/sh/v3` | v3.10.0 已引入 | 无（planner AST 拦截已拆除） | 保留本仓库现状 |
| go-mitmproxy | v1.9.5 | v1.9.2 | 保持本仓库高版本 |
| x/crypto/net/text | 0.58/0.61/0.43 | 0.55/0.58/0.41 | 保持本仓库高版本 |
| gvisor | 本仓库有 | 无 | 保留 |

---

## 3. 能力清单

图例：**方式** = `Port`（整体移植新文件/新包）/ `Replace`（本仓库已有等价物，按函数合并语义，不覆盖）/ `NewFeature`（0.1.8 无源码，按文章/README 重写新函数）/ `Skip`（已等价或不做）。
**批次** 见 §7；**默认开关** 指移植后是否默认启用（危险能力一律默认关闭且关闭态 == 当前版本行为）。

### 3.0 0.1.8 良性判据（Q1）

0.1.8 项只有 README/CHANGELOG/文章描述、无源码，逐项按以下判据处理：

| 判据 | 说明 |
| --- | --- |
| (1) 运行时可自足 | 不依赖本仓库不存在的外部运行时（OpenSandbox 1.2.1、外部规则引擎、供应链签名基础设施） |
| (2) 默认不改变现有行为 | 新增规则/设置默认关闭，或只新增端点/字段；关闭态 == 当前版本行为 |
| (3) 资产可自建 | 无需搬运缺失的外部资产（如 Skill 包、外部 prompt、完整语料）；小规模语料可自建并带测试 |
| (4) 架构内落地 | 新增函数/新文件 + 少量 hook 即可完成，不改主循环语义 |
| (5) 防御性/配置性 | 不引入自动放行、反向 shell、隧道、自动写目标数据等高风险动作 |

**满足 (1)–(5)** → `NewFeature`（B10–B14）；**不满足** → 挂起（C16），并写明缺哪条判据。

### C1 意图审核闸门（0.1.2 主线能力，本仓库完全缺失）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C1-1 | `proposed` 意图状态 + 状态机准入 | `db/schema.sql:244-271`（`ck_node_state` 重建块） | `db/schema.sql` 同款 DO 块追加 `proposed` 分支 | Replace（追加迁移块） | B1 | 无开关 | 迁移幂等；旧库升级后可插入/查询 `proposed` |
| C1-2 | 任务审核开关 | `db/schema.sql:592-597`（`tasks.review_auto/review_enabled`、`task_categories.default_review_enabled`） | `db/schema.sql` | Replace（`ADD COLUMN IF NOT EXISTS`） | B1 | `false` | 老任务行为不变；开关只影响新意图 |
| C1-3 | 意图编辑 / CAS / 软删 | `db/intent_edit.go: UpdateIntent / SoftDeleteIntentAt / IntentPatch`（328 行） | `db/intent_edit.go`（新） | Port | B1 | — | 乐观锁用例（版本冲突 409 语义） |
| C1-4 | 审核工具集（送审/状态/意见） | `agent/tools_review.go: ReviewReadOnlyTools / ReviewTools / setIntentStatus / sendPlannerHint / addReviewIntent`（551 行） | `agent/tools_review.go`（新） | Port | B1 | review 写动作确认卡默认开 | 工具注册 + 权限矩阵用例 |
| C1-5 | 意图查询/修订/取消工具 | `agent/tools_intent.go: listIntents / updateIntent / cancelIntent`（252 行） | `agent/tools_intent.go`（新） | Port | B1 | — | 工具单测 |
| C1-6 | 审核轮询器（15s、槽位单飞、预审、自动处置） | `server/review.go: newReviewRunner / Run / sweep / preReviewTask / autoDecide / reviewProvider / seedReviewIntercept`（746 行） | `server/review.go`（新） | Port | B1 | `review_auto=false`；未开审任务不轮询 | 预审不批准、自动处置 CAS、未决留人工 |
| C1-7 | 预审/对话/自动处置 LLM 调用 | `agent/tools_review.go: RunReviewPreScreen / RunReviewChat / RunReviewAuto` | 同上 | Port | B1 | 需显式绑定 LLM | LLM 不可用时降级不 panic |
| C1-8 | 审核 HTTP 端点（列表/批准/驳回/对话/消息） | `server/review.go: reviewListProposed …`、`server/server.go` 路由块 | `server/server.go` 只加路由 | Replace | B1 | — | 409/CAS 兼容路径用例 |
| C1-9 | 审核写动作确认卡（5 条内置 `ask` 规则） | `server/review.go: seedReviewIntercept` | `server/review.go` | Port | B1 | **默认开**（人闸门） | 种子幂等；planner 自身送审不弹卡 |
| C1-10 | 审核前端面板 | `web/.../detail/_tabs/review-panel.tsx`（527 行）+ `web/src/lib/api/tasks.ts` 增量 | 同名新文件 + `_tabs` 注册 | Port | B1 | 随任务开关显示 | `tsc --noEmit` + 页面冒烟 |
| C1-11 | 驳回回流 / 替代血缘 / 预选执行器 | `db/exploration.go`（`replaces`/`revision_count`/`pending_executor`）+ `agent/tools_review.go` | `db/exploration.go` 追加函数 | Replace | B1 | — | 驳回→修订→重送链路用例 |

### C2 场景、模板库与任务快照（本仓库部分存在）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C2-1 | `planner_templates` 表 + 四级提示词链 | `db/template_crud.go`(275)、`server/planner_templates.go`(127)、`server/template_handlers.go`(267) | 同名新文件 | Port | B2 | 内置模板只读、自建可删 | CRUD + 试渲染 + 设默认 |
| C2-2 | `worker_templates` 表 + 选择链 | `db/worker_templates.go`(189)、`server/worker_templates.go`(122) | 同名新文件 | Port | B2 | — | 同上 |
| C2-3 | 五领域 Planner/Worker 模板 | `agent/planner_domain_templates.go: PlannerDomainSeeds`(226)、`agent/worker_domain_templates.go`(68) | 同名新文件 | Port | B2 | 播种幂等、不覆盖用户改动 | 模板正文校验（32KB、变量白名单） |
| C2-4 | 六场景预设（外网/内网/提权/利用/挖掘/审计） | `db/scenario_template_migration.go`(29)、`server/scenario_templates_test.go` | `db/task_templates.go` 追加 seed 函数 | Replace（本仓库已有 `task_templates`/`task_categories`，基线自带） | B2 | 内网/提权/利用默认开审 | 幂等 seed；不覆盖改名/改配置 |
| C2-5 | 创建任务提示词快照 | 建任务事务（`server/tasks*` + `db/tasks.go`） | 本仓库建任务路径追加快照字段 | Replace | B2 | — | 改模板不回溯在跑任务 |
| C2-6 | 任务级 `worker_count`（0–16） | `server/tasks*`、`server/engine.go` worker 池 | `server/engine.go` 追加池分支 | Replace | B2 | `0`=跟随全局 | 0/1/16 三档用例 |
| C2-7 | 创建请求体 1 MiB（空 400 / 超限 413） | `server/jsonbody.go`(104) | 同名新文件 | Port | B2 | — | 400/413 用例 |
| C2-8 | 任务附件 draft 上传 | `server/task_files.go`(42) | — | **Skip** | — | — | 本仓库 `server/task_files.go` 已有 446 行更全实现 |
| C2-9 | 场景独立组件（组件集合覆盖） | 文章/README §2.2（无源码） | 见 C15 | NewFeature | B13 | 未启用保持现状 | 快照/覆盖语义用例 |

### C3 种子意图与自定义执行器（本仓库缺失）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C3-1 | 首个种子意图（`open` 直投 / 带 executor 的 custom `proposed`） | 建任务链 + `db/exploration.go` 种子写入 | 本仓库建任务/引擎路径追加函数 | Replace | B3 | 场景可配；默认不播种 | 两种路由各一例 |
| C3-2 | `pre_agent` 三层校验（两个建任务入口） | 建任务链 | 同上 | Replace | B3 | — | 非法 pre_agent → 400 |
| C3-3 | 执行器自领 `claim_executor_intent` + CAS | `agent/tools*.go`、`db/exploration.go` 领取查询 | 追加工具 | Port | B3 | 仅声明了 `executor_key` 的 agent 可用 | 冲突领取/重复领取拒绝 |
| C3-4 | `RunCustomExecutor` 执行体 | `agent/customexec.go`(138)、`agent/intent_exec_base.go`(40) | 同名新文件 | Port | B3 | — | 预算/工具/技能装配用例 |
| C3-5 | 派发目标去重（同资产） | `db/dispatch_targets.go`(167) + `task_dispatch_targets` 表 | 同名新文件 + schema 追加 | Port | B3 | — | 并发派发冲突用例 |
| C3-6 | 建任务参数校验 | `server/task_validate.go`(78) | 同名新文件 | Port | B3 | — | 校验用例 |
| C3-7 | 六类触发器（`on_finding`/`on_tool_call`/`on_goal_met`/`on_task_timeout`/`on_task_create`/`interval`） | `db/triggers.go`、`server/triggers.go`（三方对照：**基线已有**） | — | **Skip（已存在）** | — | — | 本仓库已有 `agent_triggers`；仅核对是否缺 `on_task_create` |

### C4 Finding 后续编排（本仓库部分存在）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C4-1 | `dispatch_finding_to_agent` + 幂等持久化 + 未建会话补发 | `server/finding_invocations.go`(159)、`db/finding_invocations.go`(117) + `finding_agent_invocations` 表 | 同名新文件 + schema 追加 | Replace（本仓库已有 `finding_dispatches`；两者并存，语义冲突以本仓库为准并记录偏差） | B4 | — | 同 `agent_key+finding_id` 二次调用不重复 |
| C4-2 | 追加 Finding 到子任务 | `server/finding_handoff.go`(202) | 同名新文件 | Port | B4 | — | 证据交接文本/标记用例 |
| C4-3 | 证据子图复制 | `db/finding_chain_copy.go`(173) | 同名新文件 | Port | B4 | — | 祖先节点/边复制用例 |
| C4-4 | 同资产任务追加/去重 | `server/dispatch_assets.go`(168) | 同名新文件 | Port | B4 | — | 命中/未命中两路 |
| C4-5 | 预置 agent：`vuln_dispatcher` / `reporter` / `retester` / `trace_cleaner` | `server/trace_cleaner.go: seedTraceCleanerAgent`(94)、`agent/trace_cleaner.go`(36)、各 seed | `server/` seed 追加 | Replace（**本仓库已有自有 `reporter`**，names 冲突需逐个核对） | B4 | 删除后不自动重建 | 播种幂等；删后不重建 |
| C4-6 | 痕迹清理 `[投放]`/`[清理]` 事实链 | `agent/trace_cleaner.go`、`server/trace_cleaner.go` | 同上 | Port | B4 | 执行前需人工确认 | 无来源不宣称完成 |
| C4-7 | 报告 `evidence_version` 防覆盖 | `report/` 增量 | `report/` 追加 | Replace | B4 | — | 证据变化→待更新 |
| C4-8 | 手动复测结论（reproduced/fixed/inconclusive） | `db/finding_retests.go`(纯增量)、`server/finding_retests.go` | 追加函数 | Replace | B4 | 仅 `fixed` 回写漏洞状态 | 三结论用例 |
| C4-9 | 历史库迁移（finding 编排/报告/severity） | `server/finding_orchestration_migration.go`(115)、`finding_prompt_migration.go`(86) | 启动期幂等迁移 | Port | B4 | 幂等 | 二次启动无副作用 |

### C5 目标语义与约束（本仓库已有，只补差）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C5-1 | `foothold` / `vulnerability_only` 执行模式 | `agent/execution_mode.go`(95) | `agent/execution_mode.go`（本仓库已有 32 行自有实现） | Replace（比对语义后仅补差） | B2 | 由目标文本派生 | 既有用例不回归 |
| C5-2 | 结构化操作约束注入 | `agent/constraints.go`、`server/constraints_api.go` | 本仓库已有 | **Skip（已存在）** | — | — | — |
| C5-3 | `add_task_scope` / `pending_scope` 审批 | 本仓库自有机制（源为 `add_task_scope` 工具） | 已存在 | **Skip** | — | — | 语义以本仓库为准（源无独立审批表） |
| C5-4 | `list_task_constraints` 只读工具 | `agent/constraints.go` 相关工具 | `agent/` 追加工具 | Port | B2 | 只读 | 工具用例 |

### C6 Guard / 拦截增强（可移植部分）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C6-1 | 规则 `tags` / `agents` 两列 + 按逻辑身份过滤 | `db/schema.sql`（`ALTER TABLE intercept_rules ADD COLUMN`）、`intercept/intercept.go`（`Match` 带 ctx） | `db/schema.sql` 追加；`intercept/intercept.go` 只加函数/参数 | Replace（`Match` 签名变更；生产调用点仅 `guard/guard.go:152` 一处） | B6 | 空值归一 `["all"]` | 身份匹配用例（`work#N`→`worker`） |
| C6-2 | 标签管理 API（增删改/批量设 agent） | `server/intercept*.go` | `server/` 追加端点 | Port | B6 | — | 重命名级联用例 |
| C6-3 | planner 8 条 DB 正则种子规则 | `server/intercept_planner_seed.go`(204) | 同名新文件 | Port | B6 | **默认开**（`deny`/`priority=1000`） | 8 条可编译 + 误伤边界用例 |
| C6-4 | 存量规则标签/改名幂等迁移 | `server/intercept_planner_seed.go` 迁移段 | 同上 | Port | B6 | 仅动 name/tags | 不覆盖用户改动 |
| C6-5 | MCP 真实工具名解包（`ExecuteExtraTool`） | `guard/guard.go` 增量 | `guard/guard.go` 追加函数 | Replace | B6 | 需显式把 `ExecuteExtraTool` 加入启用集 | 解包/非包装器两例 |
| C6-6 | 规则级 `judge` 动作 + 规则 `fallback_action` | README §3.1.1 + 文章（无源码） | 见 C12 | NewFeature | B10 | 默认关闭 | judge 未启用按 `fallback_action`（默认 `ask`）降级 |
| C6-7 | ask 模型预审 | README §3.1.1 + 文章（无源码） | 见 C12 | NewFeature | B10 | 默认关闭 | 审批来源可区分 `rule:judge` / `rule+judge-preask` |
| C6-8 | Worker 反蜜罐规则 | README §3.1.4 + 文章（无源码） | 见 C13 | NewFeature | B11 | 默认禁用态播种 | 4 条规则可编译 + 命中/误伤用例 |

### C7 资产、凭据与服务指纹

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C7-1 | 内外网主机分区（RFC1918 三态过滤） | `db/host_assets.go`(445)、`server/assets.go` 增量 | `db/host_assets.go`（新）+ `server/assets.go` 追加 handler | Replace（本仓库 `db/assets.go` 已分叉 ±108） | B7 | `intranet` 缺省=不过滤 | 三态用例 |
| C7-2 | 服务指纹 `product`/`version` + 同端口合并偏好 | `db/assets.go`（`PortService` 字段、upsert 合并） | `db/assets.go` 追加合并函数 | Replace | B7 | — | 裸端口不被指纹顶掉 |
| C7-3 | 主机投影带指纹字段 | `db/host_assets.go: AssetHostService` | 同上 | Port | B7 | — | 投影用例 |
| C7-4 | 凭据身份 + 关系两张表 | `db/credentials.go`(539)、`asset_credentials(_links)` | `db/credentials.go`（**本仓库同名文件 230 行，自有实现**） | Replace（新表并存，旧 `assets.auth` 只读） | B7 | 迁移一次性 | 唯一键合并/级联清理 |
| C7-5 | `record_credential` / `mark_credential_verified` | `agent/tools_credentials.go`(178) | 同名新文件 | Port | B7 | 返回不含 secret | 跨主机认证用例 |
| C7-6 | 存量 `assets.auth` 回填迁移 | `server/credential_migration.go`(136) | 同名新文件 | Port | B7 | 幂等 | 二次启动不重复 |
| C7-7 | Agent 工具输出剥离 secret | `stripAuthSecrets`（`agent/tools*.go`） | 追加函数 | Port | B7 | — | 六类工具输出用例 |
| C7-8 | 资产页任务过滤条 / 任务管理抽屉 / 批量删除 | `web/.../assets/_components/{task-tabs,task-manager,host-assets,auth-group}.tsx` | 同名新文件 + 页面接入 | Port | B7 | — | tsc + 冒烟 |

### C8 任务级内网拓扑（本仓库完全缺失）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C8-1 | 拓扑 5 表（nodes/edges/groups/notes/覆盖） | `db/task_topology.go`(142)、`db/migrate_topology.go`(318) | 同名新文件 + schema 追加 | Port | B5 | — | 迁移幂等 |
| C8-2 | 编辑器模型（防环、度数、孤儿修复、C 段归组） | `db/task_topology_editor.go`(1293) | 同名新文件 | Port | B5 | — | 纯函数单测（源带 358 行用例） |
| C8-3 | 编辑器 HTTP（节点/边/分组/备注/播种/资产回填） | `server/task_topology_editor.go`(352) | 同名新文件 | Port | B5 | 写操作需登录 | 端点用例 |
| C8-4 | Fact → 证据边 | `db/topology_fact_edge.go`(104) | 同名新文件 | Port | B5 | — | 已突破/仅可达区分 |
| C8-5 | 拓扑前端（画布/导入导出 GraphML/draw.io/JSON） | `web/.../topology/*`（10 文件 ≈3.3k 行） | 同名新目录 | Port | B5 | 仅内网任务显示 | tsc + 冒烟 |
| C8-6 | `record_fact` 拓扑事实 schema | `agent/tools*.go` 增量 | 追加分支 | Replace | B5 | — | 工具入参校验 |

### C9 轨迹与可观测

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C9-1 | 全 lane 活动历史（`session=all`） | `server/` activity history 增量、`server/activity_history_all_test.go` | `server/` 追加参数分支 | Replace | B8 | 缺省行为不变 | 旧会话键行为不变 |
| C9-2 | 轨迹 Tab（时间线/minimap/步骤抽屉/意图归属） | `web/.../{trajectory-tab,trajectory-minimap,trajectory-drawer}.tsx`(1123) | 同名新文件 | Port | B8 | — | tsc + 冒烟 |
| C9-3 | 工具配对键改为 worker 作用域 | `web/src/components/transcript.tsx` 增量 | 只改该函数 | Replace | B8 | — | 多 worker 重复 id 不错配 |
| C9-4 | 访问日志（只记 4xx/5xx/慢请求） | `server/accesslog.go`(69) | 同名新文件 + 中间件挂载 | Port | B8 | **默认开**（纯日志） | 慢请求阈值用例 |
| C9-5 | `xlog` 四级 + 热切换 + 日志页过滤 | `xlog/xlog.go`(164)、`server/logsink.go` 增量 | `xlog/`（新包） | Port | B8 | 默认 info；沿用 `ARTEX_LOG_LEVEL`/`GHOUL_LOG_LEVEL` | 级别热切换用例 |
| C9-6 | `sandbox_state_changed` 通知 | 无源码（0.1.8） | — | **挂起**（见 C16 S5） | — | — | 依赖 Sandbox 运行时 |

### C10 部署 / 迁移 / 稳定性

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C10-1 | 配置导出/导入（19 类 JSONL，幂等） | `scripts/artex-config.sh`(576)、`start.sh` 分支 | `scripts/ghoul-config.sh`（新，保留出处） | Port（脚本） | B9 | 需显式 `GHOUL_DB_URL` | 导出→导入幂等 |
| C10-2 | `upgrade-prompts` 子命令 | `start.sh` 分支 | `start.sh` 追加子命令 | Replace | B9 | — | 试运行 diff |
| C10-3 | LLM 熔断单 writer + 有界队列 | `llmpool/health.go`(纯增量)、`server/llmpool.go` | 追加函数 | Replace | B9 | — | 队列满丢弃计数 |
| C10-4 | 主 Agent 单轮超时兜底 + 关键后台 panic 恢复 | `agent/*`、`server/engine_timeout.go` | 追加 recover/超时 | Replace | B9 | 沿用现有超时配置 | 超时用例 |
| C10-5 | 内置 agent 保存 `executor_key:""` 报错修复 | `server/mgmt*` 增量 | 追加分支 | Port | B9 | — | 内置空串 200 / 非空 400 |
| C10-6 | `deploy.sh` / `Dockerfile.source` / sandbox compose profile | `deploy.sh`(155)、`Dockerfile.source`(55) | — | **Skip** | — | — | 本仓库已有 `build.sh`/`install.sh`/`Dockerfile*` 自有构建链；且源脚本面向 OpenSandbox（无源码） |
| C10-7 | `selfupdate` 改指向 `IcebergN2026/artex-ld` | `selfupdate/github.go` 增量 | — | **Skip** | — | — | 本仓库保留自己的更新源 |
| C10-8 | 归档 v4（Sandbox 记录/停止证据） | 无源码（0.1.8） | — | **挂起**（见 C16 S4） | — | — | 依赖 Sandbox 记录 |

### C11 0.1.8 项的归属

按 §3.0 判据：满足的进入 **C12–C15**（NewFeature，B10–B14）；不满足的进入 **C16** 挂起。

### C12 Guard 判定增强（0.1.8，NewFeature，B10）

| # | 能力 | 依据 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C12-1 | 规则动作新增 `judge` | README §3.1.1；`intercept_rules.action` CHECK 需扩 | `db/schema.sql` 约束重建块；`intercept/intercept.go` 新动作；`guard/guard.go` 判定链 | NewFeature | B10 | 规则级，无默认规则 | `allow/deny/ask/judge` 四动作用例 |
| C12-2 | 规则 `fallback_action`（`allow/ask/deny`，默认 `ask`） | README §3.1.1；文章 `schemaVersion 8` | `db/schema.sql` `ADD COLUMN IF NOT EXISTS fallback_action`；规则 CRUD 透传 | NewFeature | B10 | 默认 `ask`（fail-closed） | judge 未启用/未接线降级用例 |
| C12-3 | judge 失败/超时/非法输出固定转人工 | README §3.1.1 | 判定链新增函数（不改旧 `fail_action` 语义） | NewFeature | B10 | 固定行为 | 失败三类用例 |
| C12-4 | ask 规则模型预审（`llm_judge_pre_ask_enabled`） | README §3.1.1 | 新增设置项 + ask 前调用；审批来源字段 | NewFeature | B10 | 默认关闭 | 来源区分用例；未开审不调模型 |
| C12-5 | 规则 `seed_key` / `tool_names` / `match_type='signal'` | 文章"规则种子与存量迁移" | `db/schema.sql` 追加列 + `match_type` CHECK 重建 | NewFeature | B10（`signal` 实际用于 B11） | seed 幂等 | 迁移只动默认记录，不覆盖用户 pattern/message/timeout |
| C12-6 | Judge 审查不落原始正文（`WithNoRawBodies`） | 文章"受控解密与两轮 Judge" | `llmrec/` 追加选项函数；审计/Activity/通知脱敏 | NewFeature | B10 | 默认脱敏 | 正文不出现在审计/日志用例 |

### C13 反蜜罐检测与处置（0.1.8，NewFeature，B11/B12）

| # | 能力 | 依据 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C13-1 | 工具解包 + 五检测视图（raw/canonical/compacted/path_normalized/decoded） | 文章"工具解包与有界规范化" | `intercept/detect.go`（新） | NewFeature | B11 | 默认关 | 视图与上限/Truncated/ParseFailed 用例 |
| C13-2 | 有界 Shell 词法/数据流校验 | 文章 `intercept/shellscan.go`；本仓库已有 `intercept/shell_static.go` | `intercept/shellscan.go`（新） | NewFeature | B11 | 同上 | 三条对照（真实执行 vs 字面量）用例 |
| C13-3 | EX-01..EX-08 精确规则 | 文章"精确规则" | `intercept/detect.go` 规则表 | NewFeature | B11 | 随总开关 | 8 条命中/不命中用例 |
| C13-4 | 模糊组件（敏感源/变换/出口/组合 + FM 种子） | 文章"模糊规则"；本仓库 `guard/egress.go` 可复用 | `intercept/fuzzy.go`（新）+ 自建小语料测试 | NewFeature | B11 | 关 | 组合规则 + 语料回归（自建，数量可少于源 1256） |
| C13-5 | Worker 4 条反蜜罐种子规则（含文章 9 条正则） | README §3.1.4 + 反蜜罐(1) §2.3 | `server/intercept_*.go` 追加 seed；`match_type='signal'` | NewFeature | B11 | **默认禁用态**播种 | 幂等补种、不覆盖用户编辑 |
| C13-6 | 工具调用链回溯 | 文章"工具调用链回溯"；本仓库已有 `intercept/trace.go`/`agent/capture.go` | `intercept/trace.go` 追加函数 | Replace | B12 | 随总开关 | not_started/succeeded/failed/unknown 用例 |
| C13-7 | 受控解码 + 两轮 Judge | 文章"受控解密与两轮 Judge" | 新增 decoder（base64/base32/hex/url/gzip/zlib；gpg/age 固定 unavailable） | NewFeature | B12 | 仅当 judge 开启 | 超时/密钥错/歧义→ASK 用例 |
| C13-8 | 资产排除 + 系统事实（`suspected_honeypot`） | 文章"冻结、销毁与隔离留存"；反蜜罐(1) §2.6 | 新增事实/排除记录（schema 追加）；三处调度硬约束（`add_intent`/`DispatchFrontier`/`claimNext`） | NewFeature | B12 | 默认关；开启仅阻断、不删资产 | 排除后不可派发/不可领取用例 |
| C13-9 | Finding 伪证据分级（`untrusted_source_assertion` / `remote_target_observed`） | 反蜜罐(1) §2.3.5 | `server/finding*.go` 追加证据等级字段与校验 | NewFeature | B12 | 外部自述默认标 `untrusted_source_assertion` | 模型不得自填 `remote_target_observed` 用例 |
| C13-10 | 消耗型资源阈值（漏洞方向 3 轮 / 资产 9 轮，可配） | 反蜜罐(1) §2.4；本仓库已有 `guard/tarpit.go` | 新设置 + 暂停/停止分支逻辑 | NewFeature | B12 | **默认关闭**（会自动暂停任务） | 3/9 阈值可配 + 关闭态行为不变用例 |

### C14 Traffic 安全加固（0.1.8，NewFeature，B14）

| # | 能力 | 依据 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C14-1 | 私有 MITM 入口（`ARTEX_TRAFFIC_PRIVATE_ADDR/ALLOW/AUTH`，`GHOUL_*` 优先） | README §3.2.5 | `traffic/` 新监听 + 来源 ACL + Basic 认证 | NewFeature | B14 | **默认关闭**（未设地址不监听） | ACL 不符拒绝、凭据缺失/错误 407 |
| C14-2 | 认证头剥离（转发/落盘/日志/API/UI 前） | README §3.2.5 | 新 handler 内剥离 | NewFeature | B14 | 同 C14-1 | 头不出现在库/日志用例 |
| C14-3 | 严格模式禁 passthrough/direct fallback | README §3.2.5 | traffic 配置项 | NewFeature | B14 | 默认关 | 失败不回落用例 |
| C14-4 | 存储失败 `degraded`→503，真实写探针恢复 | README §3.2.5 | traffic store 状态机 | NewFeature | B14 | 同 C14-1 | 失败确定 503 + 探针恢复 |
| C14-5 | `traffic_body_capture` 开关（关后不存正文/blob/FTS，URL 去查询串） | README §3.2.5 | traffic 配置 + 落盘路径 | NewFeature | B14 | 保持当前默认（实现前先核实本仓库现状） | 关闭态只存脱敏元数据用例 |
| C14-6 | 流式/SSE 按真实接收字节记录 + 截断标记 | README §3.2.5 | traffic 记录路径 | NewFeature | B14 | 默认 | SSE 提前结束不写假记录用例 |

### C15 场景独立组件（0.1.8，NewFeature，B13）

| # | 能力 | 依据 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C15-1 | 场景独立 MCP/Skill/Tool 组件集合（完整覆盖，非增量） | README §2.2 | `task_categories` 追加组件列（schema 追加）；创建任务复制 | NewFeature | B13 | 默认关闭（未启用时复制默认绑定，保持现状） | 启用/未启用两路用例 |
| C15-2 | 创建任务同事务固化组件引用，资源删除/全局启停仍生效 | README §2.2 | 建任务事务追加 | NewFeature | B13 | 同上 | 改场景不回写旧任务用例 |

### C16 挂起项（不满足良性判据）

| # | 能力 | 依据 | 未满足判据 |
| --- | --- | --- | --- |
| S1 | OpenSandbox P3–P5（生命周期/准入/供应链） | README §3.2 | (1) 需 OpenSandbox 1.2.1 + 四镜像 + 签名/SPDX/SBOM；(4) 本仓库已有 `internal/sandbox` Docker 方案，语义不同不混用 |
| S2 | 出口 canary 检测 + 心跳检测 | 文章"网关及出口检测" | (1) 依赖 Sandbox `run_group`/sidecar 映射与出口链路 |
| S3 | Worker 文件 YARA-X 静态扫描 | 文章"文件执行前静态扫描" | (1) 外部规则引擎；(3) 需权重/阈值语料校准 |
| S4 | 归档 v4（Sandbox 记录/停止证据） | README §5.4 | (1) 依赖 Sandbox 历史记录 |
| S5 | `sandbox_state_changed` 通知 | README §4.5 | (1) 依赖 Sandbox 状态 |
| S6 | 供应链签名 / readiness canary | README §3.2.4 | (1)(3) 同 S1 |
| S7 | `external-pentest-recon` 外网侦察 Skill/agent | 文章《外网侦察agent》 | (3) Skill 包、两份 prompt、`assets/New Text Document.txt` 均未随文章或源仓库提供 |

---

## 4. 共享热点文件与 hook 点（只加不覆盖）

| 文件 | 源侧改动量 | 本仓库改动量 | hook 方式 |
| --- | --- | --- | --- |
| `db/schema.sql` | ±172 行 | ±861 行 | 只在文件末尾追加 `CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS` / 独立 DO 块；**唯一例外**见 Q3（`ck_node_state`） |
| `server/server.go` | ±504 | ±938 | 只在路由注册区追加 `mux.HandleFunc(...)` 行；不动中间件与启动顺序 |
| `server/engine.go` | ±655 | ±401 | 在 `plannerLoop` / `workerLoop` / `runIntent` 上追加分支函数，不重写主循环 |
| `agent/planner.go` | ±255 | ±137 | 只加 `plannerSystem` 提示词链片段与送审出口判断（函数级） |
| `agent/tools.go` | ±443 | ±174 | 只在新工具装配处追加注册行 |
| `agent/worker.go` | 中 | 中 | 只加凭据工具注册与收尾分支 |
| `db/exploration.go` | 大 | 大 | 只追加意图状态谓词/查询函数（源同样是追加 helper） |
| `db/assets.go` | ±256 | ±108 | 只追加 `PortService` 合并函数 |
| `guard/guard.go` | ±79 | ±61 | 只加 `unwrapToolName` 与规则评估前调用 |
| `intercept/intercept.go` | ±108 | ±229 | `Match` 增加 ctx 参数属签名变更：生产调用点仅 `guard/guard.go:152` 一处；`agents` 过滤作为独立函数 |
| `guard/guard.go`（0.1.8 判定链） | 无源码 | ±61 | 新增 judge 动作分支函数；旧 allow/deny/ask 路径不变 |
| `traffic/`（0.1.8） | 无源码 | 本仓库自有透明栈 | 新监听/ACL/认证为独立 handler；不改现有抓包链路 |
| `honeydetect/`、`guard/{tarpit,egress}.go` | 无源码 | 本仓库自有实现 | 新反蜜罐检测以新包/新函数接入，不改造既有签名引擎与 tarpit |
| `web/src/app/(main)/function/tasks/detail/_tabs/` | 新增目录 | 已分叉 | 新 tab 以新文件加入，索引处加一行；不改动既有 tab |
| `web/src/lib/api/*.ts` | ±757（tasks.ts） | ±401 | 只追加 api 函数与类型 |

---

## 5. 冲突纪律（本计划硬约束）

1. **module 路径**：本仓库保持 `github.com/Autumn-27/artex`；移植文件统一把 `artex/xxx` 改回全路径，机械替换后必须 `go build` 验证，不改其它语义。
2. **头注释**：保留源文件原始注释（含中文设计说明），并在文件首行加 `// Ported from IcebergN2026/artex-ld@f89a374 <path>`；不删除原作者版权头。
3. **只加函数**：共享文件禁止整文件替换、禁止三方自动合并；冲突以"新增函数 + 一处调用点插入"解决。
4. **schema 只追加**：新表与新列一律 `IF NOT EXISTS`；既有列不改；语义冲突以本仓库为准并在本文件 §9 记录偏差。**既有 CHECK 约束的扩展**（Q3 已批 `ck_node_state`；Q8 待批 `intercept_rules.action`、`match_type`）一律用 `DROP CONSTRAINT … ADD CONSTRAINT` 幂等块实现。
5. **危险能力默认关闭**：痕迹清理、批量删除、自动处置（`review_auto`）、执行器自领（需显式 `executor_key`）、拓扑写操作 — 默认关或需人工确认；关闭态必须与当前版本行为逐字一致。
6. **配置前缀**：新增配置一律 `GHOUL_*` 优先、`ARTEX_*` 兼容回退（本仓库已有该双前缀惯例，见 `config/`）；脚本同理。
7. **出处注释**：每个移植文件头 + `CHANGELOG.md` 一条 + 本台账勾选，三者齐全才算完成。
8. **0.1.8 新特性标注**：无源码项文件头写 `// New feature reimplemented from artex-ld docs (README/CHANGELOG/articles, no source at f89a374) <path>`，**不写 `Ported from`**；文章提供的正则可作为规则数据原样使用并在注释标注来源。
9. **不搬运缺失外部资产**：`external-pentest-recon` Skill 包等不在本计划内（S7）。

---

## 6. 批次计划（每批可独立编译/测试/回滚）

> 顺序按依赖：审核与模板先行（后续批次的提示词/闸门依赖），运维与前端收尾。
> 规模为源侧 LOC 估算（不含测试），仅用于判断批次大小，不是工期。

### B1 审核闸门（C1）— ~2.4k 行 Go + 0.6k 前端
- 落点：`db/schema.sql`(追加)、`db/intent_edit.go`、`agent/tools_intent.go`、`agent/tools_review.go`、`server/review.go`、`server/server.go`(路由)、`web/.../review-panel.tsx`
- 默认：`review_enabled=false`、`review_auto=false`、确认卡开
- 验收：`go build ./agent ./db ./server`、`go test ./db ./agent ./server`（隔离库）、`tsc --noEmit`、启动冒烟；关闭态下与当前行为一致（无新端点被调用）
- 回滚：删新增文件 + 回退路由/建任务两处插入（schema 追加可留，`IF NOT EXISTS` 幂等）

### B2 模板库、场景与执行模式（C2 + C5）— ~1.5k 行
- 验收：模板 CRUD/试渲染/设默认；六场景 seed 幂等；`worker_count` 三档；1MiB body；不再回溯旧任务
- 风险点：本仓库 `task_categories`/`task_templates` 已有数据，seed 必须"仅缺失时插入"

### B3 种子意图与自定义执行器（C3）— ~0.5k 行
- 验收：`open` 直投 vs custom `proposed` 两路；非法 `pre_agent` 400；领取冲突拒绝

### B4 Finding 编排（C4）— ~1.2k 行
- 验收：派发幂等、补发、证据子图、同资产去重；四个预置 agent 播种幂等且不与本仓库 `reporter` 冲突

### B5 内网拓扑（C8）— ~2.2k 行 Go + 3.3k 前端
- 验收：5 表迁移幂等；防环/孤儿修复单测；GraphML/draw.io 导出可被解析；事实建边

### B6 拦截增强（C6 可移植部分）— ~0.4k 行
- 验收：`agents` 作用域（`work#N`→`worker`）；标签重命名级联；8 条 planner 规则正则可编译 + 命中/误伤用例；MCP 解包

### B7 资产与凭据（C7）— ~1.3k 行 Go + 1.0k 前端
- 验收：内外网三态；指纹合并不回退；凭据唯一键合并；secret 不出现在 Agent 输出

### B8 轨迹与可观测（C9）— ~0.3k 行 Go + 1.1k 前端
- 验收：`session=all` 与旧会话键行为不变；多 worker 工具配对不错配；日志级别热切换

### B9 运维与稳定性（C10 可移植部分）— ~0.6k 行
- 验收：配置导出/导入幂等；`upgrade-prompts` 试运行；熔断队列满丢弃计数；panic 恢复用例

### B10 Guard 判定增强（C12）— ~0.8k 行
- 落点：`db/schema.sql`(action CHECK 重建 + `fallback_action`/`seed_key`/`tool_names` 列 + `match_type` CHECK)、`intercept/intercept.go`(judge 动作)、`guard/guard.go`(判定链)、`llmrec/`(脱敏选项)、规则 CRUD
- 默认：规则级 judge 无种子；`fallback_action` 默认 `ask`；ask 预审默认关
- 验收：四动作用例；judge 未接线降级；模型失败/超时/非法输出转人工；审批来源区分；脱敏用例
- 回滚：新增分支 + 规则 CRUD；schema 追加列可留（幂等）

### B11 反蜜罐检测（C13-1..C13-5）— ~1.5k 行 Go（含自建语料测试）
- 落点：`intercept/detect.go`、`intercept/shellscan.go`、`intercept/fuzzy.go`（新）、`server/` seed 追加
- 默认：**全部默认关闭**；worker 4 条规则以禁用态播种
- 验收：五视图/上限；8 条 EX 规则三条对照；组件组合用例；自建语料回归；种子幂等不覆盖
- 风险：误伤；用"关闭态行为不变 + 显式开启"控制

### B12 反蜜罐处置与证据（C13-6..C13-10）— ~1k 行 Go
- 默认：资产排除/两轮 judge 随总开关；3/9 轮阈值默认关
- 验收：调用链四态；受控解码失败转 ASK；排除后调度三处硬约束；伪证据等级不可自填；阈值关闭态不变
- 风险：会写排除/系统事实 → 默认关，开启前需人工确认

### B13 场景独立组件（C15）— ~0.4k 行
- 默认：未启用保持现状
- 验收：启用时完整覆盖；未启用复制默认绑定；同事务固化；旧任务回退默认绑定

### B14 Traffic 安全加固（C14）— ~0.7k 行
- 默认：私有入口默认关；正文捕获保持当前默认
- 验收：ACL/认证 407；认证头剥离；degraded 503 + 探针恢复；SSE 真实字节；关闭正文捕获后的元数据
- 风险：与 Ghoul 透明网关抓包链路共存 → 只新增入口，不改现有链路

---

## 7. 风险

| 风险 | 说明 | 缓解 |
| --- | --- | --- |
| **双闸门语义重叠** | 源的"意图审核"（proposed）与本仓库既有"拦截审批/`pending_scope` 网段审批"是两套闸门 | B1 只做意图级；拦截审批保持不动；界面上分列"审核 / 拦截"两个 tab |
| **主循环被改写** | `server/engine.go` 两侧改动量都很大（±655 / ±401） | 只加分支函数；提交前对 `plannerLoop` 做逐行 diff 复核 |
| **前端整页照搬** | 源前端 33k 行按源页面结构组织，本仓库页面已分叉（`assets-tab.tsx` 等不同） | 只取能力片段组件，页面结构由本仓库决定 |
| **module/注释噪声** | 99% 的 `ld_pure_delta` 文件含 module 前缀与头注释改写 | 移植时先做归一化 diff，只搬语义增量 |
| **schema 约束放宽** | `ck_node_state` 是"改既有约束"，偏离纯追加纪律 | 见 Q3，需你批准；做法与本仓库既有 `DROP CONSTRAINT ... ADD CONSTRAINT` 迁移块一致 |
| **xlog 全局替换** | 换日志实现有回归面 | 默认保留原输出路径，`xlog` 只做新增分级与内存环；出问题可单点回退 |
| **测试依赖 PG** | 大量 `_test.go` 需 `ARTEX_PG_DSN` 指向隔离库 | 沿用既有 `ghoul_test`（bench 实例）；无 DSN 明确 skip，不计 pass |
| **0.1.8 无源码** | B10–B14 为按 README/文章设计重写的新函数，不是上游逐函数移植，行为可能与上游真实实现有差异 | 每批在台账记录设计与偏差；默认全部关闭；不依赖外部运行时 |
| **反蜜罐组件体量大** | 源文章称组件 24/51/15 + FM 种子 19 + 语料 1256 条 | 首版精简组件并配自建小语料回归；默认关；后续按误报/漏报迭代 |
| **消耗型阈值自动暂停** | C13-10 会暂停/停止任务分支 | 默认关闭，需显式配置 3/9 阈值后才生效 |
| **Traffic 与透明网关并存** | 本仓库 traffic 已有透明栈（TCP/UDP/DNS 网关） | 私有入口作为独立监听与 handler 新增，不改现有栈 |

---

## 8. 需要你确认的问题

**已决（2026-12-18）**：Q1–Q7 见 §0.0。

| # | 仍需确认的问题 | 我的建议 |
| --- | --- | --- |
| **Q8** | B10 需要两处**既有 CHECK 约束扩展**：`intercept_rules.action` 增加 `judge`、`match_type` 增加 `signal`（与 Q3 同款 `DROP CONSTRAINT … ADD CONSTRAINT` 幂等迁移）。是否批准？ | 建议批准（Q3 同款；否则 judge 动作与 signal 规则无法落库） |
| **Q9** | 文章《外网侦察agent》对应的 Skill 包（`external-pentest-recon`、两份 prompt、`assets/New Text Document.txt`）缺失。是否提供？不提供则按 S7 移出范围 | 建议：若你能提供这些文件，则作为 B15 按文件级 Port；否则移出，仅保留文章结论在案 |
| **Q10** | C13-10 消耗型阈值（3/9 轮）会自动暂停/停止任务分支，我按**默认关闭**处理；C13-5 的 worker 反蜜罐规则按**禁用态播种**处理。是否同意？ | 建议同意：两者都改变任务调度行为，默认关最稳，需要时在系统设置显式开启 |

---

## 9. 预期偏差（预登记，随批次更新）

| 偏差 | 内容 |
| --- | --- |
| 派发表 | 源用 `finding_agent_invocations`，本仓库已有 `finding_dispatches` → 新表并存、本仓库表继续服务原链路，派发幂等以源表为准 |
| 凭据表 | 源用 `asset_credentials(_links)`，本仓库已有 `credentials` → 新表只承载"发现/认证关系"，旧表只读迁移 |
| 报告 agent | 源 `reporter` 与本仓库自有 `reporter` 同名 → 保留本仓库实现，只补源侧"证据版本"语义 |
| 日志 | 源 `xlog` 全量接管；本仓库保留现有日志输出，`xlog` 仅新增分级/内存环 |
| 0.1.8 无源码 | B10–B14 为按 README/文章设计重写的新函数，不是上游 f89a374 的逐函数移植；与上游真实实现可能存在行为差异，逐批记录 |
| 反蜜罐语料 | 源文章称 1,256 条语料；本计划自建小规模语料并带回归测试，数量不等价 |
| 沙箱联动 | 0.1.8 的冻结/销毁/quarantine/出口 canary 依赖 OpenSandbox，本仓库不实现；反蜜罐在 host 模式只阻断当前调用并记录「无 Sandbox 可冻结」 |
| 外网侦察 Skill | 缺包，按 S7 挂起（Q9） |

---

*本文件为最终计划：批准后按 B1→B14 推进，每批完成后在本文件勾选并写"改了什么 / 证据 / 偏差"。*

---

## 10. 执行记录（按批）

### B1 审核闸门（C1-1..C1-11）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/intent_review.go` | 待审/驳回查询、`ApproveIntentAt`/`RequestRevisionAt`/预审标注（版本 CAS）、`TasksWithProposed`、`ListIntentsPageWithSources` |
| 新增 | `db/intent_edit.go` | 移植自源同名文件：`UpdateIntent`/`SoftDeleteIntentAt` |
| 新增 | `db/review_flow_test.go` | 聚焦审核状态机与 `TasksWithProposed` 的 PG 测试（新写，源测试需其自有测试基建） |
| 追加 | `db/schema.sql` | `tasks.review_enabled/review_auto`、`task_categories.default_review_enabled` 列；`ck_node_state` 幂等追加 `proposed`（Q3 批准的唯一既有 CHECK 扩展） |
| 新增 | `agent/tools_review.go`、`tools_intent.go`、`tools_intent_list.go`、`tools_review_intent.go`、`review_prompt.go` | 审核工具组与三套运行入口、意图修订/取消、`list_intents`、proposed 创建内核、review 默认提示词（`claim_executor_intent` 留 B3） |
| 追加 | `agent/tools.go`、`tools_insert.go`、`planner.go`、`promptcatalog.go` | ToolSet 审核回调字段/Setter、planner/mainagent 工具表、planner 强制送审提示、`review` 提示词种子 |
| 追加 | `db/db.go` | `review` 内置 agent 种子 |
| 新增 | `server/review.go`、`server/review_task.go` | ReviewRunner/槽位/预审/自动处置/5 个 HTTP 端点、审核确认卡种子、Task 取消/驳回触发方法 |
| 追加 | `server/server.go`、`manager.go`、`dto.go`、`task_llm.go`、`task_metadata.go` | 路由、Runner 启动与种子、Task/DTO/创建/PATCH 的审核字段、planner 回调接线 |
| 新增 | `intercept/review_tools.go` | `ReviewWriteTools`/`IsReviewWriteTool` |
| 新增 | `web/src/app/(main)/function/tasks/detail/_tabs/review-tab.tsx` | 审核面板（列表/批准/驳回/对话） |
| 追加 | `web/src/lib/types.ts`、`api.ts`、`tasks/detail/page.tsx` | 审核类型/API、审核 tab 接入（仅 review_enabled 任务显示） |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept` | exit 0 |
| `go vet ./agent ./server ./db ./guard ./intercept` | exit 0 |
| `go test ./db -run 'TestReviewProposedFlow\|TestTasksWithProposed' -count=1`（`ghoul_test_ldb1`） | `ok 5.479s` |
| `go test ./agent ./intercept -count=1` | 均 `ok` |
| `go test ./server -count=1`（`ghoul_test_ldb2` 全新隔离库） | `ok 114.060s` |
| `go test ./server -count=1`（`ghoul_test_ldb1`，与前端构建并发） | **FAIL 300.192s**（原因未定位；换新库重跑通过，见下表"已知问题"） |
| `go test ./db -count=1`（`ghoul_test_ldb3` 全新隔离库） | `ok 104.409s` |
| `./node_modules/.bin/tsc --noEmit`（web） | exit 0 |
| `NEXT_EXPORT=1 ./node_modules/.bin/next build`（web） | exit 0 |

**偏差 / 未完成（均已记录，不冒充完成）**

1. `target_executor` 服务端校验依赖 B3 的 `executor_key`，本批未接（`checkExecutor` 为 nil，送审/修订不校验执行器）。
2. planner 提示改用 `list_intents(states=["proposed"])` 查看驳回稿，源 `rejected_intents` 概览块未移植。
3. `xlog` 属 B8，本批用 `log.Printf`。
4. 审核消息详情用 `ActivityPage` + 逐条 `ActivityDetailWithSources`（本仓库无 `ActivityPageWithDetail`）。
5. 任务删除/归档时调用 `cancelReview` 的调用点未接；`beginTaskOperation` 已阻止并发删除。
6. 分类预设默认审核开关（`task_categories.default_review_enabled`）仅建列；建任务按分类兜底属 B2。
7. 前端为最小可用面板，未做源面板的除错细节/快捷交互；审核 tab 仅 review_enabled 任务显示。

**已知问题**

- 首次 `go test ./server` 在 `ghoul_test_ldb1` 上失败（300.192s，无失败用例名留档）。随后在全新库 `ghoul_test_ldb2` 重跑通过；两次差异为"复用库 + 与 next build 并发"。暂记"环境/库状态相关待复核"，不计为通过。

### B1 验收状态

- 2026-12-18 用户验收通过（“验收B1然后推进完成”）。B1 初版遗留偏差继续留在 §10 B1 表，后续批次按依赖处理（B3 补 `executor_key` 校验、B2 已补分类默认审核开关）。

### B2 模板库、场景预设、提示词快照（C2-1..C2-7、C5-1、C5-4）— 2026-12-18 完成

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/planner_templates.go`（源 `db/config.go` 模板块）、`db/worker_templates.go`、`db/template_crud.go` | planner/worker 模板 CRUD、默认/删除保护、首插 seed |
| 新增 | `db/scenario_templates.go` | `ExternalPentestTemplateName`、`GetTaskCategoryByNKey`、`SeedTaskCategoryPresetIfEmpty`、`GetScenarioDefaults` |
| 追加 | `db/schema.sql` | `planner_templates`/`worker_templates` 表与索引/触发器；`task_categories` 6 列；`tasks.planner_prompt_override/worker_prompt_override` 列 |
| 追加 | `db/tasks.go` | Task/创建选项的提示词快照与 `worker_count` 字段、列顺序 |
| 新增 | `agent/planner_domain_templates.go`、`agent/worker_domain_templates.go`、`agent/tools_constraints.go` | 五领域模板种子；`list_task_constraints` 工具与 `ListConstraintsTool` 暴露 |
| 追加 | `agent/planner.go`、`agent/worker.go`、`agent/execution_mode.go` | 任务级提示词快照优先链；合并源执行模式识别语义（保留既有入口） |
| 新增 | `server/template_handlers.go`、`server/planner_templates.go`、`server/worker_templates.go`、`server/jsonbody.go`、`server/prompt_template_seed.go`、`server/task_validate.go` | 模板端点与试渲染；限长 JSON 解码；模板/场景播种；建任务校验 helper |
| 追加 | `server/server.go`、`server/manager.go`、`server/task_llm.go` | 模板路由、播种调用、建任务场景兜底与快照链、1MiB body、任务字段接线 |
| 新增 | `db/template_library_test.go`、`agent/domain_template_seed_test.go`、`server/jsonbody_test.go` | 模板 CRUD/场景预设/模板种子/执行模式/限长解码与 worker_count 校验测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -run 'TestTemplateLibraryCRUD\|TestScenarioPresetDefaults'`（`ghoul_test_ldb1`） | `ok 0.801s` |
| `go test ./agent -run 'TestDomainTemplateSeeds\|TestExecutionModeMergedDetection'` | `ok 0.013s` |
| `go test ./server -run 'TestDecodeJSONBoundedErrors\|TestValidateWorkerCount'` | `ok 0.150s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb4`） | `ok 101.184s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb4`） | `ok 112.910s` |

**偏差 / 未完成**

1. `asset_mode` 仅建列/播种，未建任务落库与 DTO 透出（占位语义，按源亦为占位）。
2. `seed_first_intent`/`seed_executor` 仅建列；种子意图与执行器属 B3。
3. 模板管理前端（源 `prompt-template-manager.tsx`）未纳入本批；后端端点齐备。
4. `migrateExternalPentestDefaultTemplates` 改名迁移未移植（本仓库首次播种即用「外网渗透」）。
5. `normalizeSourceTaskIDs` 已移植但建任务仍用本仓库既有内联实现（行为一致，未替换）。
6. `validatePreAgent` 属 B3（依赖 `executor_key`）。

### B3 种子意图与自定义执行器（C3-1..C3-6）— 2026-12-18 完成

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/agent_executor.go` | `GetAgentByExecutorKey`/`CheckExecutorKey`/`SetAgentExecutorKey`/`SetAgentPlannerControlled` |
| 新增 | `db/executor_intent.go` | `DispatchFrontier`/`ClaimExecutorIntent`/`AssignedIntents`/`HasAssignedIntent`/`HasExecutorDispatchWork`/`HasPendingUncontrolledCustomIntent`/`HasCustomExecutorIntentActive` + 过滤片段 helper |
| 新增 | `db/dispatch_targets.go` | `CanonicalAssetKey(s)`/`ListTaskDispatchTargets`/`TaskDispatchConflictError` |
| 追加 | `db/schema.sql` | `agents.executor_key`（CHECK+唯一部分索引）、`agents.planner_controlled`、`task_dispatch_targets` 表 |
| 追加 | `db/config.go`、`db/tasks.go` | Agent 结构/列/扫描加 `executor_key`/`planner_controlled`；Task/创建选项加 `PreAgent`（不落表） |
| 新增 | `agent/customexec.go`、`agent/intent_exec_base.go`、`agent/tools_executor.go` | `RunCustomExecutor`、公共装配块、`CustomExecutorTools` + `claim_executor_intent`（B1 拆出，本批恢复） |
| 新增 | `server/executor_engine.go` | `executorKeyForIntent`/`queuedIntentState`/`resolveExecutor`/`CanDispatch`/`providerForProfile→providerFn` 适配、`customExecutorLoop`/`nextExecutorCandidate`/`runCustomExecutorSafely`/`checkExecutorKey` |
| 追加 | `server/engine.go` | Engine `providerFn`；`Run` 对 `PreAgent` 任务先跑 custom 阶段再启默认 worker 池；`runIntent` 对 `payload.executor` 路由到 `RunCustomExecutor`（人工续跑消息仍走默认 worker）；`proposed` 空 executor/执行器不可用 → blocked |
| 追加 | `server/server.go`、`manager.go`、`task_validate.go` | `pre_agent` 请求字段/校验/分类 `seed_executor` 兜底、`seed_first_intent` 分类兜底、`seedFirstIntent` 写 custom proposed、`validatePreAgent`；挂 `providerFn` |
| 追加 | `server/task_llm.go`、`server/review.go` | planner 与审核对话接 `SetExecutorChecker`（补齐 B1 遗留偏差） |
| 追加 | `server/server_mgmt.go` | Agent 保存接口接受 `executor_key`/`planner_controlled` |
| 新增 | `db/executor_test.go` | executor_key CRUD/内置拒绝/DispatchFrontier/领取 CAS/active 判定测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -run 'TestExecutorKeyAndDispatch'`（`ghoul_test_ldb1`） | `ok 0.477s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb5`） | `ok 105.766s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb5`） | `ok 123.786s` |
| `go test ./intercept -count=1` | `ok 0.305s` |
| `go test ./agent -count=1` | 首次 **FAIL**（`TestDetectExecutionMode`，既有标记被替换语义覆盖）；修复为"既有标记 ∪ 源标记"后 `ok 1.504s` |

**偏差 / 未完成**

1. `on_task_create` 触发器（对话型自动接管）未移植：`hasOnTaskCreateTrigger` 恒 false，custom 阶段始终由 `customExecutorLoop` 执行。
2. 本仓库 norma v0.4.3 的 `agentcore.Options` 无 `Root` 字段：文件工具边界沿用本仓库既有 `isolateRunTools`/工具装配层。
3. `planner_controlled=false` 目前只落数据与查询（`HasPendingUncontrolledCustomIntent`）；Planner 门控抑制点（源 `shouldHoldPlannerForUncontrolledAgent` 等）待 B4 与预置 dispatch agent 一起复核接线。
4. `dispatch_targets` 仅移植数据层（`task_dispatch_targets` 写入/查询）；`spawn_task`/`append_finding_to_task` 的调用属 B4。
5. 执行器路由的端到端（真实 LLM）未做冒烟；以编译、单元与隔离库全量测试为证据。

### B4 Finding 编排（C4-1..C4-9）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/finding_invocations.go`、`server/finding_invocations.go` | `finding_agent_invocations` 幂等登记/待补发/回填会话；`dispatch_finding_to_agent` 工具与入队 |
| 追加 | `db/schema.sql` | `finding_agent_invocations` 表 + 待补发索引 |
| 新增 | `server/finding_handoff.go`、`server/dispatch_assets.go`、`db/finding_chain_copy.go`、`db/finding_lineage_selective.go` | `append_finding_to_task`、`check_internal_asset_task`、Finding 祖先链选择性复制 |
| 追加 | `db/tasks.go` | `TaskCreateOptions.DispatchAssetKeys/DispatchFindingID/CopyFindingChain`，同事务写 `task_dispatch_targets` 与复制证据链 |
| 新增 | `agent/vuln_dispatcher_prompt.go`、`server/finding_dispatch_seed.go`、`agent/trace_cleaner.go`、`server/trace_cleaner.go` | 预置 `vuln_dispatcher`/`trace_cleaner` agent 与提示词种子 |
| 追加 | `server/orchestration.go`、`server/trigger` 队列（`server.go`/`conversations.go`/`finding_invocation_queue.go`） | 编排工具注册与绑定（`dispatch_finding_to_agent`→`planner`）；触发队列携带调用引用并回填会话；`spawn_task` 新增 `finding_id`/`target_asset`/`name`/`pre_agent`/`planner_prompt`/`planner_template_id`/`planner_template_nkey`/`worker_count` 与场景/审核继承 |
| 新增 | `db/finding_invocations_test.go` | 幂等登记、待补发、会话回填测试 |
| 复用 | 本仓库已有 `finding_retests`、`reporter`、`retester`、`evidence_version` | C4-7/C4-8 已存在，未重复移植 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -run 'TestFindingInvocationIdempotent'`（`ghoul_test_ldb1`） | `ok 0.580s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb6`） | `ok 95.933s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb6`） | `ok 119.195s` |
| `go test ./intercept -count=1` | `ok 0.198s` |
| `go test ./agent -count=1` | 首次组合跑 **FAIL**（13.931s，未留失败用例名）；单独重跑 `ok 1.675s`/`1.373s`，`./agent ./intercept` 组合重跑均 `ok`；疑似时序/负载 flaky，未定位，不计为通过 |

**偏差 / 未完成**

1. 源存量库一次性迁移未移植：`finding_orchestration_migration.go`、`finding_prompt_migration.go`、`external_review_migration.go`、`upgradeVulnDispatcherV2` 等（本仓库新库无历史行）。
2. `on_task_create` 触发器未移植（对话型自动接管）。
3. `planner_controlled=false` 的 Planner 门控抑制点未接（数据/查询已就绪）。
4. `refreshBuiltinToolSchemas` 的版本 flag 刷新未为本批新参数加迁移（旧库工具 schema 不会自动更新）。
5. 预置 agent 的 `reporter`/`retester` 保留本仓库实现，只补缺失的 `vuln_dispatcher`/`trace_cleaner`。

### B5 内网拓扑（C8-1..C8-6）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/task_topology.go`、`db/task_topology_editor.go`、`db/topology_fact_edge.go`、`db/topology_store.go`、`db/migrate_topology.go` | 关系写入/编辑器/事实建边/迁移函数（`RecordTaskTopologyRelation`、`TaskTopologyEditor` 等） |
| 追加 | `db/schema.sql` | `task_topology_nodes/edges/groups/notes` 四表 |
| 新增 | `server/task_topology_editor.go` | 12 个拓扑端点（GET/节点/边/分组/备注/seed），仅内网渗透分类可用 |
| 追加 | `server/server.go` | 拓扑路由注册 |
| 追加 | `agent/tools.go` | `factItem.Topology`、`record_fact` schema 的 `topology` 字段、事实落库后 `BuildEdgesFromFact` |
| 新增 | `web/src/app/(main)/function/tasks/detail/_tabs/topology*`（11 文件） | 拓扑编辑器前端；`types.ts`/`api.ts` 追加类型与方法；详情页 coverage tab 接入切换 |
| 新增 | `db/task_topology_test.go` | 关系写入/证据门控/图查询/事实建边测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -run 'TestTaskTopologyRelationAndGraph'`（`ghoul_test_ldb1`） | `ok 0.603s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb7`） | `ok 111.028s` |
| `go test ./server -count=1` | 首轮 `ghoul_test_ldb7` **FAIL**（`TestNotifyDigestSegmentsAndDefersRemainder`，与 db/server/agent 连续跑同库）；单独重跑该用例 `ok 4.255s`；换全新库 `ghoul_test_ldb11` 全量 **ok 98.929s** |
| `go test ./intercept -count=1` | `ok 0.165s` |
| `go test ./agent -count=1`（带 DSN） | **FAIL** 3 例：`TestGraphOverviewExpandsAssociatedCompanyScope`（`coverage.scope` 为 nil）、`TestReportFindingAtomicContract`（要求 evidence，测试未给）、`TestWorkerReviewContextAcrossToolCalls`（`ReviewInput.Version` 期望 4、代码为 5）。**基线 HEAD 即不一致**（`git show HEAD:intercept/review_context.go` 为 `Version: 5`、`HEAD:agent/review_context_test.go` 期望 4；finding evidence 校验亦在 HEAD 存在），与本批移植无关；不带 DSN 时这些 DB 用例被 skip（此前 B1–B4 的 agent "ok" 即属此情况） |
| `web: ./node_modules/.bin/tsc --noEmit` | exit 0 |
| `web: NEXT_EXPORT=1 next build` | exit 0 |

**偏差 / 未完成**

1. `migrateTaskTopologyOverrides` 等存量迁移已移植但未接入启动链（新库由 schema `IF NOT EXISTS` 直接建全量结构）。
2. 前端入口按 `category_name == "内网渗透"` 近似判定（Task DTO 无 `category_nkey`）。
3. `autoLayout` 无依赖分层布局替代 `@dagrejs/dagre`（未新增依赖）。
4. 拓扑前端依赖 `@xyflow/react`（本仓库已有）与现有 UI 组件；未做浏览器端交互冒烟。

### B6 拦截增强（C6-1..C6-5）— 2026-12-18 完成

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `db/schema.sql` | `intercept_rules.tags`/`agents` 列（默认 `[]`/`["all"]`） |
| 追加 | `db/intercept.go` | `InterceptRule` 加 `Tags`/`Agents`，列清单与扫描扩展（JSON 容错 + 空 agents 归一 all） |
| 新增 | `db/intercept_tags.go` | `CreateInterceptRuleWithMeta`/`UpdateInterceptRuleWithMeta` 与标签批处理函数（原签名保持不变） |
| 新增 | `intercept/agent_scope.go` | `MatchCtx` 身份过滤、`agentBaseName`（`work#N`→`worker`）、`ruleAppliesToAgent`、`AgentNameFromContext`、`SkipReviewGateFor` |
| 追加 | `guard/guard.go` | `ExecuteExtraTool` 解包真实工具名、启用集门控、`MatchCtx`、日志/判官/审批统一真实名、审核闸门来源校验 |
| 新增 | `server/intercept_tags.go` | 标签管理端点与 `normalizeInterceptMeta` |
| 追加 | `server/intercept.go` | 规则 CRUD 接受 tags/agents 并使用 `*WithMeta` |
| 新增 | `server/intercept_planner_seed.go` | planner 8 条 DB 正则种子 + 旧名/标签/文案幂等迁移 |
| 追加 | `server/server.go` | 标签路由 + `seedPlannerInterceptRules` 启动接线 |
| 新增 | `intercept/agent_scope_test.go`、`db/intercept_tags_test.go` | 身份归一/作用域判定单测；tags/agents 写入与标签批处理 PG 测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./intercept -count=1` | `ok 0.185s`（含移植的 agent scope 单测） |
| `go test ./db -run 'TestInterceptRuleTagsAndAgents'`（`ghoul_test_ldb1`） | `ok 0.426s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb12`） | `ok 112.764s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb12`） | `ok 130.337s` |
| `go test ./agent -count=1`（无 DSN，DB 用例 skip） | `ok`（带 DSN 的 3 个基线失败见 B5 记录，不属本批） |

**偏差 / 未完成**

1. 审核确认卡种子仍走原 `CreateInterceptRule`（DB 默认 agents=`["all"]`），由 guard 的 `SkipReviewGateFor` 保证非 review 会话绕过。
2. 标签管理前端未纳入本批；后端端点齐备。
3. 规则 `judge` 动作/`fallback_action`/`match_type='signal'` 属 B10/B11（按 Q1 分解）。

### B7 资产与凭据（C7-1..C7-7 后端）— 2026-12-18 完成初版（前端待补）

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `db/credential_relations.go` | 源 `db/credentials.go`；为避免与本仓库加密凭据库冲突更名 `AssetCredentialStore`/`AssetCredential*`；身份去重、discovered/verified 关系、`AggregateAuth`/`PopulateAuth`、`QueryIntranetAssetsByTask`/`IsVisibleForTask`/`PruneOrphaned` |
| 追加 | `db/schema.sql` | `asset_credentials`/`asset_credential_links` 两表 + 索引（已修复索引语句截断导致的 schema 语法错误） |
| 新增 | `db/host_assets.go` | `QueryHosts` 主机投影 + 公司/任务/DSL/内外网三态过滤 |
| 追加 | `db/assets.go` | `PortService` 加 `Product`/`Version`；`marshalPortServices` 透传；`UpsertIP`/`AppendIPPort` 合并优先带指纹条目 |
| 新增 | `server/credential_migration.go`、`server/asset_hosts.go` | 旧 `assets.auth` 回填迁移（接启动链）；`parseBoolTriState`、`GET /api/credentials/intranet/assets` |
| 追加 | `server/assets.go`、`server/server.go` | `GET /api/assets?type=host`（`intranet` 参数）+ 路由 + 迁移调用 |
| 新增 | `agent/tools_credentials.go`、`agent/credential_strip.go` | `record_credential`/`mark_credential_verified` 工具（注册进 WorkerTools，不回显 secret）；`stripAuthSecrets` 用于 `list_assets` 输出 |
| 新增 | `db/credential_relations_test.go` | 指纹合并、主机投影内外网、凭据去重/跨资产认证/孤儿回收测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -run 'TestCredentialRelationsAndHostAssets'`（`ghoul_test_ldb1`、`ldb14`） | `ok` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb15`） | `ok 117.725s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb15`） | `ok 123.034s` |
| `go test ./intercept -count=1` | `ok 0.166s` |
| `go test ./agent -count=1`（无 DSN） | `ok 1.402s` |
| 首轮失败记录 | 追加 schema 时截断 `CREATE INDEX` 语句导致全量 schema 语法错误（已修复）；`marshalPortServices` 未透传指纹字段导致指纹合并测试失败（已修复） |

**偏差 / 未完成**

1. **前端待补**：源资产页重构组件（`host-assets.tsx`/`task-tabs.tsx`/`task-manager.tsx`/`auth-group.tsx` 与资产页分区改造）尚未移植；本批未改前端，未跑 tsc/build。
2. `insert_assets` 的 `extra` 合并未移植（源用 `extra = assets.extra || EXCLUDED.extra`；本仓库 assets 无 extra 列）。
3. 新 `asset_credentials`/`asset_credential_links` 与旧 `credentials` 表并存，旧表未改；旧 `assets.auth` 仅迁移不删列。
4. `list_untested_assets` 输出为 `[]db.CoverageAsset`（无 Auth/secret），未调用 strip。

### B7 前端补完 — 2026-12-18

- 移植 `auth-group.tsx`、`host-assets.tsx`、`task-tabs.tsx`、`task-manager.tsx`；新增适配面板 `host-assets-panel.tsx`（任务过滤/内外网三态/批量删除/任务管理抽屉）；资产页新增「主机」Tab（保留既有各资产 Tab，未做整页重构）。
- 追加类型 `AssetHostRow`/`AssetHostService`/`AssetAuthItem` 与 API `hostAssets`/`intranetTaskAssets`；`lib/utils.ts` 补 `fmtTime`；发现筛选支持 `asset_ids`（后端 `FindingFilter.AssetIDs` + `asset_ids` 查询串 + 前端 `FindingQuery.assetIDs` 序列化）。
- 证据：`go build`/`go vet` exit 0；`ghoul_test_ldb16` 上 `go test ./db -count=1` `ok 122.114s`、`go test ./server -count=1` `ok 116.854s`；`tsc --noEmit` 与 `NEXT_EXPORT=1 next build` exit 0。
- 偏差：未按源整页重构资产页（新增主机 Tab 与源页面结构不同）；未做浏览器交互冒烟。

### B8 轨迹与可观测（C9-1..C9-5）— 2026-12-18 完成

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `server/server.go` | `parseActivitySession("all")` 零过滤；`cors(accessLog(requireAuth(mux)))`；`log_level` 设置热切换+启动应用；settings 响应带 `log_level` |
| 新增 | `xlog/xlog.go`、`xlog/xlog_test.go` | 四级日志 + Oncef；`GHOUL_LOG_LEVEL` 优先/`ARTEX_LOG_LEVEL` 回退 |
| 新增 | `server/accesslog.go`、`server/accesslog_test.go` | 访问日志中间件 + req id |
| 追加 | `server/logsink.go`、`web/src/lib/types.ts`、`system/logs/page.tsx` | 级别前缀解析（含 debug）、前端 debug 过滤与样式 |
| 新增 | `web/.../_tabs/trajectory-{tab,minimap,drawer}.tsx` | 轨迹页（时间线/筛选/minimap/抽屉/意图归属） |
| 追加 | `web/src/components/transcript.tsx`、`tasks/detail/page.tsx` | `showWorkers`、workerLabel/Color 导出、worker 作用域配对、`data-seq` 锚点；轨迹 Tab 接入 |
| 新增 | `server/activity_session_all_test.go` | `session=all` 零过滤与旧键行为 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept ./xlog`、`go vet` 同 | exit 0 |
| `go test ./xlog -count=1` | `ok 0.022s` |
| `go test ./agent ./intercept -count=1`（无 DSN） | 均 `ok` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb17`） | `ok 132.997s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb17`） | `ok 142.037s` |
| `web: tsc --noEmit`、`NEXT_EXPORT=1 next build` | exit 0 |

**偏差 / 未完成**

1. `sandbox_state_changed` 通知属 0.1.8 挂起项（无源码）。
2. 日志级别热切换的后端设置与日志页过滤已支持；系统设置页的级别选择控件未加（可由 `PUT /api/settings` 设置）。
3. accesslog 仅记录 4xx/5xx/慢请求；req id 已注入 ctx（`ReqIDFrom`）。

### B9 运维与稳定性（C10-1..C10-5）— 2026-12-18 完成

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `scripts/ghoul-config.sh` | 源 `scripts/artex-config.sh` 移植；env 前缀 `GHOUL_*` 优先 / `ARTEX_*` 回退；`upgrade-prompts` 改为显式提示（不执行源审核流 SQL） |
| 追加 | `start.sh` | source 脚本 + `export-config`/`import-config`/`upgrade-prompts` 子命令 |
| 追加 | `server/llmpool.go` | 熔断状态持久化改单 writer + 有界队列（2000，满丢弃记日志） |
| 追加 | `server/server.go` | 主 Agent 单轮 10 分钟兜底超时 |
| 追加 | `agent/compaction.go` | 后台压缩 panic 恢复 |
| 新增 | `server/llmpool_health_writer_test.go` | 5000 次熔断事件不增长 goroutine |
| 既有 | `db/agent_executor.go` | 内置 agent `executor_key:""` 空操作修复（B3 已带） |
| Skip | `deploy.sh`/`Dockerfile.source`/sandbox compose、`selfupdate` | 按计划 §3 C10-6/C10-7（本仓库自有构建链与更新源） |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `sh -n start.sh`、`sh -n scripts/ghoul-config.sh` | 通过 |
| `go build ./agent ./server ./db ./guard ./intercept ./xlog`、`go vet` 同 | exit 0 |
| `GHOUL_DB_URL=... sh ./start.sh export-config <dir>`（`ghoul_test_ldb1`） | exit 0，21 个文件（19 类 + 元信息） |
| `GHOUL_DB_URL=... sh ./start.sh import-config <dir>` ×2（`ghoul_test_ldb1`） | 连续两次 exit 0 |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb18`） | `ok 106.664s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb18`） | `ok 128.636s` |
| `go test ./agent ./intercept ./xlog -count=1`（无 DSN） | 均 `ok` |
| `go test ./server -run 'TestLLMHealthRegistryBoundedWriter\|TestParseActivitySessionAll\|TestAccessLog'` | `ok 2.758s` |

**偏差 / 未完成**

1. `upgrade-prompts` 不执行源仓库的审核流提示词 SQL（该 SQL 会写入源仓库专属提示词正文，本仓库迁移均在启动时幂等执行）。
2. 配置导出/导入的 MCP 本地程序随包迁移逻辑沿源脚本；未做 MCP 二进制端到端迁移测试。
3. 部署脚本与 selfupdate 按计划 Skip。

### B10 Guard 判定增强（C12-1..C12-6，0.1.8 新特性重写）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `db/schema.sql` | `intercept_rules.action` CHECK 幂等加 `judge`、`match_type` CHECK 加 `signal`（Q8 批准的既有 CHECK 扩展）；`fallback_action`/`seed_key`/`tool_names` 列 |
| 追加 | `db/intercept.go`、`db/intercept_judge.go` | 结构体/列/扫描扩展；`CreateInterceptRuleExtended`/`UpdateInterceptRuleExtended`；`SetInterceptDecisionSource` |
| 新增 | `intercept/judge_action.go` | `RunRuleJudge`/`ResolveRuleDecision`：judge 动作、模型失败固定转人工、fallback_action 降级、ask 预审、来源标注 |
| 追加 | `intercept/intercept.go`、`intercept/agent_scope.go` | `Decision.FallbackAction/Source`；`MatchCtx` 工具范围与 fallback；Log/HandleAsk 回写 decision_source；Judge 调用接 `llmrec.WithNoRawBodies` |
| 追加 | `guard/guard.go` | 命中规则后调用 `ResolveRuleDecision` |
| 追加 | `server/intercept.go`、`server/intercept_tags.go`、`server/server.go` | 规则 CRUD 接受 fallback/tool_names/seed_key 并使用 Extended；`llm_judge_pre_ask_enabled` 设置读写与展示 |
| 追加 | `llmrec/capture.go` | `WithNoRawBodies`/`NoRawBodies`，noRaw 时不捕获正文 |
| 新增 | `db/intercept_judge_test.go` | judge/signal 存储、fallback 默认 ask、tool_names、decision_source 回写 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept/xlog/llmrec） | exit 0 |
| `go test ./db -run 'TestInterceptRuleJudgeFields'`（`ghoul_test_ldb1`） | `ok 0.502s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb19`） | `ok 130.386s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb19`） | `ok 129.296s` |
| `go test ./agent ./intercept ./xlog -count=1`（无 DSN） | 均 `ok` |

**偏差 / 未完成**

1. 规则级 judge 复用全局 Judge 配置（`llm_judge_enabled` + profile + prompt + timeout）；未启用/未接线时降级 fallback_action。
2. `match_type='signal'` 仅存储与 CRUD 支持，组件组合规则语义在 B11 落地。
3. 审计/Activity 的完整脱敏仅覆盖 llmrec 原始正文捕获；未逐字段重写全部审计日志。
4. 前端规则编辑表单未加 fallback_action/judge 选项（后端 API 已支持）；未改前端故未跑 tsc/build。

### B11 反蜜罐检测（C13-1..C13-5，0.1.8 新特性重写）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 新增 | `intercept/detect.go` | 工具解包 + 五视图 + 有界解码 + 状态标记 |
| 新增 | `intercept/shellscan.go` | 有界 shell 词法（引号/替换/管道/重定向、单引号字面量） |
| 新增 | `intercept/signal_rules.go` | EX-01..08、模糊信号、worker 组合信号与注册表 |
| 追加 | `intercept/agent_scope.go`、`intercept/intercept.go` | `match_type='signal'` 规则按内置信号评估（Guard 与 MatchWithError 两条链） |
| 新增 | `server/intercept_worker_seed.go` | 4 条 worker 反蜜罐规则（禁用态播种、幂等） |
| 追加 | `server/server.go` | 启动调用 `seedWorkerInterceptRules` |
| 新增 | `intercept/honeypot_test.go` | 文章三条对照、EX/模糊/worker 信号、有界解码与 shell 扫描测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept） | exit 0 |
| `go test ./intercept -count=1` | `ok 0.175s`（含全部 honeypot 测试） |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb20`） | `ok 100.970s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb20`） | `ok 111.161s` |
| `go test ./agent -count=1`（无 DSN） | `ok 1.394s` |

**偏差 / 未完成**

1. 文章组件目录（24 敏感源 / 51 变换出口 / 15 组合 / 19 FM 种子）与 1256 条语料未逐条复刻；首版为 8 EX + 6 模糊信号 + 4 worker 组合信号 + 自建小语料测试。
2. 信号规则默认禁用态播种（Q10）；用户启用后生效。
3. `match_type='signal'` 仅在 Guard/Match 链评估；未接入独立 `intercept/detect` 诊断 API。
4. 前端规则页未加 worker 反蜜罐分组（按 `worker拦截` 标签可筛选）。

### B12 反蜜罐处置与证据（C13-6..C13-10，0.1.8 新特性重写）— 2026-12-18 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `db/schema.sql` | `task_asset_exclusions` 表；`findings.evidence_grade`（默认 untrusted_source_assertion） |
| 新增 | `db/honeypot_exclusion.go` | 排除同事务写系统事实、撤销、查询、排除资产集合 |
| 追加 | `db/exploration.go`、`db/executor_intent.go` | Frontier/DispatchFrontier 过滤排除资产；ClaimIntent/ClaimExecutorIntent 原子复核 |
| 追加 | `agent/tools.go`、`agent/tools_review_intent.go` | add_intent / review 建意图拒绝绑定排除资产 |
| 新增 | `intercept/honeypot_trace.go` | 工具调用链四态判定 |
| 新增 | `intercept/decode.go` | 受控解码（verified/unavailable/failed，有界、可逆验证） |
| 新增 | `agent/evidence_grade.go` | 伪证据分级归一化（模型不能自填 remote_target_observed） |
| 新增 | `server/honeypot_budget.go` | 消耗型阈值配置读取 + pause/stop 纯策略（默认关闭） |
| 新增 | `db/honeypot_exclusion_test.go`、`intercept/honeypot_b12_test.go`、`agent/evidence_grade_test.go`、`server/honeypot_budget_test.go` | 排除调度约束/链状态/解码/分级/阈值测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| 专项测试 | `TestHoneypotExclusionDispatchConstraints`、`TestControlledDecode`、`TestToolChainStatusFourStates`、`TestNormalizeEvidenceGrade`、`TestHoneypotBudgetAction` 通过 |
| `go test ./agent ./intercept -count=1`（无 DSN） | `ok 1.423s` / `ok 0.204s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb21`） | `ok 99.834s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb21`） | `ok 105.473s` |
| `go test ./server -run TestHoneypotBudgetAction` | `ok 0.085s` |

**偏差 / 未完成（重要）**

1. **自动触发未接线**：蜜罐判定/规则命中后自动调用 `ExcludeTaskAsset` 的链路（worker 停止、Sandbox 冻结、重排）未接入 Guard/Engine；当前提供数据层与硬约束，需内部调用/后续接线；host 模式无 Sandbox 冻结。
2. **两轮 Judge / 调用链状态未接入 LLM 提示**：`ControlledDecode`/`ToolChainStatus` 已实现并有测试，但未拼入 `RunRuleJudge`/`ReviewInput`。
3. **证据分级未暴露**：`findings.evidence_grade` 仅列与默认值；`report_finding` 不接受模型等级（默认即 untrusted），无平台自动判定 remote_target_observed 的链路，发现 API/前端未展示。
4. **阈值策略未接引擎**：仅有配置与纯策略函数；未在 plannerLoop 中执行自动暂停/停止。
5. 撤销排除未写审计事件。

### B13 场景独立组件（C13-11..14，0.1.8 新特性重写）— 2026-12-20 完成初版

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `db/schema.sql` | `task_categories.scenario_components`（默认 `[]`） |
| 新增 | `db/scenario_components.go` | 8 个内置组件目录；校验/角色渲染/专属工具禁用/指纹；类别读写（id/name） |
| 追加 | `db/task_categories.go` | `TaskCategory.ScenarioComponents`、列/扫描/创建返回扩展 |
| 新增 | `server/scenario.go` | `GET /api/scenario-components`、`PUT /api/task-categories/{id}/scenario-components`、`scenarioPromptSuffix` |
| 追加 | `server/server.go`、`server/task_llm.go` | 路由；worker/planner 提示词追加组件片段；worker 设置组件 key |
| 追加 | `agent/worker.go`、新增 `agent/scenario_tools.go` | `SetScenarioComponents`；专属工具有限过滤 |
| 追加 | `web/src/lib/types.ts`、`web/src/lib/api.ts` | 组件类型/类别字段/API 方法 |
| 新增 | `db/scenario_components_test.go`、`agent/scenario_tools_test.go`、`server/scenario_test.go` | 目录/校验/角色/禁用/持久化/工具过滤测试 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept） | exit 0 |
| `go test ./db -run 'TestScenarioComponents'`（`ghoul_test_ldb1`） | `ok 0.458s` |
| `go test ./agent -run TestFilterScenarioExclusiveTools`、`go test ./server -run TestScenarioPromptSuffixNilDB` | 通过 |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb23`） | `ok 116.576s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb24`，修复内联类别查询后） | `ok 107.942s` |
| `tsc --noEmit`、`NEXT_EXPORT=1 next build` | exit 0 |

**偏差 / 未完成**

1. 前端场景组件编辑 UI（任务类别对话框分组+排序）未实现，仅 API/类型就绪。
2. worker 工具缓存键未加组件指纹（当前 worker 每次 run 现算工具集，无缓存键）。
3. `scenario_components=[]` 表示未配置（不追加任何组件），未做“历史内置提示词标记→组件列表”的自动迁移；review 角色组件片段尚未接入审核提示词构建。
4. 组件正文为本仓库自拟通用指令（0.1.8 无源码）。

### B14 Traffic 安全加固（C13-15，0.1.8 新特性重写）— 2026-12-20

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `server/workspace.go` | 单文件 64 MiB 上限 + 请求总量 512 MiB；超限 413 |
| 追加 | `server/chatupload.go` | 单附件 32 MiB + 请求总量 128 MiB；超限 413 |
| 追加 | `web/src/components/markdown.tsx` | Markdown 错误边界降级纯文本，文本变更后恢复 |
| 核对 | `server/task_files.go`、`server/file_content.go` | 预览 inline / 下载 attachment + RFC 5987 `filename*` 已具备 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept） | exit 0 |
| `go test ./intercept`、`go test ./agent`（无 DSN） | `ok 0.498s` / `ok 2.935s` |
| `go test ./db -count=1`（`ghoul_test_ldb23`） | `ok 116.576s` |
| `go test ./server -count=1`（`ghoul_test_ldb24`） | `ok 107.942s` |
| `tsc --noEmit`、`NEXT_EXPORT=1 next build` | exit 0 |

**偏差 / 未完成**

1. 上传上限未新增专项自动化用例（依赖既有 workspace/chat 上传测试与编译验证）。
2. Markdown 降级为 React 错误边界（解析/渲染异常），未做解析超时/复杂度限制。

---

## 11. 归档记录（2026-12-20）

**状态**：B1–B14 全部批次已落地并逐批验证（0.1.8 新特性 B10–B14 按 Q1 作为新特性重写，默认关闭；C16 挂起项保持不变）。各批「偏差 / 未完成」均已逐条登记在 §10，属于计划 §9 预登记的偏差范围（0.1.8 无源码项的首版范围取舍、本仓库既有架构差异）。

**最终验收（末次全量）**

| 项目 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept`、`go vet` 同 | exit 0 |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb23`） | `ok 116.576s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb24`） | `ok 107.942s` |
| `go test ./agent ./intercept`（无 DSN） | `ok 2.935s` / `ok 0.498s` |
| `web: tsc --noEmit`、`NEXT_EXPORT=1 next build` | exit 0 |
| `sh -n start.sh`、`sh -n scripts/ghoul-config.sh` | 通过（B9 已验证） |

**归档删除清单（删除前已列出绝对路径并确认）**

- `/home/kali/Desktop/Ghoul/.reference`（总 4192 个文件，约 117 MiB）
  - `/home/kali/Desktop/Ghoul/.reference/archive`
  - `/home/kali/Desktop/Ghoul/.reference/artex-ld`
  - `/home/kali/Desktop/Ghoul/.reference/Artex二开系列：artex-ld 二开内容详细介绍.md`
  - `/home/kali/Desktop/Ghoul/.reference/Artex 二开系列：反蜜罐思路落地（2）.md`
  - `/home/kali/Desktop/Ghoul/.reference/Artex二开系列：反蜜罐的一些思考（1）.md`
  - `/home/kali/Desktop/Ghoul/.reference/Artex 二开系列：外网侦察agent.md`
  - `/home/kali/Desktop/Ghoul/.reference/artex二开系列：思路落地.md`
  - `/home/kali/Desktop/Ghoul/.reference/tmp`

**归档后**：`/home/kali/Desktop/Ghoul/.reference` 已删除（`ls` 确认不存在）；仓库代码不依赖该目录（仅 `.git/info/exclude` 中的忽略项可保留）。未执行 git commit（用户未要求）。

### C1 反蜜罐处置闭环 + 两轮 Judge 上下文（2026-12-20，用户批准从 C1 开始）

**用户明确不做的四项**：① 旧凭据表合并（`credentials`/`asset_credentials` 双表保持并存）；② 部署脚本/`selfupdate`（按原计划 Skip）；③ 组件目录一次性凑齐 24/51/15/19；④ 历史内置提示词自动迁移（保持 `scenario_components=[]` = 未配置语义）。

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `intercept/honeypot_action.go` | `HoneypotEvent`、`IntentIDFromAgentName`（要求 `· #<id>` 分隔，避免把 `work#1` 误认意图）、`SetOnHoneypot`、`NotifyHoneypotDeny` |
| 追加 | `intercept/intercept.go`、`intercept/agent_scope.go`、`intercept/judge_action.go` | `Decision.SeedKey`；`MatchCtx` 填入并沿 judge/fallback 传递 |
| 追加 | `guard/guard.go` | 最终 deny 分支调用 `NotifyHoneypotDeny`（仅内建后由 interceptor 校验 seed_key 与上下文） |
| 追加 | `db/honeypot_exclusion.go` | `IntentAssetIDs`；`ExcludeTaskAsset` 幂等（已排除不重复写系统事实） |
| 新增 | `server/honeypot_apply.go` | `applyHoneypotExclusion`（排除意图资产 + 系统事实 + KillWork + `honeypot_excluded` Activity）；`wireInterceptHoneypot` |
| 追加 | `server/server.go` | 启动时接 `wireInterceptHoneypot` |
| 追加 | `intercept/review_context.go`、`intercept/trace.go`、`intercept/honeypot_trace.go` | `ReviewInput.decoded_evidence`（verified/unavailable）/`call_chain`；`PriorToolChainStatus`；Trace 条目读取 |
| 新增 | `intercept/c1_test.go`、`server/honeypot_apply_test.go` | 意图解析/处置事件/调用链/受控解码上下文；排除+事实+KillWork+幂等 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept/llmrec） | exit 0 |
| `go test ./intercept -run 'TestIntentIDFromAgentName\\|TestNotifyHoneypotDeny\\|TestPriorToolChainStatus\\|TestBuildReviewInputHoneypotContext'` | `ok 0.010s` |
| `go test ./server -run TestApplyHoneypotExclusion`（`ghoul_test_ldb1`） | `ok 0.495s` |
| `go test ./intercept -count=1`（无 DSN，全量） | `ok 0.194s` |
| `go test ./agent -count=1`（无 DSN） | `ok 1.299s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb25`） | `ok 96.749s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb26`） | `ok 86.359s` |

**过程中发现并修复**

1. `IntentIDFromAgentName` 初版正则 `#(\d+)$` 会把 worker 槽位 `work#1` 误当意图 id → 改为必须带 `· #` 分隔（`·\s*#(\d+)$`），并补 `work#1` 用例。
2. 将 `call_chain` 附加给 `BuildReviewInput` 触发现有安全不变量测试失败（`TestReviewInputIgnoresAuditHistoryAndPreservesCurrentCall`、`TestReviewCompletionSendsCurrentCallWithoutHistory`：全局 judge 输入不得包含历史/信封字段数必须为 6）→ 全局 judge 保持只带当前调用的 `decoded_evidence`，调用链改由 `BuildRuleReviewInput` 仅提供给规则级 judge。

**行为与偏差**

1. 自动处置只对 `seed_key` 前缀 `ah.worker.` 的内建反蜜罐规则生效；用户自建规则即使 deny 也不自动排除（需人工处理）。
2. 触发条件为最终动作 `deny`；`ask` 规则经人工批准/拒绝不在此路径自动排除（人工拒绝的审批结果保持现状）。
3. KillWork 失败（work 已结束等）不影响资产排除与系统事实落库，仅记日志。
4. Sandbox 冻结仍不可用（OpenSandbox 挂起）；系统事实与日志明确记录“host 模式无 Sandbox 可冻结”。
5. 两轮 Judge 上下文不改变原 `Version` 与其他策略；`ControlledDecode` 仍只对长度足够且可逆验证的候选声称 verified。**安全不变量适配**：既有测试与设计要求“全局兜底 Judge 输入绝不包含历史（防提示注入）”，因此 `BuildReviewInput`（全局 Judge 使用）只附加当前调用的 `decoded_evidence`，不附加调用链；调用链 `call_chain` 仅由新增 `BuildRuleReviewInput` 附加给**规则级 Judge**（`RunRuleJudge`），保持全局兜底 judge 无历史语义不变。

### C3/C4 场景组件前端编辑 + review 角色片段 + 拦截规则表单 judge/fallback/signal（2026-12-20）

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `agent/tools_review.go` | 预审/自动处置/审核对话三处配置增 `ScenarioPrompt`，非空时追加到 review 系统提示词 |
| 追加 | `server/review.go` | 三处调用传 `scenarioPromptSuffix(s.m.pg, t.CategoryName, "review")` |
| 追加 | `web/src/lib/types.ts` | `InterceptAction` 加 `judge`、`InterceptMatchType` 加 `signal`、`InterceptRule` 加 `fallback_action`/`seed_key`/`tool_names`/`tags`/`agents`（可选） |
| 追加 | `web/src/app/(main)/system/intercept/page.tsx` | 规则表单：judge 动作、fallback_action、tool_names、signal 匹配类型+信号名候选提示；ActionBadge 支持 judge；列表显示「信号」；编辑保留内置字段 |
| 追加 | `web/src/app/(main)/function/tasks/page.tsx` | 任务分类管理抽屉内「场景组件」编辑区：目录分组展示、角色标签、勾选、已选顺序上下移/移除、保存（空=未配置提示） |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept ./llmrec`、`go vet` 同 | exit 0 |
| `go test ./agent ./intercept -count=1`（无 DSN） | `ok 3.627s` / `ok 0.518s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb27`） | `ok 143.340s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb27`） | `ok 144.026s` |
| `web: tsc --noEmit`、`NEXT_EXPORT=1 next build` | exit 0 |

**偏差 / 说明**

1. 场景组件保存仅对新创建任务生效（已运行任务的提示词在创建/启动时读取；B13 既有说明不变）。
2. 场景组件目录仍为自拟 8 个组件（用户已明确不做“一次性凑齐 24/51/15/19”）。
3. 拦截规则表单对 signal 仅提供内置信号名提示（未知信号不会命中）；`seed_key` 保持只读（不在表单中编辑，编辑时原值保留）。
4. `review` 角色组件片段已接入预审/自动处置/审核对话三处；worker/planner 之前已接（B13）。

### A3 消耗型蜜罐阈值接入引擎（B12 C13-10 未完成项，2026-12-20）

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `db/schema.sql` | `task_asset_budget`（task+asset 无证据连续/累计轮次、paused/stopped） |
| 新增 | `db/asset_budget.go` | `IntentYieldedEvidence`、`RecordAssetBudgetRound`、`ResetAssetBudget`、`RecordBudgetFact`、`AssetBudgetState` |
| 追加 | `db/honeypot_exclusion.go` | `exclusionFilterSQL`/`ExcludedAssetIDs` 纳入预算 `paused/stopped` 资产 |
| 追加 | `agent/tools.go` | add_intent 拒绝文案泛化为“排除或暂停自动执行（疑似蜜罐/资源预算阈值）” |
| 新增 | `server/honeypot_budget_runtime.go` | `applyHoneypotBudget`（意图结束结算：取阈值配置→读 yields→按资产记录→跨阈值写事实/Activity）；`Engine.applyHoneypotBudget` |
| 追加 | `server/engine.go` | `runIntent` 意图终态落库后、唤醒 planner 前调用预算检查 |
| 新增 | `server/honeypot_budget_runtime_test.go` | 关闭不生效/3 轮 pause/证据清零/累计 9 轮 stop/不重复/禁令与重置 |

**证据**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build`/`go vet`（agent/server/db/guard/intercept） | exit 0 |
| `go test ./server -run TestApplyHoneypotBudgetRuntime`（`ghoul_test_ldb1`） | `ok 0.656s` |
| `go test ./agent ./intercept -count=1`（无 DSN） | `ok 1.506s` / `ok 0.282s` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_ldb28`） | `ok 139.232s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_ldb28`） | `ok 199.238s` |

**偏差 / 说明**

1. “漏洞方向”以意图绑定资产近似；轮次在每次 runIntent 终态（含 blocked/exhausted）结算。
2. pause 与 stop 都落为自动派发禁令（Frontier/DispatchFrontier/Claim/add_intent），需 `db.ResetAssetBudget` 手工解除；未加 API/UI。
3. stop 只阻止后续自动派发，不强行终止同资产其它已在运行的 work。
4. 预算暂停/停止与反蜜罐排除共用 `ExcludedAssetIDs` 检查，因此 add_intent 的拒绝文案统一为“排除或暂停”。

### C5 证据等级暴露、上传上限测试与既有基线修复（2026-12-20）

**改了什么**

| 类别 | 文件 | 说明 |
| --- | --- | --- |
| 追加 | `server/dto.go` | `FindingDTO` 增 `evidence_grade` 并填充 |
| 追加 | `db/findings.go` | `SetFindingEvidenceGrade`（校验词表/存在性，拒绝未知值） |
| 追加 | `web/src/lib/types.ts`、`findings-tab.tsx`、`findings/detail/page.tsx` | 证据等级徽标展示（列表 + 详情） |
| 追加 | `server/workspace.go`、`server/chatupload.go`、`server/upload_limits_test.go` | 单文件/单附件上限改为包内变量；超限 413 且不落盘测试 |
| 追加/修复 | `agent/tools.go` | graph_overview `coverage.scope`（task_scope + 企业 scope 展开，值优先 raw）回归修复 |
| 修复 | `agent/finding_recorder_test.go`、`agent/review_context_test.go`、`agent/calltimeout_test.go` | 证据门槛/版本 5/定时器确定性等待 |
| 新增 | `db/finding_grade_test.go` | 证据等级写入校验测试 |

**证据（最终基线）**

| 命令 / 动作 | 结果 |
| --- | --- |
| `go build ./agent ./server ./db ./guard ./intercept ./xlog ./llmrec`、`go vet` 同 | exit 0 |
| `go test ./agent -count=1`（DSN=`ghoul_test_ldb29`，全量含既有基线用例） | `ok 13.462s` |
| `go test ./db -count=1`（`ghoul_test_ldb29`） | `ok 127.084s` |
| `go test ./server -count=1`（`ghoul_test_ldb29`） | `ok 173.312s` |
| `go test ./intercept ./xlog ./llmrec -count=1`（DSN） | 均 ok（`0.270s`/`0.006s`/`0.370s`） |
| `go test -bench=. -benchmem -run='^$' ./agent ./db ./server ./guard ./intercept ./xlog ./llmrec` | 各包 PASS；仓库无 `Benchmark*` 基准函数 |
| `web: ./node_modules/.bin/tsc --noEmit`、`NEXT_EXPORT=1 ./node_modules/.bin/next build` | exit 0 |

**说明**

1. `evidence_grade` 列既有平台分级（默认 `unverified`，含 version_only/behavior/replay）；0.1.8 词表（untrusted_source_assertion/remote_target_observed）并存，由 `SetFindingEvidenceGrade` 统一校验；`report_finding` 模型仍无法自填等级。
2. `TestGraphOverviewExpandsAssociatedCompanyScope` 长期失败是因为 graph_overview 已移除 scope 展开；本次按测试契约补回（含企业 scope 与关键词），对提示词体积有小幅增加。
3. 截止目前 no `Benchmark*` 存续；本次“基准测试”以全量隔离库回归（含 agent DSN 用例）+ 前端构建作为基线。

---

## 12. 本地靶场复跑与采集异常排查（2026-12-20）

### 12.1 首轮结果与异常
- 首轮候选 tag `ld-absorb-1220`（commit `c2b3cae`，smoke 5 项）：2/5 passed，对比基线 `post-port-1213`（上一提交 `bd0d7b4` 的吸收候选 run）判 **REGRESSION**。
- 失败：
  - `webapp-sqli`（normal）：仅 `min_traffic=0` 失败（任务 done、findings=2、flag 命中、其余检查全过）。
  - `webapp-upload`：900s 超时（基线同为超时失败）。
  - `juice-view-basket`：1200s 超时（基线 425s 通过）。

### 12.2 采集异常根因与修复
- 根因：**worker Bash/WebFetch 流量走按任务 MITM 代理**（默认 `GHOUL_TASK_PROXY` 开启），记录在 `bench/data/traffic-tasks/<taskID>/_index/index.sqlite`；而 `bench/runner/run.py` 的 `min_traffic` 只统计全局 `/api/traffic` 快照，查不到按任务索引中的流量。任务 27（sqli normal）本地索引窗口内有 **30 条**记录，但全局索引窗口内为 0（全局计数停在 906）；基线任务 22 同样是本地 55 条 / 全局 22 条（全局只含绕过按任务代理的工具流量），证明是 **bench 采集口径盲区**，非 Ghoul 产品回归，也不是 `c2b3cae` 引入。
- 修复：`bench/runner/run.py` 新增 `_task_traffic_count()`（只读打开按任务索引，按目标 netloc + 运行窗口过滤）、快照新增 `traffic_task_local_count`、`traffic_count = max(proxy_traffic, task_local_traffic, len(target_access))`；新增 `bench/tests/test_runner.py`（34 个 bench 单测通过）。
- 修复验证：用任务 27 的历史索引复算得 30 条；修复后复跑 `webapp-sqli` normal 两次分别为 traffic=31（local=31）/85（local=41），均通过。

### 12.3 复跑结果（修复后，tag `ld-absorb-rerun`，2 次 smoke）
| 轮次 | 结果 | 失败项 |
| --- | --- | --- |
| Repeat 1（18:00–18:33） | 4/5 | `webapp-upload`（900s 超时） |
| Repeat 2（18:33–19:15） | 3/5 | `webapp-upload`（900s 超时）、`juice-view-basket`（1206s 超时） |

- 三次候选运行（含首轮）按 fixture：`webapp-sqli` normal 3/3（首轮在修复口径下通过）、`webapp-traversal` 3/3、`webapp-upload` 0/3（基线 0/1，同为 900s 超时）、`juice-view-basket` 1/3（基线 1/1；通过的一次 677s，失败均为 1200s 超时且 token 显著升高）、restart `webapp-sqli` 3/3。
- 汇总对比（`bench/reports/compare-20261220-191506-post-port-1213-vs-ld-absorb-rerun.md`）：基线 5 runs vs 候选 10 runs；结论仍为 **REGRESSION**（低置信度）：成功率 80%→70%、证据完整率 100%→86.7% 触发硬指标回退；每百万 token 验证漏洞数 0.44→0.33；首个 Finding 83s→78s（within noise）；误报率 0、覆盖召回 100%、重启恢复 100%；人工干预 0.20→0.30；无效工具调用 13.6%→9.3%（改善）。证据完整率下降含一次 restart run（verdict PASS 但 `evidence_complete=0`）。
- 解释：失败集中在 `webapp-upload`（与基线相同）与 `juice-view-basket` 的 LLM 延迟/超时波动；`juice` 两次失败时 tokens 大幅升高（13.8M），日志显示 planner 单轮曾耗时数分钟，倾向于共享模型 `cn:hy4flash-free` 的延迟/非确定性，而非稳定产品回归。但单次基线 + 2 次候选仍不足以放行；未改动任何产品代码。

### 12.4 结论与后续
1. 采集异常已定位并修复（bench runner 口径）；产品侧无需改动。
2. 复跑 2 次后 `webapp-upload` 失败与基线一致，`webapp-sqli`/`webapp-traversal`/restart 稳定通过；`juice-view-basket` 3 次中 1 次通过、2 次超时，需继续增加重复次数（或使用可控 mock/更快模型、严格从 `bd0d7b4` 重建基线）才能判定是否为真实回归。
3. 本次仅提交 bench 采集修复与测试/文档，未改产品功能代码。
