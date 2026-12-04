# ARTEX 历史问题定位及优化方案

> 文档性质：只读历史数据分析、根因定位与优化设计  
> 调研日期：2026-11-08  
> 分析对象：VMware Kali `<源主机>` 上的 ARTEX 0.3.19 容器、PostgreSQL、任务文件和 transcript  
> 执行边界：**本轮未修改 ARTEX/Ghoul 代码，也未修改远端数据**

## 1. 调研范围与证据

本报告使用的证据包括：

- 运行镜像：`mianhuatang11/artex:latest`
- 镜像摘要：`sha256:a0920eb3deac472e8f6b292065d58bb73365e02ff226aabb71aa5e8b83eaabc1`
- 镜像 revision label：`2d1e156da4d17e1c48dad457ae62697eb1aef285`
- PostgreSQL：16.15
- 数据库：53 张 public 表，407 MB
- 文件面：`data/` 5.1 GB，1,082 份 transcript，40,647 个任务文件
- 重点表：`activity`、`llm_usage`、`task_llm_profiles`、`server_logs`、`tool_usage`、`findings`
- 重点 transcript：`exp25-*`、`exp28-*`、`exp29-*`、`exp4-main-s2`

**版本一致性风险：**运行镜像 revision 为 `2d1e156`，但源机 `<源仓库路径>` 的 Git HEAD 为 `a9d11cb`。源码目录不能完整代表镜像内容，因此本报告以运行数据、日志和镜像 label 为主，源码只用于解释机制。

## 2. 总体判断

历史问题不是单纯的“模型能力不稳定”，而是四层机制共同作用：

1. **模型路由层**：429、额度耗尽、5xx、网络超时与熔断没有统一语义。
2. **控制面**：MainAgent 默认可查看任务空间并运行统计脚本，Planner 也有有限的开局探测能力；真正的问题是“本地分析执行”和“目标交互执行”没有分层，而不是执行能力本身错误。
3. **计划状态**：Planner 每轮是新会话，旧版跨轮计划主要存在内存中；目标版本虽有 handoff，但需要迁移后验证。
4. **完成语义**：有目标的任务主要由 Planner 的 `prove_goal` 闭环；goalless 直投任务由引擎在 frontier 抽干后结束。两类任务都缺少统一的、操作员可审计的接管关闭路径。

这四层叠加，直接形成用户看到的三类现象：

- 部分 429/503 没有触发任务级模型链迁移，最终仍需人工换模型。
- Planner 方向反复发散，主对话需要多次纠偏。
- 主对话不断要求 Planner 收口，但任务仍无法结束。

### 2.1 架构核实与过拟合控制

本轮对当前 Ghoul 和旧版 ARTEX 的工具装配、Finding 写入和 Intent 生命周期做了源码核对，结论如下。

#### MainAgent 的执行能力来源

- MainAgent 的 Bash/Read/Write/Edit/MultiEdit/LS/Glob/Grep/Sleep 来自代码级 `actool.DefaultTools()`，不是 `tools.agents` 数据库绑定。
- `builtinToolsByAgent()` 只管理 Ghoul 领域工具；SDK 通用工具“每个 agent 固定拥有”，不会出现在 `tools` 表的绑定列表中。
- MainAgent 的 Bash 工作目录是当前任务的 `tasks/<task_id>`，设计目的包括：
  - 读取用户上传附件；
  - 查看任务空间中的脚本、输出、报告和证据；
  - 执行本地统计、解析、聚合和格式转换脚本；
  - 为人工回答提供快速分析能力。
- 当前运行使用 `permission.ModeBypass`，Bash 自带的灾难命令底线不是完整沙箱；因此不能把“有 Bash”直接等同于“可以自由打目标”。

**结论：**不能全局默认禁用 MainAgent Bash。这会影响任务空间查看、统计数据、解析大文件和报告辅助等既定功能。需要限制的是命令**作用域和目的**，不是删除本地分析执行能力。

#### Finding 架构核实

- Finding 是独立漏洞记录，同时在探索图中保留 finding 节点；`report_finding` 负责双写和血缘关联。
- 漏洞指纹由规范化漏洞类别、名称和排序后的资产 ID 组成；重复上报会合并证据，而不是简单覆盖。
- 证据支持命令输出、日志、文本、附件、人工补充和可选 HTTP 流量绑定。
- TCP、RTSP、二进制、业务逻辑和非 HTTP 漏洞本来就可能没有可绑定的 HTTP 请求/响应。
- 当前 `report_finding` 将 traffic refs 定义为“可选，有已核实记录时使用”，并要求不能猜测流量 ID。

**结论：**不能把“HTTP 流量绑定率”作为所有 Finding 的统一门槛，也不能因为历史环境没有流量索引就推定 Finding 设计失败。优化必须是证据模态感知的，而不是单一流量中心化。

#### Intent 架构核实

- Intent 是开放的探索方向，不是固定漏洞分类或固定工具菜单。
- 当前 `summary` 是自由自然语言描述；`asset_ids` 和 `parent_ids` 是可选结构和血缘；`priority` 用于 frontier 排序。
- `parent_ids` 只能锚定已确认 fact/finding，顶层方向自动连到 origin fact；这已经提供了发现驱动的血缘约束。
- 状态机是 `open/running/done/blocked/exhausted/stopped/paused`；`HasActiveIntent` 以 open+running 判断探索是否仍在推进。
- Planner 是唯一自主意图生成者；MainAgent 可以人工直投一个高优先级意图，但不会接管自主规划循环。

**结论：**优化不能把 Intent 强制改成固定 taxonomy，也不能用过严的去重规则阻止本质不同的新方向。结构化字段应作为可选的辅助注释和排序信息，图谱和自由文本仍是事实来源。

#### 过拟合控制

本报告的证据分成三类，必须在后续评审中保持可区分：

| 级别 | 含义 | 使用方式 |
|---|---|---|
| E1 直接观测 | 数据库、日志、transcript 中可重复查询的事实 | 可作为问题存在性证据 |
| E2 代码路径核实 | 当前源码明确展示的机制和边界 | 可解释根因，但不能证明旧镜像全部相同 |
| E3 设计假设 | 根据单环境现象提出的整改方案 | 必须经过 shadow、回放或 A/B 验证 |

所有改造建议都按以下规则验证：

