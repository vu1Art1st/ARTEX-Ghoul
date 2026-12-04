# Ghoul C2 Phase 0-6 开发备忘

> 状态：已归档；C2 集成已完成，结论并入 `docs/PROJECT_HISTORY.md` 第 4 节，本文不再更新。
> 当前决策见 `docs/decisions/0001-c2-toshell-sidecar.md`。
>
> 本文件记录 C2 集成从契约冻结、只读接入、审批式操作到安全收口的过程。README 只保留当前已落地架构和使用方式。

## Phase 0：Toshell C2 集成

Ghoul 将 Toshell 作为唯一 C2 后端，但两者保持独立进程和独立数据库。Phase 0 已冻结 Toshell `v1.4.3`（commit `8bf4643c1affbe109993123475422f6d26897903`）的 REST 契约，不复制 Toshell 源码，也不在 Ghoul 页面中 iframe 嵌入其控制台。

当前集成采用 MCP-first 模式：Compose 自动启动 Toshell sidecar，Ghoul 只接入 Toshell 的只读 MCP 工具；Confirm/Danger 仍通过 Ghoul `c2_*` Adapter、审批中心和证据账本执行。升级 Toshell 只需调整 `TOSHELL_VERSION` 并重建 sidecar，不需要维护源码分支。

```json
{
  "c2": {
    "enabled": false,
    "provider": "toshell",
    "base_url": "http://127.0.0.1:18081",
    "api_key_ref": "env:TOSHELL_API_KEY",
    "allow_confirm": false,
    "allow_danger": false
  }
}
```

- C2 默认关闭；未知 provider、关闭适配器或未开启 Confirm 时，写入能力会自动收敛为关闭。
- `api_key_ref` 只能是 secret reference，禁止填写 Toshell API Key 明文。
- 已保存 `/api/v1/health`、`/api/v1/mcp/tools`、`/api/v1/sessions` 契约快照，并验证 sidecar 健康检查。
- Toshell 全量 38 个工具估算为 `10,705` tokens（含安全余量 `13,917`）；Ghoul 原生面为 10 个 `c2_*` 工具，估算 `1,316` tokens（含安全余量 `1,711`，预算 `2,000`）。只读 MCP 工具通过 skill-gated deferred tools 加载，不把 38 个工具固定注入每轮上下文。
- Planner 默认只加载 `c2_session_list`、`c2_session_context`、`c2_recon` 三个只读工具。
- Ghoul UI 负责会话查看/绑定、审批、常用操作和证据；载荷构建、监听器高级配置、插件、AV-Ops、BYOVD/EDR/PPL、驱动和注入保留在 Toshell 控制台。

接入说明、sidecar 模板、快照刷新和契约测试见 [`integrations/toshell/README.md`](../../integrations/toshell/README.md)。本轮新增与修改的 Ghoul 代码继续按 AGPL-3.0 发布；Toshell 仍为 MIT，未将其源码纳入 Ghoul 二进制。

> Phase 0 测试记录：`go test ./config ./integrations/toshell/...` 通过。全仓基线中，除 `server` 包依赖本机 PostgreSQL 配置以及 4 个既有 Windows 路径分隔符断言外，其余包通过；这些既有环境/平台问题不属于本次 C2 改动。

## Phase 1：可靠性基础

Phase 1 已合并长任务可靠性、预算、恢复和运维访问控制。所有能力均保持 Toshell 为唯一 C2 后端，没有引入 Pojun/artex-ymh 的监听器、植入端或隧道实现。

- **Planner handoff**：跨唤醒 todolist 持久化到 PostgreSQL，版本 CAS 防止并发覆盖；恢复失败只降级为内存规划，不影响业务图。
- **完成审计**：`prove_goal` 拒绝推断事实、空证据和 `partial/blocked` 检查点，避免提前收官。
- **Worker 预算与空转控制**：意图 token 软预算触发一次写回收尾提醒；相同工具和参数连续调用第 3 次起拦截，最多拦截 2 次；连续无写回触发 `idle_stop`。
- **Deadline 冻结感知**：VM/宿主机挂起造成超长睡眠时，按超睡时长顺延内存 deadline，避免恢复后误判任务超时。
- **执行模式**：目标明确要求“仅漏洞验证、不拿权限、不横向”时，Planner 注入最高优先级模式约束。
- **HTTP Basic Auth**：独立于 Ghoul 登录账号的访问门，支持密码哈希、HMAC 隔离的 HttpOnly Cookie、即时启用/关闭和凭据轮换失效。
- **Egress Probe 与代理池**：全局代理可测试出口 IP/延迟；关闭流量捕获时可按轮询使用代理池，捕获开启时仍由全局代理作为 MITM 上游。
- **Repeater**：服务端直连、禁止环境代理/重定向/CONNECT，逐 DNS 地址校验任务范围、拦截规则和元数据地址，并限制请求/响应大小。
- **日历任务**：复用 Ghoul 现有 trigger scheduler 的持久化触发模型，不额外复制一套重叠调度器。

