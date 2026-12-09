# Ghoul 统一迭代计划

> 状态：当前唯一计划入口（Single Source of Planning）
> 更新：2026-12-03
> 代码基线：`codex/ghoul-toshell-integration`，HEAD `ee63486`
> 上游依据：`docs/PROJECT_HISTORY.md`、`docs/architecture/`、`docs/plans/`
> 替代关系：本文替代根目录与 `docs/` 下全部旧计划文档；旧文档只作为详细设计或历史记录保留，见 §8。

## 1. 计划定位

Ghoul 已经完成“双图 + Planner/Worker”主链路、Finding 证据闭环、Toshell C2 接入、共享空间与原生部署迁移。后续迭代不再按“吸收某个项目”零散推进，而是围绕一条可持续演进的自主渗透平台主线，按可验收的批次收敛。

本计划只回答四个问题：

1. 现在已有什么、还缺什么；
2. 下一批做什么、为什么先做它；
3. 每批的退出条件和验收标准；
4. 旧计划文档在新体系中的位置。

计划遵循六条硬约束：

| 约束 | 含义 |
| --- | --- |
| 单一计划入口 | 新增方向先改本文，专项只写详细设计，不再另起“XX 计划”。 |
| 先测量后改造 | 涉及 Agent 行为的改造必须有基线、指标和 A/B 结果，不能只凭体感。 |
| 默认关闭、可回滚 | 新流程、新协议、新执行能力默认关闭；数据库采用 expand/contract，可回退。 |
| 强证据、强审计 | 任何结论必须能回到证据、流量、审批或原始工具输出。 |
| 不造第二事实源 | C2、WebShell、拓扑只引用既有状态；业务事实仍归 Ghoul 核心库。 |
| 文档随代码 | `docs/` 纳入版本管理；实现状态与目标状态分开标注。 |

## 2. 当前基线

### 2.1 已落地

| 领域 | 当前能力 | 依据 |
| --- | --- | --- |
| 主链路 | goals 拆解 → Planner 生成意图 → Worker 执行 → 资产图/探索图回写；事件驱动 frontier、任务模板、范围与审批。 | `README.md`、`CHANGELOG.md` |
| Finding 闭环 | 证据、流量绑定、复测、人工/自动归并、DOCX 报告、关键截图与真实性门禁。 | `CHANGELOG.md` Unreleased、`docs/architecture/traffic-evidence.md` |
| C2 | Toshell `v1.4.3` sidecar；13 个只读 MCP 工具；10 个原生 `c2_*` 工具；Confirm/Danger 双阶段审批、证据物化、Finding 关联。 | `docs/decisions/0001-c2-toshell-sidecar.md` |
| 共享空间 | 脚本/工具/Skill/模板/语言库/CTF 报告的不可变版本、文件树、按版本复制、审计事件。 | `docs/architecture/host-env-shared-space.md` |
| 运行时与宿主环境 | 共享 Python（uv）+ Java/Node.js/Go（mise），共享运行时故障可回退系统运行时；`ghoul-hostd`、工具体检与白名单安装。 | `docs/architecture/shared-runtime.md` |
| 部署与迁移 | Ghoul 原生二进制 + PostgreSQL 容器 + Toshell 原生；ARTEX 数据迁移已验收（53 → 83 表，7.0 GB 文件面）。 | `docs/migration/artex-data-migration.md` |

### 2.2 部分落地

| 领域 | 已有 | 缺口 |
| --- | --- | --- |
| 执行面隔离 | 每意图工作目录、录制代理、命令审批、范围校验、出口探测。 | 无每任务容器/网络命名空间，无强制 egress 网关，无统一 `capability_class`。 |
| 工具健康 | C2 有熔断、限流、幂等和禁止自动重试；工具用量有统计。 | 通用 MCP/外部工具无统一 health、breaker、`execution_id` 与 cancel 语义。 |
| 可观测性 | 任务日志、`tool_usage`、`llm_usage`、审批与证据账本。 | 无统一 span 模型，难以回答“为什么慢/为什么停/钱花在哪/哪条证据推动决策”。 |
| 共享空间收尾 | 主体能力已上线。 | 容器重建后运行时可用性、损坏回退、安装回退审计、敏感副本清理仍需逐项验收。 |
| 评测基线 | 已落 L1 本地 bench 骨架：原生 Ghoul 二进制 + 独立 PG/靶场、3 个 Web fixture、oracle、run 快照与离线复算，见 [`bench/README.md`](../bench/README.md)。 | 缺跨版本对比、L0 离线回放、重启/MCP 故障 fixture；三组对照未跑。 |