1. 不以任务 28 单条轨迹作为唯一正样本。
2. 回放至少覆盖：短任务、长任务、串行利用链、并行侦察、HTTP Finding、TCP/非 HTTP Finding、429/503、人工纠偏和正常完成。
3. 先以 shadow 或默认关闭的 feature flag 记录差异，不直接改变 Planner 的唯一规划权和 Finding 的核心生命周期。
4. 评估“成功率提升”时同时评估：新增误判、重复减少、人工操作减少、证据完整性、任务空间分析能力是否退化。
5. 若一个规则只能改善单条历史轨迹，或必须依赖任务专属关键词才能生效，则判定为过拟合，不进入默认策略。

**边界声明：**本轮可以核实“工具装配、Finding 生命周期、Intent 状态机和 Planner 权责”是否与整改方向冲突；但仅凭这一个历史环境，不能数学证明任何策略都不会过拟合。因此本文把具体阈值、去重比例和预算视为 E3 假设，必须经过 staging 回放和多任务基线验证后才能成为默认门禁。

## 3. 问题总表

| ID | 优先级 | 问题 | 关键证据 | 影响 |
|---|---|---|---|---|
| F-01 | P0 | 429/模型链自动轮转语义与审计不一致 | activity 中 11 次模型迁移全部 manual、0 次 automatic；llmpool 日志存在多次自动转移；19 条 task-llm 429 日志；409 次 LLM error | 任务级 429 仍可能人工干预，自动迁移不可统一审计和复盘 |
| F-02 | P0 | MainAgent 本地分析执行与目标测试执行未分层 | 任务 28 MainAgent 68 次 Bash 中约 63 次本地分析、4 次目标访问；Planner 42 次均为本地分析 | 少量目标命令绕过 Worker/Planner 状态；本地分析和 Agent 状态丢失风险 | 
| F-03 | P1 | Planner 意图发散与计划重排 | 任务 28：52 次 `add_intent`、69 个意图项、94 次 `TodoWrite` | 探索分散、重复派发、人工纠偏成本高 |
| F-04 | P0 | 主对话无法可靠完成/关闭任务 | `prove_goal` 只绑定 Planner；主 Agent 无完成工具；用户最后要求“注入铁律” | 任务悬空、无法收口、操作员被迫纠正 |
| F-05 | P1 | 历史证据模态不完整 | 283 findings 全有文本 evidence；traffic 索引 `exchanges=0`、`bodies=0` | 文本证据可读，但原始包不可重放；不能外推为 Finding 必须全部绑定流量 |
| F-06 | P1 | 工具契约与绑定漂移 | 22 次 `unknown tool "list_facts"`；11 次 `add_intent summary 不能为空`；34 次 steer 失败 | 模型空转、指令未落地、误判系统行为 |
| F-07 | P1 | MCP 依赖超时噪声 | 1,363 条 MCP error，其中 1,330 条为同一 Yakit MCP 超时 | 工具不可用、日志淹没真实问题、任务偶发卡顿 |
| F-08 | P1 | 数据规模成本与归档策略不足 | `activity` 约 207 MB；`side_question_sessions` 约 136 MB；文件面 5.1 GB | 迁移慢、备份成本高；查询退化仍需实测 |
| F-09 | P1 | 运行时、源码与迁移标记漂移 | 镜像 revision `2d1e156`，源码 HEAD `a9d11cb`；旧 settings 已含目标版本的 18 个一次性迁移标志 | 排障证据不一致；跨版本恢复可能跳过 prompt/tool seed 升级 |
| F-10 | P2 | 上下文压缩与超长失败缺少降级 | 4 条 compaction error；2 条 prompt too long | 长任务 Planner/Worker 中断或降级 |

### 3.1 全量复核与处置

| ID | 证据强度 | 需要纠正的表述 | 主要可用性/架构风险 | 文档处置 |
|---|---|---|---|---|
| F-01 | E1 + E2 | “统一任务链与全局池”不等于合并两层实现 | 合并路由会改变现有 health、绑定和全局回退语义 | 改为共享错误分类、尝试账本和 route group 健康，保留任务链/全局池两层 |
| F-02 | E1 + E2 | Bash 原始计数不能直接等同于目标攻击；任务 28 Planner 的 42 次均为本地分析 | 一刀切禁 Bash 会破坏任务空间查看和统计 | 改为本地分析执行与目标测试执行分层，并记录命令目的 |
| F-03 | E1 + E3 | “必须产出意图”只是可能放大因素，尚未证明为唯一根因 | 强制 taxonomy、硬去重和全局预算可能阻止合法新方向 | 保留开放 summary，增加可选注释、咨询式去重和 shadow 验证 |
| F-04 | E1 + E2 | 新增大量任务状态会破坏前后端状态枚举和归档逻辑 | `TaskStatus` 当前仅 `created/queued/running/paused/done/failed/timeout` | 优先复用现有状态，增加关闭原因/操作者审计；新状态仅在完整迁移后评估 |
| F-05 | E1 | 这是本环境证据模态缺失，不是 Finding 设计失败 | 强制 traffic 会误伤 TCP、RTSP、业务逻辑漏洞 | 按证据模态验收，traffic 仅对 HTTP/HTTPS 优先 |
| F-06 | E1 + E2 | 不需要把全部不可用工具写进 prompt | prompt 膨胀、模型误用和工具目录漂移 | 只提供当前工具面；未知工具返回最接近替代能力，控制调用返回 typed no-op |
| F-07 | E1 | 已证实的是延迟、阻塞工具调用和日志噪声，未证实“所有任务完整阻塞” | 简单永久熔断可能掩盖恢复后的 MCP | 增加短 TTL 熔断、半开探测和降级状态 |
| F-08 | E1 + E3 | 207 MB/152k activity 对该 PG 实例并非立即必须分区 | 90 天硬删除和过早分区可能破坏审计与图谱查询 | 先归档已完成任务、清理明确缓存、测量查询；分区作为规模阈值后的选项 |
| F-09 | E1 + E2 | schema.sql 幂等不等于可审计迁移 | 运行时与源码不一致、旧 flag 抑制目标 seed 会让定位和跨版本恢复失效 | 强化 digest/commit/schema hash，并增加 migration ledger |
| F-10 | E1 + E3 | compaction 失败与网关 503 同期，根因未完全分离 | 独立压缩 provider 会增加配置复杂度和新故障面 | 先做同链优雅降级和规则模板兜底；独立 provider 作为可选 |

### 3.2 不应直接认定为缺陷的观察

以下现象值得记录，但不能仅凭当前数据认定为系统 bug：

