# Ghoul 项目历史

> 更新：2026-12-03
> 性质：已完成能力、迁移与收口记录，不指导新实现。
> 新计划见 `docs/NEXT_ITERATION_PLAN.md`；未实现设计见 `docs/plans/`。
> 本文中的批次编号和未开始事项保留记录时的历史口径。判断当前任务及状态时以统一计划为准。

## 1. 从 ARTEX 到 Ghoul

Ghoul 由 ARTEX 演进而来，现为独立仓库，保留 ARTEX 的任务、资产、探索图、Finding、报告和 LLM 配置模型，但不再跟随 ARTEX 发布节奏。更名覆盖运行时目录、发布标签、二进制和文档；旧 ARTEX 命名在迁移期继续兼容（环境变量、数据目录和镜像名）。

ARTEX 0.3.15 是纯源码基线。此后 Ghoul 的主要增量集中在：Toshell C2 接入、共享空间与运行时、宿主环境、Finding 证据闭环、原生部署与数据迁移。

## 2. 双图主链路

Ghoul 的核心是“资产图 + 探索图”的双图结构：

```text
任务目标与范围
  -> goals 目标拆解
  -> Planner 生成意图
  -> Worker 执行并回写探索图
  -> 资产图 / 探索图形成事实与血缘
  -> Finding、证据、流量、复测与归并
  -> DOCX 报告与任务归档
```

已落地的关键机制：

- 事件驱动 frontier：意图按状态流转，支持并发 Worker、空转检测和长任务运行；
- Planner 多轮共享 todolist，Worker 之间做过程级信息交换；
- 任务模板、范围校验、拦截审批、命令审批和出口探测；
- 任务归档、恢复、按任务隔离的工作目录和流量录制代理。

## 3. Finding 证据闭环

Finding 从“写一段结论”升级为可追溯的证据链：

- `report_finding` 支持流量引用、证据提示和漏洞组归并；
- 流量页与漏洞详情支持跨页多选、用途/说明、排序和解除绑定；
- 复测记录、漏洞归并、人工调整和自动归并（默认关闭、输入指纹幂等）；
- DOCX 报告聚合成员证据、截图、复测和资产，统一公文样式；
- 关键截图闭环：平台打开原功能页、操作原生控件、拦截改写参数后截图，记录页面标题、DOM 哈希、响应状态和路由改写清单；
- 证据分级：`impact` / `confirmed` / `partial` / `unknown`；原始 HTTP 证据与页面截图分开标注，人工上传不能冒充原始站点证据；
- 报告交付门：结项 Finding 必须能反查证据，缺失时显式标注。

相关行为说明见 `docs/architecture/traffic-evidence.md`。

## 4. Toshell C2 集成

**决策**：继续使用 Toshell，不原生重写 C2；不把 Toshell 38 个 MCP 工具全部暴露给 Agent。详见 `docs/decisions/0001-c2-toshell-sidecar.md`。

已完成（Phase 0～6）：

- 冻结 Toshell `v1.4.3`（commit `8bf4643`）REST 契约，sidecar 独立进程、独立数据库；
- Compose 自动启动 Toshell，首启生成 API Key、MCP Token、管理员密码和密钥修订号；
- MCP 只读白名单 13 个工具，Ghoul 侧再做同名过滤；`c2-mcp-readonly` Skill 按需解锁；
- 10 个原生 `c2_*` 工具：会话、侦察、文件、进程、截图、命令、隧道、监听器、载荷；
- Confirm/Danger 双阶段审批：令牌短 TTL、参数哈希、任务/session 快照绑定，数据库只存哈希；
- 输出脱敏、限流、幂等、危险操作禁止自动重试；
- C2 证据物化、Finding 关联、审批中心与操作详情页；
- 高级控制台只在新窗口打开，不使用 iframe；监听器高级配置、插件、AV-Ops 保留在 Toshell。

未采用：Toshell 全量源码内嵌（`docs/archive/c2-native-embed-plan.md`）。原因是双数据库、双 HTTP 服务、双升级逻辑的维护成本高于 sidecar 收益。

## 5. 共享空间、运行时与宿主环境

### 5.1 共享空间

- 跨任务复用审核发布的脚本、工具、语言库、Skill、模板和完整 CTF 报告；
- 发布时拒绝符号链接、限制 512 MiB、计算内容哈希，以不可变版本保存；
- 任务工作空间中的 `shared/` 是只读版本存储，发布/停用只走专用 API；
- 资产详情读取当前或历史版本的文件树，文本在线预览，二进制/超大文件只下载；
- 发布、启停、编辑写入 `shared_asset_events`，按资产保留最近 100 条；
- 来源任务和来源路径可追溯，源任务删除后资产仍可复用。

### 5.2 运行时