验证：`go build ./...`、`go vet ./...`、定向可靠性测试和 `pnpm exec tsc --noEmit` 通过。来源包括 ARTEX-main、Pojun、artex-ymh、artex-ld、RuoJi6/ARTEX；本轮新增与修改代码继续按 AGPL-3.0 发布。

## Phase 2：证据与漏洞闭环

Phase 2 在现有 `findings` 主表上统一了发现、证据、验证、复测、归并、派发和报告链路，没有引入第二套 Finding 数据模型。

- **漏洞情报库**：支持 NVD、CISA KEV、GHSA、公开 PoC 和 nuclei 模板树同步；提供 `search_vulns`、`get_vuln`、`get_poc` 工具和系统「漏洞情报」页面，支持手动同步、中断、状态水位与组件检索。
- **证据硬闸**：critical/high 必须有机械可复现证据；纯版本/banner 匹配不能直接判高危；凭据类漏洞必须记录实际登录成功或有效会话。重复上报按任务内指纹合并，并保留二次确认证据。
- **统一证据时间线**：流量证据继续使用带哈希的快照和版本 CAS；命令输出、文件摘要、截图等通用证据写入 `finding_evidence`，两类证据通过同一 API 汇总展示，变更均递增 Finding 证据版本。
- **验证与反证**：验证结论保存 `verified / false_positive / inconclusive`，要求至少一条实际反证排查项；按漏洞类别生成反证 checklist，并保存同类场景的转向提示。
- **Finding 归并**：`finding_cases` 将同一根因的多次观测归并为交付条目，成员仍指向原始 Finding；支持人工归并、移出、统一报告版本和审计事件。
- **显式派发**：已确认 Finding 可派发回原任务继续验证或利用，派发记录冻结当时的证据版本并写入审计。
- **DOCX 报告**：任务总报告和单漏洞报告可导出 Word，包含统一报告、证据、流量绑定、复测记录、资产名称和证据截图引用。
- **工具与 Skill**：新增 `component-vuln-intel` Skill，Planner/Worker/Pentest 默认可见，情报工具按 agent 绑定加载。

验证：`go test ./vulnintel ./report ./findingverify ./agent ./db`、后端编译和 `pnpm exec tsc --noEmit` 通过。来源包括 Pojun、ARTEX-main、artex-ymh、artex-ld、RuoJi6/ARTEX；本轮新增与修改代码继续按 AGPL-3.0 发布，Toshell 仍保持独立 MIT sidecar 边界。

## Phase 3：C2 只读接入

Phase 3 通过独立 Toshell REST/WS 客户端完成只读接入，Toshell 仍是唯一 C2 后端，Ghoul 不复制其源码、不暴露 API Key，也不把 38 个原始 MCP 工具注册给 Agent。

- **REST 客户端**：支持 `health`、`sessions`、`tasks`、`listeners`、`channels/health`，API Key 只接受 `env:` / `file:` secret reference，GET 请求带有限重试，写接口不进入只读客户端。
- **同步与恢复**：启动后全量对账；30 秒周期对账；消费 `/api/v1/ws/events` 的 `session_online`、`session_offline`、`task_completed`、`task_failed`；WS 断线后保留最后事件键并全量对账，避免重复事件和孤儿状态。
- **会话绑定**：`c2_sessions`、`c2_session_bindings`、`c2_event_cursor`、`c2_events`、`c2_tasks`、`c2_listeners` 持久化到 PostgreSQL；未绑定会话不会出现在 Worker 的 C2 工具面。
- **只读页面**：`/function/c2` 展示实例健康、会话、监听器、任务摘要、事件和任务/资产绑定；不 iframe 嵌入 Toshell 控制台。
- **Planner 工具面**：`c2_session_list`、`c2_session_context`、`c2_recon` 以 deferred host tool 加载；Planner 默认 3 个，Worker 仅在任务已有绑定会话时获得同一裁剪面。`c2_recon` 在 Phase 3 只返回白名单动作和现有摘要，不创建 Toshell 任务。
- **Token 基线**：Planner 只读 3 工具 schema 为 `327` tokens（含 1.3 安全余量 `426`），低于 `2,000` schema 预算；记录见 [`integrations/toshell/contract/phase3_readonly_baseline.json`](../../integrations/toshell/contract/phase3_readonly_baseline.json)。

验证：`go test ./integrations/toshell/client ./integrations/toshell/contract`、后端编译和 `pnpm exec tsc --noEmit` 通过。Phase 3 不执行 Confirm/Danger 操作；审批式操作和证据物化在 Phase 4 落地。来源包括 Toshell、ARTEX-main、Pojun、artex-ymh、artex-ld、RuoJi6/ARTEX；Toshell 仍为独立 MIT sidecar，未纳入 Ghoul 二进制。

## Phase 4：C2 审批式操作

