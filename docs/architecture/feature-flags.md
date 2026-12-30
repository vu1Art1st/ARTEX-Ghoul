# 特性开关配置矩阵（G1.1）

> 状态：G1.1 实施记录。代码基线：`agent/feature_flags.go`、`server/feature_flags.go`、`server/sophon_flags.go`、`server/feature_flags_matrix.go`、`db/settings.go`、`internal/envcompat/`。
> 本文件只登记开关契约与关闭态语义，不改变 Planner/Worker 既有行为。

## 1. 统一解析与生效来源

所有新增开关键（I3～I8）统一通过 `agent.ResolveFeatureFlag` / `agent.ResolveFeatureFlagWithLookup` 解析，既有开关保持原有解析函数不变。

生效优先级：

1. 环境变量 `GHOUL_<KEY>`（仅当值非空白）。
2. 旧环境变量 `ARTEX_<KEY>`（只读兼容兜底；两者冲突时 `GHOUL_` 胜）。
3. 宿主注入的 `settings` DB 读取回调（键为 `<lower_key>_enabled`，例如 `EXPLORATION_HYPOTHESIS_V2` → `exploration_hypothesis_v2_enabled`）。
4. 文档默认值（新增开关全部为 `false`）。

布尔值接受 `strconv.ParseBool` 集合以及 `on/yes/off/no`（大小写不敏感）。空环境变量视为未设置。

失败语义：

- 非法环境变量对普通开关回退 `false`（来源记为 `invalid_env`），不会回落到 DB 打开能力。
- 非法 DB 值对普通开关回退 `false`（`invalid_db`）；DB 读取失败默认 `false`（`db_error`），不扩大权限。
- 唯一安全门例外是 `HONEY_BEHAVIOR_GUARD`：显式非法环境变量不得关闭已经由 DB 开启的红线，而是回落到 DB 值；DB 非法或读取失败时 fail-closed 为 `true`（`fail_closed`）。显式合法 `GHOUL_HONEY_BEHAVIOR_GUARD=off` 仍可关闭。
- 所有新增开关当前默认关闭；未接入任何行为路径，关闭态不改变 Planner/Worker/工具集/提示词。后续卡片必须在各自开关打开时才注册新行为。

## 2. 权限、授权人与审计

- 权限模型：Ghoul 是单操作者 JWT 模型（`server/auth.go`，签发 subject 固定为 `ARTEX`）。管理员即持有有效 JWT 的单操作者，可通过 `PUT /api/settings` 修改 DB 设置；没有第二套非管理员 Web 角色。MCP API token（`artex_mcp_*`，仅有 `read`/`task:create`/`task:control` 权限范围）不是设置管理员令牌。
- 环境变量只能由宿主进程操作者设置，运行时 API 不能修改；显式环境变量会把对应设置页控制项锁定（`sophon_env_overrides` 或解析来源 `env:GHOUL_*`/`env:ARTEX_*`）。旧 `ARTEX_` 前缀只读兼容，不写出。
- 被拒绝的未认证/无效令牌/非管理员配置写请求在 `requireAuth` 阶段返回 `401`，不修改设置，并写入审计。
- 审计表 `feature_flag_audit`（`db/schema.sql`，append-only，无更新/删除接口）记录：`flag_key`、`setting_key`、`action`（`update`/`denied`/`resolve`）、`source`、`effective_value`、`previous_value`、`new_value`、`actor`、`remote_addr`、`reason`、`created_at`。
  - `PUT /api/settings` 成功：每个被识别开关写一条 `update`，有效值与来源为写后真实解析结果。
  - `PUT /api/settings` 被业务校验拒绝（如非布尔值）：写 `denied`，不掩盖原有效值。
  - 未认证/无效 JWT/MCP token 写设置：在认证中间件拒绝时写 `denied`（actor 为 `anonymous` 或 `invalid-token`）。
  - 服务启动：`auditResolvedFeatureFlags` 为每个登记开关写一条 `resolve` 快照；重启后最新 `resolve` 的 `effective_value`/`source` 必须与运行时实际解析一致。