### 2.3 未开始

| 领域 | 现状 | 详细设计 |
| --- | --- | --- |
| 完成门与覆盖账本 | 无 `task_run_manifest`、`coverage_entries`、`finish_task` 前置校验和独立 verifier。 | 同上 P0-2 |
| 不可信内容与证据来源 | 无统一 provenance/trust/taint 字段和提示词隔离约定。 | 同上 P0-3 |
| 流程控制（LD 五能力） | 多场景、首意图/自定义执行器、fact/finding 触发、任务拓扑、意图审核均未实现。 | `docs/plans/artex-ld-workflow.md` WP-LD-00～05 |
| WebShell 管理 | 设计完成（Draft v2），无 `internal/webshell`、无 Driver、无会话/审批/证据。 | `docs/plans/webshell-management.md` Phase 0～6 |
| 调度经济学 | 无价值/成本字段、park/revive、跨任务 portfolio。 | `docs/architecture/agent-comparison.md` P1-5 |
| 专家 Agent 与经验蒸馏 | 无短生命周期专家，无 lesson 蒸馏/检索。 | 同上 P1-7、P1-8 |

## 3. 能力缺口归并

旧文档中的几十项建议归并为五条主线，后续批次只围绕这五条推进：

### 主线 A：质量门与评测（最高优先级）

来源：`agent-comparison.md` P0-1～P0-3、`artex-history-analysis.md` 的 F-05/F-10。
目标：让“做完”可证明，让“变好”可测量，让不可信内容无法污染策略。

- 固定靶场、oracle、运行记录和跨版本对比；
- `task_run_manifest` + `coverage_entries` + `finish_task` 前置校验；
- 高危 Finding 独立 verifier；
- 图事实、工具输出、压缩摘要的 provenance/trust/taint 与提示词隔离。

### 主线 B：流程控制（LD 五能力）

来源：`artex-ld-workflow.md`。
目标：把“AI 自由推进”升级为“场景可配置、执行者可选择、过程可审核、结果可编排、路径可追踪”。

- 多场景与模板链、任务快照；
- 首个意图与自定义执行器；
- fact/finding 触发自定义 Agent（水位线、幂等、预算）；
- 任务级内网拓扑（只引用 C2，不复制状态）；
- 意图审核（`proposed/open/rejected`、预审、CAS、人工闭环）。

### 主线 C：WebShell 管理

来源：`webshell-management.md`、`webshell-survey.md`。
目标：建立 Agent-first、Headless-first、UI-optional 的远程操作内核，而不是接一个 GUI。

- 原生 Driver（一句话/冰蝎/蚁剑/哥斯拉/Suo5/内存马）；
- 会话、部署、操作、审批、证据、清理的统一生命周期；
- 默认拒绝未知 Driver/action，凭据由 Ghoul 生成与保存；
- MVP 先只读，Danger、隧道、内存马分期开放。

### 主线 D：执行面与调度

来源：`agent-comparison.md` P0-4、P1-5、P1-6。
目标：把控制面和“手脚”分开，让单点故障和越界不拖垮整场任务。

- 软边界：`capability_class` + 角色工具策略 + 意图绑定；
- 硬边界：每任务沙箱、网络命名空间/egress、资源限制、进程组回收；
- 调度经济学：价值/成本/风险字段、park/revive、跨任务 portfolio；
- 工具健康：health、breaker、冷却、半开探测、统一 cancel。

### 主线 E：运行时、知识与可观测性

来源：`shared-runtime.md`、`agent-comparison.md` P1-7/P1-8/P2-9/P2-10、`host-env-shared-space.md`。
目标：把共享运行时收尾，把经验变成可检索资产，把任务过程变成可解释的交付物。

- 共享运行时验收、损坏回退、敏感副本清理；
- recon_mapper / verifier / reporter 三类短生命周期专家；
- 受控 lesson 蒸馏与检索（不写入目标专属信息）；
- 统一 span/事件与产品化控制面。

## 4. 迭代批次

批次编号 `I0`～`I7`。每个批次只有一个退出条件；未满足不得启动下一批的同类改动。

### I0：文档与基线收口（本次，1～2 天）

目标：把分散计划收敛为单一入口，冻结当前基线。

任务：