| 观察 | 为什么不能直接定性 | 后续验证 |
|---|---|---|
| 220 条 Finding 为 `pending` | 这可能是正常待处置队列，不代表自动确认失败 | 看人工处置流程、状态更新记录和新任务确认率 |
| 部分 task id 缺失但日志/usage 仍存在 | 独立统计表可能刻意保留删除任务后的计量数据 | 对照任务硬删除策略和外键设计 |
| `task_llm_profiles` 全部 `ready` | 人工切换不一定写 exhausted；不能单独证明自动轮转状态损坏 | 结合自动切换日志和故障注入 |
| 普通 429 不立即换 provider | 限流与额度耗尽有不同成本，立即切换可能消耗其他额度 | 对比 Retry-After、连续限流和人工切换记录 |
| activity 约 207 MB | 对 PostgreSQL 不算必然异常，尚未证明查询退化 | EXPLAIN、慢查询、页面加载和归档前后对比 |
| MainAgent 有 Bash | 这是任务空间查看和统计脚本的既定能力 | 用命令作用域和 Egress 验证是否越权 |

## 4. 详细定位

### F-01 429 与模型链自动轮转

#### 现象

- `activity.metadata.llm_transition` 中发生 11 次模型切换，全部是 `mode=manual`。
- 该 activity 审计中的 automatic task-chain transition 为 0。
- 但 `llmpool` 共有 37 条日志，其中多条是自动 provider 转移，例如 503/no healthy account 时从 wb2api 转到 mimo/glm。
- 因此正确结论是：**系统并非完全没有自动迁移；问题在任务级 429/额度策略不一致，以及任务链自动迁移没有进入统一审计。**
- `task_llm_profiles` 共 48 条链记录，全部仍为 `ready`。
- 全部 `ready` 不能单独证明状态写回有 bug；它至少说明历史人工切换没有把 profile 标成 exhausted。根因判断仍需结合日志和运行路径。
- `llm_usage` 共 37,027 次成功、409 次失败。
- 核心 429 日志：
  - task 14 出现多次 `rate_limit_exceeded`。
  - task 27 出现 `quota_exhausted`。
  - task 28 出现 `upstream_timeout` 和 `no_healthy_account`，随后人工从 DeepSeek 切到 MiniMax，8 分钟后又切回。

#### 根因

1. **任务链与全局池是两套状态机**
   - 任务显式模型链在普通 429 下只做同 provider 重试。
   - 只有错误文本被判定为“明确额度/余额耗尽”时才前移任务链。
   - 通用 429、5xx、网络超时和 `upstream_timeout` 不会自动前移。
   - 全局 `llmpool` 对 429/5xx/网络错误有另一套熔断和前移逻辑，但只有走全局池或显式绑定时才生效。

2. **错误分类过窄且不稳定**
   - 旧逻辑依赖错误字符串匹配，而不是结构化 HTTP 状态、错误码和尝试账本。
   - 普通限流 `rate_limit_exceeded` 不会被当作可前移错误。
   - 明确额度耗尽 `quota_exhausted` 和“限流”混在同一个 429 状态码下。

3. **模型切换未必切换上游账号池**
   - 多个 profile 共用同一个网关地址和账号池。
   - 当一个上游超时并声明“another account would hit the same slow upstream”时，同池模型轮转没有意义。
   - 历史需要跨越到不同厂商/不同账户池才能恢复。

4. **没有任何客户端限速配置**
   - 6 个 LLM profile 的 `rate_per_second` 和 `rate_per_minute` 全部为 0。
   - 多个 Planner/Worker 并发时，429 风险由服务端硬扛。

5. **诊断数据不足**
   - `llm_usage` 只记录 `ok/error`，没有 HTTP 状态、provider code、错误类别、Retry-After 和切换原因。
   - `llm_records` 在旧库为空，无法回看原始请求/响应；这也可能只是记录开关关闭，不能直接认定为记录丢失。

#### 优化设计

建议保留“任务显式模型链”和“全局 llmpool”两层结构，只抽取共享的错误分类、尝试账本和 route group 健康判定。不要为了统一概念直接合并两层实现，否则会改变现有绑定优先级、全局回退和 health 生命周期。

**统一错误分类**

| 错误类型 | 示例 | 默认动作 |
|---|---|---|
| `quota_exhausted` | 余额/额度耗尽 | 立即标记 profile 冷却，前移 |
| `rate_limit_transient` | 429 + Retry-After | 默认等待并重试；达到可配置阈值后按策略前移，不强制所有 429 都立刻换 provider |
| `upstream_timeout` | 503 + upstream timeout | 前移，并检查是否同上游池 |
| `transport_error` | DNS、connect、reset | 区分本地网络/目标端点，按组冷却 |
| `auth_error` | 401，或 provider code 明确为权限/模型不可用 | 标记 profile 冷却并提示人工介入；403 必须结合 provider code，不能只看状态码 |
| `bad_request` | 400、上下文过长 | 不前移，回传修复建议 |
| `overloaded` | 5xx | 指数退避，超过阈值前移 |

**统一路由组**

- `route_group` 可作为配置或从 base URL/账号池推导的共享健康键，不必成为新的路由层。
- 同组失败按组冷却；跨组才进行真正的 provider 轮转。
- 前端同时显示 profile 状态和 route group 状态。
- route group 未知时退化为单 profile 健康状态，不阻塞旧配置迁移。

**统一尝试账本**

每次 LLM 调用至少记录：

- `attempt_id`
- `task_id`
- `role`
- `profile_id`
- `route_group`
- `model`
- `http_status`
- `provider_error_code`
- `error_class`
- `retry_after_ms`
- `latency_ms`
- `attempt_no`
- `switch_reason`
- `previous_profile_id`
- `next_profile_id`

**限速和退避**

- 为每个 profile 配置 RPS/RPM 和最大并发。
- 保留现有 `0=不主动限速` 语义；限速必须是按 profile 显式启用的策略，不能迁移后自动给所有 profile 加节流。
- 429 优先遵守 `Retry-After`。
- 同 provider 连续重试次数保持可配置；额度耗尽不重试，普通限流是否前移由任务策略决定。
- 对同 route group 的失败使用组级熔断，避免 3 个模型轮着撞同一坏上游。
- 任务链与全局池共享错误分类和 group health，但各自保留现有选择优先级和回退边界。

#### 验收指标

- 在策略允许普通限流前移的故障矩阵中，无需人工操作即可完成跨组切换。
- 明确额度耗尽时，0 次同 provider 重复重试。
- 自动切换审计覆盖率 100%，每次切换有原因和前后 profile。
- 前端 5 秒内可见当前 profile、route group、冷却时间和下一次恢复时间。
- 不改变任务的 agent binding、显式模型链和全局回退优先级。