Phase 4 已把 Toshell Confirm/Danger 操作纳入 Ghoul 的策略、审批和证据链：

- `c2_operations`、`c2_operation_approvals`、`c2_evidence` 记录任务/会话绑定、参数哈希、幂等键、审批快照、Toshell task id、物化证据和 Finding 关联。
- 策略层校验任务范围、RoE、session binding、工具等级和滑动窗口限流；Confirm/Danger 默认 fail-closed，Danger 需要两阶段审批。
- 审批令牌使用服务端 HMAC、短 TTL、参数哈希、任务/会话快照绑定；数据库只保存令牌哈希，令牌由已认证审批中心签发并一次性消费。
- `c2_file_list`、`c2_process_list`、`c2_screenshot`、`c2_tunnel` 为 Confirm 工具；`c2_exec` 为 Danger 工具；读取型 `c2_recon` 可执行但只返回摘要并把输出物化。
- 输出经过 ANSI/控制字符清理、凭据脱敏、注入边界包装和大小限制；人工操作统一写入 `actor=user`、`source=manual`。
- `/system/c2/approvals` 提供审批中心，`/function/c2/operations/[id]` 提供操作详情；Toshell 管理台仅通过新窗口链接打开，不使用 iframe。

验证：`go test ./integrations/toshell/approval ./integrations/toshell/policy ./integrations/toshell/sanitize ./integrations/toshell/client ./config`、后端编译和 `pnpm exec tsc --noEmit` 通过。参考项目与 AGPL 来源说明见项目 README 的“参考项目与来源声明”一节。

## Phase 5：高级 C2 与半自主

Phase 5 在 Phase 4 的审批账本上补齐半自主 C2 工作流：

- `c2_recon` 执行白名单只读动作；`c2_exec` 固定 Danger 等级，默认关闭，开启后需要两个审批阶段，且不会自动重试。
- `c2_tunnel` 支持 list/start/stop，必须显式配置 `c2.allow_tunnel=true`，并继续受任务范围、session binding 和限流约束。
- `c2-operations` Skill 默认绑定 Worker/Pentest，明确要求先读取绑定会话、再走审批、最后把证据关联到 Finding。
- 审批中心支持将 C2 物化证据绑定到 Finding；Finding 证据时间线会保留 C2 operation/session 来源、哈希和脱敏状态。
- Planner 仍只加载 3 个只读工具；Phase 5 当时 Worker 为 8 工具面、955 estimated tokens（1,242 with safety）。当前已扩展到 10 个原生工具，最新基线见 README 的 C2 章节与 `integrations/toshell/contract/`。

验证：`go test ./integrations/toshell/contract ./integrations/toshell/policy ./integrations/toshell/sanitize` 和 `pnpm exec tsc --noEmit` 通过。Toshell 仍为独立 MIT sidecar，未复制或修改其源码。

## Phase 6：C2 安全收口

Phase 6 对 C2 接入做了发布前加固：

- 网络隔离：默认只允许 loopback sidecar；远程地址必须使用 HTTPS，并显式加入 `c2.allowed_hosts`。HTTP 客户端禁用代理继承，重定向必须留在原 host。
- 密钥管理：API Key 只接受 `env:NAME` 或 `file:PATH`；文件引用限制大小，Unix 下要求非组/其他用户可读；密钥不会返回浏览器、Agent、日志或操作参数。
- 双人审批：Danger 固定两阶段审批；令牌短 TTL、参数哈希、任务/session/binding 快照绑定，审批后一次性消费。
- 故障与注入防护：C2 输出经过控制字符清理、凭据脱敏、不可信内容边界包装和大小上限；危险操作禁止自动重试，操作幂等键防止重复投递。
- Token 回归：Phase 6 当时 Planner 只读面为 327 estimated tokens（426 safety），Worker 8 工具面为 955（1,242 safety）。当前工具面以最新契约快照为准。
- UI 边界：不嵌入 iframe；Toshell 高级控制台仅使用 `target=_blank` 新窗口链接，审批与证据绑定在 Ghoul 原生页面完成。
- 安全自检：`GET /api/c2/security` 检查密钥引用、host allowlist、TLS/loopback、审批 TTL、双阶段 Danger 和输出上限。

### 发布与回滚

1. 发布前备份 Ghoul PostgreSQL，并运行 `go test ./integrations/toshell/... ./config ./db`、`go build ./...`、`pnpm exec tsc --noEmit`。
2. 默认发布配置保持 `c2.enabled=false`、`c2.allow_confirm=false`、`c2.allow_danger=false`；需要 C2 时再逐项开启。
3. 回滚只需关闭 `c2.enabled` 停止新的 C2 操作；已提交的 Toshell 任务由 Toshell 继续执行，但 Ghoul 不再自动恢复。
4. 保留 `c2_operations`、`c2_operation_approvals` 和 `c2_evidence`，不要删除审计链；回滚前备份 Ghoul PostgreSQL，回滚不修改 Toshell 数据库。