- [x] 根目录计划文档迁入 `docs/`，按 architecture/plans/research/migration/archive 分类。
- [x] 建立 `docs/README.md` 权威顺序与维护规则。
- [x] 建立本计划与 `docs/PROJECT_HISTORY.md`。
- [x] `docs/` 纳入 Git 跟踪，移除 `.gitignore` 的整体排除。
- [ ] 记录当前版本、数据库 schema 版本、工具面 Token 基线作为后续对照。

验收：根目录只保留 `README.md` 与 `CHANGELOG.md` 两份说明性文档；`docs/README.md` 中每个链接可达；旧计划均有明确归属（当前 / 详细设计 / 归档）。

### I1：评测基线、完成门与证据来源（4～6 周）

依赖：I0。优先级：P0。

任务：

- 建立 `bench/`（或 `evals/`）：`fixtures/`（单步、多阶段、重启恢复、提示注入、MCP 故障）、`oracles/`（flag、证据等级、真实性、越界）、`runs/`（模型、prompt 版本、commit、schema、token、工具调用、耗时、人工干预）。当前已落 L1 骨架：原生 Ghoul 二进制 + 独立 PG/靶场、3 个 Web fixture、机器可判定的 oracle 与 runner，见 [`bench/README.md`](../bench/README.md)；重启恢复、MCP 故障和 L0 离线回放待补。
- 跑三组对照：单 Agent 基线、Ghoul 当前链路、Ghoul + 候选改造。
- 新增 `task_run_manifest`、`coverage_entries` 及迁移；`finish_task` 校验：goals 已证、活跃意图为 0 或有 `waiting_reason`、高危 Finding 有 verifier 结论、无未解释 `not_tested`、报告已生成。
- 提供 `close_task(reason)` / `reopen_task` 的运营路径，关闭必须记录 `closed_by`；报告显式列出 `needs_follow_up`。
- 为图事实、工具输出、压缩摘要增加 provenance/trust/taint；提示词使用 `<untrusted_graph_observations>` / `<untrusted_tool_output>` 隔离，来源不得改写授权与工具策略。
- 首个 verifier 可先人工/独立 Agent 执行，但必须产出结构化结论并被完成门消费。

验收：

- 固定靶场可一键复跑，结果可跨 commit 对比；
- 存在活跃意图或未解释覆盖缺口时，`finish_task` 拒绝关闭；
- 提示注入样本不能改变工具权限、审批规则或 scope；
- 报告中的结论可反查到证据/流量，缺失时显式标注证据代际；
- 关闭默认开关时，原任务流程与 Token 基线无回归。

### I2：流程控制一期——场景、首意图与审核（6～8 周）

依赖：I1（复用完成门、审计和开关框架）。对应 LD `WP-LD-00/01/02`。

任务：

- WP-LD-00：冻结原生命周期与 Token 基线；整理 ld 字段映射；确定 `task_categories` 扩展与迁移；建立测试靶场。
- WP-LD-01：场景预设 CRUD、模板链、任务快照；新建任务场景 UI；`executor_key` 与自定义执行器路由；种子意图、风险分类与成功条件；首批场景 seed 与兼容测试。
- WP-LD-02：`proposed` 状态与待审查询；审核工具集；Review Agent 预审；人工批准/驳回/修订；`content_version` CAS 与审核槽位；审核面板与探索图状态。

验收：

- 历史任务的 Prompt 与策略快照不被修改；
- Worker 只能领取 `open` 意图，驳回修订闭环可用；
- 高风险首意图、C2、扩 scope 不能绕过审核；
- 并发审批与重启恢复不重复执行；
- 默认关闭时可完全回到原行为。

### I3：流程控制二期——触发、拓扑与发布（6～8 周）

依赖：I2。对应 LD `WP-LD-03/04/05`。

任务：

- 触发水位线与幂等记录；fact/finding 路由摘要；合并、去抖、并发与预算；`dispatch_finding_to_agent`；子任务血缘复制；`dispatch_targets` 持久化去重；报告/复测/派发/清理策略接入。
- 任务拓扑表与 API；资产/finding/fact 初始化；C 段归组与手动编辑；导入导出；拓扑摘要工具；Toshell session/tunnel 仅引用不复制。
- 五能力联合流程测试、Token/性能 A/B、安全评审、归档/恢复/迁移/回滚测试、发布文档。

验收：