- 历史审计只增不删；回退测试或代码不得清空既存审计行。

## 3. 新增开关矩阵（I3～I8）

全部默认关闭（`false`），设置键均为 `<小写键名>_enabled`，环境变量为 `GHOUL_<KEY>`（兼容 `ARTEX_<KEY>`）。授权人：单操作者管理员 JWT（`PUT /api/settings` 或 DB 设置）；环境变量由宿主操作者设置。

| 开关键 | 阶段 | 设置键 | 默认 | 生效来源 | 作用角色 | 关闭态影响 |
| --- | --- | --- | --- | --- | --- | --- |
| `EXPLORATION_HYPOTHESIS_V2` | I3 | `exploration_hypothesis_v2_enabled` | off | env `GHOUL_/ARTEX_` > DB > 默认 | worker, planner | 不启用条件化 Fact/否定结论门禁，旧 Fact 行为不变 |
| `EXPLORATION_FRONTIER_GOAL` | I3 | `exploration_frontier_goal_enabled` | off | 同上 | planner | 不输出 Goal 模式未测前沿摘要 |
| `EXPLORATION_BUDGET_VIEW` | I3 | `exploration_budget_view_enabled` | off | 同上 | planner | 不注入预算/槽位态势块 |
| `ORG_SCOUT_ROUTING` | I4 | `org_scout_routing_enabled` | off | 同上 | planner, worker | 不启用 `recon_assess` 侦察分流模板 |
| `ORG_BOUNDED_BRANCH` | I4 | `org_bounded_branch_enabled` | off | 同上 | planner, worker | 不启用有界并行分支结论回收 |
| `ORG_SHADOW_SOLO` | I4 | `org_shadow_solo_enabled` | off | 同上 | planner, worker | 不派生 Shadow Solo |
| `ORG_REVIEWER_TICK` | I4 | `org_reviewer_tick_enabled` | off | 同上 | reviewer, planner | 不启动周期性 Reviewer 复核 |
| `CTX_APPEND_MICRO` | I5 | `ctx_append_micro_enabled` | off | 同上 | planner, worker, mainagent, chat | 保持原有 legacy MicroCompact 语义；开启时 `compactionConfig` 使用 `freeze_append`（单次固定标记折叠 + 尾部增量归档目录，`MicroMinAgeTurns` 默认 2） |
| `CTX_HISTORY_REF_TOOL` | I5 | `ctx_history_ref_tool_enabled` | off | 同上 | planner, worker | 不注册历史引用回读工具 |
| `CTX_EPISODE_HANDOFF` | I5 | `ctx_episode_handoff_enabled` | off | 同上 | planner, worker | 不启用 episode 交接摘要 |
| `CTX_EVENT_DRIVEN_BG` | I5 | `ctx_event_driven_bg_enabled` | off | 同上 | planner, worker, scheduler | 不启用事件驱动后台唤醒 |
| `HONEY_BEHAVIOR_GUARD` | I5 | `honey_behavior_guard_enabled` | off（保护门，fail-closed） | 同上；非法值/DB 读失败不得关闭已开启红线 | planner, worker | 不启用新增蜜罐行为红线；既有反蜜罐规则不受影响 |
| `ATTACK_HYPOTHESIS_CARDS` | I6 | `attack_hypothesis_cards_enabled` | off | 同上 | planner | 不呈现攻击假设卡 |
| `ATTACK_CHAIN_TEMPLATES` | I6 | `attack_chain_templates_enabled` | off | 同上 | planner, worker | 不启用多阶段攻击链模板 |
| `ATTACK_FOOTHOLD_LEDGER` | I6 | `attack_foothold_ledger_enabled` | off | 同上 | planner, worker | 不启用攻击立足点账本 |
| `SKILL_ONDEMAND_INDEX` | I7 | `skill_ondemand_index_enabled` | off | 同上 | mainagent, planner, worker | 保持现有 Skill 加载与可见性 |
| `SKILL_TOOL_TIERING` | I7 | `skill_tool_tiering_enabled` | off | 同上 | mainagent, planner, worker | 保持现有工具分层/绑定 |
| `SCHED_PORTFOLIO_TIMESLICE` | I8 | `sched_portfolio_timeslice_enabled` | off | 同上 | scheduler, planner | 保持现有调度顺序 |
| `FOOTHOLD_AUTO_RECOVER` | I8 | `foothold_auto_recover_enabled` | off | 同上 | worker, planner, engine | 不自动恢复立足点 |

