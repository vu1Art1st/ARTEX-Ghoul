# Sophon 能力吸收计划（原生实现 · 范围收敛 V2）

> 状态：**V2 草稿，待批准**（2026-12-21 17:00 按用户新口径更新；第一阶段只读侦察产物，未改业务代码）
> 口径：**不做函数级/包级移植，改为原生实现**；在合规前提下参考源项目行为、接口与测试规格，不复制源码、注释、文案、脚本、数据与品牌素材。
> 范围：只做点名四块（MCP 与本地工具 / WebShell 与隧道 / Tool Catalog / Agent 工具注册表），并接入 Ghoul 既有共享空间、宿主空间、webshell、suo5 代理；**B8–B17 本轮不纳入**。
> 原 Q1/Q2 更新：原 Q1（Sophon 授权）不再是阻断——本轮原生实现、不复制 Sophon 源码，不以 i11us0ry 对 Sophon 的授权为前置（第三方资产/品牌素材仍按第 1.3 节处理）；原 Q2 按指示**引入 gsl5.jar**，需满足第 1.3 节合规前置（vendor 或部署时提供双路径），详见第 7 节 Q1。
> 工作基线：本仓库 `codex/ghoul-toshell-integration` @ `561fdc322f9dbfc5ececb7b82fffd7d3b8bce422`（2026-12-21 16:35:45）。侦察期间并行会话先后提交 `4c27955`、`b898482`、`561fdc3`（Pojun/ARTEX-Pro/BaaRai B3、B4/B5 功能开关/preview/vision/rewrite、smoke 证据）；**本文件 V2 更新期间（约 17:04–17:12）并行会话又产生一批未提交改动**（`agent/antipoll.go`、`agent/budget.go`、`agent/data_envelope.go`、`egress/`、`db/schema.sql`、`server/engine.go`、`cmd/ghoul-maint/` 等，非本计划产物）。本计划未改动、未 revert 这些提交/改动；第二阶段开工前重新核对工作区。
> 侦察笔记：`.reference/tmp/sophon-{t1-tools-mcp,t2-webshell-tunnel,t3-agent-core,t4-platform-ui,t5-provenance-baseline}.md`（被 ignore；第四阶段归档时随 `.reference/Sophon` 一并处理）。

## 0. 结论与范围

1. **原生实现**：四块能力全部用 Ghoul 现有技术栈（Go + norma `CoreTool` + `net/http` + Postgres + Next.js）原生实现；Godzilla 官方桥采用“引入 gsl5.jar + 自写 Java helper + Go driver”；不复制 Sophon 源码/注释/文案/YAML 描述/脚本/前端素材。其行为、参数、错误阶段、产物布局与测试用例只作为规格参考（测试全部自写）。
2. **范围收敛**：本轮 = B0 + B1–B7（第 5 节）。**B8–B17 及 README/CHANGELOG 其余能力全部不纳入**（第 2.6 节逐项列明），后续如需再单独立项。
3. **接入 Ghoul 既有能力**：不另起体系——MCP 走既有 `mcp_servers`/`mcphttp`/`norma/mcp`；本地工具走既有 `tools` 表 + `hostTools()` + `toolguard`；安装走既有 `host_install_jobs`/`ghoul-hostd`；共享走既有 `shared` 服务；WebShell 走既有 `session.Session`/`sessions` 注册表；隧道走既有 `tunnel/` + `taskproxy`；PATH 走既有 `RuntimeEnv`/`BashEnv`；产物走既有 `RecordArtifact`。详见第 2.5 节。
4. **默认关闭**：延续“危险/写操作默认关闭、关闭态=当前版本行为”：YAML 工具、Catalog 安装/源码构建/Agent 安装、Agent 注册表/动态 PATH、Godzilla/Payload Factory 默认 OFF；suo5 既有隧道默认行为不变。如需开箱即用，请在 Q2 指出哪些默认改 ON。
5. **合规**：Sophon 无 LICENSE（all rights reserved）→ 仅作行为参考；gsl5.jar 按第 1.3 节合规前置（确认可再分发才 vendor，否则不提交二进制、由部署方提供）；suo5 模板从 MIT 上游取；catalog/YAML 事实数据逐条复核；finger.yaml、skills、mcp-servers、Sophon logo/文案不碰。
6. **交付顺序**：B0 → B1 → B2 → B3 → B4 → B5 → B6 → B7；每批独立编译/测试/回滚，更新 `CHANGELOG.md` 与本台账；不自动 git commit。

### 0.1 做 / 不做总览

| 类别 | 能力 | 本轮 | 批次 |
| --- | --- | --- | --- |
| 做 | MCP 服务管理增强（运行时状态/连接测试/按工具启停/可选并发与结果透传） | 是 | B1 |
| 做 | YAML 本地工具运行时（加载/参数映射/执行/自检/定义/绑定） | 是 | B2 |
| 做 | 动态 PATH（注入 Bash/子进程，不写 .bashrc）+ 宿主/共享可见 | 是 | B2/B4 |
| 做 | Agent 自主补齐工具（tool_probe/catalog ensure/register/run/env_add_path/unregister） | 是 | B3/B4 |
| 做 | Tool Catalog（钉版安装/校验/源码构建/版本管理/API/UI/Agent 工具） | 是 | B3 |
| 做 | Agent 工具注册表（session/project/global + env）与共享空间/宿主空间/webshell/suo5 代理集成 | 是 | B4 |
| 做 | suo5 SOCKS5 隧道管理增强（模板/自适应等待/CLI 参数/清单/registry 解析/代理门控） | 是 | B5 |
| 做 | Godzilla 官方协议桥（gsl5.jar + 自写 Java helper + Go driver + session 接入） | 是 | B6 |
| 做 | Payload Factory（Godzilla/suo5 交付物 + artifacts/webshell 集成） | 是 | B7 |
| 不做（延后） | B8–B17：角色 YAML、Fast/协调、Mission、资产 triage/评分/截图、指纹、情报、报告 PDF、漏洞治理、通用审计/清理、任务记忆 | 否 | 第 2.6 节 |
| 不做 | RBAC、智子分身、Campaign/Deep Path、知识库、92 skills、i18n、config YAML、部署重写、GodzillaProbe/simplified、Python suo5_manager | 否 | 第 2.6 节 |

## 1. 来源、基线与合规

### 1.1 来源与仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源仓库 | `https://github.com/i11us0ry/Sophon` |
| 目标 commit | `c745f88e2660ac64a3251728cbd6cbc719785a6d`（`2026-12-14 12:59:21 +0800`，`优化Agent调度、优化资产管理`，作者 i11us0ry） |
| 默认分支/历史 | `main`；24 commits、0 tags；首提交 `27f0085 v1.0`（2026-11-11，700 文件/211,455 行）；GitHub API `fork=false`、`parent=null`、`license=null`（无共享历史/无 merge-base） |
| 许可 | **无项目级 LICENSE**；README 明确“保留所有权利，除版权所有者书面授权外”；第三方遵循各自许可（详见 1.3） |
| 规模/文档 | 1033 tracked files；Go 595 文件/207,851 行；前端 68,737 行（Vue）；仅 `README.md`（784 行，含核心能力/更新记录）；无 `docs/`、无 `CHANGELOG.md`、无 `README-FORK` |
| 技术栈 | Go 1.25 / Gin / eino / SQLite / Vue 3.5 / MCP go-sdk；Python/Java 脚本；Chromium（PDF） |
| 本仓库基线 | 模块 `github.com/Autumn-27/artex`；Go 1.26.3；Postgres/pgx + 本地 `replace ./norma` v0.4.14；Next.js；HEAD `561fdc3`（2026-12-21 16:35:45）；1759 tracked files、1178 Go 文件/269,299 行、509 个测试文件；V2 更新时并行会话另有未提交改动（见第 9 节） |
| 侦察产物 | `.reference/Sophon` 只读 clone；T1–T5 笔记在 `.reference/tmp/sophon-*.md`；唯一新增跟踪候选文件为本计划 `docs/plans/sophon-absorption.md` |

### 1.2 原生实现边界（不复制）

- **不复制**：Sophon 的 Go/Java/Python/TS 源码、注释、README/YAML 中文描述与示例、工具脚本、前端 Vue/i18n/CSS/logo、测试文件与 fixture。其无 LICENSE，不能作为代码/文案/数据来源。
- **参考范围**：能力清单、CLI 参数/选项语义、YAML 工具字段模型、Catalog manifest 字段模型、Godzilla 阶段错误分类、Payload Factory 产物布局与 metadata 字段、suo5 等待公式与 CLI 旗标、测试覆盖点（如“auto 失败不降级”“路径穿越拒绝”等行为断言）——均用我们自己的实现与测试表达。
- **文件头注释格式**（非复制声明）：`// Native implementation for Ghoul. Behavior reference: i11us0ry/Sophon@c745f88 <area> (no source copied). Third-party: <asset@version/license>.` 不写 `Ported from` 以免误导为代码移植。
- **代码级渊源已知项**：Sophon `intercept_seed.go` 的 20 条规则与 Ghoul `db/db.go`/AGPL ARTEX 家族逐字相同（T5 核实），Ghoul 已有 → Skip；不从 Sophon 引入任何规则/数据。

| 维度 | Sophon | Ghoul 原生适配 |
| --- | --- | --- |
| HTTP/路由 | Gin `protected.*` | `net/http ServeMux` + 既有 `requireAuth`/handler 模式 |
| Agent 工具 | eino `tool.BaseTool`（jsonTool） | norma `actool.CoreTool` + `hostTools()`/`tools` 表/`ToolResolve` |
| MCP | MCP go-sdk client + stdio `sophon-tool-runner` | 既有 `mcphttp`/`norma/mcp` client；YAML 工具直接做 `CoreTool`，**不新增 go-sdk、不起独立 MCP 进程** |
| 数据库 | SQLite（内联 DDL/`?` 占位） | Postgres/pgx；只追加 `db/schema.sql`；`$n`/BIGSERIAL/JSONB/TIMESTAMPTZ |
| Agent 框架 | eino+ADK，`agent.Service` | Ghoul `agent/`（planner/worker/mainagent/ChatAgent）+ norma harness；不搬运行循环 |
| 前端 | Vue 3.5/Vite/Pinia/i18n 1955×2 | Next.js/React；只加组件/API 类型，不整页重写、不抄文案/CSS/logo |
| 外部脚本 | Python（payload_factory/godzilla_client/suo5_manager）+ Java bridge | 原生 Go 实现；仅 Godzilla 保留自写 Java helper + gsl5.jar；不再依赖 Python 运行时 |
| 数据模型 | users/projects/mission/… | 不建 `users`/`projects`；作用域映射 `session→conversation/task`、`project→task`、`global→平台全局`（单管理员） |
| 配置/开关 | `SOPHON_*` + `config.yml` 写入 | `GHOUL_*` 优先、`ARTEX_*` 回退（`internal/envcompat`）；env 优先 + DB `settings` 回退（沿用并行会话刚落的 `server/feature_flags.go`/`agent/feature_flags.go` 模式）；不引入 `config.yml` |

### 1.3 合规与第三方资产（本轮重点）

| 资产 | 现状/证据 | 本轮处理 |
| --- | --- | --- |
| Sophon 项目代码/文案/数据 | 无 LICENSE；README 保留所有权利；`intercept_seed.go` 含 AGPL 来源规则 | **不复制**；仅行为参考；所有新文件、测试、YAML 描述、前端文案、报告模板自写。Q1 不再阻断。 |
| `customTools/vendor/godzilla/gsl5.jar` | 81,574,251 字节，sha256 `d7f47595…e354e00e`，`Main-Class: core.Gsl5Main`；无 SOURCE/LICENSE；strings 指向 `Xaaaa-bip/GodzillaSuper` releases（未验证具体 release；公开 release 80.3MB 与本 JAR 81.6MB 不同）；Godzilla 上游 `BeichenDream/Godzilla` 无 license；本仓库 `docs/research/webshell-survey.md` 既有结论为不得复制/打包无许可 GodzillaSuper 二进制 | **Q2 已定：引入 gsl5.jar**。合规双路径：**(A) 可再分发（取得作者书面授权/明确许可）** → vendor 到 `packaging/godzilla/gsl5.jar`（并安装到 `data/tools/godzilla/`），附 `SOURCE.md`（来源/版本/release/commit/日期/sha256）+ `LICENSE`（JAR 内 `LICENSE-2.0.txt` 及 Godzilla 声明）+ 根 README/CHANGELOG 声明；`ghoul doctor` 校验 sha256。**(B) 暂无可再分发依据** → 仓库不提交二进制，`GHOUL_GODZILLA_JAR` 或安装脚本从固定来源获取并校验 sha256；桥接代码相同。**未补齐合规证据前不把 JAR 提交进 git**（可先完成桥接代码/测试）。JAR 81.6MB 会显著增大仓库，建议评估 Git LFS 或部署包携带。 |
| `customTools/vendor/suo5/*` | 与 `zema1/suo5 v2.2.0 @ 6904c18e276c2dc36250838d68135a5893c4f66b` 逐字节一致，MIT，含 LICENSE/SOURCE.md | **从上游重新取** 4 模板（jsp/php/aspx/js）+ LICENSE + SOURCE.md + sha256；放 `packaging/suo5-payloads/`，安装到 `data/tools/suo5-payloads/`；不谓 Sophon 复制。 |
| YAML 工具定义 / catalog manifests | Sophon 无项目许可；其文档/描述不复制 | 自写定义与简短描述；URL/sha256/version/license 当事实数据，逐条向上游 release 核对；不照搬 Sophon 中文文案/示例；首批只收审核过的工具。 |
| `finger.yaml`（16,216 行）/ `skills/` 92 目录 / `mcp-servers/` / `report_sophon_logo.png` / 报告与 UI 文案 | 来源/许可未核实或明显 Sophon 品牌；`ai-mobile-reverse-skills` 与 MIT 上游 34 文件一致但漏附 LICENSE | **不移植、不引用、不随包分发**；本轮不涉及指纹/技能/报告/UI 重绘。 |
| `exec`/`execute-python-script`/`install-python-package` YAML、`GodzillaProbe.java`、Python `simplified`、`suo5_manager.py` detached 模式 | 与 Ghoul 既有能力重复、死代码或安全模型更弱 | 不实现；见第 2.6 节。 |
| 出处/许可纪律 | 本仓库 AGPL-3.0；MIT/Apache 第三方需保留声明 | 新增代码按 AGPL；第三方 JAR/LICENSE/模板保留原许可与来源；不删既有版权头；CHANGELOG/台账记录依赖与许可。 |