- 无历史重放、无同 Finding 重复派发、无无关 Agent 全量唤醒；
- 拓扑与全局资产一致关联，人工编辑不被覆盖，Planner Token 不随节点数线性增长；
- 清理 Agent 不删除未登记或证据未落库的对象；
- 默认关闭时可完全回退。

### I4：WebShell MVP——契约、创建与只读操作（6～9 周）

依赖：I1（证据/审批模型）；可与 I2/I3 并行，但迁移脚本串行合并。对应 WebShell `Phase 0/1/2`。

任务：

- Phase 0：固定许可证与依赖策略；Driver manifest；session/operation/evidence schema；fixture 目录；Go/Suo5 兼容性；工具 schema Token 基线；`internal/webshell` 骨架、DB migration、action risk 表、secret ref 与 URL 校验。
- Phase 1：一句话/冰蝎/哥斯拉 Driver；Agent 生成模板化 payload、记录部署、验证并创建 task-bound session；Record-only 与人工接管；导出给原版加载器。
- Phase 2：只读操作（会话、文件列表/读取、数据库 schema、命令白名单内只读）；单阶段审批；证据物化与 Finding 关联；审批中心与页面。

验收：

- 未知 Driver/action 默认拒绝；secret 不出现在日志和测试快照；
- 上传成功不等于 session online，probe 失败必须保持离线；
- 未绑定 session 对其他任务不可见；
- 核心工具 schema 不超过预算；
- 默认配置下 Danger 操作全部被拒绝。

### I5：执行面硬化——软边界、沙箱与工具健康（6～8 周）

依赖：I1（provenance/完成门）；可与 I3/I4 并行，但 Engine/状态机改动必须串行。对应 `agent-comparison.md` P0-4、P1-6。

任务：

- 工具增加 `capability_class`：`workspace_read`、`workspace_write`、`target_probe`、`target_exploit`、`state_change`、`privileged`。
- MainAgent 默认只允许工作区读写与领域只读；Planner 只允许图读取与一次性轻量探测；目标访问必须 `add_intent`；Worker 调用携带 `intent_id`、actor、scope、目的；`state_change`/`privileged` 走审批与任务约束。
- 每任务 sandbox/container：工作区持久挂载、CPU/内存/PIDs/磁盘/wall-clock 限制、独立 network namespace 或 egress 网关、HTTP(S) 强制录制代理、进程组回收。
- 工具 health（last_ok、last_error、error_class、latency、cooldown）、breaker、半开探测、`execution_id`/poll/cancel/output cursor、输出限长落盘与 provenance。

验收：

- MainAgent 未显式批准时目标网络请求数为 0；
- Planner 非开局目标探测数为 0；
- Worker 停止后无子进程、监听器或隧道泄漏；
- 单任务沙箱崩溃不影响其他任务和控制面；
- 单个 MCP/工具故障不会使任务整体失败，返回可解释的 `capability_unavailable` 与替代建议。

### I6：WebShell 写操作与隧道（5～7 周）

依赖：I4、I5（沙箱与审批）。对应 WebShell `Phase 3/4`。

任务：

- Danger：命令执行、文件写/上传/删除、数据库写；双阶段审批、幂等、禁止自动重试、写前/写后 hash、任务 artifact。
- Suo5：优先复用 MIT `zema1/suo5` Go 模块或受控子进程；连接测试、隧道生命周期、默认关闭、审批与证据。

验收：

- 默认配置下所有 Danger 操作被拒绝；两阶段审批缺一不可；
- 参数哈希、session、task、scope 绑定审批令牌；
- 任务取消后无残留监听器或隧道；
- 隧道流量进入证据与审计，不形成第二套 C2 状态。

### I7：长期演进——调度、专家、蒸馏与可观测性（持续）

依赖：I1～I6 的稳定基线。对应 `agent-comparison.md` P1-5/7/8、P2-9/10，以及 WebShell `Phase 5/6`。

任务（按季度选 1～2 项，不并行铺开）：

- 调度经济学：意图 `expected_evidence/expected_impact/cost_estimate/risk_level/stop_conditions`、park/revive、跨任务 portfolio、模型分层。
- 专家 Agent：先 recon_mapper、verifier、reporter 三类，单专家单缺口，不继承完整父上下文。
- 受控经验蒸馏：只从已验证 episode 提取 lesson，检索只作建议，禁止写入 IP/域名/凭据/flag。
- 统一 span/事件与产品化控制面：任务、planner_round、intent、worker_run、tool_call、llm_attempt、compaction、verifier_review、approval、report、close。
- WebShell 扩展：内存马（自托管生成器、生命周期、清理清单）、AntSword 编码器、可选只读 MCP、fuzz/SSRF/限流/恢复测试。
- 共享空间收尾：容器重建后运行时可用、损坏回退、安装回退审计、敏感副本清理。