### F-02 MainAgent 本地分析执行与目标测试执行未分层

#### 现象

任务 28 的 transcript 统计：

| 角色 | 关键工具调用 |
|---|---|
| 主 Agent | 68 次 Bash、262 次 Read、41 次 Grep、30 次 add_hint、25 次 add_intent |
| Planner | 42 次 Bash、11 次 Read、52 次 add_intent、94 次 TodoWrite |

进一步按命令文本做启发式分类：

| Transcript | 本地分析 | 目标/网络访问 | 其他 |
|---|---:|---:|---:|
| 任务 28 MainAgent | 约 63 | 约 4 | 1 |
| 任务 28 Planner | 41 | 0 | 1 |
| 任务 29 MainAgent | 约 20 | 约 12 | 0 |
| 任务 29 Planner | 4 | 0 | 0 |

这说明：

- 原始调用计数包含合法的任务空间读取、本地统计和解析，不能直接等价为“Bash 都在攻击目标”。
- MainAgent 默认执行能力确实被大量用于附件、源码和统计脚本；一刀切禁用会破坏功能。
- 任务 28 仍有约 4 次 MainAgent 目标访问，说明执行目的分层确有必要。
- 当前样本没有证据支持“Planner 普遍自行攻击目标”；Planner 的 Bash 主要是任务空间分析。应继续约束目标执行，而不是把所有 Planner Bash 都视为越权。

历史用户消息多次要求：

- “不要自己跑，要把信息下发给规划者”
- “不是在主 Agent 中操作”
- “把相关事实和意图注入给 Planner”

#### 根因

1. MainAgent 的 Bash 是代码默认分配，用于任务空间查看和统计脚本，功能上并非错误配置。
2. 当前只有“通用 Bash”，没有把本地文件分析、日志统计、报告辅助与目标扫描、漏洞验证、横向移动区分开。
3. MainAgent 运行在 `ModeBypass`，Bash 的安全底线只拦截极少数灾难命令，工作目录是默认起点但不是硬隔离。
4. Planner 的提示词允许开局极轻量探测，同时注入了完整 DefaultTools；虽然有界，但探测权限仍靠提示词约束。
5. 用户纠偏一般落成普通 hint；hint 是叙述性文本，不是可执行的命令作用域策略。

这会造成：

- MainAgent 少量目标访问绕过 Planner 的意图图和 Worker 状态。
- Planner 的本地分析本身是合法能力，但缺少与目标执行不同的策略层和审计标签。
- 本地分析与目标执行混在同一工具面，容易导致重复执行、资源消耗和命令目的不可复盘。

#### 优化设计

**执行能力分层**

| 能力层 | MainAgent | Planner | Worker |
|---|---|---|---|
| 读探索图/资产/任务状态 | 保留 | 保留 | 按任务上下文保留 |
| 读取任务空间附件、输出和报告 | 保留 | 保留只读 | 保留 |
| 在任务空间写分析产物/草稿 | 保留 | 默认只读，确有需要时受限 | 保留 |
| 本地统计/解析脚本 | 保留，默认限制在任务工作区 | 保留只读或受限 | 保留 |
| 目标探测、扫描、漏洞验证 | 默认转交 `add_intent` | 仅保留现有极轻量开局探测 | 保留 |
| 漏洞利用、横向、C2、持久化 | 默认拒绝 | 默认拒绝 | 按任务范围和审批执行 |

**工具策略落地**

- 保持 MainAgent 的任务空间分析能力，不默认移除 Bash。
- 保留 MainAgent 在任务/会话目录内生成统计结果、解析文件和报告草稿的 Write/Edit 能力。
- 优先在现有 Bash 上增加“工作区分析/目标执行”两种策略模式，不新增重复工具，避免模型在 Bash 与 WorkspaceExec 之间选错。
- `WorkspaceExec` 模式：默认允许本地读取、统计、解析、聚合和只读分析，工作目录限定在任务/会话目录。
- `TargetExec` 模式：涉及目标地址、网络请求、扫描器、漏洞利用和横向移动时，必须由 Worker 领取意图或经过显式审批。
- 不能只靠命令名或正则识别目标访问：Python/Node 脚本同样可能发网络请求，必须有工作目录、Egress 和进程环境约束。
- 默认允许的典型本地操作：
  - `ls/find/stat/du/wc/head/tail/sed/sort/uniq/jq`
  - 对任务空间文件的 Python/Node 统计脚本
  - 解析 transcript、命令输出、报告和证据附件
- 默认需要转交或审批的典型操作：
  - 对目标执行 `curl/nmap/nc/sqlmap/nuclei` 等主动探测
  - 启动代理、隧道、监听器、C2 或持久化
  - 扫描、爆破、漏洞利用和横向移动
- 工作目录约束只是第一层，命令策略和网络 Egress 仍需在工具层执行。
- 命令策略应作为纵深防御，不应成为唯一安全边界；误判时保留显式提权/审批路径，避免正常统计脚本被永久拦截。
- Planner 保留当前设计中“仅开局、最多 1–3 次、只读理解”的能力；不要把 Planner 改成完全无执行能力，也不要让它承担 Worker 的目标执行职责。
- 所有角色动作记录 `actor_role`、命令目的分类、工作目录和是否访问目标网络，越权尝试进入审计日志。

**验收指标**

- MainAgent 对目标网络发起主动测试的命令数为 0，除非该任务明确启用了人工批准的 TargetExec。
- 任务空间查看、上传附件解析、统计脚本和日志聚合成功率不低于改造前。
- MainAgent 本地分析被误拦截的比例低于可接受阈值，并有明确替代提示。
- Planner 的非开局目标执行命令数为 0。
- 历史任务回归中角色越权告警 100% 可见。

### F-03 Planner 意图发散、重排与纠偏成本

#### 现象

任务 28 的 Planner transcript：

- 539 个 assistant 轮次。
- 52 次 `add_intent`，合计 69 个意图项。
- 94 次 `TodoWrite`。
- 64 次 `steer_work`、34 次 `kill_work`。

整个历史库中：

- `steer_work` 失败 34 次。
- `kill_work` 失败 33 次。
- 常见失败原因是“当前没有运行中的 work，可能已结束或未被领取”。

用户在主对话中反复纠正目标、优先级、废弃旧事实、要求收敛和结束。这表明问题不是单次规划错误，而是计划状态没有强约束。