新增键还通过 `GET /api/settings` 的 `feature_flags` 字段返回 `enabled/source/default/setting_key/env/legacy_env/protective/stage/roles`，并同时回显对应扁平设置键；`PUT /api/settings` 接受上述设置键的布尔值。

## 4. 存量开关清点

> “生效来源”中 `env` 为 `GHOUL_` 优先、`ARTEX_` 兼容；未列 env 的开关仅从 `settings` DB 读取。`PUT /api/settings` 写入均需单操作者管理员 JWT；审计事件统一为 `feature_flag_audit` 的 `update`/`denied`/`resolve`（环境变量开关在重启时记录 `resolve`）。设置页修改后由各模块热读或重建生效，关闭态即回到既有默认路径。

### 4.1 Agent 核心开关（`agent/feature_flags.go` / 宿主注入解析器）

| 开关键 | 设置键 / 旧兼容 | 默认 | 生效来源 | 修改权限/授权人 | 关闭影响 | 审计事件 |
| --- | --- | --- | --- | --- | --- | --- |
| `TASK_ARTIFACTS` | `task_artifacts_enabled`；env `GHOUL_TASK_ARTIFACTS`/`ARTEX_TASK_ARTIFACTS` | off | env > DB > off | 管理员 JWT `PUT /api/settings`；env 由宿主操作者 | 不注册 `save_evidence`/`list_artifacts`，附件 API 404，工作区附件不写入/不嵌入报告，保持 Pojun B3 前行为 | `update`/`denied`/`resolve` |
| `VISION` | `vision_enabled`；env `GHOUL_VISION`/`ARTEX_VISION` | off | env > DB > off | 同上 | 不注册 `view_image`，VisionGuard 剥离图片，保持无视觉能力前行为 | 同上 |
| `COVERAGE_LEDGER` | `coverage_ledger_enabled`；env `GHOUL_COVERAGE_LEDGER`/`ARTEX_COVERAGE_LEDGER` | off | env > DB > off | 同上 | 不注册 `record_coverage`，不注入覆盖台账提示/报告章节 | 同上 |
| `UNTRUSTED_BOUNDARY` | `untrusted_boundary_enabled`；env `GHOUL_UNTRUSTED_BOUNDARY`/`ARTEX_UNTRUSTED_BOUNDARY` | off | env > DB > off | 同上 | 不启用 nonce 数据封套，模型输出/工具结果格式与移植前一致 | 同上 |
| `ANTIPOLL` | `antipoll_enabled`；env `GHOUL_ANTIPOLL`/`ARTEX_ANTIPOLL` | off | env > DB > off | 同上 | 不启用工具轮询/失败循环护栏 | 同上 |

### 4.2 Server 行为开关（`server/server.go` / `server/feature_flags.go`）