- 共享 Python 优先：`uv` 管理解释器、venv 和包；
- `mise` 管理 Java、Node.js、Go 等非 Python 工具链；
- 共享运行时缺失或损坏时允许回退系统运行时，并记录降级原因；
- 共享包安装失败时允许系统 Python 安装回退，但必须审计并提示易失性；
- Agent 工具面收敛为 `runtime_status`、`runtime_ensure`、`knowledge_search` 等少量入口。

详见 `docs/architecture/shared-runtime.md`；收尾验收项见统一计划 I7。

### 5.3 宿主环境

- 展示 Agent 实际执行命令的环境，统一工具体检、白名单安装、安装代理和任务日志；
- Docker 部署下指 Agent 容器，不是物理宿主机；
- 原生部署提供 Linux `ghoul-hostd`，负责安装任务、代理和运行时探测。

能力说明见 `docs/architecture/host-env-shared-space.md`。

## 6. 数据迁移与原生部署

2026-12-03 完成 ARTEX → Ghoul 迁移，采用“Ghoul 原生 + PostgreSQL 容器 + Toshell 原生”形态：

| 项目 | 结果 |
| --- | --- |
| 数据库 | 53 表 → 83 表（新增 30、删除 0），核心表行数与源库逐项相等 |
| 文件面 | 64,638 个文件 / 7.0 GB 迁入，排除 335 个 `__pycache__` / `core.*` |
| 流量 | 16,514 条交换索引完整迁移 |
| 端口 | Ghoul `127.0.0.1:9787/9788`；Toshell `18081/18082/18090/18091`，全部回环 |
| 停机窗口 | 实际迁移约 15 分钟（dump 20 s、恢复 23 s、文件约 72 s） |
| 验收 | C2 `healthy`；MCP 38 工具注册、13 个只读放行；tasks/findings/conversations 无增减 |

配套脚本在 `deploy/native/`（`migrate-artex.sh`、`install-toshell.sh`、`start-ghoul.sh`、`start-toshell.sh`）。完整设计、统计方法和回滚步骤见 `docs/migration/artex-data-migration.md`；面向用户的迁移步骤见 `docs/migration/artex-manual-migration.md`。

## 7. 已归档与已移交

| 内容 | 处置 |
| --- | --- |
| Toshell 全量内嵌方案 | 归档，被 sidecar 决策取代 |
| C2 Phase 0～6 开发备忘 | 归档，结论已并入本文第 4 节 |
| Ghoul × Toshell 合并执行计划 | 归档，已完成 |
| LD 五能力（场景/首意图/触发/拓扑/审核） | 未开始，详细设计移交 `docs/plans/artex-ld-workflow.md`，纳入统一计划 I2/I3 |
| WebShell 管理 | 未开始，详细设计移交 `docs/plans/webshell-management.md`，纳入统一计划 I4/I6/I7 |
| 同类 Agent 对比建议 | 未实现部分纳入统一计划 I1/I5/I7，依据保留在 `docs/architecture/agent-comparison.md` |

## 8. 经验与约束

1. **不重写成熟子系统**：C2 用 Toshell，WebShell 不做 GUI 复刻，避免数月重写和高安全风险。
2. **sidecar 优于内嵌**：独立进程、独立数据库、独立升级，比把两套生命周期塞进一个二进制更可控。
3. **证据优先于结论**：没有证据、流量或复测的 Finding 不进入报告主结论。
4. **默认关闭**：C2 写操作、Danger 工具、隧道、自动归并、新流程能力默认关闭，故障时可回到原行为。
5. **单一事实源**：C2 状态归 Toshell，任务/Finding/证据归 Ghoul；拓扑和 WebShell 只引用，不复制。
6. **文档必须收敛**：分散计划会导致重复建设和状态失真；计划、设计、历史三层分离，单一入口。

## 9. 文档收敛与本地 Bench

2026-12-04 完成一次文档与评测入口收敛：

- 根目录只保留 `README.md` / `CHANGELOG.md`；`docs/` 按 `architecture/`、`plans/`、`decisions/`、`research/`、`migration/`、`archive/` 分层，`docs/README.md` 是唯一索引。
- 新增 `docs/NEXT_ITERATION_PLAN.md`（I0～I7 统一迭代计划）与本文；原分散计划保留为专题设计，并标注所属批次。
- 文档纳入 Git 跟踪；迁移文档中的内网地址与本机路径做脱敏。
- 新增 `bench/` L1 本地评测骨架：原生 Ghoul 二进制 + 独立 PostgreSQL/靶场、3 个 Web fixture、机器可判定 oracle 与 runner；真实 LLM 复用现有 provider 配置，本期不做静态 PCAP。
- 删除无法复跑的根目录 `docker-compose.bench.yml`（TSec harness）；旧实现保留在 git 历史。