#### 根因

1. **“无活动意图必须产出”是可能放大因素，但尚未证明为唯一根因**
   - 当目标表述模糊或环境已失效时，硬底线可能促使 Planner 补一个新方向。
   - 现有历史数据能证明意图量大、纠偏多，但不能仅凭结果反推每一次新增都来自该规则。
   - 因此应先把它作为 E3 假设，通过 shadow 对比“保留硬底线/增加可等待分支”的差异，不直接删除现有防停摆机制。

2. **跨轮计划主要是内存态**
   - Planner 每轮是新 session。
   - 旧版 `TodoStore` 按任务保存在进程内。
   - 进程重启、设置修改、模型切换或 Planner 对象重建后，计划清单可能丢失。
   - 目标版本已有 `planner_handoffs`，但本次迁移必须验证它是否真正接管旧任务。

3. **开放意图缺少可选的辅助去重信息**
   - 当前设计刻意允许自由 summary，这是对开放探索有利的。
   - 但没有可选的 `target/action/hypothesis/prerequisite` 注释时，Planner 只能靠语义比较 open、running、recent_done，容易漏掉措辞不同但实质重复的方向。
   - 问题不在“summary 太自由”，而在“缺少可选的咨询式去重信号”。

4. **纠偏不是结构化状态变更**
   - “抛弃旧事实”“此方向失效”“任务结束”通常写进 hint，旧事实和旧意图没有被显式标记 superseded/obsolete。
   - 图越大，旧方向越容易再次被引用。

5. **控制指令有竞态**
   - Planner 看到的是短暂快照；执行 `steer_work/kill_work` 时，work 可能已结束。
   - 失败后仅返回错误，没有自动转成 hint、goal revision 或已结束状态摘要。

#### 优化设计

**Durable Plan Handoff**

每个任务持久化一个版本化 handoff：

- 原始目标与当前有效目标
- 已确认事实
- 已废弃事实与废弃原因
- 当前假设
- 串行链步骤
- 已完成步骤
- 不可再试方向
- 预算与停止条件
- 下一轮允许产出的意图上限

目标版本已有 `planner_handoffs`，迁移后应做：

- 检查旧任务是否获得 handoff 记录。
- 在 staging 重放一次 Planner 轮次。
- 验证进程重启后 todo 和当前阶段不丢失。

**可选意图注释与咨询式去重**

保持 `summary` 为主要语义描述，不为 Intent 引入固定 taxonomy。建议在 payload 中增加可选辅助字段：

- 关联资产/主机/接口
- 动作意图（侦察、验证、利用、横向、证据补全等，仅作标签）
- 待验证假设
- 前置 fact/finding ID
- 预期产出
- 失败停止条件

约束方式：

- 字段缺失不阻止 `add_intent`，保证现有开放探索不被破坏。
- 这些字段只用于提示、排序和相似性提示，不作为强制拒绝条件。
- 若新意图与现有意图高度相似，返回“可能重复”的诊断信息和相关意图 ID，由 Planner 决定撤回、合并或继续。
- 去掉任务专属关键词匹配；不得把某个任务的目标名写进去重规则。
- 图谱节点和血缘仍为事实来源；辅助注释不能替代 exploration graph，也不能构成第二套权威计划库。

**保留 Planner 的唯一规划权**

- `planner_handoffs` 只保存跨唤醒的计划便签，是辅助状态，不复制 Goal/Intent/Fact 的权威语义。
- MainAgent 仍通过 `add_hint`、`add_intent`、`set_goals`、`set_constraints` 和 `steer_work` 操舵，不直接改写 Planner 的规划循环。
- Worker 仍只执行领取到的 Intent，不生成新目标。
- 任何去重、预算或停止条件都不能改变现有的“图变更 → Planner 唤醒 → 意图 → Worker”主链路。

**纠偏对象化**

把自然语言纠偏升级为：

- `supersede_fact(fact_id, reason)`
- `cancel_intent(intent_id, reason)`
- `set_priority(target, priority, expires_at)`
- `replace_goal(old_goal_id, new_goal, reason)`
- `declare_direction_closed(hypothesis, evidence)`

当 `steer_work` 失败时：

- 返回目标 work 的最终状态。
- 自动建议把纠偏写入 hint。
- 如果方向已无效，自动提示 `declare_direction_closed`。

**预算和停止条件**

- 预算按任务类型、执行模式和历史基线配置，不在全局写死“首轮最多 2–3 条”。
- 对确实存在多条互不依赖的方向，保留合法并行能力；预算的作用是提醒收敛，而不是阻止新方向。
- 每条串行链设置最大重复次数和证据门槛。
- 连续 N 轮无新事实、无 finding、无覆盖度增长时，Planner 只能：
  - 结束；
  - 在当前 `paused` 生命周期内记录 `waiting_reason=operator_decision`，不新增任务状态；
  - 选择一条有明确新证据支撑的方向。

**兼容性检查**

- 不改变 Intent 的开放语义、状态机和 frontier 领取规则。
- 不改变 `parent_ids` 只能引用 fact/finding 的约束。
- 不在 Worker 端自动生成 Intent。
- 不把自然语言 summary 替换成固定枚举。
- 不新增任务级生命周期状态；等待人工确认复用 `paused` 和审计原因，避免破坏前端 `TaskStatus` 联合类型、归档和终态判断。
- 任何去重或预算规则上线前，必须通过 shadow 对比“新方向发现率”和“重复派发率”。

#### 验收指标

- 与改造前基线相比，实质重复意图率下降至少 50%，不能以牺牲新方向发现率为代价。
- 单任务人工纠偏次数相对基线下降，且验收样本覆盖短任务、长任务和多目标任务。
- Planner 重启后计划步骤恢复率 100%。
- `steer_work` 竞态失败的未处理率降到 0。
- 自由 summary、可选结构字段和现有 frontier 行为不能出现回归。

### F-04 主对话无法令 Planner 完成任务

#### 现象

- 历史任务 28 在用户明确表示“任务已经结束”“不要派发新的 worker”后，Planner 仍继续产生活动。
- 用户最后要求主 Agent“调用 prove_goal”，但主 Agent 没有该工具。
- 采集时 `tasks` 中仍存在多个 `created + paused` 的非终态任务，其中包括已经进入总结阶段的任务。

#### 根因