### 1.4 依赖/工具链差异与新增前置

- **默认不新增 Go module**：YAML 用已有 `gopkg.in/yaml.v3`；DB 用 pgx；工具执行用 `internal/toolguard`；MCP 用 `mcphttp`/`norma/mcp`；不引 gin/eino/go-sqlite3/go-sdk/httpx。
- **新增运行前置**：Godzilla 桥/Payload Factory 的 Godzilla 家族需要 `java` + `javac`（JDK）；`ghoul doctor` 预检，缺失时工具返回可读错误；Docker/install 按 Q1 决定是否加 JDK（`Dockerfile`/`install.sh`/`server/tunnel.go` 当前无 Java 依赖）。suo5 模板与 Payload Factory 的 suo5 家族不需要 Java/Python。
- **复用既有**：`internal/envcompat`；`internal/testdb`；`internal/toolguard`；`internal/toolproc`? 不新增；`server/feature_flags.go`/`agent/feature_flags.go`；`hosttools`；`host_install_jobs`/`ghoul-hostd`；`shared`；`session`/`tunnel`/`taskproxy`；`server/artifacts.go`；`tools/manifest.go`；`cmd/ghoul/doctor.go`；`web/src/lib/{api,types}.ts`。
- **测试前置**：隔离测试库（`GHOUL_TEST_PG_DSN`，库名 `ghoul_test_*`/`ghoul_ci_*`，`internal/testdb` 校验）；Java/JDK 与 gsl5.jar 用于 Godzilla 集成用例（缺失则明确 skip）；前端 `pnpm exec tsc --noEmit` + `pnpm build:static`。

### 1.5 已核验 / 未验证

- **已核验**：clone/commit/日期/分支/许可/fork；README 能力与更新记录；源关键文件与函数；Ghoul 现有 MCP/工具/共享/宿主/session/tunnel/taskproxy/artifacts 接口；gsl5.jar 大小/sha256/strings；suo5 上游逐字节一致；`docs/research/webshell-survey.md` 既有结论；并行会话新提交后的 HEAD/工作区。
- **未验证（不在本阶段运行 build/test）**：gsl5.jar 的精确来源 release、内部类 API 与运行行为、再分发许可/授权；宿主 JDK 可用性；数据库测试库可用性；`actool.ToolContext`/run ctx 中 `RunInfo` 的传递细节（`RunInfo` 已有 TaskID/SessionID；工具调用是否稳定携带需 B4 首步核对）；`enrich` 是否死代码（与本轮无直接关系，仅记录）；所有实现均未开始。
- **推断**：gsl5.jar 来自 GodzillaSuper releases 由 strings 推断（未验证）；Java bridge 需运行时 `javac` 编译（参考源做法，属设计选择，需 Q1 确认）。

## 2. 能力清单与落点（仅四块）

> 判定：**Native** = 原生实现（行为参考，不复制）；**Enhance** = 在 Ghoul 既有实现上增量增强；**Reuse** = 直接复用；**Out** = 本轮不做。
> 每行“参考行为”只列源落点用于说明规格；实现与测试全部自写。验收为第二阶段拟定，第一阶段未运行。

### 2.1 MCP 与本地工具（MCP 服务 / YAML 工具 / 动态 PATH / Agent 自主补齐）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| M1 | 外部 MCP 服务 CRUD（stdio/http/sse）、args/env/url/enabled、tool_allowlist、`env:/file:` 引用、按 agent 可见性、skill 门控、deferred、工具缓存 | `handler/mcp.go:56-166`、`mcpclient/*`、`database/mcp_server.go`、`agent/mcp_discovery_tools.go` | **已有**（`mcp_servers`/`mcp_tools_cache`/`agent_visibility`/`mcphttp`/`norma/mcp`/`mcpdiscover.go`/`assembly.go`/MCP 页） | **Reuse**；不移植源发现层（Ghoul norma deferred 已替代）；只补 M2/M3 | 现状 | — | 既有行为 | 既有 MCP 用例回归全绿；不新增第二套发现层/命名 |
| M2 | MCP 运行时状态（status/last_error/tool_count）与连接测试 `POST /api/mcp/{id}/test` | `handler/mcp.go:168-204`、`mcpclient/manager.go:84-139,186-202,223-254`、`database/mcp_server.go` | **缺**（无状态列/测试端点；refresh 失败不落状态） | **Enhance**：`mcp_servers` 追加状态列；复用 `connectMCP` 做测试（10–20s 超时），结果回写；UI 状态徽标/测试按钮 | `db/schema.sql`（`ADD COLUMN IF NOT EXISTS`）；`server/mcpdiscover.go` `testMCPConnection`；`server/server_mgmt.go`；`server/server.go` 路由；`web/.../system/mcp/page.tsx` | B1 | 无新总开关；只读/显式测试；不改保存/刷新语义 | `go build/vet ./db ./server ./agent`；隔离库 `db/server` MCP 用例（`ghoul_test_sophon_b1_*`）；mock MCP 测试成功/失败落状态；旧库幂等；`web tsc`/`build:static` |
| M3 | 按 MCP 工具启停（`mcp_tool_settings`） | `database/mcp_tool.go`、`handler/mcp.go:226-348` | **部分**：仅 server 级 `tool_allowlist`/`agent_visibility`；`mcp_tools_cache.schema` 未写；无全局按工具开关 | **Enhance**：追加 `mcp_tool_settings` 表；发现/装配时过滤；`GET/PUT /api/mcp/tools`；UI 工具行开关；**不做** capability 标签（Ghoul 无对应策略，默认 `destructive` 会误伤） | `db/schema.sql`；`db/config.go` 或新 `db/mcp_tool.go`；`server/mcpdiscover.go`/`assembly.go`；`server/server.go`；`web/.../system/mcp/page.tsx` tools tab | B1 | 未设置=启用（保持现状）；禁用工具不进 Agent 工具列表 | 设置 `enabled=false` 后 `connectMCP`/`AugmentTools` 不返回该工具；未设置时工具列表逐字节不变；API 校验 1–500 项/名称存在；隔离库；`web tsc --noEmit` |
| M4 | 可选：MCP 并发限制（默认 0=不限）、`structuredContent` 透传、只读工具清单 API | `mcpclient/manager.go:302-358`、`mcpclient/client.go:320-347`、`agent/tool_inventory.go` | 缺并发/structuredContent/统一 inventory（`mcp_tools_cache.schema` 未写） | **可选 Enhance**：并发默认 0=不限；structuredContent 仅在有字段时追加（不复制源 `sophon_structured_content` 标记/HMAC）；inventory 只读聚合（可选） | `server/assembly.go`/`mcphttp`；`server/mcp_inventory.go`（可选） | B1（可选） | 默认无变化 | 单测并发上限/结果不丢且超长仍截断/无字段时逐字节一致；关闭态不变 |
| Y1 | YAML 工具定义加载：`name/command/args/enabled/short_description/description/parameters`（`flag/positional/format/options/default/template`）、`environment`、`timeout_seconds`、`requires_binaries/requires_python/requires_capabilities`、`allowed_exit_codes`；生成 JSON Schema | `toolrunner/loader.go:14-200`、`tools/README.md`、`tools/*.yaml`（24）、`customTools/definitions`（3） | **缺**（现有自定义工具为 DB `tools.exec` 的 `{param}` 模板） | **Native**：新包 `localtools/`（`Definition`/`Parameter`/`LoadDir`/`InputSchema`/`Summary`）；只认 `.yaml`（与源代码一致；不跟 README 的 `.yml`）；定义目录 `GHOUL_TOOLS_DIR`（默认空=不加载）；非法 env/超长 timeout 归一化/跳过缺 name/command 项 | `localtools/loader.go` 等；`tools/definitions/` | B2 | `GHOUL_YAML_TOOLS=off`；`GHOUL_TOOLS_DIR` 空；启用 `on` 或 `reviewed` | `go test ./localtools`（解析/排序/跳过/非法 env/timeout 上限/空定义）；关闭态工具列表不变 |
| Y2 | 参数→argv 映射（flag/positional/combined/template/options/default/bool/additional_args/scan_type） | `toolrunner/executor.go:531-800`、`tools/nmap.yaml` | **缺**（`customtool.renderTemplate` 仅 `{param}` 字符串替换） | **Native**：`localtools/args.go` `BuildArgs` 直接产 argv、**不经 shell**；模板仅用于审批展示；`additional_args` 仅白名单工具开放；`scan_type` 仅 nmap 语义；选项枚举/默认/布尔 false 省略 | `localtools/args.go` | B2 | 随总开关 | 表驱动单测：flag/位置/合并/template/枚举/default/`false` 不出现/引号解析/scan_type；含空格/引号/`$(...)` 参数不被 shell 解释 |
| Y3 | YAML 工具执行：workspace 约束、env、超时、输出上限、进程组、allowed_exit_codes、grep/rg 无匹配 | `toolrunner/executor.go:45-235,337-410`、`process_budget_linux.go`、`cmd/tool-runner/main.go:92-180` | 有 `internal/toolguard`；**缺** YAML 执行器/参数引擎/定义 | **Native + Reuse**：执行走 `internal/toolguard`（超时/内存/PID/输出上限/进程组）；补齐 `timeout_seconds`（收紧上限）、`environment` 白名单、`allowed_exit_codes`、`/tmp`→workspace（仅声明时）、grep/rg 无匹配不判错（可选）；不复制 procwrap/process_budget | `localtools/exec.go`；`internal/toolguard` | B2 | 随总开关；不纳入 `exec`/`execute-python-script`/`install-python-package`（与 Bash/script/runtime_ensure 重复且绕 guard） | 超时/截断/env 白名单/工作目录越界拒绝/退出码/无匹配单测；`go vet ./localtools` |
| Y4 | YAML 工具暴露与绑定（不起独立 MCP 进程） | `cmd/tool-runner/main.go`、`app.go:639-720`、`tools/README.md` | Ghoul 直接消费 norma `CoreTool`；无 go-sdk | **Native 设计**：每个 YAML 定义生成 `CoreTool`；经 `tools` 表 `kind=yaml` seed 行 + `hostTools()` 注入（获得按 agent 绑定/描述覆盖/启停/deferred）；`ToolResolve` 对无行工具放行的语义不改，因此必须 seed + 绑定；不新增 go-sdk/子进程/端口；外部 MCP 如需暴露 YAML 工具，后续扩展既有 `/mcp` 服务（本轮不做） | `server/orchestration.go` `hostTools`；`server/assembly.go`；`db/schema.sql`（`tools.kind` 无 CHECK，无需改列）；`tools` seed（key 与内置/自定义工具冲突时默认拒绝并报错，不做静默覆盖） | B2 | 默认 off；启用后默认仅绑定 agent 可见 | 关闭态 `hostTools`/工具集不变；开启后仅绑定 agent 可见；无新进程/端口；装配单测 |
| Y5 | YAML 工具自检（命令存在/`requires_binaries`/`requires_python`/`requires_capabilities`/脚本路径） | `toolcatalog/inventory.go:49-249`、`handler/mcp_doctor.go:290-575` | **缺**（有 `tools/manifest`、`runtime_doctor`、`ghoul doctor`） | **Native**：`localtools/doctor.go` + 扩展 `cmd/ghoul/doctor.go` + `/api/hostenv/status`；capability 用 `CapEff` 粗检或跳过；只告警不阻断启动 | `localtools/doctor.go`；`cmd/ghoul/doctor.go`；`server/shared_api.go` | B2 | 只读 | 缺 binary/python 返回 pending；doctor 输出；不阻断启动 |
| Y6 | YAML 定义内容（首批审核子集） | `tools/*.yaml`（24）+ `customTools/definitions`（3） | 无 YAML 定义；部分工具由 hosttools 安装 | **Native 重写**：自写简短描述/示例，不抄 Sophon 文案；URL/sha256/version/license 逐条向上游核对；首批建议见 B2（如 `nmap/httpx/nuclei/naabu/katana/sqlmap/ffuf/dirsearch/wafw00f/jadx` 等只读/常用）；Godzilla/Payload Factory/suo5 归 B5–B7；`customTools` 脚本（bypass-403/dnslog/host-collision）本轮不移植（不在点名四块，provenance 未审） | `tools/definitions/*.yaml` | B2 | 仅 `reviewed` 白名单；默认 off | YAML 解析/自检；逐条来源/哈希/许可记录；不复制源文案检查 |
| P1 | 动态 PATH（session/project/global 目录注入 Bash 与工具子进程；不写 `.bashrc`/profile/容器环境） | `agent/tool_provisioning.go:307-364`、`toolrunner/executor.go:365-384`、`service.go:3236` | **缺**；`RuntimeEnv` PATH 只有 venv/uv/mise+系统；`data/tools`/注册目录不在 PATH；`shell` kind 仅追加 Bash 描述 | **Native + Enhance**：新增 `agent.ToolPathProvider`（仿 `ToolAugment`/`ToolResolve` 全局钩子）；`RuntimeEnvWithToolPaths` + 4 个 `BashEnv` 调用点 + `tool_run`/YAML/`customtool` 子进程 env；顺序 `session→project→global→catalog/tools 目录`；仅存在目录；拒绝 `..`；不写 shell rc | `agent/runtime.go`；`agent/{worker,planner,mainagent,chat}.go`；`server/assembly.go`；`agent/assembly.go` 钩子 | B2 基础钩子；B4 接注册表/目录 | `GHOUL_AGENT_TOOL_REGISTRY=off` 时 PATH 逐字节不变 | 无路径时 `RuntimeEnv` 输出逐字节一致；顺序/去重/目录存在/拒绝 `..`；隔离库；`go vet ./agent ./server` |
| P2 | 统一工具结果协议、toolerror/tool_outcome、轮次缓存、tolerantTool | `agent/tool_result.go`、`tool_turn_cache.go`、`internal/toolerror` | 缺；Ghoul 用 norma harness/`guardPanic`/`tool_usage`/`xlog` | **Out/Skip**：不在点名四块；会改变 transcript/结果语义；以自写测试/既有日志为准 | — | — | — | — |