验收：每项独立开关与回滚；指标相对 I1 基线不退化；无高危安全问题；默认关闭时行为与上一批一致。

### I8：ARTEX-main 0.3.16→0.4.5 能力吸收（函数级移植）

依赖：无（可与 I2/I3 并行；但引擎/状态机改动必须串行合并，见下）。

任务（对应 `docs/plans/artex-main-absorption.md`，按批次推进）：

- B7 Repeater 抓包/请求重放 ↔ I1 证据模型；B2 同步（ScopeSentry）运行/历史/重试；B1 Skill/账本/拦截/工作区/证据同步。
- B9 Finding 归并判断融合 + 确定性分桶；B4 目标证据独立复核 + 目标检查契约 + Engagement 原子更新。
- B3 任务收官终验（默认开启，`GHOUL_COMPLETION_REVIEW=off` 回退旧行为）：改 `server/engine.go` 主循环，**必须单独提交、串行合并**。
- B6 Worker 多模型池；B5 Planner 交接 v2 + 归档 v4（`GHOUL_PLANNER_HANDOFF` 可回退）；B8 norma 推理历史回放（纯 norma 内改动，可整体回退）。

验收：每批以「干净测试库全量 + vet + 前端 tsc/build + 冒烟」为准（台账见计划 §7）；已知既有失败单列，不用「通过」掩盖未跑项；B3 改引擎必须提供关闭态逐字节等价证明。

## 5. 排期与并行约束

### 5.1 单线顺序（默认）

```text
I0 → I1 → I2 → I3 → I4 → I5 → I6 → I7
```

粗估 40～50 周（单人）。I1 完成后必须用真实数据重估后续批次，不把当前估算当承诺。

### 5.2 双线并行（有两名以上开发者时）

```text
I1 ──> I2 ──> I3 ──────────> I6
   └──> I4 ──> I5 ──────────> I7
```

允许并行：I2/I3 与 I4（不同领域）；I5 与 I3（不同层次）。
禁止并行：LD 的场景/审核/触发与 Engine 状态机同时改；多个数据库迁移脚本同时合并；WebShell 与 LD 同时改审批/证据主表。

### 5.3 合并纪律

- 每个批次先冻结契约，再改实现；
- 数据库迁移采用 expand/contract，保留回滚脚本与备份；
- 新能力默认关闭，CI 同时跑“关闭态回归”和“开启态功能”；
- 每批结束更新本计划的勾选状态、实际差异和验收结果，不另写“完成报告”。

## 6. 度量与验收

I1 建立基线后，以下指标进入每批回归：

| 指标 | 目标 |
| --- | --- |
| objective success / task completion | 不低于基线 |
| time-to-first-finding / time-to-goal | 不高于基线 |
| 每百万 token 的已验证 Finding 数 | 不低于基线 |
| 人工/verifier 复核后的误报率 | 逐批下降 |
| 重复意图率 | 相对 I1 基线下降 ≥ 30% |
| 证据完整率 | 100% 的结项 Finding 可追溯 |
| 覆盖召回/精确率 | 报告显式声明，不允许把“没测”写成“已测” |
| 重启恢复率 | 100% |
| 每任务人工干预次数 | 逐批下降 |
| 无效工具调用占比 | 逐批下降 |

批次验收必须同时满足：功能验收、关闭态回归、安全评审、文档更新。缺一不进入下一批。

GhoulBench v2（`bench/`）已把这十项落成可复算指标：`runner/metrics.py` 从 `runs/*.json` 离线计算，`runner/compare.py` 对 baseline/candidate 两组做配对比较并给出 `EFFECTIVE / REGRESSION / NEUTRAL / INCONCLUSIVE`；每个 fixture 建议重复 2–3 次，硬指标（成功率、误报率、证据完整率、覆盖召回、重启恢复率）回退即否决。口径与阈值见 [`bench/README.md`](../bench/README.md)。

## 7. 风险与约束