| 开关键 | 设置键 / 环境来源 | 默认 | 生效来源 | 修改权限/授权人 | 关闭影响 | 审计事件 |
| --- | --- | --- | --- | --- | --- | --- |
| `ARTIFACT_PREVIEW` | `artifact_preview_enabled`；env `GHOUL_ARTIFACT_PREVIEW`/`ARTEX_ARTIFACT_PREVIEW` | off | env > DB > off | 管理员 JWT / 宿主 env | 附件只下载不生成/返回内联预览 | `update`/`denied`/`resolve` |
| `COVERAGE_MATRIX` | `coverage_matrix_enabled`；env `GHOUL_COVERAGE_MATRIX`/`ARTEX_COVERAGE_MATRIX` | off | env > DB > off | 同上 | 不计算覆盖矩阵，只读 API/报告覆盖章节保持关闭 | 同上 |
| `NOISE_GOVERNOR` | `noise_governor_enabled`（同时写 `noise_profile`） | off | DB > off | 管理员 JWT | 不按噪声治理档自动设置出口节奏配置 | 同上 |
| `TRAFFIC_REWRITE` | `traffic_rewrite_enabled` | off | DB > off | 管理员 JWT | 不加载/执行改写规则与 tamper hooks | 同上 |
| `AGENT_TRAFFIC_BINDING` | `agent_traffic_binding` | off | DB > off | 管理员 JWT | 不向 agent 注入流量绑定/证据关联工具要求 | 同上 |
| `FINDING_AUTO_MERGE` | `finding_auto_merge_enabled` | off | DB > off | 管理员 JWT | 不自动派发漏洞归并任务 | 同上 |
| `LLM_RECORD` | `llm_record` | off | DB > off | 管理员 JWT | 不录制 LLM 请求/响应正文 | 同上 |
| `TRAFFIC_CAPTURE` | `traffic_capture` | off | DB > off | 管理员 JWT | 不启动 MITM 代理，不注入 traffic 工具/提示词 | 同上 |
| `WEB_SEARCH` | `web_search_enabled` | off | DB > off | 管理员 JWT | 不向 agent 提供联网搜索工具 | 同上 |
| `TASK_CONCURRENCY` | `task_concurrency_enabled` | off | DB > off | 管理员 JWT | 不启用任务并发上限/排队 | 同上 |
| `LLM_POOL` | `llm_pool_enabled` | off | DB > off | 管理员 JWT | 不启用模型轮询/故障转移到下一个配置 | 同上 |
| `LLM_POOL_BIND_FALLBACK` | `llm_pool_bind_fallback` | off | DB > off | 管理员 JWT | 绑定角色的配置失败时不兜底回轮询链 | 同上 |
| `CONSTRAINTS_INJECT_PLANNER` | `constraints_inject_planner` | on | DB > on | 管理员 JWT | 不把任务操作约束注入 Planner 系统提示 | 同上 |
| `CONSTRAINTS_INJECT_WORKER` | `constraints_inject_worker` | on | DB > on | 管理员 JWT | 不把任务操作约束注入 Worker 系统提示 | 同上 |
| `NOA_COMPACTION` | `noa_compaction` | off | DB > off | 管理员 JWT | 回退到内置上下文压缩 | 同上 |
| `INTENT_BUDGET` | `intent_budget_enabled` | on | DB > on | 管理员 JWT | 不注入意图级软预算收尾提醒 | 同上 |
| `PLANNER_HANDOFF_SAVE` | `planner_handoff_save` | on | DB > on | 管理员 JWT | 不保存 Planner 交接快照 | 同上 |
| `PLANNER_HANDOFF_RESTORE` | `planner_handoff_restore` | on | DB > on | 管理员 JWT | 不恢复 Planner 交接快照 | 同上 |
| `RUNTIME_HTTP_IDENTITY` | `runtime.http_identity`（JSON：`http_identity_enabled`）；env `GHOUL_HTTP_IDENTITY`/`ARTEX_HTTP_IDENTITY` | on | env（非 off/false/no/0/disabled 即为开）> DB > on | 管理员 JWT / 宿主 env | 出站 HTTP 恢复 Go 默认 Header，不附加浏览器身份 | `update`/`denied`/`resolve` |
| `RUNTIME_TOOL_GUARD` | `runtime.tool_guard`（JSON：`tool_guard_enabled`）；env `GHOUL_TOOL_GUARD`/`ARTEX_TOOL_GUARD` | on | env（同上）> DB > on | 管理员 JWT / 宿主 env | Bash 回退为无每命令资源限制的原 SDK 工具 | `update`/`denied`/`resolve` |
| `LLM_JUDGE_PRE_ASK` | `llm_judge_pre_ask_enabled` | off | DB > off | 管理员 JWT | ask 规则不先经模型预审 | 同上 |
| `NOTIFY_ENABLED` | `notify_enabled` | on | DB > on | 管理员 JWT | 不投递漏洞 IM 通知 | 同上 |
| `HONEYPOT_BUDGET` | `honeypot_budget_enabled` | off | DB > off | 管理员 JWT/DB 设置 | 不按连续无产出轮次暂停/排除蜜罐资产 | 启动/变更审计 |
| `MCP_SERVER` | `mcp_server_enabled` | off | DB > off | 管理员（`/api/mcp-server/settings`） | `/mcp` 入口不暴露 | 设置接口审计/启动快照 |
| `VULNINTEL_ENABLED` | `vulnintel_enabled` | on | DB > on | 管理员（漏洞情报 API） | 停止漏洞情报后台同步/查询 | 设置接口审计/启动快照 |
| `VULNINTEL_POC` | `vulnintel_poc_enabled` | off | DB > off | 管理员（漏洞情报 API） | 不关联 PoC 数据 | 设置接口审计/启动快照 |
| `EGRESS_BLACKLIST_SYNC` | `egress_blacklist_sync_asset_intercept` | off | DB > off | 管理员（出口黑名单 API） | 资产拦截不自动同步到出口黑名单 | 设置接口审计/启动快照 |