### 2.2 WebShell 与隧道（Godzilla 官方协议桥 / Payload Factory / suo5 SOCKS5 隧道管理）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| W1 | Godzilla 官方协议桥：gsl5.jar 官方 Payload/Cryption；`operation ∈ list/help/test`；阶段错误 + key 指纹 + `auto/official` 不降级；URL/headers/TLS/超时校验 | `tools/GodzillaBridge.java:25-292`、`godzilla_client.py:414-666`、`godzilla.yaml`、`customTools/vendor/godzilla/gsl5.jar` | **无** Godzilla 协议；`session` 仅一句话/加密马；既有调研要求不复制无许可 GodzillaSuper；但 Ghoul 有 session/tunnel 框架 | **Native**：Go driver 调用**自写 Java helper**（反射 gsl5.jar，不抄源）；jar 引入按 1.3 合规双路径；`list` 从 jar 动态列 payload/cryptor，`help` 含参数说明，`test` 做官方协议验证；phase ∈ `configure/cryptor_init/cryptor_check/payload_init/payload_test/basics_info/alive`；`key_fingerprint=sha256(secretKeyX)[:16]`（仅审计/脱敏，不回显 key）；`auto/official` 失败不降级 simplified（**不做 simplified**）；TLS 默认校验（反源默认 false，允许显式配置/审批）；URL 仅 http/https、headers 禁 CRLF、超时 0.5–120s；Java helper 运行时 `javac -cp gsl5.jar` 编译并缓存（可按 jar sha256/mtime 失效），仅固定 classpath，不接受用户路径 | 新 `godzilla/`（或 `internal/webshell/godzilla/`）：`jar.go`（解析/校验/doctor）、`bridge.go`（javac/java 缓存/调用）、`catalog.go`、`probe.go`、`errors.go`；`server/webshell_godzilla.go`；`packaging/godzilla/`；`cmd/ghoul/doctor.go`；`Dockerfile`/`install.sh`（JDK，按 Q1） | B6 | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_GODZILLA=off`（`on` 显式）；`GHOUL_GODZILLA_JAR` 空（或 vendor 后默认路径）；`GHOUL_GODZILLA_TLS_VERIFY=true`；无 jar/JDK 时返回明确错误不崩溃 | 无 jar/JDK 时用注入 seam 跑单测；有 jar/JDK 时测 `list/help` 与阶段错误（本地 httptest 假端点，不连真实目标）；URL/headers/CRLF/TLS/超时/不降级/key 指纹稳定且不含明文；隔离库；`go vet`；冒烟（有 jar 时 doctor/help；无 jar 时提示） |
| W2 | Godzilla 接入 Ghoul 立足点会话（复用 `session_exec/read/write/recon`、`tunnel_deploy`、`tunnel_teardown`、taskproxy） | 源为独立 MCP 工具；Ghoul `session.Session` 抽象 + `sessions` 表 + 会话工具 | 缺 | **Native + Enhance**：实现 `session.Session` 的 Godzilla 驱动（`Test/Exec/ReadFile/WriteFile/Close`）；`sessions` 新 kind（如 `godzilla_php/jsp/aspx`，或 `kind=godzilla`+`lang`，以现有表为准新增分支）；`SessionStore` AES-GCM 加密存 secret（不返回 Agent）；`initSessions` 恢复；`register_session` 增加 `driver=godzilla` 参数（url/password/secret_key/payload/cryptor/language/encoding/headers/timeout/TLS）或新增 `register_godzilla_session`；启动陈旧探活复用 `startupProbeStale`；既有 `session_*` 与 `tunnel_deploy(adapter=suo5)` 对 Godzilla 会话直接可用；`generate_webshell` 原样保留 | `session/godzilla*.go`；`db/sessions.go` kind 分支；`server/session.go` `initSessions`/`registerSessionTool`/`sessionTools`；`server/tunnel.go` 无需改（经 `sessReg`） | B6 | 关闭时既有 session 工具/恢复逐字节不变；`GHOUL_WEBSHELL_GODZILLA=off` 时不注册 Godzilla 驱动/工具 | 单测（httptest/注入 driver）：注册→`session_exec/read/write`→`tunnel_deploy(suo5)` 用 fake 走通；重启恢复/陈旧探活；secret 加密且不回显；URL 校验；既有 session 测试全绿；隔离库 |
| W3 | Payload Factory 交付物：Godzilla WebShell + suo5 服务端脚本 + `client-config/verify/start_tunnel/request.http/metadata/report` | `payload_factory.py:29-646`、`payload_factory.yaml` | **无**；Ghoul 有 `generate_webshell`（自研加密马，内联返回 content+key）与 `RecordArtifact` | **Native**：新 `payloadfactory/` 包 + `server/webshell_payload.go`（工具 `payload_factory`）。Godzilla 家族调自写 Java helper（gsl5.jar）；suo5 家族复制 MIT 模板；支持矩阵：Godzilla java jsp/jspx、csharp aspx/ashx、php、asp；suo5 java jsp、csharp aspx、php、javascript js。产物：Shell 文件、`client-config.json`、`verify.py` 等价验证脚本（或 Go/CLI 说明）、`start_tunnel.py` 等价启动脚本、`request.http` 参数化模板、`metadata.json`（来源/版本/commit/jar sha256/shell sha256/bytes/时间）、`report.md`（明确未验证、不伪造证据）；`artifact_id`=UTC 时间戳+随机；目录 0700/文件 0600；写 task workspace 并可按需 `RecordArtifact`（≤20MB/文件）；`request.http` 不使用“假上传包”占位。**安全偏差**：不把明文 password/secret_key 返回 Agent/日志（存服务端/0600 artifact 或 session secret；返回 path/id/掩码）；如你要求兼容源返回明文，另开 `GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off` 显式开关（默认 off）。 | 新 `payloadfactory/`（`factory/godzilla/suo5/provenance/report`）；`server/webshell_payload.go`；`server/session.go` 工具注册；`server/artifacts.go` 复用；`session/session.go` 关联 | B7 | `GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；Godzilla 家族需 `GHOUL_WEBSHELL_GODZILLA` + jar；默认不生成文件；不替代 `generate_webshell` | 单测（`t.TempDir()`）：suo5 组合不依赖 Java；Godzilla 有 jar/JDK 时（否则显式 skip）；0600/0700；metadata sha256 与实际一致；suo5 metadata 含 `zema1/suo5` v2.2.0/`6904c18…`；unsupported 组合结构化错误；路径穿越/非法 URL/CRLF 拒绝；secret 不进输出/日志/报告；artifact 落库；隔离库；`go vet` |
| W4 | Godzilla Shell 生成（JSP/JSPX/ASPX/ASHX/PHP/ASP） | `GodzillaGenerate.java:15-160`、`payload_factory.py:391-496` | 无 | **Native**：通过自写 Java helper 调用 gsl5 的官方生成器；生成失败返回阶段/原因；不支持的 cryptor/容器明确报错；产物/哈希写入 metadata | 同上（B7） | B7（依赖 B6） | 随 W3 | 生成物静态断言（长度/密码引用/格式）；metadata；无真实请求；无 jar/JDK 时 skip 明确 |
| W5 | suo5 服务端模板 + 清单/安装/校验 | `customTools/vendor/suo5/*`（v2.2.0 `6904c18…` MIT）、`tools/catalog/suo5.yaml` | **实际缺口**：`data/tools/suo5-payloads` 空；`tools-manifest` 未钉 payload 哈希/version/arm64；只支持 php/jsp/aspx，缺 js | **Native/Reuse**：从上游 zema1/suo5 v2.2.0 取 `suo5.jsp/php/aspx/js` + LICENSE + SOURCE.md + sha256；放 `packaging/suo5-payloads/`，安装到 `data/tools/suo5-payloads/`；`packaging/tools-manifest.json` 补 `version:2.2.0`、arm64 sha256、payload 哈希、`--help` verify；`Suo5PayloadFile` 支持 php/jsp/aspx；`suo5.js` 随包但会话映射待 Node 支持；`cmd/ghoul/doctor.go` 校验；`install.sh`/`update.sh` 安装模板 | `packaging/suo5-payloads/*`；`packaging/tools-manifest.json`；`install.sh`/`update.sh`；`cmd/ghoul/doctor.go`；`tunnel/suo5.go` | B5 | 既有隧道默认；无新危险开关；沿用 `GHOUL_SUO5_PAYLOADS_DIR` | `sha256sum` 与 manifest 一致；`go test ./tools ./cmd/ghoul ./tunnel`；`ghoul doctor` 齐备 OK/缺 warn；隔离库 `server -run TestSuo5` |
| W6 | suo5 SOCKS5 隧道管理（自适应等待、CLI 参数、help/状态、registry/catalog 解析、代理门控） | `suo5_manager.py:312-527`、`suo5.yaml`、`README.md:188` | **已有更强受管隧道**：`tunnel/`（DB 台账/端口池/健康/重连/teardown/socks CONNECT 决定性验证/RoE/MITM 热切换）+ `server/tunnel.go` + `taskproxy.go`；缺模板/参数/等待/resolver | **Enhance/Reuse（不移植 Python manager）**：(1) 自适应等待 `min(60,max(15,5,timeout*(retry+1)+5))`；(2) `tunnel_deploy` 扩展 `timeout/retry/mode/method/headers/ua/no_gzip/no_browser_headers/debug`（默认 timeout=5/retry=1/mode=auto/method=POST，旧行为不变）；`--auth` 必启、`--listen 127.0.0.1:<port>`；(3) `--proxy` 受 `GHOUL_TUNNEL_ALLOW_PROXY`（默认 off，防绕 RoE/出口）；(4) suo5 二进制解析优先级：`GHOUL_SUO5_PATH` > registry（session→project→global，名为 `suo5`）> catalog 安装（`<dataDir>/tools/suo5`）> 默认 `data/tools/suo5`；模板优先级：`GHOUL_SUO5_PAYLOADS_DIR` > catalog/shared > `data/tools/suo5-payloads` > `packaging/suo5-payloads`；(5) 帮助用工具 schema/描述或只读 `tunnel_help`（不复制源 help JSON；不返回 auth）；(6) 不复制 detached/`.suo5` 状态/Python manager；既有 `OnStateChange→RefreshTaskProxy` 不变 | `tunnel/suo5.go`（`suo5UpWait` `:41`、`Suo5Args` `:96`、`PlanSuo5`、`deploySuo5Into`）；`tunnel/plan.go`（`Plan` 追加 omitempty 字段，兼容旧 `deploy_params`）；`server/tunnel.go` `tunnelDeployTool` schema/传参；`server/tunnel.go` `initTunnels` resolver；`server/taskproxy.go` 复用；`server/session.go` 无需改 | B5（B4 提供 registry 解析接口；B5 先支持 env/catalog/default，B4 后接 registry） | 既有 `tunnel_*` 行为/台账不变；新参数默认同旧；`GHOUL_TUNNEL_ALLOW_PROXY=off`；registry 未启用时忽略 registry | 单测等待公式（`startupWait(5,1)>=15`、`startupWait(20,2)<=60`）；`Suo5Args` 表驱动；旧 `deploy_params` 兼容；fake suo5 脚本测自适应等待/teardown 无残留；参数校验（proxy/header CRLF/长度）；resolver 优先级；隔离库；`go vet`；help 不泄露 auth |
| W7 | suo5 Catalog 条目与 Agent 自补齐 | `tools/catalog/suo5.yaml` | 部分（manifest 已有相同 amd64 sha `629dc3e5…`） | **Enhance**：B3 加入 `suo5` catalog manifest（binary + payloads）；`tool_probe`/`tool_catalog_ensure` 检查/安装；`tool_register` 可登记自编译 suo5，隧道 resolver 使用；`tool_catalog_validate` 校验模板 | B3/B5 钩子 | B3/B5 | 随 Catalog/Registry | Catalog 安装→verify→tunnel 可用；registry 自定义 suo5→tunnel 使用；doctor；测试见 B3/B4/B5 |
| W8 | `GodzillaProbe.java` / Python `simplified` / detached `suo5_manager` / per-conversation `.suo5` 状态 | `GodzillaProbe.java`、`godzilla_client.py:299-411`、`suo5_manager.py` | 无 | **Out**：死代码/旧兼容/与 Ghoul session 加密马重复且更弱/与受管台账冲突；不实现 | — | — | — | — |
### 2.3 Tool Catalog（已审核工具的快速安装/校验/源码构建/版本管理，不限制 Agent 自行下载）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| C1 | 钉版 manifest 与严格校验：HTTPS-only（loopback 例外）、sha256、zip/tar 安全解包（路径穿越/符号链接/大小上限）、状态机（installed/missing/not_executable/update_required/checksum_mismatch/verify_failed/unsupported）、安装状态文件、目录确定性哈希 | `toolcatalog/catalog.go:34-121,131-310,461-560,616-1016`；`tools/catalog/*.yaml`（13） | **缺**；`hosttools` 是硬编码 apt/github/python 列表，GitHub 安装拉 latest 且不校验 sha256；`tools/manifest`+`ghoul doctor` 只做事后校验 | **Native**：新包 `toolcatalog/`；manifest 目录 `GHOUL_TOOL_CATALOG_DIR` 默认 `<BaseDir>/packaging/tool-catalog`（YAML）；安装根 `GHOUL_TOOL_CATALOG_ROOT` 默认 `<dataDir>/tools`（与 tunnel/tools-manifest 对齐）；状态 `<dataDir>/.catalog/<name>.json`；下载重定向仅 HTTPS/loopback；sha256 必填；解包安全；复用 `tools.Check` 做已部署校验；**不替换 `hosttools`** | 新 `toolcatalog/{catalog,manifest,archive,state,verify}.go`；`packaging/tool-catalog/*.yaml`；`cmd/ghoul/doctor.go` | B3 | 只读 `status/verify` 可用；**install 仅显式用户操作 + confirm**；不自动安装/升级（force 显式） | `go test ./toolcatalog`：manifest 校验/弱 URL/重定向降级/zip 路径穿越/符号链接/超限/sha 不匹配不落地/状态转换/篡改检测；本地 loopback 安装 fixture；`go vet` |
| C2 | 源码构建：`copy`/`go`/`autotools`（configure/make；含 `hydra`/`john` 参数）/`ruby`；源码缓存；`<root>/bin/<cmd>` wrapper；`python` 模式 `PYTHONPATH`；`setcap` 仅 `cap_net_bind_service/net_admin/net_raw` | `toolcatalog/build.go:32-100,276-459,461-692`；`tools/catalog/{hydra,john,ksubdomain,impacket,sqlmap,wafw00f}.yaml` | **缺**；`hosttools` 仅 apt/github/python | **Native**：仅内置 manifest 固定 recipe；**不接受请求传 URL/命令/目标路径**；固定 argv，不拼 shell；源码缓存 `<dataDir>/tool-catalog-cache/<sha256>`；产物 wrapper `<dataDir>/tools/bin/<cmd>`；`setcap` 需显式开关/root（经 `ghoul-hostd`）；GPL 系（hydra/john）先复核许可与本地构建义务；首批 recipe：`copy`（impacket/sqlmap/wafw00f）、`go`（ksubdomain）、可选 `hydra/john` | `toolcatalog/build.go`；`server/tool_catalog.go`；`hosttools`/`cmd/ghoul-hostd` 扩展 | B3 | `GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`；开启后仍需 confirm；构建/安装默认在 `dataDir` 下（无需 root）；`setcap`/系统路径走显式开关+hostd | fake toolchain + 本地 tar/zip 单测各 recipe/缓存/原子替换/失败清理；`validateBuildSpec` 表驱动（路径越界/未知 recipe/弱 URL/目标越界拒绝）；构建失败日志可读；不联网测试 |
| C3 | 版本/状态与 verify API：`GET /api/tools/catalog`、`GET /api/tools/catalog/{name}`、`POST /api/tools/catalog/{name}/verify` | `toolcatalog/catalog.go:58-81,312-399`；`handler/mcp_catalog.go:13-75` | 缺 | **Native**：状态机与 `verify`；只读；不自动升级 | `toolcatalog/`；`server/tool_catalog.go`；`server/server.go` 路由 | B3 | 只读；不自动升级 | 状态转换/篡改/缺文件/不可执行/unsupported 单测；API 200/4xx；未认证 401 |
| C4 | 安装/构建长任务：执行、日志、取消、重启恢复 | 源同步 HTTP（5min client）无 job 表 | Ghoul 有 `host_install_jobs` + `hosttools.Installer` + `cmd/ghoul-hostd`（异步/日志/取消/`RecoverHostInstallJobs`） | **Reuse/Enhance**：catalog install/build 复用 `host_install_jobs`（新 kind `catalog-install`/`catalog-build`）；本地写 `dataDir` 的安装/构建走本地 runner；需特权（系统路径/`setcap`）走 `ghoul-hostd`；不建第二套 job 表 | `server/tool_catalog.go`；`hosttools/installer.go` 或新 `toolcatalog/jobs.go`；`server/shared_api.go`（jobs 查询/取消复用）；`cmd/ghoul-hostd` | B3 | 安装/构建需显式确认；不后台自动更新 | 隔离库：job 落库/状态流转/重启 `interrupted`/取消/日志；`hosttools` 既有测试回归；失败清理 |
| C5 | HTTP/UI：catalog 列表/状态/版本/安装/校验/job 日志；只收 `{name, force, confirm}`，不接受 URL/命令/目标路径 | `handler/mcp_catalog.go`；`tools/*.yaml` 文档；前端无对应页 | 无；已有 `system/hostenv` + `system/tools` 页 | **Native**：`server/tool_catalog.go` handler + 路由；UI 在 `system/hostenv` 加「Tool Catalog」区块（状态/版本/安装/校验/job 日志，复用 HostInstallJobs），或 `system/tools` 新 tab（Q3 可定）；env 脱敏；未启用/未确认 4xx；未认证 401 | `server/tool_catalog.go`；`server/server.go`；`web/.../system/{hostenv,tools}/page.tsx`；`web/src/lib/{api,types}.ts` | B3 | 未确认 install 4xx；默认只读 | handler 单测（confirm/force/name 校验/不接受 URL）；未认证 401；`web tsc`/`build:static`；冒烟 |
| C6 | Agent 侧 `tool_catalog_status/install/verify/ensure`（ensure：已装→already_available；不可装→not_installable + 提示自行下载/构建/注册；不限制 Agent） | `agent/tool_catalog_tools.go:12-162`；`handler/mcp.go:148-159` | 缺；有 `runtime_status`/`runtime_ensure`（Python/mise/apt）但无 catalog | **Native**：`server/tool_catalog_tools.go`（norma `CoreTool`）；`orchestration.go` seed 绑定（mainagent/worker/planner/auto 按需）；`install` 必须 `confirm=true` 且受 `GHOUL_TOOL_CATALOG_AGENT_INSTALL` + 拦截/审批约束；`ensure` 不可装时明确提示可继续用 Bash 下载/构建 + `tool_register`；与 `runtime_status`/`runtime_ensure` 互指但不替换 | `server/tool_catalog_tools.go`；`server/orchestration.go` seed；`server/assembly.go` | B3 | `GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`（Agent 默认只能 status/verify）；开启仍需 confirm + 审批；不限制 Bash 自行下载 | 单测 confirm 缺失拒绝/not_installable/already_available/已装返回；seed/绑定/关闭态工具列表不变；隔离库 |
| C7 | 与既有 `hosttools`/`tools-manifest`/`runtime_ensure` 并存与并集展示 | `hosttools`（29 项）、`packaging/tools-manifest.json`、`cmd/ghoul/doctor.go` | 已有 | **Reuse/Enhance**：不替换 apt/pip/uv/mise；`hostenvStatus`/`runtime_status` 返回 `hosttools + catalog + registry` 并集（只读）；`ghoul doctor` 增加 catalog manifest/JAR/suo5 模板/已装工具校验；`packaging/tools-manifest.json` 补 suo5 模板/payload 哈希；catalog 安装落 `<dataDir>/tools` 与 manifest 对齐；缺失只 warn 不阻断 | `server/shared_api.go` `hostenvStatus`；`server/runtime_tools.go`；`tools/manifest.go`；`cmd/ghoul/doctor.go`；`packaging/tools-manifest.json` | B3 | 既有行为不变 | `hosttools`/`runtime` 测试回归；hostenvStatus 并集断言；doctor 校验齐备 OK/缺文件 warn；隔离库 |
| C8 | 不把 Catalog 当白名单；Agent 可自行下载/构建 | `README.md:127-141` | Ghoul Bash/自定义工具/`runtime_ensure` 已满足 | **保持不变量**：Catalog 只是已审核快速路径；不限制 Bash/`create_custom_tool`/`tool_register`；文档/工具描述写明 | 工具描述/文档/测试 | B3 | — | 验收断言：Catalog 开/关时 Bash/自定义工具/Agent 自行下载仍可用；不引入工具白名单 |

**首批 catalog manifests（事实数据逐条向上游复核，不复用 Sophon 文案/许可判断）**：建议 `suo5`（binary+payloads，2.2.0，MIT）、`godzilla`（gsl5.jar，sha256 以实测完整值为准，许可按 Q1）、`chisel`、`nuclei`、`httpx`、`naabu`、`katana`、`ffuf`、`sqlmap`、`dirsearch`、`wafw00f`、`jadx`；源码构建首批 `copy`（impacket/sqlmap/wafw00f）、`go`（ksubdomain）；`hydra`/`john` 视许可复核与 Q4 决定。每项 manifest 必须含 `name/version/description/license/verify_args` 与 `artifacts` 或 `build`；未复核/许可不明项不进入默认 catalog（可标记 `disabled`）。

### 2.4 Agent 工具注册表 + 动态 PATH（会话/项目/全局 + 环境变量）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A1 | 数据模型：`agent_tool_registry`（id、scope(session/project/global)、owner_user_id(空=平台)、conversation_id、task_id、name、command、args JSONB、env JSONB、version、source、health_check JSONB、enabled、status(registered/verified/unverified)、last_error、shared_asset_id、shared_version、created_at、updated_at；唯一键按 scope）与 `agent_tool_paths`（id、scope、owner_user_id、conversation_id、task_id、path、created_at、updated_at；唯一键） | `database/tool_registry.go:12-521`；`database/database.go:1336-1372` | **缺**；`tools` 表是全局模型工具目录（无 scope/env/health），语义不同 | **Native**：`db/schema.sql` 只追加新表（Postgres）；新 `db/agent_tool_registry.go`；表名用 `agent_tool_registry`/`agent_tool_paths` 避免与 `tools` 混淆（源名可列偏差）；不建 `users`/`projects` 表；`owner_user_id` 预留空字符串 | `db/schema.sql`；`db/agent_tool_registry.go` | B4 | 新表不影响旧行为 | 隔离库 `ghoul_test_sophon_b4_*`：CRUD/唯一键/scope 过滤/删除/级联/脱敏/幂等 |
| A2 | `tool_probe`：查 PATH、注册表、当前会话/项目目录、共享空间、Catalog 状态、hosttools、包管理器、编译器、推荐工具目录 | `agent/tool_provisioning.go:41-110` | **缺**；`runtime_status` 只看运行时+`hosttools.Inventory` | **Native**：`server/agent_tool_tools.go`；汇总 `LookPath`（含动态 PATH）+ 注册表（session→project→global）+ 候选目录（`<dataDir>/tools`/`tools/bin`、当前 workspace）+ `toolcatalog.Status` + `shared.Service.List` + `hosttools.Inventory` + apt/apt-get/dnf/yum/apk/pip/pip3/uv/npm/pnpm/cargo/go/gcc/g++/make/cmake/javac/java/rustc/dotnet；只读 | `server/agent_tool_tools.go`；`server/orchestration.go` hostTools seed | B4 | 随总开关 `GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具不注册） | 单测 found/registered/catalog/shared/host/packageManagers 状态；关闭态工具列表不变；隔离库 |
| A3 | `tool_register`：注册 Agent 自行下载/解压/编译的工具；args/env/version/source/health_check/enabled/scope；绝对路径自动登记目录 PATH；健康检查失败标 `unverified`；**可选共享发布/从共享登记**（见 2.5） | `agent/tool_provisioning.go:112-224`；`database/tool_registry.go:199-276` | **部分**：`create_custom_tool` 可建 `command/script/http/shell`，但无 scope/env/health/版本/来源；`shell` 仅追加 Bash 描述；无 PATH 注入 | **Native**：写注册表；`health_check` 经 `toolguard` 执行（15s）；成功 `verified`/失败 `unverified`（仍创建，返回输出/错误）；绝对命令目录自动 `agent_tool_paths`；`publish_shared=true` 时把工具包目录发布到 `shared`（`kind=tool`，要求目录+入口；记录 `shared_asset_id/version`；发布失败回显 `shared_error` 但不丢注册）；`from_shared_asset_id` 时先 `shared.Service.Materialize` 到当前工作目录再登记；env 敏感值脱敏返回/支持 `env:`/`file:` 引用（复用 `resolveMCPEnv` 模式）；仍允许 Bash 任意下载/构建 | `server/agent_tool_tools.go`；`db/agent_tool_registry.go`；`server/shared_api.go`/`shared.Service` 钩子；`server/orchestration.go` seed | B4 | 随总开关；开启后注册/发布受拦截/审批/审计；scope 校验（project 需 task、session 需 conversation 或 task、global 单管理员可写但审计） | 单测：scope 校验/健康检查 verified/unverified/绝对路径自动 PATH/重复名 upsert/env 脱敏/`publish_shared` 调 shared 并记录 `shared_asset_id`/`from_shared_asset_id` materialize+登记；隔离库 |
| A4 | `tool_run`：按注册名执行，自动拼默认 args+本次 args+env+工作目录；默认超时 120s；输出≤256KiB；经拦截/审批/审计；未注册提示 probe/register；不替换 Bash | `agent/tool_provisioning.go:226-305,487-565` | **缺**；自定义 command 工具可执行但无注册表/默认参数/env/工作目录 | **Native**：按 `session→project→global` 解析；`command + default args + call args` 直传 argv（**不经 shell**）；env 合并注册 env + 动态 PATH；工作目录取 `tc.WorkingDir` 或注册/`RunInfo.WorkDir`；执行走 `internal/toolguard`（超时/输出/进程组）；复用现有 intercept/guard 审批（按工具名/命令串，等效 `exec` 拦截策略；如无规则则按审批配置）；记账现有 `tool_usage`/`xlog`/activity（不新建 audit_logs）；未找到给提示；不替换 Bash | `server/agent_tool_tools.go`；`internal/toolguard`；`server/intercept` / guard 钩子 | B4 | 随总开关；执行受 guard/审批/超时/输出约束 | 单测 args 拼接/env/工作目录/输出上限/超时/未找到/拦截拒绝；关闭态工具列表/Bash 不变；隔离库；冒烟 |
| A5 | `tool_env_add_path`：目录加入 session/project/global 动态 PATH；仅注入子进程；不写 `.bashrc`/profile/容器环境；只接受存在目录/绝对路径 | `agent/tool_provisioning.go:307-364`；`tool_runtime_paths` | **缺**；Bash PATH 来自 `RuntimeEnv`（venv/uv/mise+系统），`data/tools`/注册目录不在 PATH | **Native + Enhance**：写 `agent_tool_paths`；`agent.ToolPathProvider` 解析当前上下文（`RunInfo.SessionID/TaskID`）路径，按 `session→project→global` 去重；`RuntimeEnvWithToolPaths` 注入 `BashEnv`（`worker/planner/mainagent/chat` 4 处）；`tool_run`/YAML 工具/`customtool` 子进程 env 同样注入；另外当开关开启时把 `<dataDir>/tools`、`<dataDir>/tools/bin` 纳入候选；不写 shell rc；拒绝相对路径/`..`/不存在/非目录；保留系统 PATH 顺序在末尾 | `server/agent_tool_tools.go`；`agent/runtime.go`（`RuntimeEnv` 改造/新函数）；`agent/{worker,planner,mainagent,chat}.go`；`server/assembly.go`；`agent/assembly.go` 钩子 | B4（基础钩子 B2 可先落，无路径时不变） | `GHOUL_AGENT_TOOL_REGISTRY=off` 时 5 工具不注册且 PATH 逐字节不变；开启后生效 | 单测：无路径时 `RuntimeEnv` 输出与现状逐字节一致；有路径时顺序/去重/目录校验/`..` 拒绝；隔离库 PATH CRUD；冒烟：fake 工具→注册→PATH 可见→unregister 后不可见；`go vet ./agent ./server ./db` |
| A6 | `tool_unregister`：删除注册或 PATH 条目（不删文件）；按 scope/归属限制 | `agent/tool_provisioning.go:366-410`；`database/tool_registry.go:345-359,488-502` | 缺 | **Native**：按 `id`/`kind=tool 或 path` 删除；不删已下载文件、不删 shared 资产；单管理员按 session/task/global 归属校验；管理 API 可删 | `server/agent_tool_tools.go`；`db/agent_tool_registry.go` | B4 | 随总开关 | 单测 tool/path 删除/不存在/跨任务归属拒绝/文件保留；隔离库 |
| A7 | 注册表管理 API/UI：列表（env 脱敏）、删除确认、作用域/来源/状态/共享关联/PATH 展示 | `handler/mcp_catalog.go:77-150`；`McpView.vue`；`README.md:325-327` | **缺**；`/api/tools` 只列 `tools` 表 | **Native**：`GET /api/tools/registry`（返回 `tools` + `paths`，env 值脱敏 `***`、不回传明文）；`DELETE /api/tools/registry/{id}?kind=tool` 或 `?kind=path`；UI 在 `system/tools` 加「Agent 工具注册表 / 动态 PATH」tab（或 `system/mcp`，Q3 定）；安全提示；未认证 401 | `server/agent_tool_tools.go`；`server/server.go`；`web/.../system/tools/page.tsx`；`api.ts`/`types.ts` | B4 | 只读/删除；env 脱敏 | 单测脱敏/作用域过滤/删除；`web tsc --noEmit`/`build:static`；未认证 401 |
| A8 | 与 `tools` 表/`customTools`/`hostTools` 关系（避免两套工具目录冲突） | 源独立 `tool_registry` + YAML 工具目录；Ghoul 有 `tools` 表 + `hostTools()` + `ToolResolve` | 已有 | **Native 设计**：注册表独立表；5 个平台工具与 catalog 工具在 `server/orchestration.go` `hostTools` 追加并 seed 绑定；YAML 工具入 `tools` 表 `kind=yaml` 行由 `ToolResolve` 按绑定过滤；不把每个注册项变成 `tools` 行；关闭态 `hostTools` 返回不变；`create_custom_tool`/`create_mcp` 原样保留并互指 | `server/orchestration.go` `hostTools`；`server/assembly.go`；`server/platform_tools.go`（互指文案只追加） | B4 | 随总开关 | 关闭态 hostTools/工具集不变；开启后新工具仅绑定 agent 可见；既有 custom/MCP 测试回归 |
| A9 | 审计/记账（注册/运行/PATH/删除/安装/共享发布） | 源 `audit_logs`/`tool_executions` | Ghoul 有 `tool_usage`、`xlog`、`activity`、`host_install_jobs`、`accesslog`；无通用 `audit_logs` | **Reuse**：记录到现有 `tool_usage`/`xlog`/activity/`host_install_jobs`（按现有字段与查询）；不新建通用审计表（B16 已延后）；日志/详情不含 env 明文/密码/key | `server/agent_tool_tools.go`；`server/tool_usage.go`；`xlog`；`host_install_jobs` | B4 | 随功能 | 单测/冒烟确认注册、运行、安装有记录且无 secret；不改变现有记账接口 |

### 2.5 与 Ghoul 既有能力的集成（本轮明确要求）

| 既有能力 | 现有实现/位置 | 本计划如何增强 | 批次 | 验收 |
| --- | --- | --- | --- | --- |
| **共享空间** | `shared/service.go`（`Publish` 支持 `kind=tool` 目录资产、`Materialize`、`resolveWorkspace` 相对 dataDir）；`shared_assets`/`shared_asset_versions`/`shared_asset_events`；`agent/shared_tools.go`（`shared_search/get/materialize`）；`/api/shared/*`；`shared_api.go`；`shared.Env()` | 1) `tool_register` 增可选 `publish_shared`：把工具包目录通过 `shared.Service.Publish`（`kind=tool`，目录+入口）发布，记录 `shared_asset_id/version`；2) `tool_register` 增可选 `from_shared_asset_id`：先 `Materialize` 到当前 workspace 得到入口，再登记为工具（并可按 scope 生效）；3) `tool_probe` 检索共享空间中的工具类资产；4) `shared_search/get/materialize` 现有行为/接口不变，不自动注册（Agent 显式调用 `tool_register from_shared_asset_id` 或 `tool_env_add_path`）；5) 共享资产/注册表元数据均可关联任务来源（`source_task_id`/`origin`），不存明文 env/secret | B4 | 发布→`shared_search` 可见→`shared_get` 读说明→`shared_materialize` 得到入口→`tool_register from_shared_asset_id`→`tool_run`；既有 `shared` 测试全绿；隔离库验证 `shared_asset_id` 关联；失败（非目录/无入口/越界）返回明确错误 |
| **宿主空间** | `hosttools`（`Inventory` 29 项/apt/github/python/mise/uv 安装器）；`host_install_jobs`；`cmd/ghoul-hostd`；`runtime_status`/`runtime_ensure`；`/api/hostenv/*`；`tools/manifest.go`；`cmd/ghoul/doctor.go`；`agent/runtime.go` `RuntimeEnv` | 1) Catalog 安装/构建复用 `host_install_jobs`+`ghoul-hostd`，产物落 `<dataDir>/tools`（与 `tools-manifest`/tunnel 对齐）；2) `hostenvStatus`/`runtime_status` 返回 `hosttools + catalog + registry` 并集（只读，不改 `hosttools.Inventory` 语义）；3) `ghoul doctor` 增加 catalog/JAR/suo5 模板/已装工具/注册表自检（缺文件 warn 不阻断）；4) 动态 PATH 开启时注入 `<dataDir>/tools`/`tools/bin`/注册目录，Bash 可直接调用；5) `runtime_ensure` 保持 Python/mise/apt 路径，不替换；`tool_probe` 汇总 hosttools 与编译器/包管理器 | B2/B3/B4 | hostenv 并集断言；Catalog 安装→hostenv/doctor/`tool_probe` 可见；Bash 经 PATH 调用 catalog 工具；`hosttools`/`runtime` 既有测试全绿；隔离库 |
| **WebShell** | `session/session.go` `Session` 接口；`session/http_shell*.go`；`sessions` 表（AES-GCM secret）；`server/session.go` `initSessions`/`registerSessionTool`/`session_exec/read/write`/`generate_webshell`；`server/tunnel.go` `tunnel_deploy`；`taskproxy` | 1) 新增 Godzilla `Session` 驱动并接入 `sessions`/`initSessions`/`register_session`（`driver=godzilla` 或新工具），使现有 `session_*`、`session_recon`、`tunnel_deploy(adapter=suo5)`、`tunnel_teardown`、taskproxy 自动支持 Godzilla 会话；2) secret 走 `SessionStore` 加密，不回显；3) Payload Factory 产物（Shell/metadata 等）落在 task workspace/artifacts，按需 `RecordArtifact`，用于上传后再登记；4) `generate_webshell`（自研加密马）保持原样不回归；5) Godzilla `list/help/test` 工具与 session 驱动共用底层；6) 既有会话列表/恢复/陈旧探活/审计逻辑只追加新 kind 分支 | B6/B7 | fake/session 注入：注册→exec/read/write→tunnel_deploy(suo5) 走通；重启恢复/陈旧探活；secret 加密不回显；既有 session/tunnel 测试全绿；隔离库；有 jar 时 Godzilla test 阶段错误用例 |
| **suo5 代理 / 隧道** | `tunnel/suo5.go`（`PlanSuo5`/`deploySuo5Into`/`Suo5Args`/固定 30s 等待）；`server/tunnel.go`（`initTunnels`/`tunnelDeployTool`/`tunnel_list/teardown`）；`tunnel/health.go`；`server/taskproxy.go`（`RefreshTaskProxy`/`pickUpstream`）；`packaging/tools-manifest.json`；`packaging/suo5-payloads`（缺） | 1) 上游 MIT 模板入库+安装+manifest/doctor；2) 自适应等待、CLI 扩展参数、help；3) 二进制 resolver：`GHOUL_SUO5_PATH` > registry（session/project/global）> catalog 安装 > 默认 `data/tools/suo5`；模板 resolver 同理；4) Agent 可 `tool_register` 自编译 suo5（registry）或 `tool_catalog_ensure` 安装，隧道使用；5) 动态 PATH 使 Bash 可调用 suo5；6) `--proxy` 门控（默认 off）；7) 既有 DB 台账/端口池/健康/重连/teardown/socks CONNECT 验证/RoE/MITM `OnStateChange→RefreshTaskProxy` 全部保留；不移植 Python manager/detached | B3/B4/B5 | 等待公式/参数表驱动/旧 `deploy_params` 兼容/fake suo5 自适应等待与 teardown 无残留；resolver 优先级（env > registry > catalog > default）；registry 自定义 suo5 被 tunnel 使用；Catalog 安装→verify→tunnel；既有 `tunnel`/`taskproxy` 测试；隔离库；不泄露 auth |
| **MCP** | `mcp_servers`/`mcp_tools_cache`/`agent_visibility`；`mcphttp`/`norma/mcp`；`mcpdiscover.go`；`server/assembly.go`；`system/mcp` 页 | 仅做 B1 增强（状态/测试/按工具启停/可选并发与 structuredContent）；YAML 工具不走 MCP 子进程；外部 MCP 现有的 agent 可见性/skill 门控/allowlist/deferred 不改 | B1 | 现有 MCP 测试 + 新增用例；关闭态无变化 |
| **Tool Catalog ↔ Agent 自补齐** | `tool_probe`/`tool_catalog_*`/`tool_register`/`tool_run`/`tool_env_add_path` | `tool_probe` 同时报告 PATH/注册表/Catalog/共享/hosttools/编译器；`tool_catalog_ensure` 先查 PATH/注册表再按 Catalog 安装+verify；未收录时提示 Agent 自行下载/构建后 `tool_register`；始终不限制 Bash 自行下载/构建（非白名单） | B3/B4 | 全链路测试：probe 缺→catalog ensure→verify→run；probe 缺且 catalog 无→not_installable→Bash 下载→register→run；Bash 自由下载不被阻止；关闭态不变 |
| **Artifacts / 任务工作区** | `server/artifacts.go` `RecordArtifact`（≤20MB/文件、任务配额、去重、路径校验）；`agent/tools_artifacts.go` `list_artifacts`/`save_evidence`；`data/tasks/<id>/artifacts` | Payload Factory 产物先写 task workspace（`<runDir>/artifacts/payload-factory/<id>/`），再按需 `RecordArtifact` 登记关键文件（Shell/metadata/report）；大文件/目录保留在 workspace 并返回路径；不绕过配额/路径校验；不把 gsl5.jar 当 artifact | B7 | 单测：产物路径校验/RecordArtifact 落库/配额拒绝/目录可列；隔离库 |

### 2.6 本轮不纳入（B8–B17 及 README 其余能力）

> 按用户指示：B8–B17 对渗透能力提升有限，**本轮全部不实现**；以下仅登记去向，后续如需再单独立项。

| 原批次/能力 | 处理 | 说明 |
| --- | --- | --- |
| B8 角色/Task Profile/Work Profile YAML、系统 Agent YAML 化 | 延后 | 对渗透执行提升有限；Ghoul 现有 DB agents/prompts/scenario_components 继续用 |
| B9 主 Agent Fast/协调双模式 + 上下文重构 | 延后 | 同上；现有 planner/worker/mainagent 路径不变 |
| B10 Mission 自主推进/事件/完成校验 | 延后 | 同上；现有 goals/completion/triggers 继续用 |
| B11 资产 HTTP triage/评分/代表/截图/工作队列 | 延后 | 依赖重（httpx/go-rod/浏览器）且非本轮；资产页/调度不变 |
| B12 指纹管理（引擎+规则） | 延后 | `finger.yaml` 来源/许可未核实；不嵌入/不随包 |
| B13 情报（FOFA/Hunter + intel_search/internet_search） | 延后 | 外部付费 Key/外发数据，非本轮 |
| B14 报告 PDF/报告包/工作台 | 延后 | 现有 Markdown/DOCX/CSV/md-zip/docx-zip 已可用；Chromium/CJK 字体另立项 |
| B15 漏洞治理（LLM 审核闸门/编写/草稿队列） | 延后 | 改 `report_finding` 写入时序、风险高；现有证据/核验/reporter 继续用 |
| B16 通用审计日志/可观测/存储保留清理 | 延后 | 本轮新增动作复用 `tool_usage`/`host_install_jobs`/`xlog`/activity，不新建 audit_logs；通用清理另立项 |
| B17 任务工作记忆 | 延后 | 非本轮 |
| RBAC/多用户、智子分身、Campaign/Deep Path/Hypothesis/源码审计平台层、知识库 RAG | 不纳入 | 架构冲突/体量大；保持 Ghoul 单管理员与现有模型 |
| 92 个 skills 整包、代码审计平台层 | 不纳入 | 品牌/工具名耦合+许可不完整；不复制 |
| 中英文 i18n、Sophon 品牌/logo/CSS、config.yml/在线 YAML 写入、Kali install 脚本/nginx 拓扑 | 不纳入 | Ghoul 中文+明暗主题+既有部署链；不抄素材/拓扑 |
| YAML `exec`/`execute-python-script`/`install-python-package`、`GodzillaProbe.java`、Python `simplified`、`suo5_manager.py`/detached 进程、`.suo5` 状态、`mcp-servers/pent_claude_agent` | 不实现 | 与 Ghoul 既有重复/绕 guard/死代码/与受管台账冲突/无许可 |

### 2.7 新增环境变量/开关清单（拟）

全部走 `envcompat.Get("GHOUL_...", "ARTEX_...")`；空=未设置；默认关闭/现状优先。实现时按 `server/feature_flags.go` 模式：env 显式优先，其次 DB `settings` 回退（除纯启动项）。最终以 `README`/`config.example` 登记为准。

- **MCP**：`GHOUL_MCP_MAX_CONCURRENT_PER_SERVER=0`、`GHOUL_MCP_MAX_CONCURRENT_TOTAL=0`（0=不限，保持现状；可选）。
- **YAML 工具 / PATH**：`GHOUL_YAML_TOOLS=off`（`off`/`on`/`reviewed`）、`GHOUL_TOOLS_DIR`（空）、`GHOUL_TOOLS_PATH_EXTRA`（空，可选额外 PATH 目录，冒号分隔；默认空=PATH 不变）。
- **Tool Catalog**：`GHOUL_TOOL_CATALOG=on`（只读 status/verify + UI；install 需 confirm；若你想默认全关可改 `off`）、`GHOUL_TOOL_CATALOG_DIR`（默认 `<BaseDir>/packaging/tool-catalog`）、`GHOUL_TOOL_CATALOG_ROOT`（默认 `<dataDir>/tools`）、`GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`、`GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`。
- **Agent 注册表 / 动态 PATH**：`GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具 + 动态 PATH + 共享/宿主联动总开关）；开启后 `tool_register` 的 `publish_shared` 默认 false，显式传 true 才发布。
- **Godzilla**：`GHOUL_WEBSHELL_ENABLED=false`（WebShell 新增能力总门：Godzilla 桥 + session 驱动 + Payload Factory）、`GHOUL_WEBSHELL_GODZILLA=off`（`off`/`on`）、`GHOUL_GODZILLA_JAR`（空；为空时按 `<dataDir>/tools/godzilla/gsl5.jar` → `<BaseDir>/packaging/godzilla/gsl5.jar` 查找）、`GHOUL_GODZILLA_TLS_VERIFY=true`（默认严格校验；自签目标需显式/审批放开）、`GHOUL_GODZILLA_TIMEOUT`（默认 10s）。
- **Payload Factory**：`GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`、`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`（是否兼容源返回明文 secret；默认 off，按 Ghoul secret 边界）、`GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES`（默认 10MiB/文件，受 `RecordArtifact` 20MB 限制）。
- **suo5 / 隧道**：`GHOUL_TUNNEL_ALLOW_PROXY=off`、`GHOUL_TUNNEL_SUO5_UP_WAIT_MAX=60s`（可选覆盖上限）；沿用 `GHOUL_SUO5_PATH`、`GHOUL_SUO5_PAYLOADS_DIR`、`GHOUL_CHISEL_PATH`、`GHOUL_TOOLS_MANIFEST`。
- **测试/既有**：`GHOUL_TEST_PG_DSN` + `GHOUL_TEST_GUARD`（隔离库）；`GHOUL_PG_DSN`（运行时，禁止测试库复用）；`GHOUL_JAVA_HOME`/系统 `java`、`javac`（Godzilla）；`GHOUL_TOOLS_MANIFEST`。
## 3. 共享热点与 hook 点

| 热点 | 现有位置 | 计划 hook | 风险控制 |
| --- | --- | --- | --- |
| `db/schema.sql` | 110 张表；`mcp_servers` `:837`、`mcp_tools_cache` `:870`、`tools` `:941`、`host_install_jobs` `:1077`；幂等整体 Exec（`db/db.go:20-21,46`） | 只追加：`mcp_servers` 列（`status/last_error/tool_count`，`ADD COLUMN IF NOT EXISTS`）；`mcp_tool_settings` 表；`agent_tool_registry`/`agent_tool_paths` 表；不新建 catalog job 表（复用 `host_install_jobs.kind`）、不新建 `audit_logs`/`users`/`projects` | 不改既有列/约束；新表名避开既有 110 表；每次启动幂等；`CREATE TABLE/INDEX IF NOT EXISTS`；隔离库验证旧库升级 |
| `server/server.go` | 路由段 `~840-1368`；`api := cors(accessLog(s.requireAuth(mux)))` `:1374`；`/api/tools*` `:1219-1228`、`/api/mcp*` `:1230-1234`、`/api/hostenv/*` `:961-968`、`/api/shared/*` `:969-983`、`/api/tunnels` `:1345-1346` | 只追加路由：`POST /api/mcp/{id}/test`、`GET/PUT /api/mcp/tools`、`/api/tools/catalog*`、`GET/DELETE /api/tools/registry*`；设置项（若需 DB fallback）追加到 `getSettings`/`putSettings`（`:4308/4415`）；不改既有路由/鉴权语义 | 复用 `requireAuth`/Basic/API token；新端点未认证 401；关闭态工具列表/既有 API 不变 |
| `server/server_mgmt.go` / `server/mcpdiscover.go` | `pgListMCP` `:888`、`pgSaveMCP` `:896`、`pgRefreshMCP` `:926`、`pgMCPTools` `:976`；`connectMCP` `:28`、`filterMCPTools` `:81`、`discoverAndCacheMCP` `:159` | `pgListMCP` 返回新字段；`pgSaveMCP`/`pgRefreshMCP` 回写状态；新增 `testMCPConnection`；`connectMCP`/`pgMCPTools` 应用 `mcp_tool_settings` 过滤；可选写 `mcp_tools_cache.schema` | 默认无设置=启用；`tool_allowlist` 语义保持；旧 MCP 行为不改；状态写失败只日志 |
| `server/assembly.go` / `server/orchestration.go` | `wireAgentAugment` `:27`、`hostTools` `:153-167`、`wireTools` `:214`、`ToolResolve` `:269`；`hostTools` `:39-88`、seed 绑定 `:800-816` | `hostTools` 追加 YAML 工具/Catalog/注册表平台工具；seed 新工具并绑定（mainagent/worker/planner/auto 按需）；deferred 映射按需；装配 `ToolPathProvider`；`ToolResolve` 按 `tools.kind=yaml` 绑定过滤 | 关闭开关时 `hostTools` 返回与现一致；YAML/平台工具必须 seed+绑定，避免 `ToolResolve` 无行放行给所有 agent；不破坏 `DeferredInfo`/`guardPanic`/结算契约 |
| `agent/runtime.go` + 4 个 `BashEnv` 调用点 | `RuntimeEnv` `:132`、PATH `:199-206`；`worker.go:525`、`planner.go:513`、`mainagent.go:153`、`chat.go:144`（注入 `agentcore.Options.BashEnv`）；`agent/assembly.go:26-34` 钩子模式 | 新增 `RuntimeEnvWithToolPaths` 或 `agent.ToolPathProvider`（仿 `ToolAugment`/`ToolResolve` 全局钩子，由 `server/assembly.go` 装配）；AST 顺序 `session→project→global→catalog/tools`；`tool_run`/YAML/`customtool` 子进程 env 同注入；不写 `.bashrc`/profile/容器环境 | **关闭时 `RuntimeEnv` 输出逐字节不变（单测）**；只接受存在的绝对目录、拒绝 `..`；需核对 `RunInfo` 在工具调用 ctx 中可用（`RunInfo{TaskID,SessionID,...}` 已有；B4 首步验证，缺失则用 context value 注入） |
| `agent/assembly.go` / `agent/toolcatalog.go` | `AugmentTools` `:39`、`ToolAugment`/`ToolResolve` `:26-34`、`builtinToolsByAgent` `:38`、`defaultUnbound` | 新全局钩子放 `agent/assembly.go` 或 `runtime.go`；新平台工具不入 `builtinToolsByAgent`（走 `hostTools`+`tools` seed）；YAML 工具 seed `kind=yaml` | 不破坏 `DeferredInfo`/`guardPanic`；内置工具 seed 首次插入不覆盖用户编辑；关闭态工具集不变 |
| `agent/shared_tools.go` / `shared/service.go` / `server/shared_api.go` | `shared_search/get/materialize`；`Publish`（`kind=tool` 要求目录+入口）；`resolveWorkspace`（相对 dataDir，禁止 shared 自身）；`sharedList/Publish`；`shared.Service.Materialize` | 在注册表工具中调用 `shared.Service.Publish`/`Materialize`（不替换 `shared` 实现）；`shared_search` 可搜到 `kind=tool`；现有 `shared_*` 参数/返回不变（仅新工具参数） | 目录/入口/路径校验沿用 `shared`；共享源不得是 shared 自身；越界/符号链接拒绝；发布失败不丢注册；不把 secret/env 明文写共享 |
| `server/session.go` / `session/` / `db/sessions.go` | `Session` 接口 `session/session.go:23`；`Registry`；`initSessions` `:55`（switch kind `:75`）；`registerSessionTool` `:205`；`sessionTools` `:193`；`generate_webshell` `:355`；`SessionStore` AES-GCM secret；`startupProbeStale` | 新增 `session/godzilla*.go` 实现 `Session`；`initSessions` switch 增 Godzilla kind 分支（`RestoreGodzillaShell`/构造）；`register_session` 增 `driver` 及 Godzilla 凭据参数（或新 `register_godzilla_session`，Q3）；`SessionStore` 存加密 secret；`sessionTools` 追加 `webshell_godzilla` 工具；`session_exec/read/write/recon`、`tunnel_deploy` 不改（经 `sessReg`）；`generate_webshell` 原样保留 | 关闭开关时既有 session 行为/恢复逐字节不变；secret 加密且不返回 Agent/日志；URL/headers/TLS 校验；既有 session 测试全绿 |
| `server/tunnel.go` / `tunnel/suo5.go` / `tunnel/plan.go` / `server/taskproxy.go` | `initTunnels` `:31-69`（env + 默认 `data/tools/suo5`）；`tunnel_deploy` schema `:215-224`/传参 `:290-306`；`suo5UpWait` `:41`；`Suo5Args` `:96`；`PlanSuo5` `:142`；`deploySuo5Into` `:231`；`taskproxy.go` `RefreshTaskProxy`/`pickUpstream`；`server/server.go:377` 初始化 | 自适应等待（`timeout/retry`）；`Plan` 加 omitempty 字段（兼容旧 `deploy_params`）；`tunnel_deploy` 扩展参数；`--proxy` 门控；suo5 二进制/模板 resolver（env > registry > catalog > default）；`tunnel_help` 或描述；`OnStateChange→RefreshTaskProxy` 保持；提示词/拦截工具名对齐 | 既有 `tunnel_*` 行为/台账不变；默认参数同旧；旧 `deploy_params` 可读；不复制 detached/Python manager；参数校验（proxy 协议/header CRLF/长度）；不泄露 auth |
| `packaging/` / `tools/manifest.go` / `cmd/ghoul/doctor.go` / `Dockerfile` / `install.sh` / `update.sh` | `packaging/tools-manifest.json`（17 项，suo5 sha 已一致、模板未钉）；`tools/manifest.go` `:12-120`；`cmd/ghoul/doctor.go` `:107-140`；Dockerfile 无 JDK；`install.sh`/`update.sh` | 新增 `packaging/suo5-payloads/{4 模板,LICENSE,SOURCE.md}`；新增 `packaging/godzilla/`（`gsl5.jar` 视 Q1 + `GodzillaBridge.java` 自写 + `SOURCE.md`/`LICENSE`）；manifest 补 suo5 version/arm64/payload 哈希、JAR 条目；doctor 校验 catalog/JAR/模板/已装工具；部署脚本安装模板/JAR/JDK（按 Q1） | 不删除旧 manifest 条目；缺文件 warn 不阻断；vendor 需许可证据；仓库体积/权限最小化；不把无许可 JAR 提交 |
| `server/artifacts.go` / `agent/tools_artifacts.go` | `RecordArtifact` `:147`（≤20MB/文件、配额/去重/路径校验）；`list_artifacts`/`save_evidence`；`data/tasks/<id>/artifacts` | Payload Factory 产物先写 `<runDir>/artifacts/payload-factory/<id>/`，再按需 `RecordArtifact`（Shell/metadata/report 等 ≤20MB 单文件）；不绕过配额/路径校验；gsl5.jar 不作为 artifact | 路径必须在 `tasks/<taskID>` 内；保持现有 artifact 配额/去重/预览逻辑不变；大文件/目录留 workspace 并返回路径 |
| `server/feature_flags.go` / `agent/feature_flags.go` / `internal/envcompat` | env-first + DB settings fallback（B4/B5 新提交引入）；`envcompat.Get(primary,legacy)`；`getSettings`/`putSettings` | 新开关优先 env `GHOUL_*`（旧 `ARTEX_*` 回退），必要时 DB `settings` fallback；在 `README`/`config.example`/`CHANGELOG` 登记；关闭态默认值=现状 | 空环境变量=未设置；不改变现有开关语义；新增开关集中在 `feature_flags.go` 或专用文件 |
| `web/src/...` | `system/mcp/page.tsx`（503 行）、`system/tools/page.tsx`（843 行）、`system/hostenv/page.tsx`、`intranet/`；`lib/{api,types}.ts` | 只追加：MCP 状态/测试/工具开关；`system/tools` 的 Agent 注册表/PATH tab（或 `system/mcp`）；`system/hostenv` 的 Tool Catalog 区块（复用 HostInstallJobs）；`types.ts`/`api.ts` 追加 | 不整页重写、不拷 Vue/i18n/文案；`tsc --noEmit`+`build:static`；默认隐藏未启用功能；未认证/关闭态行为 |
| `internal/envcompat` / `CHANGELOG.md` / `docs/plans/sophon-absorption.md` | `envcompat.go:11`；`CHANGELOG.md [Unreleased]`；本计划 | 新 env 清单（第 2.7 节）；每批 CHANGELOG 一条；本台账勾选 + 证据/偏差/回滚 | 不自动 commit；不 revert 并行/用户改动；不伪造测试结果 |

## 4. 实施纪律（原生实现版）

1. **原生实现，不复制**：不复制 Sophon 源码/注释/文案/脚本/YAML 描述/前端与测试；新文件头写“原生实现 + 行为参考 + 第三方资产许可”，不写 `Ported from` 假装移植；测试用例自写。
2. **共享文件只追加**：只加函数/类型/字段/路由/hook；禁止整文件替换、禁止三方合并；与既有语义冲突以 Ghoul 为准并记录偏差。
3. **依赖最小化**：默认不新增 Go module（不引 gin/eino/go-sdk/httpx/sqlite）；确需新增须先批准并登记许可证。第三方资产（gsl5.jar、suo5 模板、catalog 上游源码）必须保留 LICENSE/SOURCE/SHA256；gsl5.jar 按第 1.3 节合规双路径。
4. **schema 只追加**：只允许 `CREATE TABLE IF NOT EXISTS`/`CREATE INDEX IF NOT EXISTS`/`ADD COLUMN IF NOT EXISTS`；不改既有列/约束；Postgres 类型；不建 `users`/`projects`/第二套 job 表/`audit_logs`；新表与既有表共存。
5. **配置与开关**：`GHOUL_*` 优先、`ARTEX_*` 回退（`internal/envcompat`）；env 显式优先 + DB settings fallback（沿用 `server/feature_flags.go`/`agent/feature_flags.go`）；空=未设置；默认关闭/现状；登记 `README`/`config.example`/`CHANGELOG`。
6. **危险能力默认关闭**：YAML 工具执行、Tool Catalog 安装/源码构建/Agent 安装、Agent 注册表/动态 PATH、Godzilla/Payload Factory 默认 OFF；关闭态必须与当前版本一致，并有“关闭态逐字节/行为不变”回归测试；开启需显式配置/`confirm=true`/人工审批/审计。
7. **安全不变量**：Godzilla TLS 默认校验（反源默认 false）；不向 Agent/日志/共享资产返回明文 password/secret_key（默认）；URL/headers/CRLF/路径穿越/符号链接/大小上限校验；Java helper 只加载固定 jar、固定 classpath、编译缓存目录受控；`--proxy` 默认禁用；artifact 0600/0700；socks 入口只绑定 127.0.0.1 且 `--auth` 必启；不限制 Bash 自行下载但所有工具执行经 guard/审批/超时/输出上限；测试只用本地 loopback/fake，不连真实目标。
8. **审计与记账**：复用现有 `tool_usage`/`host_install_jobs`/`xlog`/activity/`accesslog`，不新建 `audit_logs`（B16 延后）；记录操作类型/名称/结果/耗时等元数据，不记 secret/env 明文。
9. **测试与数据**：DB 测试只连 `GHOUL_TEST_PG_DSN` 且库名 `ghoul_test_*`/`ghoul_ci_*`（`internal/testdb` 校验；`GHOUL_TEST_GUARD=1`）；禁止生产库；无 DSN/无 JDK/无 jar 时明确标 `skip`，**不写成通过**；安装/构建测试只用本地 fixture/loopback，不联网；冒烟用隔离数据目录+隔离测试库。
10. **每批独立**：可独立编译/测试/回滚；完成后更新 `CHANGELOG.md [Unreleased]` + 本台账；不自动 git commit；不 revert 用户/并行会话改动。
11. **诚实汇报**：未跑过的测试不写通过；推断/未验证显式标注；失败用例逐条列并标“是否与本批相关”。

## 5. 批次计划（B0 + B1–B7）

### 5.0 B0 前置（批准后、写任何代码前）

- **合规与资产**：确认 Q1（gsl5.jar：可再分发→vendor；否则外部提供；JDK 加装）；确认 suo5 上游取模板；确认 catalog 首批清单与逐条 URL/SHA256/license 复核；明确“原生实现、不复制”检查清单。
- **基线**：记录 `git rev-parse HEAD`（当前 `561fdc3`）与 `git status --short`（当前 clean）；跑一次当前基线 `go build ./...`/`go vet`/相关包测试/前端检查并记录既有失败；若期间出现并行/用户未提交改动，暂停并与你确认避让方式。
- **测试环境**：准备隔离 PG（`GHOUL_TEST_PG_DSN=.../ghoul_test_sophon_b0`，`GHOUL_TEST_GUARD=1`；或经你批准用 `docker-compose.test.yml`）；确认 `java`/`javac`（Godzilla）、gsl5.jar 位置（外部或 vendor）、前端 pnpm 可用性；不可用项登记为后续 skip。
- **依赖/开关**：登记第 2.7 节全部新 env 与默认值；确认 Q2 默认开关、Q3 UI/集成语义、Q4 catalog 清单、Q5 安全策略、Q6 YAML 形态、Q7 测试环境、Q8 提交策略。
- **批前门**：第 7 节问题有结论；未批准的批次不做；先写最小 smoke/回归基线再动代码。

### 5.1 B1–B7 明细

| 批次 | 内容 | 可独立验证 | 默认开关/关闭态 | 回滚方式 | 依赖 |
| --- | --- | --- | --- | --- | --- |
| **B1** | MCP 管理增强：M2 状态/测试、M3 按工具启停（必做）；M4 并发/structuredContent/inventory（可选）。`db/schema.sql` 追加 `mcp_servers` 列与 `mcp_tool_settings`；`server/mcpdiscover.go`/`server_mgmt.go`/`assembly.go`/`server.go`；`web/.../system/mcp` | `go build/vet ./db ./server ./agent`；隔离库 `server/db` MCP 用例（`ghoul_test_sophon_b1_*`）；mock MCP 测试成功/失败落状态；`enabled=false` 工具不进 Agent 列表；未设置时工具列表逐字节不变；`web tsc --noEmit`/`build:static`；冒烟 | 无新总开关；只追加列/端点；per-tool 未设置=启用；并发 0=不限；关闭态=现状 | 移除新路由/字段/过滤分支；新列可保留 | B0 |
| **B2** | YAML 本地工具运行时 + 动态 PATH 基础：`localtools/`（loader/args/exec/check）、`tools/definitions/` 首批审核定义、`tools` 表 `kind=yaml` seed/绑定、`hostTools` 注入、`ToolPathProvider`/`RuntimeEnvWithToolPaths` 基础钩子、doctor/`/api/hostenv/status` 自检；不新增 go-sdk/独立 MCP 进程 | `go test ./localtools` 表驱动（解析/args/flag/位置/枚举/default/引号/`$(...)` 不解释/超时/越界/无匹配）；`go test ./agent ./server` 装配：关闭态工具集/PATH 逐字节不变、开启仅绑定 agent 可见；隔离库 `tools` seed/绑定；`go vet ./localtools ./agent ./server`；冒烟只读定义（如 `--version`） | `GHOUL_YAML_TOOLS=off`；`GHOUL_TOOLS_DIR` 空；默认 PATH 不变（`GHOUL_TOOLS_PATH_EXTRA` 空）；定义仅 `reviewed` 白名单 | 关开关；移除 `localtools/` 与 `hostTools` 注入/定义目录；旧表不动 | B0 |
| **B3** | Tool Catalog：`toolcatalog/`（manifest/下载校验/安全解包/状态/verify/源码构建/缓存/wrapper）、`packaging/tool-catalog/*.yaml` 首批、`host_install_jobs`/`ghoul-hostd` 复用、`server/tool_catalog.go` API、`server/tool_catalog_tools.go` 4 个 Agent 工具、`hostenv`/`runtime_status`/`doctor` 并集与自检、`system/hostenv`（或 `system/tools`）UI、suo5/godzilla 等 manifest 条目 | `go test ./toolcatalog`（manifest/URL/重定向/zip 穿越/符号链接/超限/sha 不匹配不落地/状态机/构建 fake toolchain）；`go test ./server -run TestToolCatalog`（confirm/不接受 URL/未认证 401）；隔离库 job 落库/取消/恢复；`hosttools` 回归；`cmd/ghoul/doctor`；`web tsc`/`build:static`；冒烟 status/verify/篡改检测/未确认 4xx | 只读 `status/verify` 可用；`GHOUL_TOOL_CATALOG=on`（只读；若 Q2 要全关改 `off`）；`GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`；`GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`；install 需 `confirm=true`；不自动升级；Agent 仍可用 Bash 自行下载 | 删除新路由/Agent 工具绑定；关开关；已安装文件保留 `data/tools`；`hosttools` 不动 | B0，B2（自检/定义） |
| **B4** | Agent 工具注册表 + 动态 PATH + 共享/宿主集成：新表 `agent_tool_registry`/`agent_tool_paths`、`db/agent_tool_registry.go`、`server/agent_tool_tools.go`（`tool_probe/register/run/env_add_path/unregister`）、`RuntimeEnvWithToolPaths` + 4 个 `BashEnv` 注入、`publish_shared`/`from_shared_asset_id`、hostenv/runtime_status 并集、注册表 API/UI、现有 `tool_usage`/`xlog`/`activity` 记录 | `go test ./db -run TestAgentToolRegistry`（scope/唯一键/删除/脱敏）；`go test ./agent -run TestRuntimeEnvPaths`（无路径 PATH 逐字节不变；顺序/去重/目录校验/`..` 拒绝）；`go test ./server -run TestAgentToolProvisioning`（probe/register/run/env_add_path/unregister/共享发布与 materialize/拦截拒绝）；隔离库 `ghoul_test_sophon_b4_*`；`shared` 既有测试回归；`web tsc`/`build:static`；冒烟 fake 工具注册→run→PATH 可见→unregister；关闭态工具/PATH 不变 | `GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具不注册、PATH 不变）；`GHOUL_TOOLS_PATH_EXTRA` 空；开启后注册/发布/运行受拦截/审批/审计；`publish_shared` 显式；global 单管理员可写+审计；env 脱敏 | 关开关；移除 `hostTools` 注入与 PATH provider；新表保留；Bash 环境恢复 | B2（PATH 钩子），B3（catalog 状态/ensure） |
| **B5** | suo5 补齐 + 隧道/代理增强：`packaging/suo5-payloads` 上游 MIT 模板+LICENSE+SOURCE.md+sha256；manifest 补 version/arm64/payload 哈希；安装/update/doctor；`tunnel/suo5.go` 自适应等待/参数/`--proxy` 门控；`Plan` 兼容字段；`tunnel_deploy` schema/传参/help；suo5 二进制/模板 resolver（env > registry > catalog > default）；catalog `suo5` 条目与 registry 自定义 suo5 使用；提示词/拦截名对齐 | `sha256sum` 与 manifest 一致；`go test ./tunnel ./tools ./cmd/ghoul -count=1`（等待公式/参数表驱动/旧 `deploy_params` 兼容/fake suo5 自适应等待/teardown 无残留/参数校验）；resolver 优先级单测/集成；`server -run TestSuo5` 隔离库；`go vet`；`ghoul doctor`；冒烟 | 既有 `tunnel_*` 行为/台账不变；新参数默认 `mode=auto/method=POST/timeout=5/retry=1`；`GHOUL_TUNNEL_ALLOW_PROXY=off`；`GHOUL_SUO5_PATH` 优先；registry/catalog 未启用时只看 env/默认 | 回退 `Suo5Args`/等待/参数默认；模板保留不影响旧行为；移除 resolver 新分支 | B0；B3/B4（resolver 接 catalog/registry；可先 env/default） |
| **B6** | Godzilla 官方协议桥 + gsl5.jar 引入 + 自写 Java helper + Go driver + 立足点会话接入：`jar`/`bridge`/`catalog`/`probe`/`errors`；`list/help/test`；阶段错误/key 指纹/不降级/TLS 默认校验；`packaging/godzilla/`（JAR 视 Q1、自写 `GodzillaBridge.java`、SOURCE/LICENSE）；`session/godzilla*.go` 实现 `Session`；`sessions` 新 kind/恢复/`register_session` 扩展；`webshell_godzilla` 工具；doctor/JDK 部署（按 Q1） | 无 jar/JDK：seam 单测（URL/headers/CRLF/TLS/超时/错误映射/指纹/不降级）；有 jar/JDK：`list/help` 与阶段错误（本地 httptest 假端点，不连真实目标）；session 注册→`session_exec/read/write`→`tunnel_deploy(suo5)` fake 走通；重启恢复/陈旧探活；secret 加密不回显；既有 session/tunnel 测试全绿；隔离库；`go vet`；冒烟/doctor（有/无 jar） | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_GODZILLA=off`（`on` 显式）；`GHOUL_GODZILLA_JAR` 空（或默认路径）；`GHOUL_GODZILLA_TLS_VERIFY=true`；无 JAR/JDK 明确报错不崩溃；不做 simplified | 关开关；移除工具/驱动/kind 分支；外部 JAR 不删用户文件；不把 JAR 提交除非 Q1 许可确认 | B0；B1/B2（工具装配/PATH）；B5（会话隧道联动，可选） |
| **B7** | Payload Factory：`payloadfactory/` 原生 Go；Godzilla 家族（自写 Java helper 调 gsl5 生成器）+ suo5 家族（MIT 模板）；交付物（Shell/client-config/verify/start_tunnel/request.http/metadata/report）；0600/0700；`recordArtifact`；secret 默认不回传明文；`payload_factory` 工具；与 session/artifacts 集成；不替代 `generate_webshell` | 单测（`t.TempDir()`）：suo5 各组合（不依赖 Java）；Godzilla 各组合（有 jar/JDK 时，否则 skip）；权限 0600/0700；metadata sha256 一致；suo5 来源字段；unsupported 组合错误；路径穿越/非法 URL/CRLF 拒绝；secret 不进输出/日志/报告；artifact 落库/配额；`go vet`；隔离库；冒烟（开启时生成到 workspace，关闭态工具不存在） | `GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；Godzilla 家族另受 `GHOUL_WEBSHELL_GODZILLA` + JAR 约束；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`；默认不生成文件；`generate_webshell` 不变 | 关开关；移除工具/注册/路由；task workspace/artifacts 中已生成产物可保留；不删模板/JAR | B0；B5（suo5 模板）；B6（JAR/Java helper） |

### 5.2 执行顺序

1. **B0**（合规/基线/环境）→ **B1**（MCP 小批）→ **B2**（YAML 运行时 + PATH 基础）。
2. **B3**（Tool Catalog）→ **B4**（注册表 + 动态 PATH + 共享/宿主集成）。
3. **B5**（suo5 模板/参数/等待/resolver）可与 B3/B4 并行（resolver 先 env/default，再接 registry/catalog）。
4. **B6**（gsl5.jar + Java bridge + Godzilla session）依赖 B1/B2 工具装配与 Q1 合规；**B7**（Payload Factory）依赖 B5/B6。
5. 每批完成后：跑本批 verification + 关闭态回归 + 更新台账/CHANGELOG；等用户检查后再进入下一批或提交。
## 6. 验收命令与证据要求

> 第一阶段/V2 文档更新**未运行任何 build/test/冒烟**；以下命令在第二阶段逐批执行并记录真实输出与失败用例。

- **编译**：受影响包 `go build ./...` 或按批缩小（如 `go build ./db ./agent ./server ./localtools ./toolcatalog ./tunnel ./payloadfactory ./godzilla ./cmd/...`）；改动前端/内嵌时 `go build -tags embedui ./cmd/ghoul`。
- **静态检查**：`go vet` 受影响包；`gofmt`；前端 `pnpm --dir web exec biome check src`（可选/按仓库 CI）。
- **无 DB 单测**：`go test ./localtools ./toolcatalog ./tunnel ./godzilla ./payloadfactory ./tools ./cmd/ghoul -count=1`（按批选择）；用 fake/httptest/`t.TempDir()`，不连真实目标。
- **隔离 DB 测试**：设置 `GHOUL_TEST_PG_DSN=postgres://.../ghoul_test_sophon_<batch>`（库名必须 `ghoul_test_*` 或 `ghoul_ci_*`，`internal/testdb` 校验；`GHOUL_TEST_GUARD=1` fail-closed）后运行 `go test <pkg> -count=1`；可经你批准使用 `docker-compose.test.yml`/`./scripts/wsl-docker-test.sh` 启隔离 PG；**禁止连生产库**；无 DSN 时 DB 测试标 `skip`，不写成通过；每批尽量用全新库。
- **前端**：若改 `web/`：`cd web && pnpm exec tsc --noEmit && pnpm build:static`（或 `pnpm --dir web ...`）；只改 MCP/tools/hostenv/intranet 相关页面时也需跑。
- **冒烟**：隔离数据目录 + 隔离测试库真实启动，如 `.cache/smoke-sophon-bN/ghoul -addr 127.0.0.1:<port> -proxy '' -data .cache/smoke-sophon-bN/data`；核对 `/api/health`=200、`/api/auth/status`=200、新增接口（未认证 401、关闭态 404/拒绝、开启态按需）、启动日志无 panic/fatal；记录命令与结果。
- **关闭态回归**：每个默认关闭能力在未配置/关闭时跑既有相关测试与断言：工具列表不变、`RuntimeEnv` PATH 逐字节不变、`hostTools` 返回不变、MCP 行为不变、session/tunnel 既有测试全绿。
- **Godzilla jar/JDK 用例**：无 `java`/`javac` 或 gsl5.jar 时相关集成用例显式 `t.Skip` 并记录；有 jar 时跑 `list/help`、阶段错误（本地假端点）、session 往返；**不连真实目标**。
- **工具链/清单**：`sha256sum` 与 `packaging/tools-manifest.json`/catalog manifest 一致；`go test ./tools ./cmd/ghoul`；`ghoul doctor`（缺文件 warn 不阻断）；隔离库上跑 `server -run TestSuo5`。
- **失败处理**：失败用例逐条列出；与本批相关→修复；不相关→单列既有/环境基线失败（附 `git rev-parse HEAD` 与输出摘要）；不把 skip 写成 pass。
- **记录**：每批在第 8 节台账补“改了什么 / 证据（命令+结果）/ 偏差 / 已知失败（是否相关）/ 回滚方式 / 状态勾选”，并追加 `CHANGELOG.md [Unreleased]` 一条；不自动 commit，不 revert 用户/并行改动。

## 7. 风险与需要确认的问题

> 请在批准第二阶段前逐项回复（可简写“Q1=a, Q2=b …”）。Q1 影响合规与打包；Q2–Q6 影响默认值/交互/范围；Q7–Q8 影响执行环境。B8–B17 全部不纳入已按你的指示写入第 2.6 节；如其中有个别项要求保留，请直接指出。

1. **【Q1·gsl5.jar 引入与合规】** 按你的指示引入 jar（原 Q2 已选）。请确认：
   - (a) 是否已取得/可取得 `gsl5.jar` 的再分发授权（作者书面许可或明确开源许可）？若有，走 vendor 路径：`packaging/godzilla/gsl5.jar` + `SOURCE.md`（来源/版本/release/日期/sha256）+ `LICENSE` + 文档声明，并允许提交 81.6MB 二进制（或放 Git LFS/部署包）。
   - (b) 若暂无授权：是否接受“不提交二进制，由 `GHOUL_GODZILLA_JAR` 或安装脚本从固定来源获取并校验 sha256”；桥接代码/测试/文档先按此实现？
   - (c) 是否接受运行期依赖 `java` + `javac`（首次运行用 `javac -cp gsl5.jar` 编译自写 Java helper 并缓存），并在 `Dockerfile`/`install.sh` 增加 JDK（如 `default-jdk-headless`/`openjdk-17-jdk-headless`）？
   - (d) 当前 JAR 的完整 sha256/精确来源 release 尚未确认（已有前缀 `d7f47595…e354e00e` 与 strings 线索）；是否由你提供/确认该 JAR 文件与来源说明，B0 计算完整 sha256 并固化？
2. **【Q2·默认开关】** 按“关闭态=现状”原则拟默认：`GHOUL_YAML_TOOLS=off`；`GHOUL_TOOL_CATALOG=on`（仅只读 status/verify+UI；install 需 confirm；源码构建/Agent 安装 off）；`GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具+动态 PATH 默认不启用）；`GHOUL_WEBSHELL_ENABLED=false`、`GHOUL_WEBSHELL_GODZILLA=off`、`GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；`GHOUL_TUNNEL_ALLOW_PROXY=off`；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`；`GHOUL_GODZILLA_TLS_VERIFY=true`。是否同意？或哪些要默认为 ON（例如 Agent 工具注册表/动态 PATH、YAML 工具、Catalog 只读）？
3. **【Q3·集成语义与工具命名】**
   - 共享空间：`tool_register` 的 `publish_shared` 要求工具为“目录包 + 入口文件”（沿用 `shared.Publish` `kind=tool` 约束）；`from_shared_asset_id` 通过 `shared.Service.Materialize` 复制到当前 workspace 后再登记；`shared_materialize` 现有行为不变、不自动注册。是否接受？若你希望单文件二进制也能共享，是否允许注册时自动包成目录（wrapper + README）？
   - 宿主空间：Catalog 安装到 `<dataDir>/tools`（与现有 tunnel/manifest 对齐）；`hostenvStatus`/`runtime_status` 返回 hosttools+catalog+registry 并集；`ghoul doctor` 校验；UI 的 Catalog 区块放 `system/hostenv`、注册表/PATH tab 放 `system/tools`（或都放 `system/mcp`）——是否接受？
   - WebShell：是否接受 **Godzilla 作为 `session.Session` 驱动接入现有 `register_session`/`session_exec|read|write|recon`/`tunnel_deploy(adapter=suo5)`**（最大化复用 Ghoul 现有能力；工具名建议 `godzilla` 或 `webshell_godzilla` + `register_session` 增 `driver`/新 `register_godzilla_session`）？还是要求独立 `webshell_*` 工具集（不走 `sessions` 表）？
   - suo5：resolver 顺序 `GHOUL_SUO5_PATH` > registry（session→project→global）> catalog > 默认 `data/tools/suo5`；registry 条目名为 `suo5` 时被隧道采用；`--proxy` 默认禁用需 `GHOUL_TUNNEL_ALLOW_PROXY=on`；`tunnel_help` 或工具描述提供帮助——是否接受？
4. **【Q4·Tool Catalog 范围与首批清单】** 首批是否按建议：`suo5`（binary+payloads）、`godzilla`（gsl5.jar，按 Q1）、`chisel`、`nuclei`、`httpx`、`naabu`、`katana`、`ffuf`、`sqlmap`、`dirsearch`、`wafw00f`、`jadx`；源码构建首批 `copy`（impacket/sqlmap/wafw00f）、`go`（ksubdomain）、可选 `hydra`/`john`（先做 GPL/构建义务复核）？是否增删？安装根 `<dataDir>/tools`、状态 `<dataDir>/.catalog` 是否接受？`godzilla` 作为特殊 catalog 条目（jar 文件 + sha256）还是独立于 catalog 的 `packaging/godzilla/`？
5. **【Q5·安全默认与 Payload Factory 契约】** 是否接受：默认**不向 Agent 返回明文 password/secret_key**（存服务端/0600 文件/`SessionStore`；Agent 拿 artifact id/路径/掩码；如需兼容源返回明文用 `GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=on` 显式开启）；TLS 默认校验（自签目标需显式/审批放开）；Payload Factory 哪些文件登记 `RecordArtifact`（建议 Shell、`metadata.json`、`report.md`；`client-config.json` 含凭据、默认只留服务端/workspace 0600，不自动登记共享）；`request.http` 改为参数化模板而非“假上传包”；`suo5.js` 是否随包（会话映射待 Node 支持）？
6. **【Q6·YAML 工具与 MCP 增强】** 是否接受：YAML 工具直接实现为 norma `CoreTool`（`tools` 表 `kind=yaml` seed+绑定+`hostTools` 注入；不新增 go-sdk、不起独立 MCP 进程）；兼容源 YAML 字段模型但描述/示例全部自写；首批定义从 `nmap/httpx/nuclei/naabu/katana/sqlmap/ffuf/dirsearch/wafw00f/jadx` 等只读/常用开始；`exec`/`execute-python-script`/`install-python-package` 不纳入；MCP 可选增强（M4 并发/structuredContent/inventory）是否要做？
7. **【Q7·测试环境与运行前置】** 当前环境未设置 `GHOUL_TEST_PG_DSN`：是否允许我启动 `docker-compose.test.yml` 隔离 PG（或提供既有 bench 实例 DSN，如 `127.0.0.1:55432`）？DB 测试只连 `ghoul_test_*`/`ghoul_ci_*`。宿主是否有 `java`/`javac`、能否提供/放置 gsl5.jar 供 B6/B7 集成测试？缺失时相关用例显式 `skip` 可接受吗？测试不联网（仅 loopback fixture）；前端改动需跑 `tsc`+`build:static`。
8. **【Q8·工作区与提交】** 当前 HEAD `561fdc3`，但 V2 更新时并行会话已有一批未提交改动（约 40 项，见第 9 节）；我每批开工前重新核对 `git status` 并避让，不 revert；**不自动 git commit**——每批完成后由你检查再决定提交，还是授权我按批 commit（默认不 commit）？若并行/你的未提交改动与本批目标文件冲突，我暂停并询问？

## 8. 执行台账（第二阶段填写模板）

> 每批落地后补：改了什么 / 证据（命令+结果）/ 偏差 / 已知失败（是否相关）/ 回滚方式 / 状态勾选。**第一阶段与 V2 文档更新未运行任何 build/test/冒烟；以下均为未开始。**

- [ ] **B0 前置**：Q1–Q8 确认；合规清单（JAR/suo5 模板/catalog 事实/Native 边界）；基线 `561fdc3` + clean；基线 build/vet/测试；隔离 PG/JDK/JAR/前端环境确认并记录缺口
- [ ] **B1 MCP 管理增强**（M2 状态/测试、M3 按工具启停；可选 M4）
- [ ] **B2 YAML 本地工具运行时 + 动态 PATH 基础**（默认 off；关闭态工具集/PATH 逐字节不变）
- [ ] **B3 Tool Catalog**（首批 manifests/源码构建 off/安装 confirm/Agent 工具 off/hostenv+doctor+UI）
- [ ] **B4 Agent 工具注册表 + 动态 PATH + 共享/宿主集成**（默认 off；scope/PATH/共享发布/宿主并集/API+UI）
- [ ] **B5 suo5 模板/等待/参数/清单 + 隧道/代理增强**（MIT 模板/自适应等待/扩展参数/resolver/代理门控）
- [ ] **B6 Godzilla 官方协议桥 + gsl5.jar + Java helper + session 接入**（默认 off；许可证合规；jar/JDK 用例）
- [ ] **B7 Payload Factory**（Godzilla/suo5 交付物 + artifacts/webshell 集成；默认 off；secret 边界）
- [ ] **Defer 记录**：B8–B17 全部不纳入（按用户指示）；RBAC/智子/Campaign/Deep Path/知识库/92 skills/i18n/部署重写不纳入
- [ ] **归档**：全部批准批次验收完成后，先 `realpath` 列出 `.reference/Sophon` 与 `.reference/tmp/sophon-*` 绝对路径并确认，再删除；台账勾选“已归档”

**单批证据模板**：

```
### Bx — <名称>（日期）
**改了什么**：...
**证据**：
| 命令/检查 | 结果 |
| --- | --- |
| `go build ...` | ... |
| `go vet ...` | ... |
| `go test ...`（隔离库 ghoul_test_sophon_bx_*） | ... / skip（原因） |
| 前端 `tsc`/`build:static` | ... |
| 冒烟 `...` | ... |
| 关闭态回归 | ... |
**偏差/说明**：...
**已知失败**：...（相关/不相关）
**回滚方式**：...
```

## 9. 既有工作区与归档说明

- **本轮（V2）产物**：仅更新 `docs/plans/sophon-absorption.md`；未改任何源码、配置、schema、数据或 Git 提交；未运行 build/test/冒烟。`.reference/Sophon` 与 `.reference/tmp/sophon-*.md` 仍保留（被 `.git/info/exclude` 忽略），供第二阶段实现对照与 Q1 合规核对。
- **基线变化**：侦察开始时 HEAD `db42099` 且有未提交 B3 改动；并行会话随后提交 `4c27955`（BaaRai/ARTEX-Pro/Pojun B3）→ `b898482`（B4/B5 功能开关、preview/vision、rewrite）→ `561fdc3`（B4/B5 bench smoke 证据）；当前 HEAD `561fdc3`。**V2 更新时（约 17:04–17:12）并行会话又产生一批未提交改动/未跟踪文件**（`agent/mainagent.go`、`planner.go`、`worker.go`、`antipoll.go`、`budget.go`、`data_envelope.go`、`noise_profile.go`、`egress/`、`db/schema.sql`、`db/config.go`、`db/tasks.go`、`server/engine.go`、`server/feature_flags.go`、`server/goals.go`、`server/manager.go`、`server/server.go`、`server/task_control.go`、`cmd/ghoul-maint/`、前端若干页等，约 40 项）。本计划只更新本文件，未触碰/未 revert 这些并行改动；第二阶段开工前重新核对 `git status` 并避让。并行会话新落的 `server/feature_flags.go`/`agent/feature_flags.go` 的 env-first + DB settings fallback 模式将在本轮新开关中复用。
- **第二阶段纪律**：每批开工前核对 `git rev-parse HEAD`/`git status --short`；只改本批范围；共享文件只追加；schema 只追加；危险能力默认关闭；每批更新本台账 + `CHANGELOG.md`；不自动 commit；不 revert 用户/并行改动；若并行会话改动与目标文件冲突，暂停并向用户说明。
- **第四阶段归档**：全部批准能力验收后，先列出 `.reference/Sophon` 与 `.reference/tmp/sophon-*` 绝对路径并确认，再删除；台账勾选“已归档”；不删除其他 `.reference/*` 参考目录或用户文件。