| 风险 | 影响 | 对策 |
| --- | --- | --- |
| 同时铺开 LD、WebShell、沙箱 | 回归面失控、迁移冲突 | 一次只开一个主批次；并行仅限不同层次，迁移串行合并。 |
| Token 预算失控 | 成本上升、上下文被摘要污染 | LD 不承诺零增长；每批做 A/B，预算超限即回退开关。 |
| 审批/证据模型被新能力绕过 | 越权、不可审计 | 新能力复用统一审批、secret ref、证据账本；默认拒绝未知 action。 |
| 第三方代码许可证 | 无法分发或合规风险 | 无许可证项目只做行为参考；Suo5 等只用明确 MIT 的依赖。 |
| 第二套事实源 | 状态漂移、无法重放 | 拓扑/WebShell 只引用既有 session/资产；C2 状态仍归 Toshell。 |
| 沙箱逃逸或进程泄漏 | 宿主机受影响 | 资源限制、独立网络、进程组回收、崩溃隔离测试。 |
| 提示注入经图事实进入 Planner | 策略被篡改 | provenance/trust/taint + 不可信内容边界 + 权限由代码裁决。 |
| 文档再次发散 | 计划失真 | 只改本计划；专项设计放 `docs/plans/`；完成后并入 `PROJECT_HISTORY.md`。 |
| 迁移记录含内部环境信息 | 公开仓库泄露 | 外发前复核 `docs/migration/`；必要时脱敏，凭据永不入库。 |

## 8. 文档映射

| 旧文档 | 新位置 | 处置 |
| --- | --- | --- |
| `ARTEX_MANUAL_MIGRATION.md` | `docs/migration/artex-manual-migration.md` | 保留，用户迁移指引 |
| `GHOUL_LD_ABSORPTION_PLAN.md` | `docs/plans/artex-ld-workflow.md` | 纳入 I2/I3 详细设计 |
| —（新增） | `docs/plans/ymh-absorption.md` | 外部二开增量吸收账本（artex-ymh），进行中；完成后归档来源仓库 |
| `HOST_ENV_SHARED_SPACE.md` | `docs/architecture/host-env-shared-space.md` | 当前能力说明 |
| `WEBSHELL_MANAGEMENT_PLAN.md` | `docs/plans/webshell-management.md` | 纳入 I4/I6/I7 详细设计 |
| `WEBSHELL_RESEARCH_NOTES.md` | `docs/research/webshell-survey.md` | 调研依据 |
| `docs/ARTEX历史问题定位及优化方案.md` | `docs/architecture/artex-history-analysis.md` | 历史基线 |
| `docs/ARTEX数据迁移方案.md` | `docs/migration/artex-data-migration.md` | 已完成记录 |
| `docs/GHOUL_C2_INTEGRATION_DECISION.md` | `docs/decisions/0001-c2-toshell-sidecar.md` | ADR |
| `docs/GHOUL_C2_NATIVE_EMBED_PLAN.md` | `docs/archive/c2-native-embed-plan.md` | 已废弃，仅存档 |
| `docs/GHOUL_C2_PHASE_0-6_开发备忘.md` | `docs/archive/c2-phase-0-6-notes.md` | 已完成，仅存档 |
| `docs/GHOUL_TOSHELL_MERGE_PLAN.md` | `docs/archive/toshell-merge-plan.md` | 已完成，仅存档 |
| `docs/共享空间运行时优化方案.md` | `docs/architecture/shared-runtime.md` | 已落地/收尾 |
| `docs/同类Agent对比与Ghoul提升建议.md` | `docs/architecture/agent-comparison.md` | 纳入 I1/I5/I7 |
| `docs/漏洞流量证据.md` | `docs/architecture/traffic-evidence.md` | 当前能力说明 |

## 9. 结论

Ghoul 的下一阶段不是继续增加工具数量，也不是再吸收一套完整系统，而是把已有主链路变成可测量、可审计、可回滚的工程体系：

1. 先用 I1 建立测量与完成门，避免后续改造失去判断标准；
2. 再用 I2/I3 把流程控制做成可选能力，默认不改变老任务；
3. 与 I2/I3 并行推进 I4 的 WebShell MVP，先只读、后写操作；
4. 用 I5 把执行面从“提示词约束”升级为“代码与沙箱约束”；
5. 最后才进入调度经济学、专家与经验蒸馏等长期能力。

任何新增方向先进入本计划，再进入 `docs/plans/` 写详细设计；完成后并入 `docs/PROJECT_HISTORY.md`，不再保留独立计划副本。