### 4.3 仅环境变量开关（`internal/envcompat/` 与宿主解析器）

| 开关键 / 环境变量 | 默认 | 生效来源 | 修改权限/授权人 | 关闭影响 | 审计事件 |
| --- | --- | --- | --- | --- | --- |
| `COMPLETION_REVIEW` / `GHOUL_COMPLETION_REVIEW`（`ARTEX_` 兼容） | on | env > on | 仅宿主进程操作者；不在设置页热改 | 收官终验与 `remaining_work` schema 回退到移植前行为 | 启动 `resolve` 记录有效值 |
| `DELIVERY_REPORT_V2` / `GHOUL_DELIVERY_REPORT_V2` | on | env > on | 仅宿主 env | 交付报告回退到 B1 前路径 | 启动 `resolve` |
| `REPORT_EVAL_ENABLED` / `GHOUL_REPORT_EVAL_ENABLED` | off | env > off | 仅宿主 env | `/api/report-eval` 返回 404 | 启动 `resolve` |
| `RESTORE` / `GHOUL_RESTORE` | off | env > off | 仅宿主 env | 备份恢复接口 403 `restore_disabled` | 启动 `resolve` |
| `TAMPER_HOOKS` / `GHOUL_TAMPER_HOOKS_ENABLED` | off | env > off（`GHOUL_` 优先） | 仅宿主 env | 不编译/执行受限 Go tamper hooks；普通 rewrite 规则仍受 `TRAFFIC_REWRITE` 控制 | 启动 `resolve` |
| `GATE` / `GHOUL_GATE` | 自动：回环监听 off，非回环监听 on | env > 自动判定 | 仅宿主 env/启动参数 | 不启用入口伪装门控 | 启动 `resolve`/宿主日志 |

### 4.4 Sophon 宿主解析器开关（`server/sophon_flags.go`）

以下均遵循 `GHOUL_*` > `ARTEX_*` > DB `settings` > 默认；`PUT /api/settings` 需管理员 JWT，显式 env 会出现在 `sophon_env_overrides` 并锁定 UI 控制项。关闭时对应能力/工具不注册或保持禁用，历史上已 seed 的工具行保留不删除，重新打开后恢复。