1. **常规目标闭环由 Planner 掌握，MainAgent 没有直接完成接口**
   - `prove_goal` 只绑定 Planner。
   - 主 Agent 有 `set_goals`，但没有完成、关闭、覆盖或删除目标的直接工具。
   - `goal_met` 被设计为不默认绑定 Planner。
   - 例外是 goalless 直投任务：没有 open goal 且 frontier 无 open/running intent 时，引擎会自动落 `done`。
   - 因此问题不是“系统只有一种完成路径”，而是操作员从主对话无法统一、可审计地处理目标闭环和直投任务收尾。

2. **目标状态和任务状态耦合**
   - “技术目标是否达成”和“操作员是否结束本次任务”共用同一个完成路径。
   - 当目标本身写错、环境失效或目标已不适用时，Planner 无法正常闭环。

3. **终态门与唤醒逻辑**
   - 终态任务会吞掉普通唤醒。
   - 新增目标会显式恢复任务，但 hint/intent 对终态的处理不一致。
   - 用户在对话中“要求结束”并不等于结构化关闭。

4. **缺少人工接管协议**
   - 若 Planner 卡死、模型不可用或持续误判，操作员无法用一次可审计动作关闭任务。
   - 只能反复 add_hint、steer_work、等待心跳或删除任务。

#### 优化设计

**任务生命周期兼容策略**

当前前后端和归档逻辑共同依赖的任务状态是：

`created / queued / running / paused / done / failed / timeout`

第一阶段不要新增 `closed_by_goals`、`closed_by_operator` 或 `waiting_for_operator` 等顶层状态，否则会同时影响数据库约束、前端联合类型、状态筛选、归档资格、终态判断和 SSE/API 契约。

推荐做法：

- 保留现有状态枚举。
- 在 `done` 上增加关闭原因元数据，例如 `closed_by=planner|operator`、`close_reason`、`closed_at`、`actor`。
- 等待人工决策复用 `paused`，通过 `waiting_reason` 和 activity 展示原因。
- 若未来确实需要独立生命周期状态，必须提供数据库、API、前端、归档和回滚的一体化迁移，不能只改后端枚举。

**增加受控操作员关闭**

新增面向 UI/API 的 `close_task`：

- 必填原因。
- 记录操作员和证据。
- 取消所有运行中的 Planner/Worker。
- 保留 open goals 和相关证据，不篡改目标；关闭后以现有 `done` 状态加 `closed_by=operator` 元数据表达。
- 禁止任务继续自动派发意图。
- 后续 `reopen_task` 复用现有终态→运行态的守卫式恢复路径，不绕过时限、删除屏障和操作日志。

主 Agent 可以提出关闭建议，但不直接拥有关闭权限；关闭必须走操作员动作或显式审批。

**目标修订**

- 复用现有 goal 节点的编辑/删除能力和 `UpdateGoalPayload/DeleteGoal` 语义，不新建第二套目标存储。
- 每次修订产生目标 revision/审计事件，并可沿用现有 Planner goal 触发。
- Planner 看到的是当前有效 revision，不是永久累积的旧目标集合。

**完成看门狗**

- 连续多轮无新事实、无 finding、无覆盖度增长时，将任务置为 `paused` 并写入 `waiting_reason=operator_decision`，不新增顶层状态。
- 前端显示“为什么无法完成”：缺失证据、目标不可验证、模型不可用、所有意图已停止等。

#### 验收指标

- 操作员一次动作可关闭任务，并取消所有在跑 work。
- 关闭后 0 个新意图。
- 每个关闭任务有审计记录。
- 目标写错时可在不删除任务的情况下完成修订和恢复。

### F-05 历史证据模态不完整

#### 现象

- 283 条 findings 全部有文本 evidence，平均 653 字符。
- 279 条有 report。
- `exchanges=0`、`exchange_bodies=0`、`blob_refs=0`。
- `traffic_evidence_snapshots` 和 `finding_traffic_bindings` 为空。

#### 影响

- 漏洞报告可以读，但无法从报告跳回原始请求/响应。
- 迁移后新的 evidence 结构无法自动填充历史记录。
- 复现、审计和误报复核成本高。
- 但这不是 Finding 设计要求所有漏洞必须绑定 HTTP 流量的证据；问题在于本环境只保留了文本 evidence。

#### 优化设计

1. 保留现有 Finding 生命周期、指纹去重、独立漏洞记录和探索图 finding 节点。
2. 历史数据通过 `evidence_audit` 或等价的审计元数据标记为 `legacy_text_only`，不新增会改变 Finding 核心状态的强制字段。
3. 从任务目录中提取现成的 `.req/.resp/.json/.txt/.pcap/.log`，建立附件清单、哈希和来源路径。
4. 不猜测 traffic ID，不把相似域名/时间的流量强行绑定。
5. 是否自动绑定流量继续服从现有 agent traffic binding 设置，迁移不强制开启。
6. 对可授权复现的漏洞，重新采集 baseline/proof/verification 三类流量；对 TCP、RTSP、二进制和业务逻辑漏洞，允许命令输出、日志、附件和人工复测记录作为一等证据。
7. 新 Finding 的证据门按漏洞类型判定：
   - HTTP/HTTPS：有已核实流量时优先绑定；未绑定时必须说明原因，并保留其他可验证证据。
   - TCP/非 HTTP/业务逻辑：不强制 traffic，要求命令输出、日志、响应片段或附件之一。
   - 人工补充证据：走现有 evidence version 和审计链，不直接覆盖原始证据。
   - report 继续绑定 evidence version；缺少 traffic 不应阻止合法的非 HTTP Finding。

#### 验收指标

- 历史 findings 100% 可读。
- 0 条伪造流量绑定。
- 新 findings 100% 至少有一种可验证证据模态（文本、日志、命令输出、附件或流量）。
- HTTP/HTTPS findings 的流量绑定率按漏洞类别统计并作为观测指标；阈值由多样化基线决定，不直接采用本环境的 283 条样本。
- 非 HTTP findings 不被 traffic 绑定要求误伤。
- Finding 数量、指纹合并、状态流转和历史 report 在 shadow 对比中无回归。

### F-06 工具契约与绑定漂移

#### 现象

- 22 次 `unknown tool "list_facts"`。
- 11 次 `add_intent summary 不能为空`。
- 6 次 `record_fact summary 不能为空`。
- `steer_work` 失败 34 次，`kill_work` 失败 33 次。
- 旧库 `list_facts` 只绑定 mainagent/planner，不绑定 worker，但模型仍尝试调用。

#### 根因

- 工具可见性由代码默认工具集、DB 领域工具绑定和模型上下文共同决定；三者可能漂移。
- 模型会虚构“看起来应该存在”的工具。
- 参数校验失败后只返回错误，没有同轮纠正建议。
- `steer_work/kill_work` 基于快照操作，目标意图已结束时不具备幂等成功语义。

#### 优化设计

- prompt 只声明当前角色真实可用的工具面；不注入完整的“不可用工具列表”，避免 prompt 膨胀和反向诱导。
- `unknown tool` 返回：
  - 最接近的当前角色可用替代工具；
  - 建议动作；
  - 不回显大段工具目录。
- 参数缺失时返回最短修复提示，并要求同轮重试。
- `steer_work/kill_work` 对已结束意图返回 typed no-op，例如 `accepted=false,current_state=done`；不能静默返回成功，也不能当作普通失败制造误导。
- typed no-op 必须进入 activity 审计，前端可展示“目标已结束，无需纠偏”。

#### 验收指标

- 未知工具调用率相对基线下降，且不因提示工具目录增加模型误调用。
- 参数校验错误后同轮纠正成功率相对基线提升。
- 已结束意图的控制调用返回一致 typed no-op，且 100% 可审计。

### F-07 MCP 超时与日志噪声

#### 现象

- 1,363 条 `mcp` error，其中 1,330 条是同一 Yakit MCP 端点超时。
- 其余主要是浏览器 MCP `context canceled` 和暂停/终止任务时带入的取消原因，不能全部算作端点故障。
- 超时从 2026-10-12 持续到 2026-11-06，横跨多个任务。
- 同一错误逐次记 error，导致真实模型/任务错误被淹没。
- 这些记录直接证明工具调用超时、等待和日志噪声；不足以单独证明所有任务因该 MCP 无法完成。

#### 根因

- 外部 MCP 依赖无健康状态和熔断。
- 每次工具调用都等待超时。
- 错误日志没有按 server + error class 聚合。
- 工具不可用没有被建模为“能力降级”，而是普通调用失败。

#### 优化设计

- MCP server 级健康探测。
- 连续失败后短 TTL 熔断，期间快速返回 `capability_unavailable`。
- 熔断到期后必须半开探测；若 MCP 恢复，不能因永久禁用状态继续屏蔽工具。
- 任务继续使用其他工具，并在 UI 显示降级状态。
- 同一错误窗口只记录一条 error 和计数。
- 告警按“连续失败时长 + 影响任务数”触发。

#### 验收指标

- 单 MCP 故障不阻塞不依赖该能力的任务步骤。
- 同错误日志按窗口聚合，避免逐次 error 淹没真实错误；比例以基线测量为准。
- MCP 恢复后半开探测可以重新启用，不要求人工重启。
- UI 5 秒内显示 MCP 不可用。

### F-08 数据规模、归档与长期运行成本

#### 现象

- `activity` 约 207 MB，占数据库一半。
- `side_question_sessions` 约 136 MB。
- `activity` 152,980 行，`conversation_activities` 15,308 行。
- 文件面 5.1 GB，其中最大单文件包括约 889 MB 的模型数据集、两个约 866 MB 的 core dump，以及多个工具链/repo。

#### 风险

- 迁移窗口变长、备份成本高；这是已确认成本。
- 是否已经造成明显查询退化仍需 EXPLAIN、慢查询和页面加载数据验证，不能只凭表大小判断。
- core dump、Chrome profile 和下载工具可能含敏感数据。

#### 优化设计

- 优先利用现有任务归档机制，把已完成任务整体冷归档，而不是直接删除 activity 或规划 90 天硬保留。
- 对热库执行 `VACUUM (ANALYZE)`、补充必要索引并采集慢查询；没有实测性能瓶颈前不做 activity 月分区。
- 只有在表规模、查询延迟和归档收益达到明确阈值后，再评估分区；分区必须同时验证外键、归档恢复和查询计划。
- 对 side question 设置消息数/字节上限，仅限制新增长，不裁剪历史会话。
- 自动清理：
  - `__pycache__`
  - browser cache
  - PID/socket/temp
  - core dump
- 重复 blob 按 SHA-256 去重。
- 自动清理只处理明确可再生或临时文件，不删除 activity、fact、finding、transcript 或证据附件。
- 任务完成后生成归档包，在线保留摘要、证据引用和可恢复索引。

#### 验收指标

- 归档前后任务、activity、fact、finding、transcript 和证据均可恢复，不出现静默丢失。
- 数据库月增长有预算和告警。
- 单任务原始产物大小可观测、可限额。
- 分区若实施，必须证明查询延迟或维护收益，而不是仅以表大小为理由。

### F-09 运行时、源码与迁移标记漂移

#### 现象

- 运行镜像 revision：`2d1e156`
- 源码 HEAD：`a9d11cb`
- 镜像版本：`0.3.19`
- 源码 describe：`v0.3.13-48-ga9d11cb`
- 源库没有独立的 schema migration ledger。
- 目标代码的 18 个一次性迁移标志在源 `settings` 中已经存在，恢复后目标启动可能跳过对应 prompt/tool binding seed。

#### 影响

- 用源码行解释运行时行为可能出错。
- 修复 PR 无法准确确认是否已在容器中。
- 迁移和回滚无法复现同一二进制。
- 只依赖幂等 `schema.sql` 和 settings flag，无法审计某次跨版本迁移到底应用了哪些语义变更。
- 旧 flag 可能让目标的新默认 prompt/tool schema 不生效，但页面仍能正常打开，形成隐性行为漂移。

#### 建议

- 生产部署只使用带 digest 的固定 tag。
- 每次构建记录：
  - image digest
  - git commit
  - go version
  - schema hash
  - prompt/tool seed version
- 故障报告必须引用 digest。
- 增加只追加的 schema migration ledger（version、checksum、applied_at、actor、result），旧 settings flag 仅作为兼容标记，不再作为唯一迁移证据。
- 迁移 staging 中对比 `settings`、`agent_prompts`、`tools.schema`、`tools.agents`，对旧 flag 是否抑制目标升级做显式检查。

### F-10 上下文压缩与超长失败

#### 现象

- 4 条 compaction error。
- 2 条 `prompt too long`。
- 失败发生在 2026-10-14，和网关 503 时间重叠。

#### 根因

- 4 条 compaction error 与 Provider 503 同期，说明两者可能相关，但当前证据不足以把“依赖同一模型链”认定为唯一根因。
- 上下文窗口是动态 profile 属性，但任务中途切换模型后，旧消息未必立即适配新窗口。
- 压缩失败后缺少规则化降级。