| 开关键 | 设置键 / 环境变量 | 默认 | 生效来源 | 修改权限/授权人 | 关闭影响 | 审计事件 |
| --- | --- | --- | --- | --- | --- | --- |
| `YAML_TOOLS` | `yaml_tools_enabled`（`off/on/reviewed`）；`GHOUL_YAML_TOOLS`/`ARTEX_YAML_TOOLS` | off | env > DB > off | 管理员 JWT / 宿主 env | 不执行 YAML 工具，不进入拦截规则执行链 | `update`/`denied`/`resolve` |
| `AGENT_TOOL_REGISTRY` | `agent_tool_registry_enabled`；`GHOUL_AGENT_TOOL_REGISTRY` | off | env > DB > off | 同上 | 注册表工具过滤隐藏 | 同上 |
| `TOOL_CATALOG` | `tool_catalog_enabled`；`GHOUL_TOOL_CATALOG` | on | env > DB > on | 同上 | catalog 工具过滤隐藏 | 同上 |
| `TOOL_CATALOG_SOURCE_BUILD` | `tool_catalog_source_build_enabled`；`GHOUL_TOOL_CATALOG_SOURCE_BUILD` | off | env > DB > off | 同上 | 不允许 catalog 源码构建 | 同上 |
| `TOOL_CATALOG_AGENT_INSTALL` | `tool_catalog_agent_install_enabled`；`GHOUL_TOOL_CATALOG_AGENT_INSTALL` | off | env > DB > off | 同上 | 不允许 agent 触发安装 | 同上 |
| `MCP_STRUCTURED_CONTENT` | `mcp_structured_content_enabled`；`GHOUL_MCP_STRUCTURED_CONTENT` | off | env > DB > off | 同上 | MCP structured content 钩子关闭 | 同上 |
| `WEBSHELL_ENABLED` | `webshell_enabled`；`GHOUL_WEBSHELL_ENABLED` | off | env > DB > off | 同上 | WebShell 工具/路由主开关关闭 | 同上 |
| `GODZILLA_ENABLED` | `godzilla_enabled`；`GHOUL_WEBSHELL_GODZILLA` | off | env > DB > off | 同上 | Godzilla 驱动不可用（即使 WebShell 主开关开启） | 同上 |
| `GODZILLA_TLS_VERIFY` | `godzilla_tls_verify`；`GHOUL_GODZILLA_TLS_VERIFY` | on | env > DB > on | 同上 | 关闭 TLS 校验（仅管理员显式操作） | 同上 |
| `PAYLOAD_FACTORY` | `payload_factory_enabled`；`GHOUL_WEBSHELL_PAYLOAD_FACTORY` | off | env > DB > off | 同上 | 不生成 WebShell payload | 同上 |
| `PAYLOAD_PLAINTEXT_SECRETS` | `payload_plaintext_secrets`；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT` | off | env > DB > off | 同上 | 不允许明文密钥进入 payload 输出 | 同上 |
| `TUNNEL_ALLOW_PROXY` | `tunnel_allow_proxy`；`GHOUL_TUNNEL_ALLOW_PROXY` | off | env > DB > off | 同上 | 禁止经代理部署隧道 | 同上 |

### 4.5 非布尔模式开关（同属配置面，随设置页/DB 生效）

| 设置键 | 默认 / 取值 | 生效来源 | 修改权限/授权人 | 关闭/默认影响 | 审计事件 |
| --- | --- | --- | --- | --- | --- |
| `finding_verify_mode` | `auto`（`auto`/`off`） | DB | 管理员 JWT | `off` 跳过自动派发验证，手动验证不受影响 | 设置接口/启动 `resolve` |
| `roe_enforcement` | `warn`（`off/warn/strict`） | DB | 管理员 JWT | 行为按既有 RoE 模式，范围规则不缓存 | 设置接口/启动 `resolve` |
| `worker_idle_stop_mode` | `off`（`off/advisory/enforce`） | DB | 管理员 JWT/DB | 不启用闲置 worker 提醒/停止 | 设置接口/启动 `resolve` |
| `noise_profile` | 由 egress 配置决定（`off/quiet/balanced/aggressive`） | DB | 管理员 JWT | 不自动调噪声档；受 `NOISE_GOVERNOR` 联动 | 设置接口/启动 `resolve` |

## 5. 关闭态与验证口径

- 新增 19 个开关默认全关，未接入 Planner/Worker/工具/提示词行为路径；现有开关默认值未改。
- 关闭态既有测试不做任何期望调整；G1.1 新增矩阵测试覆盖缺省、显式真/假、旧前缀、前缀冲突、非法值、DB 读取失败、DB 非法值、重启后有效值与审计一致、未认证/无效令牌/MCP token 修改受保护开关被拒绝并留审计。
- 回退：关闭所有新增开关（保持默认）即可回到原行为；如需彻底回退代码，回退本卡提交即可，数据库 `feature_flag_audit` 追加表与新设置键保留不删，历史审计和已有设置不丢失。