#### 优化设计

- 第一优先级是同一模型链失败时的规则化摘要模板兜底，必须保留目标、当前计划、最近证据和未完成意图。
- 独立压缩 provider 是可选方案，不作为默认架构；启用前必须评估新增密钥、配额、延迟和故障域。
- 压缩前按当前 profile 的上下文窗口重新估算。
- 压缩失败或截断后至少保留：
  - 目标
  - 当前计划
  - 最近证据
  - 未完成意图
- 强制截断时必须写入 `context_truncated` 审计。
- 不得因压缩失败伪造“任务完成”或静默清空探索图。

## 5. 建议整改顺序

### Phase 0：迁移前

1. 固定镜像 digest 和 schema 版本。
2. 导出历史 `settings`、prompt、tool bindings、LLM profile 和 health 状态。
3. 按《ARTEX 数据迁移方案》完成 staging 演练。
4. 迁移后所有非终态任务保持 paused。

### Phase 1：先修路由和可观测性

- 统一任务链与全局池的共享错误分类和尝试账本。
- 保留两层路由结构，共享 route group 健康，不直接合并实现。
- 增加 route group、attempt ledger、Retry-After、审计切换。
- 重置旧熔断状态前先导出。

这是收益最高的一步，因为 429、503、超时直接造成任务停机。

### Phase 2：再修控制面

- MainAgent 本地分析执行与目标测试执行分层，保留任务空间查看和统计脚本能力。
- Planner 开局探测保持有界，Worker 继续承担目标执行。
- 增加可选的纠偏对象和意图辅助注释，不改变 Planner 唯一规划权。
- Planner handoff 持久化验证。
- 操作员 `close_task`。

这一步解决“主对话纠正很多次仍不生效”和“无法结束任务”。

### Phase 3：补证据和数据治理

- 标记历史文本证据。
- 回填可提取的任务附件。
- 新 Finding 按 HTTP、非 HTTP 和业务逻辑类型设置证据质量门，不强制所有漏洞绑定流量。
- 优先任务归档、临时文件清理和查询测量；activity 分区作为规模阈值后的选项。

### Phase 4：运维收敛

- MCP 熔断和降级。
- 数据增长告警。
- 版本、schema、prompt、tool seed 的发布清单和 migration ledger。
- 定期恢复演练。

## 6. 统一验收面板

建议在目标系统增加以下运行指标。除“0 条伪造证据”“关闭后不再派发”这类不变量外，具体比例和次数先作为候选目标，必须经基线和 shadow 校准：

| 指标 | 目标 |
|---|---|
| 自动 LLM 切换 | 故障矩阵中由策略允许自动恢复的场景无人工介入 |
| 因可重试 429/5xx 的人工模型切换 | 故障矩阵中为 0；provider 全局不可用不计入自动恢复承诺 |
| 明确额度耗尽后的同 provider 重试 | 0 |
| 单任务人工纠偏次数 | 相对基线下降，不牺牲新方向发现率 |
| Planner 实质重复意图率 | 相对基线下降 ≥ 50% |
| Planner 重启后计划恢复率 | 100% |
| MainAgent 目标测试执行次数 | 0（未显式批准时） |
| MainAgent 任务空间分析能力回归 | 0 |
| 操作员关闭任务动作次数 | 1 |
| 关闭后新意图数 | 0 |
| 新 Finding 至少一种证据模态覆盖率 | 100% |
| Finding 指纹合并/状态/报告回归 | 0 |
| MCP 单点故障阻塞任务数 | 0 |
| 数据完整性问题 | 0 |

## 7. 迁移相关专项建议

1. **不要用历史统计直接训练或重放**
   - 任务 28 的 Planner 轨迹包含多次人工纠偏、环境失效和错误事实。
   - 这条轨迹适合做负样本和回归测试，不适合作为默认策略样例。

2. **旧模型健康状态不要原样信任**
   - `llm_profile_health` 中的 last_error 可能早已失效。
   - 迁移后先导出，再清理旧冷却状态。

3. **历史任务保持 paused**
   - 迁移完成后不要自动恢复。
   - 先抽样验证任务 2、4、5、14、25、28、29 的 transcript、计划状态和文件面。

4. **任务完成测试要覆盖**
   - Planner 正常 `prove_goal`。
   - 目标不存在/目标写错。
   - 模型链耗尽。
   - 操作员人工关闭。
   - 关闭后重新打开。

5. **报告必须标注证据代际**
   - `legacy_text_only`
   - `artifact_only`
   - `traffic_bound`
   - `replayed`

6. **回归样本必须跨问题类型**
   - 路由：任务 2（503/no healthy account）、5 和 14（429/压缩）、22 和 25（网络/403），另加合成 Retry-After、quota、401、400 故障。
   - Planner：25、28、29，同时加入一个简单短任务和一个无目标直投任务，防止只优化复杂长任务。
   - Finding：283 条历史文本证据，加上 HTTP、TCP、RTSP/二进制、业务逻辑各一组新样本。
   - 生命周期：`created/queued/running/paused/done/failed/timeout` 全部做前后端状态、筛选、归档和恢复回归。
   - 工具能力：MainAgent 任务空间查看/统计脚本必须保留正样本；角色越权必须保留负样本。

## 8. 结论

当前历史问题的主因不是单个模型“不会做”，而是系统把“路由、执行、计划、完成”四个职责放进了不完全一致的边界：

- 429 是否切换由错误字符串决定。
- MainAgent 的本地分析工具是代码默认分配，但“何时执行目标测试”仍主要靠提示词约束。
- Planner 计划是否保留由进程生命周期决定。
- 目标型任务的完成由 Planner 证据闭环决定；直投任务由 frontier 抽干决定。

优化方向应当是把这四件事变成共享契约、分层能力和可审计动作，而不是推翻现有双图和 Planner/Worker 分工：

- 路由有共享错误分类和 route group，但保留任务链/全局池两层结构。
- 角色有本地分析与目标执行的分层能力策略，同时保留任务空间查看和统计脚本。
- 计划有持久化 handoff。
- 完成有 Planner 证据闭环，也有操作员接管闭环。
- 任务关闭复用现有状态并增加原因审计，不轻率扩展生命周期枚举。

按本文顺序实施，并在 shadow/回归中逐项验证，可以优先降低人工切换模型和主对话反复纠偏的成本，同时避免把单环境阈值固化成新的系统约束。
