# Sophon 能力吸收计划（原生实现 · 范围收敛 V3）

> 状态：**V3 执行完成（2026-12-24）**（2026-12-22 按 Q1–Q8 确认定稿；2026-12-24 你确认 `gsl5.jar`=官方 3.1.9.2、JDK17 按 Temurin 17 离线、并通知开工；B0–B7 已按本计划实现并验证，见 §8 台账与 `CHANGELOG.md`；B8–B17 不纳入；未自动 commit）
> 口径：**不做函数级/包级移植，全部原生实现**；在合规前提下参考源项目行为、接口、错误阶段、产物布局与测试规格，不复制源码、注释、文案、脚本、YAML 描述、数据与品牌素材。
> 范围：只做四块——MCP 与本地工具 / WebShell 与隧道 / Tool Catalog / Agent 工具注册表，并接入 Ghoul 既有共享空间、宿主空间、webshell、suo5 代理；**B8–B17 及 README 其余能力全部不纳入**（第 2.6 节）。
> 已确认（2026-12-22）：Q1 你提供 `gsl5.jar`、无需授权顾虑，JDK17 走离线运行环境（宿主有 `java`/`javac`；缺失用 `mise` 兜底）；Q2 默认按上表且**所有开关都要在页面有设置**；Q3 按推荐；Q4 按建议但**优先 GitHub Releases 二进制**、源码构建仅兜底（接受 `<dataDir>/tools` 路径）；Q5 按建议；Q6 YAML 工具实现为 norma `CoreTool`、**执行类纳入**、**MCP 增强全做**；Q7 允许启 `docker-compose.test.yml`、宿主有 java/javac 否则 `mise` 安装；Q8 你仍在做其他改动，当前会话只完善计划，待通知后执行，不自动 commit。
> 工作基线：计划 V3 定稿于 `a51b156`（2026-12-21 23:55:16，工作区当时有你未提交的 bench 改动）；2026-12-24 开工时已前进到 `714556b`（`chore: consolidate repo layout and bench tooling`，你的 bench 改动已由你提交），工作区干净；本轮实现全部未提交，见 §9。侦察笔记仍在 `.reference/tmp/sophon-*.md`（被 ignore；未删除）。
> 侦察笔记：`.reference/tmp/sophon-{t1-tools-mcp,t2-webshell-tunnel,t3-agent-core,t4-platform-ui,t5-provenance-baseline}.md` 与 `.reference/tmp/gsl5-README.md`（已于 2026-12-25 随 `.reference/Sophon` 一并删除；归档记录见 `docs/plans/merged-references-archive.md`）。

## 0. 结论与范围

1. **原生实现**：四块能力全部用 Ghoul 现有栈（Go + norma `CoreTool` + `net/http` + Postgres + Next.js）原生实现；Godzilla 官方桥 = **你提供的 `gsl5.jar` + 自写 Java helper + 原生 Go driver + 接入既有 `session.Session`**；不复制 Sophon 源码/注释/文案/YAML 描述/脚本/前端素材。
2. **范围收敛**：本轮 = B0 + B1–B7（第 5 节）。**B8–B17 及 README/CHANGELOG 其余能力全部不纳入**（第 2.6 节逐项登记），后续如需再单独立项。
3. **接入 Ghoul 既有能力**（第 2.5 节）：MCP 走既有 `mcp_servers`/`mcphttp`/`norma/mcp`；本地工具走既有 `tools` 表 + `hostTools()` + `toolguard`；安装走既有 `host_install_jobs`/`ghoul-hostd`；共享走既有 `shared` 服务；WebShell 走既有 `session.Session`/`sessions` 注册表；隧道走既有 `tunnel/` + `taskproxy`；PATH 走既有 `RuntimeEnv`/`BashEnv`；产物走既有 `RecordArtifact`。
4. **默认关闭 + 页面开关**：延续“危险/写操作默认关闭、关闭态=当前版本行为”；默认值见第 2.7/7 节。**所有新开关（含路径/数值类）都要在页面有开关或输入框**：`system/settings`、`system/mcp`、`system/tools`、`system/hostenv` 按归属放置；env 显式设置时优先并在页面显示“env 覆盖”状态（锁定/提示）。
5. **合规**：Sophon 无 LICENSE → 仅行为参考；`gsl5.jar` 由你提供并按第 1.3 节记录来源/版本/完整 SHA256/LICENSE（无需授权顾虑）；离线 JDK17 与 suo5 模板分别记录许可/来源；catalog/YAML 事实数据逐条复核；`finger.yaml`、`skills`、`mcp-servers`、Sophon logo/文案不碰。
6. **交付顺序**：**先等你通知“其他改动完成”** → B0（合规/基线/环境）→ B1 → B2 → B3 → B4 → B5 → B6 → B7；每批独立编译/测试/回滚，更新 `CHANGELOG.md` 与本台账；不自动 git commit。

### 0.1 做 / 不做总览

| 类别 | 能力 | 本轮 | 批次 |
| --- | --- | --- | --- |
| 做 | MCP 增强：状态/测试、按工具启停、并发限制、`structuredContent` 透传、只读工具清单（全做） | 是 | B1 |
| 做 | YAML 本地工具运行时：加载/参数映射/执行/自检/定义/绑定；**含执行类**（`exec`、`execute-python-script`、`install-python-package`） | 是 | B2 |
| 做 | 动态 PATH（注入 Bash/子进程，不写 .bashrc）+ 宿主/共享可见 | 是 | B2/B4 |
| 做 | Agent 自主补齐工具（tool_probe / catalog ensure / register / run / env_add_path / unregister） | 是 | B3/B4 |
| 做 | Tool Catalog：优先 GitHub Releases 钉版二进制；离线安装/校验/版本管理；源码构建仅兜底且默认 OFF；Agent 仍可自行下载 | 是 | B3 |
| 做 | Agent 工具注册表（session/project/global + env）与共享空间/宿主空间/webshell/suo5 代理集成 | 是 | B4 |
| 做 | suo5 SOCKS5 隧道管理增强（MIT 模板/自适应等待/CLI 参数/清单/registry 解析/`tunnel_help`/代理门控） | 是 | B5 |
| 做 | Godzilla 官方协议桥（你提供 gsl5.jar + 自写 Java helper + Go driver + session 驱动 + `webshell_godzilla`） | 是 | B6 |
| 做 | Payload Factory（Godzilla/suo5 交付物 + artifacts/webshell 集成） | 是 | B7 |
| 不做（延后） | B8–B17：角色 YAML、Fast/协调、Mission、资产 triage/评分/截图、指纹、情报、报告 PDF、漏洞治理、通用审计/清理、任务记忆 | 否 | 第 2.6 节 |
| 不做 | RBAC、智子分身、Campaign/Deep Path、知识库、92 skills、i18n、config YAML、部署重写、GodzillaProbe/simplified、Python suo5_manager/detached | 否 | 第 2.6 节 |

### 0.2 已确认决策（2026-12-22）

| 项 | 你的决定 | 计划落实 |
| --- | --- | --- |
| Q1 gsl5.jar | 你提供 jar、无需授权顾虑；JDK17 下载离线运行环境 | 见 1.3.1/1.3.2：记录来源/版本/SHA256/LICENSE；vendor 到 `packaging/godzilla/gsl5.jar`；B0 验证实际 jar 版本与 API；JDK17 离线包优先，宿主 java/javac 可用则用，缺失用 mise 兜底 |
| Q2 开关 | 按上表默认，且都需要页面开关 | 默认值保留；第 2.7/2.8 节新增页面开关映射；settings/DB fallback + env override 显示 |
| Q3 集成/命名 | 按推荐 | 共享空间目录包+入口；Catalog 在 `system/hostenv`、注册表在 `system/tools`；Godzilla 作为 session 驱动；suo5 resolver 顺序与代理门控；工具名 `webshell_godzilla`/`payload_factory`/`tunnel_help` |
| Q4 Catalog | 按建议；优先 GitHub releases 二进制，源码构建没必要；接受路径 | 默认 manifest 全用 Releases artifacts（linux amd64/arm64 + sha256）；源码构建 recipe 保留为兜底/可选、默认 OFF；安装根 `<dataDir>/tools`、状态 `<dataDir>/.catalog` |
| Q5 安全 | 按建议 | 默认不返回明文 secret；TLS 默认校验；artifact 清单；`request.http` 参数化；`suo5.js` 随包不映射 |
| Q6 YAML/MCP | 接受 CoreTool；执行要纳入；MCP 增强做；问 YAML 层意义 | YAML 工具由 Agent 直接调用（它就是工具定义层）；`exec`/`execute-python-script`/`install-python-package` 纳入并复用 guard/共享运行时；MCP 全做；收益见 2.1.1 |
| Q7 测试环境 | 允许启 docker-compose.test.yml；宿主有 java/javac，缺失用 mise 安装 | B0 启动隔离 PG；Java 解析顺序：离线 JDK17/宿主 → mise；缺 jar/JDK 用例显式 skip |
| Q8 执行时机 | 你仍在做其他改动；当前会话只完善计划；完成后通知再执行 | 本会话不改代码/不跑测试/不 commit；开工前重新核对 HEAD 与工作区，避让你的 bench 等改动 |

## 1. 来源、基线与合规

### 1.1 来源与仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源仓库 | `https://github.com/i11us0ry/Sophon` |
| 目标 commit | `c745f88e2660ac64a3251728cbd6cbc719785a6d`（`2026-12-14 12:59:21 +0800`，`优化Agent调度、优化资产管理`，作者 i11us0ry） |
| 默认分支/历史 | `main`；24 commits、0 tags；首提交 `27f0085 v1.0`（2026-11-11，700 文件/211,455 行）；GitHub API `fork=false`、`parent=null`、`license=null`（无共享历史/无 merge-base） |
| 许可 | **无项目级 LICENSE**；README 明确“保留所有权利，除版权所有者书面授权外”；第三方遵循各自许可 |
| 规模/文档 | 1033 tracked files；Go 595 文件/207,851 行；前端 68,737 行（Vue）；仅 `README.md`（784 行，含核心能力/更新记录）；无 `docs/`、无 `CHANGELOG.md`、无 `README-FORK` |
| 技术栈 | Go 1.25 / Gin / eino / SQLite / Vue 3.5 / MCP go-sdk；Python/Java 脚本；Chromium（PDF） |
| 本仓库基线 | 模块 `github.com/Autumn-27/artex`；Go 1.26.3；Postgres/pgx + 本地 `replace ./norma` v0.4.14；Next.js；HEAD `a51b156`（2026-12-21 23:55:16）；1806 tracked files、1221 Go 文件/278,571 行、523 个测试文件；工作区仅你的 bench 改动（见第 9 节） |
| 侦察产物 | `.reference/Sophon` 只读 clone；T1–T5 笔记与 `gsl5-README.md` 在 `.reference/tmp/`；本文件 `docs/plans/sophon-absorption.md` |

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
| 外部脚本 | Python（payload_factory/godzilla_client/suo5_manager）+ Java bridge | 原生 Go 实现；仅 Godzilla 保留自写 Java helper + `gsl5.jar`；不再依赖 Python 运行时 |
| 数据模型 | users/projects/mission/… | 不建 `users`/`projects`；作用域映射 `session→conversation/task`、`project→task`、`global→平台全局`（单管理员） |
| 配置/开关 | `SOPHON_*` + `config.yml` 写入 | `GHOUL_*` 优先、`ARTEX_*` 回退（`internal/envcompat`）；env 优先 + DB `settings` 回退（沿用 `server/feature_flags.go`/`agent/feature_flags.go` 模式）；全部开关页面可设；不引入 `config.yml` |

### 1.3 合规与第三方资产

| 资产 | 现状/证据 | 本轮处理（已确认） |
| --- | --- | --- |
| Sophon 项目代码/文案/数据 | 无 LICENSE；README 保留所有权利；`intercept_seed.go` 含 AGPL 来源规则 | **不复制**；仅行为参考；所有新文件、测试、YAML 描述、前端文案自写。 |
| `gsl5.jar` | 详见 1.3.1：Sophon 中为 vendored 预编译二进制，GSL5 **3.1.7.1**；当前可追溯上游 `kali789123/GodzillaSuper`（GSL5）；最新官方 release 3.1.9.2；Sophon 文件 81,574,251 字节，sha256 `d7f47595…` | **由你提供**，无需授权顾虑；仍保留合规记录：`packaging/godzilla/gsl5.jar` + `SOURCE.md`（来源/版本/日期/完整 SHA256）+ `LICENSE`（JAR 内 LICENSE 文本与来源说明）+ 根 README/CHANGELOG 声明；B0 检测实际 jar 的 `RELEASE_TAG`/API/许可行为；默认候选为 Sophon 同款 3.1.7.1，如你用 3.1.9.x 以你提供文件为准并验证兼容。`GHOUL_GODZILLA_JAR` 始终可覆盖。 |
| JDK17 离线运行环境 | 当前宿主 `java`=OpenJDK 25，但 PATH 中无 `javac`；`mise` 可用（2026.10.25）；Q1/Q7 决定下载离线运行环境，缺失时 mise 安装 | 见 1.3.2：优先离线 JDK17（部署物料/`GHOUL_JDK17_DIR`）；否则宿主 `java`+`javac`；否则 `mise install java@17`；Docker/install 增加 JDK17 或复用离线包；JAR/JDK 大文件不默认入 git（放部署包/缓存/由你提供）。 |
| `suo5` 模板 | 与 `zema1/suo5 v2.2.0 @ 6904c18…` 逐字节一致，MIT，SOURCE/LICENSE；Ghoul `data/tools/suo5-payloads` 为空、manifest 未钉 payload 哈希 | 从上游重新取 `suo5.jsp/php/aspx/js` + LICENSE + SOURCE.md + sha256；放 `packaging/suo5-payloads/`，安装到 `data/tools/suo5-payloads/`；manifest/doctor 校验。 |
| YAML 定义 / Catalog manifests | Sophon 无项目许可；文案不复制 | 自写定义与简短描述；URL/sha256/version/license 逐条向上游 release 核对；首批工具全部优先 Releases 二进制（见 2.3）。 |
| `finger.yaml`、`skills/` 92 目录、`mcp-servers/`、`report_sophon_logo.png`、报告/UI 文案 | 许可未核实/品牌素材/不纳入 | **不移植、不引用、不随包分发**。 |
| 执行类 YAML（`exec`/`execute-python-script`/`install-python-package`） | Sophon 用它们包装 shell/python/venv；与 Ghoul Bash/script/runtime_ensure 重叠 | **纳入**（Q6），但全部自写并复用 Ghoul `toolguard`/拦截/审批/共享 uv 运行时；不复制源脚本；见 2.1。 |

#### 1.3.1 `gsl5.jar` 来源调查结论（回答你的问题）

**结论：Sophon 仓库里的 `gsl5.jar` 是 GSL5 3.1.7.1 的预编译包，由作者作为二进制 vendored 进 Sophon；Sophon 仓库本身没有构建它，也无法从其 git 历史证明作者是“从 GitHub Release 下载”还是“本地编译/从别处获取”。**

证据（2026-12-22 重新核验）：
- **Sophon 侧**：`customTools/vendor/godzilla/gsl5.jar` 只在提交 `2280458`（2026-11-24）作为二进制新增，无 SOURCE.md、无构建脚本、无源码；`tools/godzilla_client.py`/`payload_factory.py` 仅运行时定位该 jar 并编译自写 Java helper；README 只说“项目内置 gsl5.jar”。因此 Sophon 不是用自身脚本编译它。
- **jar 内容**：81,574,251 字节；sha256 `d7f47595ce5ed5d17762ba16411b616861b7467b9e0c6706a919c990e354e00e`；`META-INF/MANIFEST.MF` 的 `Main-Class: core.Gsl5Main`、`Created-By: 1.8.0_431`；`core/ApplicationContext.class` 与 `core/ui/MainActivity.class` 中 `RELEASE_TAG = 3.1.7.1`；包含 GSL5 特性（MCP 服务/`startMcp`、`OperationAuditLog`、`ShellAvscan`、`ModernUi`、`gsl5://` 导入协议、`ApplicationConfig` 许可校验等）以及 `core/ui/MainActivity.java.ascii` 源码转储与依赖类；无主项目 `pom.properties`/构建元数据。
- **内嵌更新地址**：`core/ui/MainActivity.class` 含 `https://api.github.com/repos/Xaaaa-bip/GodzillaSuper/releases/latest` 与 `https://github.com/Xaaaa-bip/GodzillaSuper/releases/tag/`；`Xaaaa-bip/GodzillaSuper` 当前 404（账户/仓库不可访问）。
- **当前可追溯上游**：GitHub 搜索指向 `kali789123/GodzillaSuper`（“GSL5 — Godzilla Super Loader 5”），默认分支 `main`，README 含更新日志/源码说明/编译构建/MCP；版本 3.1.7.1（2026-09-07）的 Release **只有 Source code（zip/tar.gz），没有二进制资产**；只有 3.1.9.1（`gsl5.jar` 76.4MB，sha256 `456f8de2b062b14ffee4b0cfec1b64c39927018a7605b58d0165b26be4724cbc`）与 3.1.9.2（`gsl5.jar` 76.6MB，sha256 `b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31`，2026-12-16）提供预编译 jar。GSL5 README 说明源码默认 GBK、构建需仓库外 `lib/`/`bin/` 依赖、`build.ps1` 打包；预编译 jar 不纳入仓库。
- **推论（未验证）**：Sophon 的 3.1.7.1 jar 与当前官方 3.1.9.x release 大小/哈希均不同；很可能来自 3.1.7.1 源码/旧 `Xaaaa-bip` 仓库 release/镜像或作者本地构建的修改版（含 `MainActivity.java.ascii` 等非常规内容），**无法确认具体下载 URL 或编译者**。GitHub 上“多个 gsl5.jar”对应不同版本/分支/构建（3.1.7.1、3.1.9.1、3.1.9.2 等，大小/哈希不同），不能混用。
- **给我们的落地建议**：由你指定最终文件（推荐二选一）：
  - **A（与 Sophon 对齐）**：用 3.1.7.1 同源文件（sha256 `d7f47595…`），行为最接近 Sophon 验证过的组合；但该版本当前无官方 Release 下载，需要你提供文件；
  - **B（官方最新）**：用 3.1.9.2（sha256 `b071004c…`，76.6MB，2026-12-16），来源清晰、可校验；但版本较新（Web UI/AI Harness/NetCore 等），B0 需验证 `core.ApplicationContext`/`Cryption`/`Payload`/`ShellEntity` 反射 API、`list/help/test`、Payload Factory 生成与 `ApplicationConfig` 许可校验是否影响 headless 调用；如有差异在 adapter 层适配（不改业务语义）。
  - 无论哪个：B0 计算完整 sha256、读取 `RELEASE_TAG`、记录 `SOURCE.md`；保留 `GHOUL_GODZILLA_JAR` 覆盖与 `ghoul doctor` 校验。

#### 1.3.2 离线 JDK17 运行环境方案（Q1/Q7）

- **目标**：不依赖宿主是否装好完整 JDK；提供离线 JDK17（含 `java` + `javac`，编译自写 Java helper 需要 `javac`）。
- **解析顺序**（运行期与 doctor 一致）：
  1. `GHOUL_JAVA_HOME`/`GHOUL_JDK17_DIR` 指向的 JDK（含 `bin/java`、`bin/javac`）；
  2. 离线 JDK17 目录：`<dataDir>/tools/jdk17`（由部署脚本/安装包解压，或 `packaging/jdk17/` 部署物料）；
  3. 宿主 PATH 中同时存在 `java` + `javac`（当前宿主有 `java` 25、无 `javac`，B0 需确认/补装）；
  4. `mise` 管理的 JDK：调用现有 `runtime_ensure action=install_mise_tool spec=java@17` 或直接 `mise install java@17`（Q7 允许），并解析其 `java`/`javac` 路径；
  5. 都没有 → Godzilla/Payload Factory 返回明确可读错误并提示安装/配置；`ghoul doctor` 报缺失。
- **离线包来源**：B0 下载并固定一个 OpenJDK 17 LTS 发行包（建议 Eclipse Temurin 17，Adoptium，linux-amd64/arm64 tar.gz，记录版本/URL/SHA256/许可文本），解压到部署物料/`data/tools/jdk17`；**不默认提交进 git**（几十 MB 级，随部署包/缓存/安装脚本下载，或由你提供离线包）。若你已有指定离线 JDK17 包，以你的为准。
- **安全/健壮**：Java helper 仅用该 JDK17 的 `javac`/`java`，固定 `-cp gsl5.jar`，编译产物缓存到 `<dataDir>/tools/godzilla/bridge-<hash>/`，按 JAR sha256 + bridge 源码 hash 失效；超时/输出上限；不执行用户提供的 Java 源码；不接受任意 `-cp`。

### 1.4 依赖/工具链差异与新增前置

- **默认不新增 Go module**：YAML 用已有 `gopkg.in/yaml.v3`；DB 用 pgx；执行用 `internal/toolguard`；MCP 用 `mcphttp`/`norma/mcp`；不引 gin/eino/go-sqlite3/go-sdk/httpx。
- **新增运行前置**：Godzilla/Payload Factory（Godzilla 家族）需要 JDK17（离线/宿主/mise 兜底）与你提供的 `gsl5.jar`；suo5 模板与 Payload Factory（suo5 家族）不需要 Java/Python。
- **复用既有**：`internal/envcompat`、`internal/testdb`、`internal/toolguard`、`server/feature_flags.go`/`agent/feature_flags.go`、`hosttools`、`host_install_jobs`/`ghoul-hostd`、`shared`、`session`/`tunnel`/`taskproxy`、`server/artifacts.go`、`tools/manifest.go`、`cmd/ghoul/doctor.go`、`web/src/lib/{api,types}.ts`。
- **测试环境**：Q7 允许启动 `docker-compose.test.yml` 隔离 PG（库名 `ghoul_test_sophon_<batch>`，`GHOUL_TEST_PG_DSN` + `GHOUL_TEST_GUARD=1`）；禁止生产库；不联网（除本地 loopback fixture）；缺 JAR/JDK 用例显式 skip。
- **页面开关**：全部新开关进入 `settings`/`feature_flags`（env 优先 + DB fallback）并在页面呈现；见 2.7/2.8。

### 1.5 已核验 / 未验证

- **已核验**：Sophon clone/commit/许可/fork；README 与关键源码；Ghoul 现有 MCP/工具/共享/宿主/session/tunnel/taskproxy/artifacts 接口；`gsl5.jar` 版本/哈希/关键类/更新 URL；GSL5 上游 Release 资产哈希；suo5 上游逐字节一致；`docs/research/webshell-survey.md` 既有结论；当前 HEAD `a51b156` 与 bench 工作区改动。
- **未验证（待 B0/实现阶段）**：你最终提供的 `gsl5.jar` 版本/哈希/API 兼容性与 `ApplicationConfig` 许可校验在 headless 下是否干扰；JDK17 离线包下载地址/哈希；`actool.ToolContext`/run ctx 中 `RunInfo` 传递细节（`RunInfo{TaskID,SessionID,...}` 已有；B4 首步验证）；本计划所有实现均未开始。
## 2. 能力清单与落点（仅四块）

> 判定：**Native** = 原生实现（行为参考，不复制）；**Enhance** = 在 Ghoul 既有实现上增量增强；**Reuse** = 直接复用；**Out** = 本轮不做。
> 每行“参考行为”只列源落点用于说明规格；实现与测试全部自写。验收为第二阶段拟定，当前阶段未运行。

### 2.1 MCP 与本地工具（MCP 服务 / YAML 工具 / 动态 PATH / Agent 自主补齐）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关（页面可设） | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| M1 | 外部 MCP 服务 CRUD（stdio/http/sse）、args/env/url/enabled、tool_allowlist、`env:/file:` 引用、按 agent 可见性、skill 门控、deferred、工具缓存 | `handler/mcp.go:56-166`、`mcpclient/*`、`database/mcp_server.go`、`agent/mcp_discovery_tools.go` | **已有**（`mcp_servers`/`mcp_tools_cache`/`agent_visibility`/`mcphttp`/`norma/mcp`/`mcpdiscover.go`/`assembly.go`/MCP 页） | **Reuse**；不移植源发现层（Ghoul norma deferred 已替代）；只补 M2/M3/M4 | 现状 | — | 既有行为 | 既有 MCP 用例回归全绿；不新增第二套发现层/命名 |
| M2 | MCP 运行时状态（status/last_error/tool_count）与连接测试 `POST /api/mcp/{id}/test` | `handler/mcp.go:168-204`、`mcpclient/manager.go:84-139,186-202,223-254`、`database/mcp_server.go` | **缺**（无状态列/测试端点；refresh 失败不落状态） | **Enhance**：`mcp_servers` 追加状态列；复用 `connectMCP` 做测试（10–20s 超时），结果回写；UI 状态徽标/测试按钮；失败可重试但不自动轮询 | `db/schema.sql`（`ADD COLUMN IF NOT EXISTS`）；`server/mcpdiscover.go` `testMCPConnection`；`server/server_mgmt.go`；`server/server.go` 路由；`web/.../system/mcp/page.tsx` | B1 | 只读/显式测试；不改保存/刷新语义 | `go build/vet ./db ./server ./agent`；隔离库 `db/server` MCP 用例；mock MCP 测试成功/失败落状态；旧库幂等；`web tsc`/`build:static` |
| M3 | 按 MCP 工具启停（`mcp_tool_settings`） | `database/mcp_tool.go`、`handler/mcp.go:226-348` | **部分**：仅 server 级 `tool_allowlist`/`agent_visibility`；`mcp_tools_cache.schema` 未写；无全局按工具开关 | **Enhance**：追加 `mcp_tool_settings` 表；发现/装配时过滤；`GET/PUT /api/mcp/tools`；UI 工具行开关；**不做** capability 标签（Ghoul 无对应策略，默认 `destructive` 会误伤）；发现时可选写 `mcp_tools_cache.schema` | `db/schema.sql`；`db/config.go` 或新 `db/mcp_tool.go`；`server/mcpdiscover.go`/`assembly.go`；`server/server.go`；`web/.../system/mcp/page.tsx` tools tab | B1 | 未设置=启用（保持现状）；禁用工具不进 Agent 工具列表 | 设置 `enabled=false` 后 `connectMCP`/`AugmentTools` 不返回该工具；未设置时工具列表逐字节不变；API 校验 1–500 项/名称存在；隔离库；`web tsc --noEmit` |
| M4 | MCP 增强（全做）：并发限制（每服务/全局）、`structuredContent` 透传、只读工具清单 API、`mcp_tools_cache.schema` 写入 | `mcpclient/manager.go:302-358`、`mcpclient/client.go:320-347`、`agent/tool_inventory.go` | 缺并发/structuredContent/统一 inventory（`mcp_tools_cache.schema` 未写） | **Enhance（纳入）**：(1) 并发闸：每服务/全局信号量，0=不限；超过时排队/超时返回可读错误；(2) `structuredContent` 仅当上游返回时按固定约定追加，无字段输出逐字节不变；**不复制**源 `sophon_structured_content` 标记/HMAC 名称与算法（用 Ghoul 自有格式/自写测试）；默认关闭、页面可开；(3) 只读 `GET /api/mcp/tool-inventory` 汇总直接/延迟/MCP/平台工具与参数；(4) `mcp_tools_cache.schema` 发现时写入 | `server/assembly.go`/`mcphttp`/`norma/mcp` 包装；`db/config.go`；`server/mcp_inventory.go`（新）；`server/server.go`；`web/.../system/mcp/page.tsx`（并发/structuredContent/清单） | B1 | `GHOUL_MCP_MAX_CONCURRENT_PER_SERVER=0`（不限）、`GHOUL_MCP_MAX_CONCURRENT_TOTAL=0`（不限）；`GHOUL_MCP_STRUCTURED_CONTENT=off`（默认关闭，保持现有输出）；inventory 只读 | 单测并发上限（0=不限、超限拒绝/排队、超时）；structuredContent 开启后不丢且超长仍截断、关闭时逐字节一致；inventory 只读聚合；隔离库；`web tsc`；关闭态 MCP 测试全绿 |
| Y1 | YAML 工具定义加载：`name/command/args/enabled/short_description/description/parameters`（`flag/positional/format/options/default/template`）、`environment`、`timeout_seconds`、`requires_binaries/requires_python/requires_capabilities`、`allowed_exit_codes`；生成 JSON Schema | `toolrunner/loader.go:14-200`、`tools/README.md`、`tools/*.yaml`（24） | **缺**（现有自定义工具为 DB `tools.exec` 的 `{param}` 模板） | **Native**：新包 `localtools/`（`Definition`/`Parameter`/`LoadDir`/`InputSchema`/`Summary`）；只认 `.yaml`（与源代码一致）；定义目录 `GHOUL_TOOLS_DIR`（默认空=不加载）；非法 env/超长 timeout 归一化/跳过缺 name/command 项；short_description 用于模型可见描述，完整 description 保存在定义/清单，可通过只读 `tool_help`（可选）或页面查看 | `localtools/loader.go` 等；`tools/definitions/` | B2 | `GHOUL_YAML_TOOLS=off`；`GHOUL_TOOLS_DIR` 空；启用 `on` 或 `reviewed`（页面开关+目录输入） | `go test ./localtools`（解析/排序/跳过/非法 env/timeout 上限/空定义）；关闭态工具列表不变 |
| Y2 | 参数→argv 映射（flag/positional/combined/template/options/default/bool/additional_args/scan_type） | `toolrunner/executor.go:531-800`、`tools/nmap.yaml` | **缺**（`customtool.renderTemplate` 仅 `{param}` 字符串替换） | **Native**：`localtools/args.go` `BuildArgs` 直接产 argv、**不经 shell**（执行类工具按其定义显式用 `sh -c`）；模板仅用于审批展示；`additional_args` 仅白名单工具开放；`scan_type` 仅 nmap 语义；选项枚举/默认/布尔 false 省略 | `localtools/args.go` | B2 | 随总开关 | 表驱动单测：flag/位置/合并/template/枚举/default/`false` 不出现/引号解析/scan_type；含空格/引号/`$(...)` 参数不被外层 shell 解释 |
| Y3 | YAML 工具执行：workspace 约束、env、超时、输出上限、进程组、allowed_exit_codes、grep/rg 无匹配；**含执行类定义** | `toolrunner/executor.go:45-235,337-410`、`process_budget_linux.go`、`cmd/tool-runner/main.go:92-180`、`tools/{exec,execute-python-script,install-python-package}.yaml` | 有 `internal/toolguard`；**缺** YAML 执行器/参数引擎/定义 | **Native + Reuse**：执行走 `internal/toolguard`（超时/内存/PID/输出上限/进程组）；补齐 `timeout_seconds`（收紧上限）、`environment` 白名单、`allowed_exit_codes`、`/tmp`→workspace（仅声明时）、grep/rg 无匹配不判错（可选）；**执行类纳入**（自写定义/脚本，不复制源）：(1) `exec`：`sh -c` + `command` 位置参数 + `shell` 白名单（sh/bash），工作目录强制当前 workspace，超时/输出上限，**与 Bash 走同一 `toolguard`/拦截/审批链**，不提供绕行；(2) `execute-python-script`：脚本内容位置参数，使用 Ghoul 共享 uv Python/venv（`GHOUL_PYTHON`/shared uv，不使用 `~/.sophon/venvs`），`toolguard` 执行；`env_name` 兼容参数映射到共享 venv/任务 venv（偏差记录）；(3) `install-python-package`：包名位置参数，优先复用 `runtime_ensure`/共享 uv 安装，不另建 venv；均受 `GHOUL_YAML_TOOLS` + 拦截/审批约束；同时保留 Bash/`script`/`runtime_ensure` 原路径 | `localtools/exec.go`；`tools/definitions/{exec,execute-python-script,install-python-package}.yaml`（自写）+ 可选包装脚本；`internal/toolguard`；`server/agent` 拦截钩子 | B2 | 随总开关；执行类工具默认随 `GHOUL_YAML_TOOLS=off` 不注册；开启后仍受 guard/审批/超时/输出约束 | 超时/截断/env 白名单/工作目录越界拒绝/退出码/无匹配/执行类拦截审批/`shell` 非法值拒绝；`go vet ./localtools`；关闭态 Bash/script/runtime_ensure 不变 |
| Y4 | YAML 工具暴露与绑定（不起独立 MCP 进程） | `cmd/tool-runner/main.go`、`app.go:639-720`、`tools/README.md` | Ghoul 直接消费 norma `CoreTool`；无 go-sdk | **Native 设计**：每个 YAML 定义生成 `CoreTool`；经 `tools` 表 `kind=yaml` seed 行 + `hostTools()` 注入（获得按 agent 绑定/描述覆盖/启停/deferred）；`ToolResolve` 对无行工具放行的语义不改，因此必须 seed + 绑定；key 与内置/自定义工具冲突时默认拒绝并报错，不做静默覆盖；不新增 go-sdk/子进程/端口；外部 MCP 如需暴露 YAML 工具后续扩展既有 `/mcp`（本轮不做） | `server/orchestration.go` `hostTools`；`server/assembly.go`；`db/schema.sql`（`tools.kind` 无 CHECK，无需改列）；`tools` seed | B2 | 默认 off；启用后默认仅绑定 agent 可见 | 关闭态 `hostTools`/工具集不变；开启后仅绑定 agent 可见；无新进程/端口；装配单测 |
| Y5 | YAML 工具自检（命令存在/`requires_binaries`/`requires_python`/`requires_capabilities`/脚本路径） | `toolcatalog/inventory.go:49-249`、`handler/mcp_doctor.go:290-575` | **缺**（有 `tools/manifest`、`runtime_doctor`、`ghoul doctor`） | **Native**：`localtools/doctor.go` + 扩展 `cmd/ghoul/doctor.go` + `/api/hostenv/status`；capability 用 `CapEff` 粗检或跳过；只告警不阻断启动 | `localtools/doctor.go`；`cmd/ghoul/doctor.go`；`server/shared_api.go` | B2 | 只读 | 缺 binary/python 返回 pending；doctor 输出；不阻断启动 |
| Y6 | YAML 定义内容（首批审核子集，含执行类） | `tools/*.yaml`（24）+ `customTools/definitions`（3） | 无 YAML 定义；部分工具由 hosttools 安装 | **Native 重写**：自写简短描述/示例，不抄 Sophon 文案；URL/sha256/version/license 逐条向上游核对；首批：执行类 `exec/execute-python-script/install-python-package` + 常用只读/扫描类 `nmap/httpx/nuclei/naabu/katana/sqlmap/ffuf/dirsearch/wafw00f/jadx` 等（按 Q4/Catalog 可安装/已装情况调整，缺工具自检提示）；Godzilla/Payload Factory/suo5 用原生工具而非 YAML（W1–W7）；`customTools` 的 bypass-403/dnslog/host-collision 本轮不移植（不在点名四块，provenance 未审） | `tools/definitions/*.yaml` | B2 | 仅 `reviewed` 白名单；默认 off | YAML 解析/自检；逐条来源/哈希/许可记录；不复制源文案检查 |
| P1 | 动态 PATH（session/project/global 目录注入 Bash 与工具子进程；不写 `.bashrc`/profile/容器环境） | `agent/tool_provisioning.go:307-364`、`toolrunner/executor.go:365-384`、`service.go:3236` | **缺**；`RuntimeEnv` PATH 只有 venv/uv/mise+系统；`data/tools`/注册目录不在 PATH；`shell` kind 仅追加 Bash 描述 | **Native + Enhance**：新增 `agent.ToolPathProvider`（仿 `ToolAugment`/`ToolResolve` 全局钩子）；`RuntimeEnvWithToolPaths` + 4 个 `BashEnv` 调用点 + `tool_run`/YAML/`customtool` 子进程 env；顺序 `session→project→global→<dataDir>/tools→<dataDir>/tools/bin→GHOUL_TOOLS_PATH_EXTRA`（去重、仅存在目录、拒绝 `..`）；不写 shell rc；**生效条件**：`GHOUL_AGENT_TOOL_REGISTRY=on` 时注入注册路径+工具目录+extra；若 registry 关闭但 `GHOUL_TOOLS_PATH_EXTRA` 非空，仅注入 extra（显式）；两者默认空/关 → PATH 逐字节不变 | `agent/runtime.go`；`agent/{worker,planner,mainagent,chat}.go`；`server/assembly.go`；`agent/assembly.go` 钩子 | B2 基础钩子；B4 接注册表/目录 | `GHOUL_AGENT_TOOL_REGISTRY=off`、`GHOUL_TOOLS_PATH_EXTRA` 空；页面开关 | 无路径时 `RuntimeEnv` 输出逐字节一致；顺序/去重/目录存在/拒绝 `..`；隔离库；`go vet ./agent ./server` |
| P2 | 统一工具结果协议、toolerror/tool_outcome、轮次缓存、tolerantTool | `agent/tool_result.go`、`tool_turn_cache.go`、`internal/toolerror` | 缺；Ghoul 用 norma harness/`guardPanic`/`tool_usage`/`xlog` | **Out/Skip**：不在点名四块；会改变 transcript/结果语义；以自写测试/既有日志为准 | — | — | — | — |

#### 2.1.1 为什么需要 YAML 定义层（回答 Q6：Agent 不是直接调用工具吗？）

**Agent 确实直接调用这些 YAML 工具**——YAML 不是“绕过 Agent”或额外的一跳，而是**工具定义层**。在 Sophon 里，`sophon-tool-runner` 启动时读取 `tools/*.yaml`，把每个 YAML 转成 MCP 工具（名称/描述/JSON Schema），Agent 像调用任何 MCP 工具一样调用它，runner 再把参数映射成 argv 执行命令。在 Ghoul 里我们省掉 MCP 子进程，直接把每个 YAML 定义转成 norma `CoreTool`，Agent 调用方式完全一样。因此“直接让 Agent 调 YAML 工具”与“需要 YAML 定义层”并不矛盾：YAML 就是让 Agent **不用每次手写 Bash 参数**就能调用外部 CLI 的声明式定义。

源项目做这层的目的/好处（结合其实现）：
1. **新增外部工具不用写/编译 Go 代码**：一个 YAML 文件声明 `command/args/parameters/environment/timeout_seconds/requires_*`，就能把 nmap、sqlmap、httpx 等 CLI 注册成有 schema 的工具；新增/改参数/调默认值只需改 YAML（数据），不必发版改代码。
2. **结构化参数映射、减少模型乱拼命令**：YAML 支持 flag（`-u value`）、positional、combined（`--flag=value`）、template、枚举 `options`、默认值、布尔、`additional_args`、`scan_type`；runner 把模型给的结构化参数转成 argv，比让模型从长描述里拼 Bash 更稳定、可校验（枚举/必填），且默认值可集中维护。
3. **安全与一致性边界**：argv 直传不经外层 shell（除 `exec` 这类显式 shell 定义）；统一超时上限、输出上限、工作目录约束（`/tmp` 重写）、环境变量白名单、`allowed_exit_codes`、grep/rg 无匹配不判错；`requires_binaries/python` 自检；在 Ghoul 全部走 `toolguard`+拦截/审批，消除每个工具各自实现的差异。
4. **上下文与发现效率**：`short_description` 给工具列表/模型省 token；完整 description/参数说明可放定义/页面/`tool_help`；工具目录可枚举、可审核、可绑定到 agent；同时**不是白名单**——Agent 仍可用 Bash 自行下载/构建/运行未收录工具。
5. **与工具补齐闭环配合**：`tool_probe` 发现缺工具 → `tool_catalog_ensure` 走 Catalog 安装/校验 → 或 Agent 自行下载/构建 → `tool_register`/`tool_env_add_path`；YAML 定义提供稳定、可审核的常用工具面，Catalog/Registry 处理“平台未预置”的工具。
6. **Sophon 选择独立 MCP runner 的原因与 Ghoul 取舍**：Sophon 用独立 stdio MCP 进程便于统一走 MCP、进程隔离/回收（`procwrap`）和外部客户端复用；代价是多一个进程/协议层/依赖（go-sdk）与调试成本。Ghoul 的 Agent 本身直接消费 norma `CoreTool`（无需 MCP 中转），所以保留 YAML 定义层、去掉 MCP 子进程：收益（声明式、schema、统一执行/审批）保留，复杂度降低；代价是少了独立进程隔离（由 `toolguard`+进程组/超时/输出上限覆盖）。特殊工具（Godzilla/Payload Factory/suo5 管理）需要复杂协议/Java 桥/状态机，用原生 Go 工具（B5–B7）而非硬塞进 YAML；YAML 面向外部 CLI 包装与执行类工具（`exec`/python/install）。

### 2.2 WebShell 与隧道（Godzilla 官方协议桥 / Payload Factory / suo5 SOCKS5 隧道管理）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关（页面可设） | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| W1 | Godzilla 官方协议桥：你提供的 `gsl5.jar` 官方 Payload/Cryption；`operation ∈ list/help/test`；阶段错误 + key 指纹 + `auto/official` 不降级；URL/headers/TLS/超时校验 | `tools/GodzillaBridge.java:25-292`、`godzilla_client.py:414-666`、`godzilla.yaml`、`customTools/vendor/godzilla/gsl5.jar` | **无** Godzilla 协议；`session` 仅一句话/加密马；既有调研要求不复制无许可 GodzillaSuper；但 Ghoul 有 session/tunnel 框架 | **Native**：Go driver 调用**自写 Java helper**（反射 `gsl5.jar`，不抄源）；`list` 从 jar 动态列 payload/cryptor，`help` 含参数说明，`test` 做官方协议验证；phase ∈ `configure/cryptor_init/cryptor_check/payload_init/payload_test/basics_info/alive`；`key_fingerprint=sha256(secretKeyX)[:16]`（仅审计/脱敏，不回显 key）；`auto/official` 失败不降级 simplified（**不做 simplified**）；TLS 默认校验（反源默认 false，允许页面/显式配置+审批放开）；URL 仅 http/https、headers 禁 CRLF、超时 0.5–120s；Java helper 由离线 JDK17（或宿主/mise）`javac -cp gsl5.jar` 编译并缓存（按 jar sha256 + bridge 源码 hash 失效），仅固定 classpath，不接受用户路径；工具名 **`webshell_godzilla`** | 新 `godzilla/`：`jar.go`（解析/校验/doctor）、`bridge.go`（JDK17 解析/javac/java 缓存/调用）、`catalog.go`、`probe.go`、`errors.go`；`server/webshell_godzilla.go`；`packaging/godzilla/`（gsl5.jar 由你提供 + 自写 `GodzillaBridge.java` + SOURCE/LICENSE）；`cmd/ghoul/doctor.go`；`Dockerfile`/`install.sh`（JDK17） | B6 | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_GODZILLA=off`（`on` 显式）；`GHOUL_GODZILLA_JAR` 空（为空按 `<dataDir>/tools/godzilla/gsl5.jar` → `packaging/godzilla/gsl5.jar`）；`GHOUL_GODZILLA_TLS_VERIFY=true`；无 jar/JDK 时明确错误不崩溃 | 无 jar/JDK 时用注入 seam 跑单测；有 jar/JDK 时测 `list/help` 与阶段错误（本地 httptest 假端点，不连真实目标）；URL/headers/CRLF/TLS/超时/不降级/key 指纹稳定且不含明文；隔离库；`go vet`；冒烟（有 jar 时 doctor/help；无 jar 时提示） |
| W2 | Godzilla 接入 Ghoul 立足点会话（复用 `session_exec/read/write/recon`、`tunnel_deploy`、`tunnel_teardown`、taskproxy） | 源为独立 MCP 工具；Ghoul `session.Session` 抽象 + `sessions` 表 + 会话工具 | 缺 | **Native + Enhance（Q3 按推荐）**：工具名 **`webshell_godzilla`**（list/help/test）；实现 `session.Session` 的 Godzilla 驱动（`Test/Exec/ReadFile/WriteFile/Close`）；`sessions` 新 kind（`godzilla_php/jsp/aspx` 或 `kind=godzilla`+`lang`，以现有表新增分支）；`SessionStore` AES-GCM 存 secret；`initSessions` 恢复；**`register_session` 增 `driver` 参数**（默认现有；`driver=godzilla` 时接受 url/password/secret_key/payload/cryptor/language/encoding/headers/timeout/tls_verify）；启动陈旧探活复用 `startupProbeStale`；既有 `session_*` 与 `tunnel_deploy(adapter=suo5)` 对 Godzilla 会话直接可用；`generate_webshell` 原样保留；提示词/拦截中不存在的 `godzilla`/`shell_test` 引用改为实际工具名（`webshell_godzilla`/`register_session`） | `session/godzilla*.go`；`db/sessions.go` kind 分支；`server/session.go` `initSessions`/`registerSessionTool`/`sessionTools`；`server/tunnel.go` 无需改（经 `sessReg`）；`server/trace_cleaner.go`/`agent/trace_cleaner.go`/`agent/worker_domain_templates.go`/`server/intercept_planner_seed.go` 名称对齐 | B6 | 关闭时既有 session 工具/恢复逐字节不变；`GHOUL_WEBSHELL_ENABLED=false`/`GHOUL_WEBSHELL_GODZILLA=off` 时不注册 Godzilla 驱动/工具 | 单测（httptest/注入 driver）：注册→`session_exec/read/write`→`tunnel_deploy(suo5)` 用 fake 走通；重启恢复/陈旧探活；secret 加密且不回显；URL 校验；既有 session 测试全绿；隔离库 |
| W3 | Payload Factory 交付物：Godzilla WebShell + suo5 服务端脚本 + `client-config/verify/start_tunnel/request.http/metadata/report` | `payload_factory.py:29-646`、`payload_factory.yaml` | **无**；Ghoul 有 `generate_webshell`（自研加密马，内联返回 content+key）与 `RecordArtifact` | **Native**：新 `payloadfactory/` 包 + `server/webshell_payload.go`（工具 **`payload_factory`**）。Godzilla 家族调自写 Java helper（`gsl5.jar`）；suo5 家族复制 MIT 模板；支持矩阵：Godzilla java jsp/jspx、csharp aspx/ashx、php、asp；suo5 java jsp、csharp aspx、php、javascript js。产物：Shell 文件、`client-config.json`、`verify.py` 等价验证脚本（自写/或说明）、`start_tunnel.py` 等价启动脚本（自写）、`request.http` 参数化模板、`metadata.json`（来源/版本/commit/jar sha256/shell sha256/bytes/时间）、`report.md`（明确未验证、不伪造证据）；`artifact_id`=UTC 时间戳+随机；目录 0700/文件 0600；写 task workspace；**按 Q5**：默认不把明文 password/secret_key 返回 Agent/日志（存服务端/0600 artifact/`SessionStore`；Agent 拿 path/id/掩码）；`client-config.json` 仅服务端/workspace 0600，不自动登记 `RecordArtifact`/不共享；登记 `RecordArtifact` 的为 Shell、`metadata.json`、`report.md`（≤20MB/文件）；`request.http` 不使用“假上传包”占位；如需兼容源返回明文用页面开关 `GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off` 显式开启 | 新 `payloadfactory/`（`factory/godzilla/suo5/provenance/report`）；`server/webshell_payload.go`；`server/session.go` 工具注册；`server/artifacts.go` 复用；`session/session.go` 关联 | B7 | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；Godzilla 家族需 `GHOUL_WEBSHELL_GODZILLA=on` + jar；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`；默认不生成文件；不替代 `generate_webshell` | 单测（`t.TempDir()`）：suo5 组合不依赖 Java；Godzilla 有 jar/JDK 时（否则显式 skip）；0600/0700；metadata sha256 与实际一致；suo5 metadata 含 `zema1/suo5` v2.2.0/`6904c18…`；unsupported 组合结构化错误；路径穿越/非法 URL/CRLF 拒绝；secret 不进输出/日志/报告（默认）；artifact 落库/配额；隔离库；`go vet` |
| W4 | Godzilla Shell 生成（JSP/JSPX/ASPX/ASHX/PHP/ASP） | `GodzillaGenerate.java:15-160`、`payload_factory.py:391-496` | 无 | **Native**：通过自写 Java helper 调用 gsl5 的官方生成器；生成失败返回阶段/原因；不支持的 cryptor/容器明确报错；产物/哈希写入 metadata；不复制源 Java 代码 | 同上（B7） | B7（依赖 B6） | 随 W3 | 生成物静态断言（长度/密码引用/格式）；metadata；无真实请求；无 jar/JDK 时 skip 明确 |
| W5 | suo5 服务端模板 + 清单/安装/校验 | `customTools/vendor/suo5/*`（v2.2.0 `6904c18…` MIT）、`tools/catalog/suo5.yaml` | **实际缺口**：`data/tools/suo5-payloads` 空；`tools-manifest` 未钉 payload 哈希/version/arm64；只支持 php/jsp/aspx，缺 js | **Native/Reuse**：从上游 zema1/suo5 v2.2.0 取 `suo5.jsp/php/aspx/js` + LICENSE + SOURCE.md + sha256；放 `packaging/suo5-payloads/`，安装到 `data/tools/suo5-payloads/`；`packaging/tools-manifest.json` 补 `version:2.2.0`、arm64 sha256、payload 哈希、`--help` verify；`Suo5PayloadFile` 支持 php/jsp/aspx；`suo5.js` 随包但不进会话映射（待 Node 支持）；`cmd/ghoul/doctor.go` 校验；`install.sh`/`update.sh` 安装模板 | `packaging/suo5-payloads/*`；`packaging/tools-manifest.json`；`install.sh`/`update.sh`；`cmd/ghoul/doctor.go`；`tunnel/suo5.go` | B5 | 既有隧道默认；无新危险开关；沿用 `GHOUL_SUO5_PAYLOADS_DIR` | `sha256sum` 与 manifest 一致；`go test ./tools ./cmd/ghoul ./tunnel`；`ghoul doctor` 齐备 OK/缺 warn；隔离库 `server -run TestSuo5` |
| W6 | suo5 SOCKS5 隧道管理（自适应等待、CLI 参数、help/状态、registry/catalog 解析、代理门控） | `suo5_manager.py:312-527`、`suo5.yaml`、`README.md:188` | **已有更强受管隧道**：`tunnel/`（DB 台账/端口池/健康/重连/teardown/socks CONNECT 决定性验证/RoE/MITM 热切换）+ `server/tunnel.go` + `taskproxy.go`；缺模板/参数/等待/resolver/help | **Enhance/Reuse（不移植 Python manager）**：(1) 自适应等待 `min(60,max(15,5,timeout*(retry+1)+5))`；(2) `tunnel_deploy` 扩展 `timeout/retry/mode/method/headers/ua/no_gzip/no_browser_headers/debug`（默认 timeout=5/retry=1/mode=auto/method=POST，旧行为不变）；`--auth` 必启、`--listen 127.0.0.1:<port>`；(3) `--proxy` 受页面开关 `GHOUL_TUNNEL_ALLOW_PROXY`（默认 off，防绕 RoE/出口）；(4) suo5 二进制解析：`GHOUL_SUO5_PATH` > registry（session→project→global，名为 `suo5`）> catalog 安装（`<dataDir>/tools/suo5`）> 默认 `data/tools/suo5`；模板：`GHOUL_SUO5_PAYLOADS_DIR` > catalog/shared > `data/tools/suo5-payloads` > `packaging/suo5-payloads`；(5) 新增只读 **`tunnel_help`**（参数说明、当前 suo5/template 解析路径、可用性；不返回 auth）；(6) 不复制 detached/`.suo5` 状态/Python manager；既有 `OnStateChange→RefreshTaskProxy` 不变 | `tunnel/suo5.go`（`suo5UpWait` `:41`、`Suo5Args` `:96`、`PlanSuo5`、`deploySuo5Into`）；`tunnel/plan.go`（`Plan` 追加 omitempty 字段，兼容旧 `deploy_params`）；`server/tunnel.go` `tunnelDeployTool` schema/传参、`initTunnels` resolver、`tunnelHelpTool`；`server/taskproxy.go` 复用 | B5（B4 提供 registry 解析接口；B5 先支持 env/catalog/default，B4 后接 registry） | 既有 `tunnel_*` 行为/台账不变；新参数默认同旧；`GHOUL_TUNNEL_ALLOW_PROXY=off`；registry 未启用时忽略 registry | 单测等待公式（`startupWait(5,1)>=15`、`startupWait(20,2)<=60`）；`Suo5Args` 表驱动；旧 `deploy_params` 兼容；fake suo5 脚本测自适应等待/teardown 无残留；参数校验（proxy/header CRLF/长度）；resolver 优先级；隔离库；`go vet`；`tunnel_help` 不泄露 auth |
| W7 | suo5 Catalog 条目与 Agent 自补齐 | `tools/catalog/suo5.yaml` | 部分（manifest 已有相同 amd64 sha `629dc3e5…`） | **Enhance**：B3 加入 `suo5` catalog manifest（release binary + payloads）；`tool_probe`/`tool_catalog_ensure` 检查/安装；`tool_register` 可登记自编译 suo5，隧道 resolver 使用；`tool_catalog_verify`/doctor 校验模板 | B3/B5 钩子 | B3/B5 | 随 Catalog/Registry | Catalog 安装→verify→tunnel 可用；registry 自定义 suo5→tunnel 使用；doctor；测试见 B3/B4/B5 |
| W8 | `GodzillaProbe.java` / Python `simplified` / detached `suo5_manager` / per-conversation `.suo5` 状态 | `GodzillaProbe.java`、`godzilla_client.py:299-411`、`suo5_manager.py` | 无 | **Out**：死代码/旧兼容/与 Ghoul session 加密马重复且更弱/与受管台账冲突；不实现 | — | — | — | — |
### 2.3 Tool Catalog（已审核工具的快速安装/校验/版本管理，不限制 Agent 自行下载）

> Q4 确认：**优先 GitHub Releases 二进制**；源码构建仅作兜底/可选能力（默认 OFF），不要求为常用工具从源码编译；接受安装根 `<dataDir>/tools`、状态 `<dataDir>/.catalog`。

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关（页面可设） | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| C1 | 钉版 manifest 与严格校验：HTTPS-only（loopback 例外）、sha256、zip/tar 安全解包（路径穿越/符号链接/大小上限）、状态机（installed/missing/not_executable/update_required/checksum_mismatch/verify_failed/unsupported）、安装状态文件、目录确定性哈希 | `toolcatalog/catalog.go:34-121,131-310,461-560,616-1016`；`tools/catalog/*.yaml`（13） | **缺**；`hosttools` 是硬编码 apt/github/python 列表，GitHub 安装拉 latest 且不校验 sha256；`tools/manifest`+`ghoul doctor` 只做事后校验 | **Native**：新包 `toolcatalog/`；manifest 目录 `GHOUL_TOOL_CATALOG_DIR` 默认 `<BaseDir>/packaging/tool-catalog`（YAML）；安装根 `GHOUL_TOOL_CATALOG_ROOT` 默认 `<dataDir>/tools`（与 tunnel/tools-manifest 对齐）；状态 `<dataDir>/.catalog/<name>.json`；下载重定向仅 HTTPS/loopback；sha256 必填；解包安全；复用 `tools.Check` 做已部署校验；**不替换 `hosttools`** | 新 `toolcatalog/{catalog,manifest,archive,state,verify}.go`；`packaging/tool-catalog/*.yaml`；`cmd/ghoul/doctor.go` | B3 | 只读 `status/verify` 可用；**install 仅显式操作 + confirm**；不自动安装/升级（force 显式） | `go test ./toolcatalog`：manifest 校验/弱 URL/重定向降级/zip 路径穿越/符号链接/超限/sha 不匹配不落地/状态转换/篡改检测；本地 loopback 安装 fixture；`go vet` |
| C2 | 二进制安装（Releases）+ 源码构建兜底：`copy`/`go`/`autotools`（configure/make；含 `hydra`/`john` 参数）/`ruby`；源码缓存；`<root>/bin/<cmd>` wrapper；`python` 模式 `PYTHONPATH`；`setcap` 仅 `cap_net_bind_service/net_admin/net_raw` | `toolcatalog/build.go:32-100,276-459,461-692`；`tools/catalog/{hydra,john,ksubdomain,impacket,sqlmap,wafw00f}.yaml` | **缺**；`hosttools` 仅 apt/github/python | **Native**：**默认 manifests 全部走 `artifacts`（GitHub Releases 二进制，按 linux-amd64/arm64 + sha256 + archive/member/destination）**；源码构建 recipes（copy/go/autotools/ruby）保留为兜底/可选能力，仅当某工具无可用 release 时启用，默认 `GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`；仅内置 manifest 固定 recipe；**不接受请求传 URL/命令/目标路径**；固定 argv 不拼 shell；源码缓存 `<dataDir>/tool-catalog-cache/<sha256>`；wrapper `<dataDir>/tools/bin/<cmd>`；`setcap` 需显式开关/root（经 `ghoul-hostd`）；GPL 系如需源码构建先复核；Python 类工具（sqlmap/wafw00f/impacket）优先复用现有 `hosttools`/共享 uv 安装，或 pinned source `copy` 包装（不编译），不作为默认 release catalog 必需项 | `toolcatalog/artifact.go`+`build.go`；`server/tool_catalog.go`；`hosttools`/`cmd/ghoul-hostd` 扩展 | B3 | 源码构建 `GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`（页面开关）；开启后仍需 confirm；构建/安装在 `dataDir` 下（无需 root）；`setcap`/系统路径走显式开关+hostd | fake toolchain + 本地 tar/zip 单测各 recipe/缓存/原子替换/失败清理；`validateBuildSpec` 表驱动（路径越界/未知 recipe/弱 URL/目标越界拒绝）；release artifact 安装/校验用本地 loopback fixture；不联网测试 |
| C3 | 版本/状态与 verify API：`GET /api/tools/catalog`、`GET /api/tools/catalog/{name}`、`POST /api/tools/catalog/{name}/verify` | `toolcatalog/catalog.go:58-81,312-399`；`handler/mcp_catalog.go:13-75` | 缺 | **Native**：状态机与 `verify`；只读；不自动升级；页面显示版本/来源/状态/许可 | `toolcatalog/`；`server/tool_catalog.go`；`server/server.go` 路由 | B3 | 只读；不自动升级 | 状态转换/篡改/缺文件/不可执行/unsupported 单测；API 200/4xx；未认证 401 |
| C4 | 安装长任务：执行、日志、取消、重启恢复 | 源同步 HTTP（5min client）无 job 表 | Ghoul 有 `host_install_jobs` + `hosttools.Installer` + `cmd/ghoul-hostd`（异步/日志/取消/`RecoverHostInstallJobs`） | **Reuse/Enhance**：catalog install/build 复用 `host_install_jobs`（新 kind `catalog-install`/`catalog-build`）；本地写 `dataDir` 的安装走本地 runner；需特权（系统路径/`setcap`）走 `ghoul-hostd`；不建第二套 job 表 | `server/tool_catalog.go`；`hosttools/installer.go` 或新 `toolcatalog/jobs.go`；`server/shared_api.go`（jobs 查询/取消复用）；`cmd/ghoul-hostd` | B3 | 安装/构建需显式确认；不后台自动更新 | 隔离库：job 落库/状态流转/重启 `interrupted`/取消/日志；`hosttools` 既有测试回归；失败清理 |
| C5 | HTTP/UI：catalog 列表/状态/版本/安装/校验/job 日志；只收 `{name, force, confirm}`，不接受 URL/命令/目标路径；页面显示许可/来源 | `handler/mcp_catalog.go`；`tools/*.yaml` 文档 | 无；已有 `system/hostenv` + `system/tools` 页 | **Native**：`server/tool_catalog.go` handler + 路由；UI 在 `system/hostenv` 加「Tool Catalog」区块（状态/版本/许可/安装/校验/job 日志，复用 HostInstallJobs），页面加源码构建开关/Agent 安装开关；env 脱敏；未启用/未确认 4xx；未认证 401 | `server/tool_catalog.go`；`server/server.go`；`web/.../system/hostenv/page.tsx`（+ `system/settings` 开关）；`web/src/lib/{api,types}.ts` | B3 | 未确认 install 4xx；默认只读；按钮受页面开关控制 | handler 单测（confirm/force/name 校验/不接受 URL）；未认证 401；`web tsc`/`build:static`；冒烟 |
| C6 | Agent 侧 `tool_catalog_status/install/verify/ensure`（ensure：已装→already_available；不可装→not_installable + 提示自行下载/构建/注册；不限制 Agent） | `agent/tool_catalog_tools.go:12-162`；`handler/mcp.go:148-159` | 缺；有 `runtime_status`/`runtime_ensure`（Python/mise/apt）但无 catalog | **Native**：`server/tool_catalog_tools.go`（norma `CoreTool`）；`orchestration.go` seed 绑定（mainagent/worker/planner/auto 按需）；`install` 必须 `confirm=true` 且受页面/环境 `GHOUL_TOOL_CATALOG_AGENT_INSTALL` + 拦截/审批约束；`ensure` 不可装时明确提示可继续用 Bash 下载/构建 + `tool_register`；与 `runtime_status`/`runtime_ensure` 互指但不替换 | `server/tool_catalog_tools.go`；`server/orchestration.go` seed；`server/assembly.go` | B3 | `GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`（Agent 默认只能 status/verify）；开启仍需 confirm + 审批；不限制 Bash 自行下载 | 单测 confirm 缺失拒绝/not_installable/already_available/已装返回；seed/绑定/关闭态工具列表不变；隔离库 |
| C7 | 与既有 `hosttools`/`tools-manifest`/`runtime_ensure`/`doctor` 并存与并集展示 | `hosttools`（29 项）、`packaging/tools-manifest.json`、`cmd/ghoul/doctor.go` | 已有 | **Reuse/Enhance**：不替换 apt/pip/uv/mise；`hostenvStatus`/`runtime_status` 返回 `hosttools + catalog + registry` 并集（只读）；`ghoul doctor` 增加 catalog manifest/JAR/JDK/suo5 模板/已装工具校验；`packaging/tools-manifest.json` 补 suo5 模板/payload 哈希；catalog 安装落 `<dataDir>/tools` 与 manifest 对齐；缺失只 warn 不阻断 | `server/shared_api.go` `hostenvStatus`；`server/runtime_tools.go`；`tools/manifest.go`；`cmd/ghoul/doctor.go`；`packaging/tools-manifest.json` | B3 | 既有行为不变 | `hosttools`/`runtime` 测试回归；hostenvStatus 并集断言；doctor 校验齐备 OK/缺文件 warn；隔离库 |
| C8 | 不把 Catalog 当白名单；Agent 可自行下载/构建 | `README.md:127-141` | Ghoul Bash/自定义工具/`runtime_ensure` 已满足 | **保持不变量**：Catalog 只是已审核快速路径；不限制 Bash/`create_custom_tool`/`tool_register`；文档/工具描述写明 | 工具描述/文档/测试 | B3 | — | 验收断言：Catalog 开/关时 Bash/自定义工具/Agent 自行下载仍可用；不引入工具白名单 |

**首批 catalog manifests（Q4 确认方向：Releases 二进制优先；URL/sha256/version/license 逐条向上游核对，不使用 Sophon 文案/许可判断）**：
- **默认 release 二进制**：`suo5`（2.2.0 binary amd64/arm64 + payloads）、`chisel`、`nuclei`、`httpx`、`naabu`、`katana`、`ffuf`、`dirsearch`、`jadx`；每项提供 linux-amd64/linux-arm64 可用时（没有 arm64 的在 manifest 标 `unsupported` 或仅 amd64）。
- **Godzilla JAR**：由 B6 的 `packaging/godzilla/` 与 `GHOUL_GODZILLA_JAR` 管理（你提供）；Catalog 可选 `godzilla` 条目（若选官方 3.1.9.2 可由 Catalog 下载并校验 sha256；若用你提供的 3.1.7.1 则标记 `installed`/外部提供，不自动下载）。
- **可选/非默认**：Python 工具（`sqlmap`/`wafw00f`/`impacket`）优先走 `hosttools`/共享 uv 或 pinned source `copy`；`hydra`/`john` 优先宿主 apt/`hosttools` 或源码构建兜底；`ksubdomain` 有 release 用 release、否则 `go` 构建兜底。源码构建 manifest 保留但默认不启用（`GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`）。
- 安装根 `<dataDir>/tools`，wrapper/可执行 PATH 目录 `<dataDir>/tools/bin`，状态 `<dataDir>/.catalog`，源码缓存 `<dataDir>/tool-catalog-cache`。

### 2.4 Agent 工具注册表 + 动态 PATH（会话/项目/全局 + 环境变量）

| # | 能力 | 参考行为（Sophon 落点） | Ghoul 现状 | 本轮做法 | 目标落点 | 批次 | 默认开关（页面可设） | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A1 | 数据模型：`agent_tool_registry`（id、scope(session/project/global)、owner_user_id(空=平台)、conversation_id、task_id、name、command、args JSONB、env JSONB、version、source、health_check JSONB、enabled、status(registered/verified/unverified)、last_error、shared_asset_id、shared_version、created_at、updated_at；唯一键按 scope）与 `agent_tool_paths`（id、scope、owner_user_id、conversation_id、task_id、path、created_at、updated_at；唯一键） | `database/tool_registry.go:12-521`；`database/database.go:1336-1372` | **缺**；`tools` 表是全局模型工具目录（无 scope/env/health），语义不同 | **Native**：`db/schema.sql` 只追加新表（Postgres）；新 `db/agent_tool_registry.go`；表名用 `agent_tool_registry`/`agent_tool_paths` 避免与 `tools` 混淆；不建 `users`/`projects` 表；`owner_user_id` 预留空字符串 | `db/schema.sql`；`db/agent_tool_registry.go` | B4 | 新表不影响旧行为 | 隔离库 `ghoul_test_sophon_b4_*`：CRUD/唯一键/scope 过滤/删除/级联/脱敏/幂等 |
| A2 | `tool_probe`：查 PATH、注册表、当前会话/项目目录、共享空间、Catalog 状态、hosttools、包管理器、编译器、推荐工具目录 | `agent/tool_provisioning.go:41-110` | **缺**；`runtime_status` 只看运行时+`hosttools.Inventory` | **Native**：`server/agent_tool_tools.go`；汇总 `LookPath`（含动态 PATH）+ 注册表（session→project→global）+ 候选目录（`<dataDir>/tools`/`tools/bin`、当前 workspace）+ `toolcatalog.Status` + `shared.Service.List` + `hosttools.Inventory` + apt/apt-get/dnf/yum/apk/pip/pip3/uv/npm/pnpm/cargo/go/gcc/g++/make/cmake/javac/java/rustc/dotnet + JDK17/JAR 状态；只读 | `server/agent_tool_tools.go`；`server/orchestration.go` hostTools seed | B4 | 随总开关 `GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具不注册） | 单测 found/registered/catalog/shared/host/packageManagers/JDK-JAR 状态；关闭态工具列表不变；隔离库 |
| A3 | `tool_register`：注册 Agent 自行下载/解压/编译的工具；args/env/version/source/health_check/enabled/scope；绝对路径自动登记目录 PATH；健康检查失败标 `unverified`；**可选共享发布/从共享登记** | `agent/tool_provisioning.go:112-224`；`database/tool_registry.go:199-276` | **部分**：`create_custom_tool` 可建 `command/script/http/shell`，但无 scope/env/health/版本/来源；`shell` 仅追加 Bash 描述；无 PATH 注入 | **Native**：写注册表；`health_check` 经 `toolguard` 执行（15s）；成功 `verified`/失败 `unverified`（仍创建，返回输出/错误）；绝对命令目录自动 `agent_tool_paths`；**`publish_shared=true`**：仅接受“目录包 + 入口文件”（沿用 `shared.Publish` `kind=tool` 约束；单文件返回明确错误/提示先打包；不自动打包），调用 `shared.Service.Publish` 并记录 `shared_asset_id/version`，发布失败回显 `shared_error` 但不丢注册；**`from_shared_asset_id`**：先 `shared.Service.Materialize` 到当前工作目录得到入口，再登记为工具；env 敏感值脱敏返回/支持 `env:`/`file:` 引用（复用 `resolveMCPEnv` 模式）；仍允许 Bash 任意下载/构建 | `server/agent_tool_tools.go`；`db/agent_tool_registry.go`；`server/shared_api.go`/`shared.Service` 钩子；`server/orchestration.go` seed | B4 | 随总开关；开启后注册/发布受拦截/审批/审计；scope 校验（project 需 task、session 需 conversation 或 task、global 单管理员可写但审计） | 单测：scope 校验/健康检查 verified/unverified/绝对路径自动 PATH/重复名 upsert/env 脱敏/`publish_shared` 目录包校验+调 shared/单文件拒绝/`from_shared_asset_id` materialize+登记；隔离库 |
| A4 | `tool_run`：按注册名执行，自动拼默认 args+本次 args+env+工作目录；默认超时 120s；输出≤256KiB；经拦截/审批/审计；未注册提示 probe/register；不替换 Bash | `agent/tool_provisioning.go:226-305,487-565` | **缺**；自定义 command 工具可执行但无注册表/默认参数/env/工作目录 | **Native**：按 `session→project→global` 解析；`command + default args + call args` 直传 argv（**不经 shell**）；env 合并注册 env + 动态 PATH；工作目录取 `tc.WorkingDir` 或注册/`RunInfo.WorkDir`；执行走 `internal/toolguard`（超时/输出/进程组）；复用现有 intercept/guard 审批（按工具名/命令串，等效 `exec` 拦截策略；如无规则则按审批配置）；记账现有 `tool_usage`/`xlog`/activity（不新建 audit_logs）；未找到给提示；不替换 Bash | `server/agent_tool_tools.go`；`internal/toolguard`；`server/intercept` / guard 钩子 | B4 | 随总开关；执行受 guard/审批/超时/输出约束 | 单测 args 拼接/env/工作目录/输出上限/超时/未找到/拦截拒绝；关闭态工具列表/Bash 不变；隔离库；冒烟 |
| A5 | `tool_env_add_path`：目录加入 session/project/global 动态 PATH；仅注入子进程；不写 `.bashrc`/profile/容器环境；只接受存在目录/绝对路径 | `agent/tool_provisioning.go:307-364`；`tool_runtime_paths` | **缺**；Bash PATH 来自 `RuntimeEnv`（venv/uv/mise+系统），`data/tools`/注册目录不在 PATH | **Native + Enhance**：写 `agent_tool_paths`；`agent.ToolPathProvider` 解析当前上下文（`RunInfo.SessionID/TaskID`）路径，按 `session→project→global` 去重；`RuntimeEnvWithToolPaths` 注入 `BashEnv`（`worker/planner/mainagent/chat` 4 处）；`tool_run`/YAML 工具/`customtool` 子进程 env 同样注入；`GHOUL_AGENT_TOOL_REGISTRY=on` 时把 `<dataDir>/tools`、`<dataDir>/tools/bin` 纳入候选；`GHOUL_TOOLS_PATH_EXTRA` 非空时显式追加（即使 registry 关闭）；不写 shell rc；拒绝相对路径/`..`/不存在/非目录；系统 PATH 顺序保持末尾 | `server/agent_tool_tools.go`；`agent/runtime.go`（`RuntimeEnv` 改造/新函数）；`agent/{worker,planner,mainagent,chat}.go`；`server/assembly.go`；`agent/assembly.go` 钩子 | B4（基础钩子 B2 可先落，无路径时不变） | `GHOUL_AGENT_TOOL_REGISTRY=off` 且 `GHOUL_TOOLS_PATH_EXTRA` 空时 PATH 逐字节不变；页面开关/输入 | 单测：无路径时 `RuntimeEnv` 输出与现状逐字节一致；有路径时顺序/去重/目录校验/`..` 拒绝；隔离库 PATH CRUD；冒烟：fake 工具→注册→PATH 可见→unregister 后不可见；`go vet ./agent ./server ./db` |
| A6 | `tool_unregister`：删除注册或 PATH 条目（不删文件）；按 scope/归属限制 | `agent/tool_provisioning.go:366-410`；`database/tool_registry.go:345-359,488-502` | 缺 | **Native**：按 `id`/`kind=tool 或 path` 删除；不删已下载文件、不删 shared 资产；单管理员按 session/task/global 归属校验；管理 API 可删 | `server/agent_tool_tools.go`；`db/agent_tool_registry.go` | B4 | 随总开关 | 单测 tool/path 删除/不存在/跨任务归属拒绝/文件保留；隔离库 |
| A7 | 注册表管理 API/UI：列表（env 脱敏）、删除确认、作用域/来源/状态/共享关联/PATH 展示 | `handler/mcp_catalog.go:77-150`；`McpView.vue`；`README.md:325-327` | **缺**；`/api/tools` 只列 `tools` 表 | **Native**：`GET /api/tools/registry`（返回 `tools` + `paths`，env 值脱敏 `***`、不回传明文）；`DELETE /api/tools/registry/{id}?kind=tool` 或 `?kind=path`；UI 在 **`system/tools`** 加「Agent 工具注册表 / 动态 PATH」tab（Q3 确认）；安全提示；未认证 401 | `server/agent_tool_tools.go`；`server/server.go`；`web/.../system/tools/page.tsx`；`api.ts`/`types.ts` | B4 | 只读/删除；env 脱敏；页面开关 | 单测脱敏/作用域过滤/删除；`web tsc --noEmit`/`build:static`；未认证 401 |
| A8 | 与 `tools` 表/`customTools`/`hostTools` 关系（避免两套工具目录冲突） | 源独立 `tool_registry` + YAML 工具目录；Ghoul 有 `tools` 表 + `hostTools()` + `ToolResolve` | 已有 | **Native 设计**：注册表独立表；5 个平台工具与 catalog 工具在 `server/orchestration.go` `hostTools` 追加并 seed 绑定；YAML 工具入 `tools` 表 `kind=yaml` 行由 `ToolResolve` 按绑定过滤；不把每个注册项变成 `tools` 行；关闭态 `hostTools` 返回不变；`create_custom_tool`/`create_mcp` 原样保留并互指 | `server/orchestration.go` `hostTools`；`server/assembly.go`；`server/platform_tools.go`（互指文案只追加） | B4 | 随总开关 | 关闭态 hostTools/工具集不变；开启后新工具仅绑定 agent 可见；既有 custom/MCP 测试回归 |
| A9 | 审计/记账（注册/运行/PATH/删除/安装/共享发布） | 源 `audit_logs`/`tool_executions` | Ghoul 有 `tool_usage`、`xlog`、`activity`、`host_install_jobs`、`accesslog`；无通用 `audit_logs` | **Reuse**：记录到现有 `tool_usage`/`xlog`/activity/`host_install_jobs`（按现有字段与查询）；不新建通用审计表（B16 已延后）；日志/详情不含 env 明文/密码/key | `server/agent_tool_tools.go`；`server/tool_usage.go`；`xlog`；`host_install_jobs` | B4 | 随功能 | 单测/冒烟确认注册、运行、安装有记录且无 secret；不改变现有记账接口 |

### 2.5 与 Ghoul 既有能力的集成（Q3 按推荐）

| 既有能力 | 现有实现/位置 | 本计划如何增强 | 批次 | 验收 |
| --- | --- | --- | --- | --- |
| **共享空间** | `shared/service.go`（`Publish` 支持 `kind=tool` 目录资产、`Materialize`、`resolveWorkspace` 相对 dataDir）；`shared_assets`/`shared_asset_versions`/`shared_asset_events`；`agent/shared_tools.go`（`shared_search/get/materialize`）；`/api/shared/*`；`shared.Env()` | 1) `tool_register` 可选 `publish_shared`：**仅目录包+入口**（`shared.Publish` `kind=tool` 约束；单文件不自动打包、返回明确错误提示先打包），记录 `shared_asset_id/version`；2) `tool_register` 可选 `from_shared_asset_id`：`shared.Service.Materialize` 到当前 workspace 得入口后登记；3) `tool_probe` 检索共享空间工具类资产；4) `shared_search/get/materialize` 现有行为/接口不变，不自动注册；5) 元数据可关联任务来源，不存明文 env/secret | B4 | 发布→`shared_search` 可见→`shared_get` 读说明→`shared_materialize` 得到入口→`tool_register from_shared_asset_id`→`tool_run`；单文件发布拒绝；既有 `shared` 测试全绿；隔离库验证 `shared_asset_id` 关联 |
| **宿主空间** | `hosttools`（`Inventory` 29 项/apt/github/python/mise/uv 安装器）；`host_install_jobs`；`cmd/ghoul-hostd`；`runtime_status`/`runtime_ensure`；`/api/hostenv/*`；`tools/manifest.go`；`cmd/ghoul/doctor.go`；`agent/runtime.go` `RuntimeEnv` | 1) Catalog 安装/构建复用 `host_install_jobs`+`ghoul-hostd`，产物落 `<dataDir>/tools`（与 `tools-manifest`/tunnel 对齐）；2) `hostenvStatus`/`runtime_status` 返回 `hosttools + catalog + registry` 并集（只读，不改 `hosttools.Inventory` 语义）；3) `ghoul doctor` 增加 catalog/JAR/JDK17/suo5 模板/已装工具/注册表自检（缺文件 warn 不阻断）；4) 动态 PATH 开启时注入 `<dataDir>/tools`/`tools/bin`/注册目录，Bash 可直接调用；5) `runtime_ensure` 保持 Python/mise/apt 路径（缺失 JDK 时可走 `mise install java@17`）；`tool_probe` 汇总 hosttools 与编译器/包管理器 | B2/B3/B4 | hostenv 并集断言；Catalog 安装→hostenv/doctor/`tool_probe` 可见；Bash 经 PATH 调用 catalog 工具；`hosttools`/`runtime` 既有测试全绿；隔离库 |
| **WebShell** | `session/session.go` `Session` 接口；`session/http_shell*.go`；`sessions` 表（AES-GCM secret）；`server/session.go` `initSessions`/`registerSessionTool`/`session_exec/read/write`/`generate_webshell`；`server/tunnel.go` `tunnel_deploy`；`taskproxy` | 1) 新增 Godzilla `Session` 驱动并接入 `sessions`/`initSessions`/`register_session`（`driver=godzilla`），使现有 `session_*`、`session_recon`、`tunnel_deploy(adapter=suo5)`、`tunnel_teardown`、taskproxy 自动支持 Godzilla 会话；2) secret 走 `SessionStore` 加密，不回显；3) Payload Factory 产物（Shell/metadata/report 等）落 task workspace/artifacts，按需 `RecordArtifact`，用于上传后再登记；4) `generate_webshell`（自研加密马）保持原样不回归；5) `webshell_godzilla`（list/help/test）与 session 驱动共用底层；6) 既有会话列表/恢复/陈旧探活/审计逻辑只追加新 kind 分支；7) 提示词/拦截中 `godzilla`/`shell_test` 旧引用改为实际工具名 | B6/B7 | fake/session 注入：注册→exec/read/write→tunnel_deploy(suo5) 走通；重启恢复/陈旧探活；secret 加密不回显；既有 session/tunnel 测试全绿；隔离库；有 jar 时 Godzilla test 阶段错误用例 |
| **suo5 代理 / 隧道** | `tunnel/suo5.go`（`PlanSuo5`/`deploySuo5Into`/`Suo5Args`/固定 30s 等待）；`server/tunnel.go`（`initTunnels`/`tunnelDeployTool`/`tunnel_list/teardown`）；`tunnel/health.go`；`server/taskproxy.go`（`RefreshTaskProxy`/`pickUpstream`）；`packaging/tools-manifest.json`；`packaging/suo5-payloads`（缺） | 1) 上游 MIT 模板入库+安装+manifest/doctor；2) 自适应等待、CLI 扩展参数、`tunnel_help`；3) 二进制 resolver：`GHOUL_SUO5_PATH` > registry（session/project/global）> catalog 安装 > 默认 `data/tools/suo5`；模板 resolver 同理；4) Agent 可 `tool_register` 自编译 suo5（registry）或 `tool_catalog_ensure` 安装，隧道使用；5) 动态 PATH 使 Bash 可调用 suo5；6) `--proxy` 门控（默认 off，页面开关）；7) 既有 DB 台账/端口池/健康/重连/teardown/socks CONNECT 验证/RoE/MITM `OnStateChange→RefreshTaskProxy` 全部保留；不移植 Python manager/detached | B3/B4/B5 | 等待公式/参数表驱动/旧 `deploy_params` 兼容/fake suo5 自适应等待与 teardown 无残留；resolver 优先级（env > registry > catalog > default）；registry 自定义 suo5 被 tunnel 使用；Catalog 安装→verify→tunnel；既有 `tunnel`/`taskproxy` 测试；隔离库；不泄露 auth |
| **MCP** | `mcp_servers`/`mcp_tools_cache`/`agent_visibility`；`mcphttp`/`norma/mcp`；`mcpdiscover.go`；`server/assembly.go`；`system/mcp` 页 | B1 全做（状态/测试/按工具启停/并发/structuredContent/inventory）；YAML 工具不走 MCP 子进程；外部 MCP 现有的 agent 可见性/skill 门控/allowlist/deferred 不改 | B1 | 现有 MCP 测试 + 新增用例；关闭态无变化；页面开关生效 |
| **Tool Catalog ↔ Agent 自补齐** | `tool_probe`/`tool_catalog_*`/`tool_register`/`tool_run`/`tool_env_add_path` | `tool_probe` 同时报告 PATH/注册表/Catalog/共享/hosttools/JDK/JAR/编译器；`tool_catalog_ensure` 先查 PATH/注册表再按 Catalog 安装+verify；未收录时提示 Agent 自行下载/构建后 `tool_register`；始终不限制 Bash 自行下载/构建（非白名单） | B3/B4 | 全链路测试：probe 缺→catalog ensure→verify→run；probe 缺且 catalog 无→not_installable→Bash 下载→register→run；Bash 自由下载不被阻止；关闭态不变 |
| **Artifacts / 任务工作区** | `server/artifacts.go` `RecordArtifact`（≤20MB/文件、任务配额、去重、路径校验）；`agent/tools_artifacts.go` `list_artifacts`/`save_evidence`；`data/tasks/<id>/artifacts` | Payload Factory 产物先写 task workspace（`<runDir>/artifacts/payload-factory/<id>/`），再按需 `RecordArtifact` 登记 Shell/metadata/report（≤20MB/文件；client-config 不在登记清单）；大文件/目录保留在 workspace 并返回路径；不绕过配额/路径校验；不把 gsl5.jar 当 artifact | B7 | 单测：产物路径校验/RecordArtifact 落库/配额拒绝/目录可列；隔离库 |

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
| `GodzillaProbe.java`、Python `simplified`、`suo5_manager.py`/detached 进程、`.suo5` 状态、`mcp-servers/pent_claude_agent` | 不实现 | 死代码/与 Ghoul 既有重复/与受管台账冲突/无许可 |

### 2.7 开关默认值与规则

> 规则：全部走 `envcompat.Get("GHOUL_...", "ARTEX_...")`；**env 显式设置优先**（空=未设置），否则读取 DB `settings`（页面开关写入）；页面显示当前生效值与来源（env 覆盖时控件锁定/提示）；默认值如下；不改变旧行为。

- **MCP**：`GHOUL_MCP_MAX_CONCURRENT_PER_SERVER=0`、`GHOUL_MCP_MAX_CONCURRENT_TOTAL=0`（0=不限）；`GHOUL_MCP_STRUCTURED_CONTENT=off`（默认关闭保持现有输出）。
- **YAML 工具 / PATH**：`GHOUL_YAML_TOOLS=off`（`off/on/reviewed`）；`GHOUL_TOOLS_DIR`（空）；`GHOUL_TOOLS_PATH_EXTRA`（空）；`GHOUL_AGENT_TOOL_REGISTRY=off`（5 工具 + 动态 PATH 总开关）。
- **Tool Catalog**：`GHOUL_TOOL_CATALOG=on`（只读 status/verify + UI；install 需 confirm）；`GHOUL_TOOL_CATALOG_DIR` 默认 `<BaseDir>/packaging/tool-catalog`；`GHOUL_TOOL_CATALOG_ROOT` 默认 `<dataDir>/tools`；`GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`；`GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`。
- **Godzilla / JDK17**：`GHOUL_WEBSHELL_ENABLED=false`（Godzilla 桥 + session 驱动 + Payload Factory 总门）；`GHOUL_WEBSHELL_GODZILLA=off`；`GHOUL_GODZILLA_JAR` 空（回退 `<dataDir>/tools/godzilla/gsl5.jar` → `packaging/godzilla/gsl5.jar`）；`GHOUL_GODZILLA_TLS_VERIFY=true`；`GHOUL_GODZILLA_TIMEOUT=10`；`GHOUL_JDK17_DIR` 空（回退 `<dataDir>/tools/jdk17` → 宿主 java+javac → mise）；`GHOUL_JAVA_HOME` 可选。
- **Payload Factory**：`GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`；`GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES`（默认 10MiB/文件，受 `RecordArtifact` 20MB 限制）。
- **suo5 / 隧道**：`GHOUL_TUNNEL_ALLOW_PROXY=off`；`GHOUL_TUNNEL_SUO5_UP_WAIT_MAX=60s`（可选）；沿用 `GHOUL_SUO5_PATH`、`GHOUL_SUO5_PAYLOADS_DIR`、`GHOUL_CHISEL_PATH`、`GHOUL_TOOLS_MANIFEST`。
- **测试/既有**：`GHOUL_TEST_PG_DSN` + `GHOUL_TEST_GUARD`（隔离库）；`GHOUL_PG_DSN`（运行时，禁止测试库复用）。

### 2.8 页面开关映射（Q2：所有开关都要页面可设）

| 页面 | 控件/区域 | 对应 env / DB setting 键（拟） | 默认 | 说明 |
| --- | --- | --- | --- | --- |
| `system/settings` | 「工具与扩展」卡 | `yaml_tools_enabled`/`GHOUL_YAML_TOOLS`（off/on/reviewed 下拉）；`yaml_tools_dir`/`GHOUL_TOOLS_DIR`（输入）；`tools_path_extra`/`GHOUL_TOOLS_PATH_EXTRA`（输入）；`agent_tool_registry_enabled`/`GHOUL_AGENT_TOOL_REGISTRY`（开关）；`tool_catalog_enabled`/`GHOUL_TOOL_CATALOG`（开关）；`tool_catalog_source_build_enabled`/`GHOUL_TOOL_CATALOG_SOURCE_BUILD`（开关）；`tool_catalog_agent_install_enabled`/`GHOUL_TOOL_CATALOG_AGENT_INSTALL`（开关） | 按 2.7 | 保存于 `settings`；env 显式时锁定/提示；修改即时生效（读开关实时解析或热更新） |
| `system/settings` | 「WebShell 与隧道」卡 | `webshell_enabled`/`GHOUL_WEBSHELL_ENABLED`；`godzilla_enabled`/`GHOUL_WEBSHELL_GODZILLA`；`godzilla_jar`/`GHOUL_GODZILLA_JAR`（路径输入，空=自动查找）；`godzilla_tls_verify`/`GHOUL_GODZILLA_TLS_VERIFY`；`godzilla_timeout_seconds`/`GHOUL_GODZILLA_TIMEOUT`；`jdk17_dir`/`GHOUL_JDK17_DIR`（路径输入）；`payload_factory_enabled`/`GHOUL_WEBSHELL_PAYLOAD_FACTORY`；`payload_plaintext_secrets`/`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT`；`tunnel_allow_proxy`/`GHOUL_TUNNEL_ALLOW_PROXY`；`suo5_path`/`GHOUL_SUO5_PATH`、`suo5_payloads_dir`/`GHOUL_SUO5_PAYLOADS_DIR`（可选输入） | 按 2.7 | 保存于 `settings`；危险项默认关；env 覆盖提示；显示 JDK/JAR/suo5 解析状态（来自 doctor/解析器） |
| `system/mcp` | MCP 卡片 + 工具 tab | `mcp_max_concurrent_per_server`/`GHOUL_MCP_MAX_CONCURRENT_PER_SERVER`；`mcp_max_concurrent_total`/`GHOUL_MCP_MAX_CONCURRENT_TOTAL`；`mcp_structured_content_enabled`/`GHOUL_MCP_STRUCTURED_CONTENT`；按工具启用（`mcp_tool_settings` 行内开关）；连接测试/状态徽标；只读 Tool Inventory | 按 2.7 | per-tool 开关未设置=启用；连接测试显式触发；inventory 只读 |
| `system/tools` | YAML 工具 / Agent 工具注册表 / 动态 PATH / 自定义工具 | `yaml_tools_enabled` 等可复用/链接到 settings；YAML 工具列表（来源/自检/绑定）、注册表列表（env 脱敏/scope/status/删除确认/共享关联）、动态 PATH 列表（删除） | 按 2.7 | YAML/注册表 tab 仅在开启时显示内容（否则提示去 settings 开启）；env 脱敏 |
| `system/hostenv` | Tool Catalog 区块 + 宿主工具并集 | 只读状态/版本/许可/来源、安装/校验按钮、job 日志、源码构建开关/Agent 安装开关（可放此处或 settings）；显示 `hosttools`+catalog+registry 并集 | 按 2.7 | install 需 confirm；源码构建开关默认 off；未确认 4xx |
| `intranet`（会话/隧道页） | 会话/隧道展示 | 显示 Godzilla 会话 kind（只读）；suo5 隧道状态既有；不新增危险操作 | — | 不改变现有会话/隧道操作；工具调用仍走 Agent 工具 |

**验收**：设置页/页面开关读写（GET/PUT settings）与 env 覆盖逻辑单测；页面切换开关后行为生效（例如开 `GHOUL_YAML_TOOLS` 后工具出现、关后消失；开 structuredContent 后透传、关后逐字节一致）；env 显式设置时控件锁定并显示提示；默认状态下页面开关不改变任何既有行为；前端 `tsc --noEmit` + `build:static`。

## 3. 共享热点与 hook 点

| 热点 | 现有位置 | 计划 hook | 风险控制 |
| --- | --- | --- | --- |
| `db/schema.sql` | 110 张表；`mcp_servers` `:837`、`mcp_tools_cache` `:870`、`tools` `:941`、`host_install_jobs` `:1077`；幂等整体 Exec（`db/db.go:20-21,46`） | 只追加：`mcp_servers` 列（`status/last_error/tool_count`，`ADD COLUMN IF NOT EXISTS`）；`mcp_tool_settings` 表；`agent_tool_registry`/`agent_tool_paths` 表；不新建 catalog job 表（复用 `host_install_jobs.kind`）、不新建 `audit_logs`/`users`/`projects` | 不改既有列/约束；新表名避开既有 110 表；每次启动幂等；`CREATE TABLE/INDEX IF NOT EXISTS`；隔离库验证旧库升级 |
| `server/server.go` | 路由段 `~840-1368`；`api := cors(accessLog(s.requireAuth(mux)))` `:1374`；`/api/tools*` `:1219-1228`、`/api/mcp*` `:1230-1234`、`/api/hostenv/*` `:961-968`、`/api/shared/*` `:969-983`、`/api/tunnels` `:1345-1346` | 只追加路由：`POST /api/mcp/{id}/test`、`GET/PUT /api/mcp/tools`、`GET /api/mcp/tool-inventory`、`/api/tools/catalog*`、`GET/DELETE /api/tools/registry*`；设置项追加到 `getSettings`/`putSettings`（`:4308/4415`）及 settings payload；不改既有路由/鉴权语义 | 复用 `requireAuth`/Basic/API token；新端点未认证 401；关闭态工具列表/既有 API 不变 |
| `server/server_mgmt.go` / `server/mcpdiscover.go` | `pgListMCP` `:888`、`pgSaveMCP` `:896`、`pgRefreshMCP` `:926`、`pgMCPTools` `:976`；`connectMCP` `:28`、`filterMCPTools` `:81`、`discoverAndCacheMCP` `:159` | `pgListMCP` 返回新字段；`pgSaveMCP`/`pgRefreshMCP` 回写状态；新增 `testMCPConnection`；`connectMCP`/`pgMCPTools` 应用 `mcp_tool_settings` 过滤；发现时写 `mcp_tools_cache.schema` | 默认无设置=启用；`tool_allowlist` 语义保持；旧 MCP 行为不改；状态写失败只日志 |
| `server/assembly.go` / `server/orchestration.go` | `wireAgentAugment` `:27`、`hostTools` `:153-167`、`wireTools` `:214`、`ToolResolve` `:269`；`hostTools` `:39-88`、seed 绑定 `:800-816` | `hostTools` 追加 YAML 工具/Catalog/注册表平台工具；seed 新工具并绑定（mainagent/worker/planner/auto 按需）；deferred 映射按需；装配 `ToolPathProvider`；`ToolResolve` 按 `tools.kind=yaml` 绑定过滤；MCP 并发/structuredContent 包装 | 关闭开关时 `hostTools` 返回与现一致；YAML/平台工具必须 seed+绑定，避免 `ToolResolve` 无行放行给所有 agent；不破坏 `DeferredInfo`/`guardPanic`/结算契约 |
| `agent/runtime.go` + 4 个 `BashEnv` 调用点 | `RuntimeEnv` `:132`、PATH `:199-206`；`worker.go:525`、`planner.go:513`、`mainagent.go:153`、`chat.go:144`（注入 `agentcore.Options.BashEnv`）；`agent/assembly.go:26-34` 钩子模式 | 新增 `RuntimeEnvWithToolPaths` 或 `agent.ToolPathProvider`（仿 `ToolAugment`/`ToolResolve` 全局钩子，由 `server/assembly.go` 装配）；顺序 `session→project→global→<dataDir>/tools→tools/bin→extra`；`tool_run`/YAML/`customtool` 子进程 env 同注入；不写 `.bashrc`/profile/容器环境 | **关闭时 `RuntimeEnv` 输出逐字节不变（单测）**；只接受存在的绝对目录、拒绝 `..`；需核对 `RunInfo` 在工具调用 ctx 中可用（`RunInfo{TaskID,SessionID,...}` 已有；B4 首步验证，缺失则用 context value 注入） |
| `agent/assembly.go` / `agent/toolcatalog.go` | `AugmentTools` `:39`、`ToolAugment`/`ToolResolve` `:26-34`、`builtinToolsByAgent` `:38`、`defaultUnbound` | 新全局钩子放 `agent/assembly.go` 或 `runtime.go`；新平台工具不入 `builtinToolsByAgent`（走 `hostTools`+`tools` seed）；YAML 工具 seed `kind=yaml` | 不破坏 `DeferredInfo`/`guardPanic`；内置工具 seed 首次插入不覆盖用户编辑；关闭态工具集不变 |
| `agent/shared_tools.go` / `shared/service.go` / `server/shared_api.go` | `shared_search/get/materialize`；`Publish`（`kind=tool` 要求目录+入口）；`resolveWorkspace`（相对 dataDir，禁止 shared 自身）；`sharedList/Publish`；`shared.Service.Materialize` | 在注册表工具中调用 `shared.Service.Publish`/`Materialize`（不替换 `shared` 实现）；`shared_search` 可搜到 `kind=tool`；现有 `shared_*` 参数/返回不变（仅新工具参数） | 目录/入口/路径校验沿用 `shared`；共享源不得是 shared 自身；越界/符号链接拒绝；发布失败不丢注册；不把 secret/env 明文写共享 |
| `server/session.go` / `session/` / `db/sessions.go` | `Session` 接口 `session/session.go:23`；`Registry`；`initSessions` `:55`（switch kind `:75`）；`registerSessionTool` `:205`；`sessionTools` `:193`；`generate_webshell` `:355`；`SessionStore` AES-GCM secret；`startupProbeStale` | 新增 `session/godzilla*.go` 实现 `Session`；`initSessions` switch 增 Godzilla kind 分支；`register_session` 增 `driver` 及 Godzilla 凭据参数；`SessionStore` 存加密 secret；`sessionTools` 追加 `webshell_godzilla` 工具（受开关控制）；`session_exec/read/write/recon`、`tunnel_deploy` 不改（经 `sessReg`）；`generate_webshell` 原样保留 | 关闭开关时既有 session 行为/恢复逐字节不变；secret 加密且不返回 Agent/日志；URL/headers/TLS 校验；既有 session 测试全绿；提示词/拦截名对齐 |
| `server/tunnel.go` / `tunnel/suo5.go` / `tunnel/plan.go` / `server/taskproxy.go` | `initTunnels` `:31-69`（env + 默认 `data/tools/suo5`）；`tunnel_deploy` schema `:215-224`/传参 `:290-306`；`suo5UpWait` `:41`；`Suo5Args` `:96`；`PlanSuo5` `:142`；`deploySuo5Into` `:231`；`taskproxy.go` `RefreshTaskProxy`/`pickUpstream`；`server/server.go:377` 初始化 | 自适应等待（`timeout/retry`）；`Plan` 加 omitempty 字段（兼容旧 `deploy_params`）；`tunnel_deploy` 扩展参数；`--proxy` 门控；suo5 二进制/模板 resolver（env > registry > catalog > default）；新增只读 `tunnel_help`；`OnStateChange→RefreshTaskProxy` 保持；提示词/拦截工具名对齐 | 既有 `tunnel_*` 行为/台账不变；默认参数同旧；旧 `deploy_params` 可读；不复制 detached/Python manager；参数校验（proxy 协议/header CRLF/长度）；不泄露 auth |
| `packaging/` / `tools/manifest.go` / `cmd/ghoul/doctor.go` / `Dockerfile` / `install.sh` / `update.sh` | `packaging/tools-manifest.json`（17 项，suo5 sha 已一致、模板未钉）；`tools/manifest.go` `:12-120`；`cmd/ghoul/doctor.go` `:107-140`；Dockerfile 无 JDK；`install.sh`/`update.sh` | 新增 `packaging/suo5-payloads/{4 模板,LICENSE,SOURCE.md}`；新增 `packaging/godzilla/`（你的 `gsl5.jar` + `GodzillaBridge.java` 自写 + `SOURCE.md`/`LICENSE`）；离线 JDK17 物料/下载脚本 + `GHOUL_JDK17_DIR`；manifest 补 suo5 version/arm64/payload 哈希、JAR 条目；doctor 校验 catalog/JAR/JDK/模板/已装工具；部署脚本安装模板/JAR/JDK17（离线包/或 mise 兜底） | 不删除旧 manifest 条目；缺文件 warn 不阻断；JAR/JDK 大文件不默认进 git；来源/许可记录；`ghoul doctor` 清理提示 |
| `server/artifacts.go` / `agent/tools_artifacts.go` | `RecordArtifact` `:147`（≤20MB/文件、配额/去重/路径校验）；`list_artifacts`/`save_evidence`；`data/tasks/<id>/artifacts` | Payload Factory 产物先写 `<runDir>/artifacts/payload-factory/<id>/`，再按需 `RecordArtifact`（Shell/metadata/report，≤20MB/单文件）；不绕过配额/路径校验；gsl5.jar 不作为 artifact；client-config 仅服务端/workspace 0600 | 路径必须在 `tasks/<taskID>` 内；保持现有 artifact 配额/去重/预览逻辑不变；大文件/目录留 workspace 并返回路径 |
| `server/feature_flags.go` / `agent/feature_flags.go` / `internal/envcompat` | env-first + DB settings fallback（B4/B5 新提交引入）；`envcompat.Get(primary,legacy)`；`getSettings`/`putSettings` | 新开关优先 env `GHOUL_*`（旧 `ARTEX_*` 回退），否则 DB `settings`；在 `README`/`config.example`/`CHANGELOG` 登记；关闭态默认值=现状；页面所有开关读写同一键 | 空环境变量=未设置；不改变现有开关语义；新增开关集中在 `feature_flags.go` 或专用文件 |
| `web/src/...` | `system/{mcp,tools,hostenv,settings}/page.tsx`、`intranet/`；`lib/{api,types}.ts` | 只追加：`system/settings` 新增「工具与扩展」「WebShell 与隧道」卡；`system/mcp` 状态/测试/并发/structuredContent/工具开关/inventory；`system/tools` YAML 工具/注册表/动态 PATH tab；`system/hostenv` Tool Catalog 区块；`types.ts`/`api.ts` 追加 | 不整页重写、不拷 Vue/i18n/文案；`tsc --noEmit`+`build:static`；env 覆盖提示/锁定；默认隐藏未启用内容 |
| `internal/envcompat` / `CHANGELOG.md` / `docs/plans/sophon-absorption.md` | `envcompat.go:11`；`CHANGELOG.md [Unreleased]`；本计划 | 新 env 清单（第 2.7 节）；每批 CHANGELOG 一条；本台账勾选 + 证据/偏差/回滚 | 不自动 commit；不 revert 并行/用户改动；不伪造测试结果 |

## 4. 实施纪律（原生实现版）

1. **原生实现，不复制**：不复制 Sophon 源码/注释/文案/脚本/YAML 描述/前端与测试；新文件头写“原生实现 + 行为参考 + 第三方资产许可”，不写 `Ported from` 假装移植；测试用例自写；YAML 工具描述/示例自写。
2. **共享文件只追加**：只加函数/类型/字段/路由/hook；禁止整文件替换、禁止三方合并；与既有语义冲突以 Ghoul 为准并记录偏差。
3. **依赖最小化**：默认不新增 Go module（不引 gin/eino/go-sdk/httpx/sqlite）；确需新增须先批准并登记许可证。第三方资产（`gsl5.jar`、离线 JDK17、suo5 模板、catalog 上游二进制）必须保留 LICENSE/SOURCE/SHA256；`gsl5.jar` 由你提供，B0 记录来源/版本/哈希/许可文本。
4. **schema 只追加**：只允许 `CREATE TABLE IF NOT EXISTS`/`CREATE INDEX IF NOT EXISTS`/`ADD COLUMN IF NOT EXISTS`；不改既有列/约束；Postgres 类型；不建 `users`/`projects`/第二套 job 表/`audit_logs`；新表与既有表共存。
5. **配置与开关**：`GHOUL_*` 优先、`ARTEX_*` 回退（`internal/envcompat`）；env 显式优先 + DB `settings` fallback（沿用 `server/feature_flags.go`/`agent/feature_flags.go`）；**所有新开关页面可设**并显示 env 覆盖状态；空=未设置；默认关闭/现状；登记 `README`/`config.example`/`CHANGELOG`。
6. **危险能力默认关闭**：YAML 工具（含执行类）、Tool Catalog 安装/源码构建/Agent 安装、Agent 注册表/动态 PATH、Godzilla/Payload Factory 默认 OFF；关闭态必须与当前版本一致，并有“关闭态逐字节/行为不变”回归测试；开启需显式配置/`confirm=true`/人工审批/审计。
7. **安全不变量**：Godzilla TLS 默认校验（反源默认 false）；不向 Agent/日志/共享资产返回明文 password/secret_key（默认；兼容明文需页面开关）；URL/headers/CRLF/路径穿越/符号链接/大小上限校验；Java helper 只加载固定 `gsl5.jar`、固定 classpath、受控编译缓存；`--proxy` 默认禁用；artifact 0600/0700；socks 入口只绑定 127.0.0.1 且 `--auth` 必启；执行类 YAML（`exec` 等）与 Bash 同样走 `toolguard`/拦截/审批，不成为绕过通道；不限制 Bash 自行下载；测试只用本地 loopback/fake，不连真实目标。
8. **审计与记账**：复用现有 `tool_usage`/`host_install_jobs`/`xlog`/activity/`accesslog`，不新建 `audit_logs`（B16 延后）；记录操作类型/名称/结果/耗时等元数据，不记 secret/env 明文。
9. **测试与数据**：DB 测试用 `docker-compose.test.yml` 起的隔离 PG（Q7 允许）或你提供的 `GHOUL_TEST_PG_DSN`，库名 `ghoul_test_*`/`ghoul_ci_*`（`internal/testdb` 校验；`GHOUL_TEST_GUARD=1`）；禁止生产库；无 DSN/无 JAR/JDK 时明确标 `skip`，**不写成通过**；安装/构建测试只用本地 fixture/loopback，不联网；冒烟用隔离数据目录+隔离测试库。
10. **每批独立**：可独立编译/测试/回滚；完成后更新 `CHANGELOG.md [Unreleased]` + 本台账；不自动 git commit；不 revert 用户/并行会话改动；**当前会话（2026-12-22）只更新计划，不执行实现，等你通知**。
11. **诚实汇报**：未跑过的测试不写通过；推断/未验证显式标注；失败用例逐条列并标“是否与本批相关”。
## 5. 批次计划（B0 + B1–B7）

### 5.0 B0 前置（等你通知后执行）

- **合规与资产**：接收你提供的 `gsl5.jar`（记录文件名/来源/版本/完整 SHA256/`RELEASE_TAG`/LICENSE；默认候选 Sophon 同款 3.1.7.1 或官方 3.1.9.2，B0 以你给的文件为准并验证兼容）；确认 suo5 上游模板；确认 catalog 首批 Releases 清单与逐条 URL/SHA256/license 复核；确认“原生实现、不复制”检查清单。
- **离线 JDK17**：按 1.3.2 准备 JDK17 离线包（Temurin/OpenJDK 17 LTS，linux-amd64/arm64，固定 SHA256/许可），解压到部署物料/`data/tools/jdk17`；当前宿主有 `java` 25 但无 `javac`，B0 确认/安装；运行期解析顺序按 1.3.2；`mise install java@17` 作为兜底（Q7）。
- **基线与工作区**：记录 `git rev-parse HEAD`/`git status --short`（当前 `a51b156` + 你的 bench 改动；你完成其他改动后以当时状态为准）；跑基线 `go build ./...`/`go vet`/相关包测试/前端检查并记录既有失败；避让你的未提交改动，不 revert。
- **隔离测试库**：按 Q7 启动 `docker-compose.test.yml` 隔离 PG（库名 `ghoul_test_sophon_b0`，`GHOUL_TEST_PG_DSN` + `GHOUL_TEST_GUARD=1`；不得连生产库）；或使用你提供的 DSN。
- **批前门**：第 7 节剩余小项（jar 文件/版本、JDK17 来源）确认；记录“未批准/未到执行时机不做”。

### 5.1 B1–B7 明细

| 批次 | 内容 | 可独立验证 | 默认开关/关闭态（页面可设） | 回滚方式 | 依赖 |
| --- | --- | --- | --- | --- | --- |
| **B1** | MCP 增强（全做）：M2 状态/测试、M3 按工具启停、M4 并发限制 + `structuredContent` 透传 + 只读 `tool-inventory` + `mcp_tools_cache.schema` 写入；`db/schema.sql` 追加 `mcp_servers` 列与 `mcp_tool_settings`；`server/mcpdiscover.go`/`server_mgmt.go`/`assembly.go`/`server.go`；`web/.../system/mcp` + settings 开关；审计用现有 `tool_usage`/`xlog` | `go build/vet ./db ./server ./agent`；隔离库 `db/server` MCP 用例；mock MCP 测试成功/失败落状态；`enabled=false` 工具不进入 Agent 列表；未设置时列表逐字节不变；并发 0=不限/超限行为；structuredContent 开关关=逐字节一致、开=透传且超长截断；`web tsc --noEmit`/`build:static`；冒烟 | 无新总开关；只追加列/端点；per-tool 未设置=启用；并发 0=不限；structuredContent 默认 off；页面开关读写 + env 覆盖提示 | 移除新路由/字段/过滤分支；新列可保留；页面开关关闭即回退 | B0 |
| **B2** | YAML 本地工具运行时 + 动态 PATH 基础：`localtools/`（loader/args/exec/check/`tool_help` 可选）、`tools/definitions/` 首批定义（含执行类 `exec/execute-python-script/install-python-package` + 常用只读/扫描类）、`tools` 表 `kind=yaml` seed/绑定、`hostTools` 注入、`ToolPathProvider`/`RuntimeEnvWithToolPaths` 基础钩子、doctor/`/api/hostenv/status` 自检；执行类复用 `toolguard`/拦截/审批/共享 uv；不新增 go-sdk/独立 MCP 进程；页面开关（settings/tools） | `go test ./localtools` 表驱动（解析/args/flag/位置/枚举/default/引号/`$(...)` 不解释/超时/越界/无匹配/执行类 `shell` 校验）；`go test ./agent ./server` 装配：关闭态工具集/PATH 逐字节不变、开启仅绑定 agent 可见；执行类经拦截/审批；隔离库 `tools` seed/绑定；`go vet ./localtools ./agent ./server`；冒烟只读定义（如 `--version`）+ 拦截下 `exec` 拒绝/放行 | `GHOUL_YAML_TOOLS=off`；`GHOUL_TOOLS_DIR` 空；默认 PATH 不变（`GHOUL_TOOLS_PATH_EXTRA` 空）；定义仅 `reviewed`；执行类随总开关 off 不注册；页面可设 | 关开关；移除 `localtools/` 与 `hostTools` 注入/定义目录；旧表不动；Bash/script/runtime_ensure 不变 | B0 |
| **B3** | Tool Catalog（Q4：Releases 二进制优先）：`toolcatalog/`（manifest/下载校验/安全解包/状态/verify/源码构建兜底/缓存/wrapper）、`packaging/tool-catalog/*.yaml` 首批（suo5/chisel/nuclei/httpx/naabu/katana/ffuf/dirsearch/jadx + 可选 godzilla）、`host_install_jobs`/`ghoul-hostd` 复用、`server/tool_catalog.go` API、`server/tool_catalog_tools.go` 4 个 Agent 工具、`hostenv`/`runtime_status`/`doctor` 并集与自检、`system/hostenv` UI + settings 开关；源码构建默认 off、页面可开 | `go test ./toolcatalog`（manifest/URL/重定向/zip 穿越/符号链接/超限/sha 不匹配不落地/状态机/release artifact 安装；构建 fake toolchain 兜底）；`go test ./server -run TestToolCatalog`（confirm/不接受 URL/未认证 401）；隔离库 job 落库/取消/恢复；`hosttools` 回归；`cmd/ghoul/doctor`；`web tsc`/`build:static`；冒烟 status/verify/篡改检测/未确认 4xx；页面开关控制 install/源码构建/Agent 安装 | 只读 `status/verify` 可用；`GHOUL_TOOL_CATALOG=on`（只读）；`GHOUL_TOOL_CATALOG_SOURCE_BUILD=off`；`GHOUL_TOOL_CATALOG_AGENT_INSTALL=off`；install 需 `confirm=true`；不自动升级；Agent 仍可用 Bash 自行下载 | 删除新路由/Agent 工具绑定；关开关；已安装文件保留 `data/tools`；`hosttools` 不动 | B0，B2（doctor/定义可选） |
| **B4** | Agent 工具注册表 + 动态 PATH + 共享/宿主集成：新表 `agent_tool_registry`/`agent_tool_paths`、`db/agent_tool_registry.go`、`server/agent_tool_tools.go`（`tool_probe/register/run/env_add_path/unregister`）、`RuntimeEnvWithToolPaths` + 4 个 `BashEnv` 注入、`publish_shared`（仅目录包+入口）/`from_shared_asset_id`、hostenv/runtime_status 并集、`system/tools` 注册表/PATH tab、现有 `tool_usage`/`xlog`/activity 记录；页面开关 | `go test ./db -run TestAgentToolRegistry`（scope/唯一键/删除/脱敏）；`go test ./agent -run TestRuntimeEnvPaths`（无路径 PATH 逐字节不变；顺序/去重/目录校验/`..` 拒绝）；`go test ./server -run TestAgentToolProvisioning`（probe/register/run/env_add_path/unregister/共享发布与 materialize/单文件拒绝/拦截拒绝）；隔离库 `ghoul_test_sophon_b4_*`；`shared` 既有测试回归；`web tsc`/`build:static`；冒烟 fake 工具注册→run→PATH 可见→unregister；关闭态工具/PATH 不变 | `GHOUL_AGENT_TOOL_REGISTRY=off`；`GHOUL_TOOLS_PATH_EXTRA` 空；开启后注册/发布/运行受拦截/审批/审计；`publish_shared` 显式；global 单管理员可写+审计；env 脱敏；页面可设 | 关开关；移除 `hostTools` 注入与 PATH provider；新表保留；Bash 环境恢复 | B2（PATH 钩子），B3（catalog 状态/ensure） |
| **B5** | suo5 补齐 + 隧道/代理增强：`packaging/suo5-payloads` 上游 MIT 模板+LICENSE+SOURCE.md+sha256；manifest 补 version/arm64/payload 哈希；安装/update/doctor；`tunnel/suo5.go` 自适应等待/参数/`--proxy` 门控；`Plan` 兼容字段；`tunnel_deploy` schema/传参/`tunnel_help`；suo5 二进制/模板 resolver（env > registry > catalog > default）；catalog `suo5` 条目与 registry 自定义 suo5 使用；提示词/拦截名对齐；页面开关 | `sha256sum` 与 manifest 一致；`go test ./tunnel ./tools ./cmd/ghoul -count=1`（等待公式/参数表驱动/旧 `deploy_params` 兼容/fake suo5 自适应等待/teardown 无残留/参数校验）；resolver 优先级单测/集成；`server -run TestSuo5` 隔离库；`go vet`；`ghoul doctor`；冒烟；`tunnel_help` 不含 auth | 既有 `tunnel_*` 行为/台账不变；新参数默认 `mode=auto/method=POST/timeout=5/retry=1`；`GHOUL_TUNNEL_ALLOW_PROXY=off`；`GHOUL_SUO5_PATH` 优先；registry/catalog 未启用时只看 env/默认；页面开关 | 回退 `Suo5Args`/等待/参数默认；模板保留不影响旧行为；移除 resolver/help 新分支 | B0；B3/B4（resolver 接 catalog/registry） |
| **B6** | Godzilla 官方协议桥 + 你提供的 gsl5.jar + 自写 Java helper + Go driver + 立足点会话接入（Q1/Q3/Q7）：`jar`/`bridge`（JDK17 解析/javac 缓存）/`catalog`/`probe`/`errors`；`webshell_godzilla`（list/help/test）；phase 错误/key 指纹/不降级/TLS 默认校验；`packaging/godzilla/`（`gsl5.jar` + 自写 `GodzillaBridge.java` + SOURCE/LICENSE）；离线 JDK17 物料/解析；`session/godzilla*.go` 实现 `Session`；`sessions` 新 kind/恢复/`register_session` 增 `driver=godzilla`；提示词/拦截名对齐；页面开关 | 无 jar/JDK：seam 单测（URL/headers/CRLF/TLS/超时/错误映射/指纹/不降级）；有 jar/JDK：`list/help` 与阶段错误（本地 httptest 假端点，不连真实目标）；session 注册→`session_exec/read/write`→`tunnel_deploy(suo5)` fake 走通；重启恢复/陈旧探活；secret 加密不回显；既有 session/tunnel 测试全绿；隔离库；`go vet`；冒烟/doctor（有/无 jar、JDK 解析）；页面开关 | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_GODZILLA=off`（`on` 显式）；`GHOUL_GODZILLA_JAR` 空（回退默认路径）；`GHOUL_GODZILLA_TLS_VERIFY=true`；`GHOUL_JDK17_DIR` 空（回退）；无 JAR/JDK 明确报错不崩溃；不做 simplified；页面可设 | 关开关；移除工具/驱动/kind 分支；JAR/JDK 保留；不删你提供的文件；既有 session 不变 | B0；B1/B2（工具装配/PATH）；B5（会话隧道联动，可选） |
| **B7** | Payload Factory（Q5 按建议）：`payloadfactory/` 原生 Go；Godzilla 家族（自写 Java helper 调 gsl5 生成器）+ suo5 家族（MIT 模板）；交付物（Shell/client-config/verify/start_tunnel/request.http/metadata/report）；0600/0700；`RecordArtifact` 仅 Shell/metadata/report（client-config 不入/不共享）；默认不返回明文 secret；`payload_factory` 工具；与 session/artifacts 集成；不替代 `generate_webshell`；页面开关 | 单测（`t.TempDir()`）：suo5 各组合（不依赖 Java）；Godzilla 各组合（有 jar/JDK 时，否则 skip）；权限 0600/0700；metadata sha256 一致；suo5 来源字段；unsupported 组合错误；路径穿越/非法 URL/CRLF 拒绝；secret 不进输出/日志/报告（默认）；明文开关 off/on 行为；artifact 落库/配额（client-config 不登记）；`go vet`；隔离库；冒烟（开启时生成到 workspace，关闭态工具不存在） | `GHOUL_WEBSHELL_ENABLED=false`；`GHOUL_WEBSHELL_PAYLOAD_FACTORY=false`；Godzilla 家族需 `GHOUL_WEBSHELL_GODZILLA=on` + JAR；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=off`；默认不生成文件；`generate_webshell` 不变；页面可设 | 关开关；移除工具/注册/路由；task workspace/artifacts 中已生成产物可保留；不删模板/JAR | B0；B5（suo5 模板）；B6（JAR/Java helper） |

### 5.2 执行顺序与门

1. **等待你通知“其他改动完成”** → 重新核对 HEAD/`git status`；避让你的未提交改动（当前仅 bench 目录）。
2. **B0**（合规/基线/隔离 PG/JDK17/JAR 确认）→ **B1**（MCP 全做）→ **B2**（YAML 运行时+执行类+PATH 基础）→ **B3**（Catalog）→ **B4**（注册表+动态 PATH+共享/宿主）。
3. **B5**（suo5 模板/等待/参数/resolver）可与 B3/B4 并行（resolver 先 env/default，再接 registry/catalog）。
4. **B6**（gsl5.jar + Java helper + Godzilla session + 工具）依赖 B0 的 jar/JDK 与 B1/B2 工具装配；**B7**（Payload Factory）依赖 B5/B6。
5. 每批完成后：跑本批 verification + 关闭态回归 + 页面开关验证 + 更新台账/CHANGELOG；等用户检查后再进入下一批或提交。

## 6. 验收命令与证据要求

> **当前阶段未运行任何 build/test/冒烟**；以下命令在第二阶段逐批执行并记录真实输出与失败用例。

- **编译**：受影响包 `go build ./...` 或按批缩小（`go build ./db ./agent ./server ./localtools ./toolcatalog ./tunnel ./payloadfactory ./godzilla ./cmd/...`）；改动前端/内嵌时 `go build -tags embedui ./cmd/ghoul`。
- **静态检查**：`go vet` 受影响包；`gofmt`；前端 `pnpm --dir web exec biome check src`（可选/按仓库 CI）。
- **无 DB 单测**：`go test ./localtools ./toolcatalog ./tunnel ./godzilla ./payloadfactory ./tools ./cmd/ghoul -count=1`（按批）；fake/httptest/`t.TempDir()`，不连真实目标。
- **隔离 DB 测试**：用 `docker-compose.test.yml` 启隔离 PG（Q7 允许）或你提供的 `GHOUL_TEST_PG_DSN`；库名必须 `ghoul_test_*`/`ghoul_ci_*`（`internal/testdb` 校验；`GHOUL_TEST_GUARD=1`）；`go test <pkg> -count=1`；禁止生产库；无 DSN 时 DB 测试标 `skip`，不写成通过；每批尽量用全新库。
- **前端**：若改 `web/`：`cd web && pnpm exec tsc --noEmit && pnpm build:static`（或 `pnpm --dir web ...`）；页面开关/设置卡改动必跑。
- **冒烟**：隔离数据目录 + 隔离测试库真实启动，如 `.cache/smoke-sophon-bN/ghoul -addr 127.0.0.1:<port> -proxy '' -data .cache/smoke-sophon-bN/data`；核对 `/api/health`=200、`/api/auth/status`=200、新增接口（未认证 401、关闭态 404/拒绝、开启态按需）、页面开关切换生效、启动日志无 panic/fatal；记录命令与结果。
- **页面开关验收**：settings GET/PUT 往返；env 覆盖时锁定/提示；默认关闭不改变工具列表/`RuntimeEnv` PATH/`hostTools`/MCP 输出；切换开关后行为生效；`tsc`/`build:static`。
- **关闭态回归**：每个默认关闭能力在未配置/关闭时跑既有相关测试与断言：工具列表不变、`RuntimeEnv` PATH 逐字节不变、`hostTools` 返回不变、MCP 行为不变、session/tunnel 既有测试全绿。
- **Godzilla jar/JDK 用例**：无 `java`/`javac` 或 JAR 时相关集成用例显式 `t.Skip` 并记录；有 JAR/JDK17 时跑 `list/help`、阶段错误（本地假端点）、session 往返、Payload Factory 生成；**不连真实目标**。
- **工具链/清单**：`sha256sum` 与 `packaging/tools-manifest.json`/catalog manifest 一致；`go test ./tools ./cmd/ghoul`；`ghoul doctor`（缺文件 warn 不阻断）；隔离库上跑 `server -run TestSuo5`。
- **失败处理**：失败用例逐条列出；与本批相关→修复；不相关→单列既有/环境基线失败（附 `git rev-parse HEAD` 与输出摘要）；不把 skip 写成 pass。
- **记录**：每批在第 8 节台账补“改了什么 / 证据（命令+结果）/ 偏差 / 已知失败（是否相关）/ 回滚方式 / 状态勾选”，并追加 `CHANGELOG.md [Unreleased]` 一条；不自动 commit，不 revert 用户/并行改动。

## 7. 已确认决策与剩余小项

### 7.1 已确认（2026-12-22，Q1–Q8）

| 项 | 结论 |
| --- | --- |
| Q1 | 你提供 `gsl5.jar`，无需授权顾虑；JDK17 用离线运行环境；B0 记录来源/版本/完整 SHA256/许可并验证 `RELEASE_TAG`/API；候选 A=Sophon 同款 3.1.7.1（sha `d7f47595…`）、B=官方 3.1.9.2（sha `b071004c…`），以你给的文件为准 |
| Q2 | 默认按第 2.7 节；**所有开关都要页面可设**（第 2.8 节）；env 显式优先并显示覆盖状态 |
| Q3 | 按推荐：共享发布要求目录包+入口（单文件拒绝/不自动打包）；Catalog 在 `system/hostenv`、注册表/PATH 在 `system/tools`；Godzilla 作为 `session.Session` 驱动，工具名 `webshell_godzilla` + `register_session(driver=godzilla)`；suo5 resolver 顺序与 `--proxy` 门控；`tunnel_help` |
| Q4 | 按建议但 Releases 二进制优先；源码构建仅兜底、默认 OFF；首批 release 工具清单见 2.3；接受 `<dataDir>/tools`/`.catalog` 路径；`godzilla` 由 B6 管理 |
| Q5 | 默认不返回明文 secret；TLS 默认校验；`RecordArtifact` 仅 Shell/metadata/report；`request.http` 参数化；`suo5.js` 随包不映射；兼容明文用页面开关 `GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT=on` |
| Q6 | YAML 工具为 norma `CoreTool`（Agent 直接调用）；执行类 `exec/execute-python-script/install-python-package` 纳入并走 guard/审批/共享 uv；MCP 增强全做；YAML 层目的/收益见 2.1.1 |
| Q7 | 允许启 `docker-compose.test.yml`；宿主有 java/javac 则用；否则 `mise install java@17`；离线 JDK17 作为首选/部署物料；缺 JAR/JDK 用例显式 skip |
| Q8 | 你仍在做其他改动；**当前会话只完善计划**，不改代码/不跑测试/不 commit；你通知后开始 B0，开工前重新核对工作区并避让 |

### 7.2 开工前后结论（原剩余小项，已闭环）

1. **`gsl5.jar`**：你确认使用**官方 3.1.9.2** 并直接下载；B0 已下载到 `packaging/godzilla/gsl5.jar`（80,296,769 字节，sha256 `b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31`），写入 `packaging/godzilla/SOURCE.md` 并保留内嵌 `licenses/LICENSE.txt`（Apache-2.0）与 `licenses/LICENSE-META`（PostgreSQL）；内嵌 `RELEASE_TAG` 仍报 3.1.9.1（3.1.9.2 发布资产如此），已记录。`GHOUL_GODZILLA_JAR` 可覆盖。
2. **离线 JDK17**：已按 Temurin 17.0.21.1+2 下载并解压到 `.cache/jdk17`（x64 sha256 `0b0ac5ea…`；arm64 sha256 `1d808f4b…`），新增 `scripts/install-jdk17.sh` 固定 URL/SHA256/许可，不入 git；当前宿主 `java`=OpenJDK 25 无 `javac`，验证/运行通过 `.cache/jdk17`（`GHOUL_JDK17_DIR`）。`mise` 仍为兜底；`AutoInstallJDK` 默认 false（不静默安装）。
3. **开工信号**：你 2026-12-24 通知开工；开工时 HEAD `714556b`、工作区干净；实现全程未触碰/未 revert 你的 bench 改动。

## 8. 执行台账（2026-12-24 已填写）

> 结果：B0–B7 全部落地并验证；B8–B17 不纳入；未自动 commit；工作区改动与证据见下。

- [x] **等待开工通知**：2026-12-24 收到“可以开工了”；核对 HEAD `714556b`、工作区干净；避让 bench。
- [x] **B0 前置**：下载官方 `gsl5.jar` 3.1.9.2 并核对 sha256；写入 `packaging/godzilla/SOURCE.md` + licenses；下载/解压 Temurin 17.0.21.1+2 至 `.cache/jdk17`（`scripts/install-jdk17.sh`）；隔离测试库用 bench PG 的 `ghoul_test_sophon_*`（`GHOUL_TEST_PG_DSN`+`GHOUL_TEST_GUARD=1`，不碰 `ghoul_bench`/生产库）；基线 `go build`/`go vet` 通过。
- [x] **B1 MCP 增强**：`db/schema.sql` 追加 `mcp_servers.status/last_error/tool_count`、`mcp_tools_cache.schema`、`mcp_tool_settings`；`db/config.go` + `db/mcp_settings.go`；`server/mcpdiscover.go`、`server/mcp_sophon.go`、`server/mcp_limits.go`、`server/assembly.go`、`server/server.go`、`mcphttp/client.go`、`norma/mcp/mcp.go`；状态/测试/按工具启停/并发/`structuredContent`/inventory；页面开关。证据：`server -run 'TestMCP|TestSophonSettings'` 通过（含真实 stdio fixture 的 test/缓存 schema/按工具过滤/DB 状态）；`mcphttp` structuredContent 单测通过；`agent` 全包通过。
- [x] **B2 YAML 工具**：`localtools/`（loader/args/exec/check/safety + 测试）、`tools/definitions/`（13 个自写定义）、`server/localtools_tools.go` + 测试；`server.go`/`orchestration.go`/`sophon_flags.go`/`sophon_wiring.go` 接线（启动 seed、页面开关 seed、`ensureYAMLInterceptTools`、`yamlToolPathProvider`、`GET /api/tools/yaml`）。证据：`go test ./localtools` ok；`server -run 'TestYAML|TestLocalTool'` 4 组通过（含 DB seed/冲突/权限/超时/PATH）；默认 off 时工具/PATH 不变。
- [x] **B3 Tool Catalog**：`toolcatalog/`（manifest/archive/catalog/build/exec/paths + 测试）、`packaging/tool-catalog/*.yaml`（10 个）、`server/tool_catalog.go`、`server/tool_catalog_tools.go` + 测试；路由/启动 seed/hostenv 并集/tool_probe/doctor 接线；前端 hostenv 区块。证据：`go test ./toolcatalog` ok；`server -run TestToolCatalog` 7 组通过；冒烟真实安装 `chisel 1.13.1`+verify 成功、`chisel --version`=1.13.1；未确认 install=400、url 字段=400。
- [x] **B4 注册表 + PATH**：`db/agent_tool_registry.go` + 测试、`server/agent_tool_tools.go` + 测试；`server.go`/`orchestration.go` 接线（seed、`agent.ToolPathProvider`、routes）；`agent/runtime.go` + 4 个 BashEnv 调用点（`ToolPathsFor`）；共享 `publish_shared`/`from_shared_asset_id`。证据：`go test ./db -run TestAgentToolRegistry` ok；`server -run 'TestAgentTool|TestToolRegistry'` 7 组通过（含 shared 发布/物化/注册/运行、拦截拒绝、env 脱敏、PATH 关闭态不变）；`agent` 全包通过；冒烟运行期开/关切换后 5 工具出现/消失、PATH 提供器工作。
- [x] **B5 suo5 补齐**：`packaging/suo5-payloads/`（MIT 模板+LICENSE+SOURCE.md）、`packaging/tools-manifest.json`（保留旧字段，增补 version/artifacts/files/upstream/commit/license）、`tunnel/{suo5,plan,deploy}.go` + 新测试、`server/tunnel.go` + `tunnel_suo5_test.go`、`tools/manifest.go` arch-aware。证据：`go test ./tunnel ./tools ./cmd/ghoul` ok（含 fake CLI 自适应等待/回滚、resolver 优先级、`tunnel_help` 无 auth、旧 `deploy_params` 兼容）；`server -run 'TestSuo5|TestTunnel'` 通过。
- [x] **B6 Godzilla 桥 + session**：`godzilla/{GodzillaBridge.java,jar,bridge,catalog,probe,errors}.go` + 测试；`session/godzilla.go` + 测试；`server/webshell_godzilla.go` + 测试；`server/session.go`（工具门控/`register_session(driver=godzilla)`/`initSessions` 恢复/`seedSessionTools` 合并）；`session/http_shell.go` 追加字段；`db/sessions.go` 注释；4 个提示/拦截文案对齐；`scripts/install-jdk17.sh`。证据：`go test ./godzilla` 21/21、`./session`、`server -run 'TestGodzilla|TestWebshellGodzilla'` 12/12 通过（真实 bridge `list/help/test` 阶段错误+TLS 默认校验、fake driver 的 register/restore/陈旧探活/加密 secret、旧 HTTP 回归）；`TestPayloadGodzillaGeneratorWiring` 真实 jar 生成通过。
- [x] **B7 Payload Factory**：`payloadfactory/` + 测试、`server/webshell_payload.go` + 测试、`server/sophon_wiring.go`（`payloadArtifactHook` 接 `RecordArtifact`；`payloadGodzillaGenerator` 接 `godzilla.Generate`）；`orchestration.go`/`server.go` 接线。证据：`go test ./payloadfactory` 12 项通过；`server -run TestPayload` 7/7 通过（含真实 jar 生成、suo5 交付物、secret 边界、0600/0700、失败清理、artifact 登记）；`payload_factory` 在 webshell+payload 开关关闭时不存在。
- [x] **前端**：`web/src/lib/{types,api}.ts`、`system/settings` 两卡片、`system/mcp`、`system/hostenv`、`system/tools`。证据：`web` `pnpm exec tsc --noEmit` + `pnpm run build:static` 通过（42/42 静态页）。
- [x] **Defer 记录**：B8–B17 全部不纳入；RBAC/智子/Campaign/Deep Path/知识库/92 skills/i18n/部署重写不纳入（§2.6）。
- [x] **归档**：`.reference/Sophon`、`.reference/tmp/sophon-*` 已删除；`.cache/jdk17` 保留（可重建测试环境）。

**偏差/已知项（诚实记录）**：
1. 依赖/命名：`gsl5.jar` 内嵌 `RELEASE_TAG`=3.1.9.1（发布标签 3.1.9.2），未改 JAR；`godzilla` 生成器按官方 `Cryption.generate` 路径；raw 加密器生成物嵌入派生 key 而非字面 password（测试已按此校正）。
2. Catalog 安装为**同步**请求，未接 `host_install_jobs` 异步 job（C4 的异步 job 化未做）；源构建默认 off；`dirsearch` 上游为 GPL-2.0（仅 release 二进制，无源构建 recipe）。
3. Godzilla `start_tunnel.py` 为诚实指引脚本（Godzilla 族通过 `register_session(driver=godzilla)`/`webshell_godzilla` 接入），非独立隧道；suo5 族为可执行脚本。
4. `tool_catalog_agent_install` 默认 off；`GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT` 默认 off；所有危险能力默认关闭，关闭态冒烟验证新工具不出现、PATH/既有工具行为不变。
5. 提示词/拦截中旧 `godzilla`/`shell_test` 引用已对齐到 `webshell_godzilla`/`register_session`；`trace_cleaner` 在工具未绑定时提示“以既有证据为准”。
6. 未自动 commit；工作区含你原有 bench 之外的本轮改动（见 §9）。
7. **测试说明**：全量 `go test ./server -count=1` 在全新隔离库 `ghoul_test_sophon_srvfinal` **735 项通过（exit 0）**；`TestApplyHoneypotBudgetRuntime` 在同一库重复跑时因上一轮残留 `honeypot_budget_enabled` 设置会在第 2 轮提前 pause（单跑/新库通过，既有测试设置未清理），与本轮改动无关。

**单批证据模板**（保留供后续批次/归档使用）：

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
| 页面开关/关闭态回归 | ... |
**偏差/说明**：...
**已知失败**：...（相关/不相关）
**回滚方式**：...
```

## 9. 当前工作区与归档说明

- **2026-12-24 本轮产物（均未提交）**：新增 `localtools/`、`toolcatalog/`、`godzilla/`、`payloadfactory/`、`tools/definitions/`、`packaging/tool-catalog/`、`packaging/suo5-payloads/`、`packaging/godzilla/`（含 80MB `gsl5.jar` + SOURCE/licenses）、`scripts/install-jdk17.sh`、`db/{mcp_settings,agent_tool_registry}.go`、`server/{sophon_flags,sophon_hostenv,sophon_wiring,sophon_integration_test,mcp_limits,mcp_sophon,mcp_sophon_test,agent_tool_tools*,localtools_tools*,tool_catalog*,webshell_godzilla*,webshell_payload*,tunnel_suo5_test}.go`、`session/godzilla*.go`、`mcphttp/structured_test.go`、`tunnel/*` 新测试；修改 `db/schema.sql`（只追加）、`db/config.go`、`db/sessions.go`（注释）、`server/{server,assembly,orchestration,mcpdiscover,session,shared_api,tunnel,intercept_planner_seed,trace_cleaner}.go`、`tunnel/{suo5,plan,deploy}.go`、`tools/manifest.go`、`packaging/tools-manifest.json`、`agent/{runtime,worker,planner,mainagent,chat,trace_cleaner,worker_domain_templates}.go`、`mcphttp/client.go`、`norma/mcp/mcp.go`、`cmd/ghoul/doctor.go`、`CHANGELOG.md`、`docs/plans/sophon-absorption.md`、`web/src/**`（前端 2 个新组件 + 6 个页面/lib 文件）。
- **本轮验证（隔离库 `ghoul_test_sophon_*`）**：`go build`/`go vet` 受影响包通过；`go test ./db`（124.9s）、`./localtools`、`./toolcatalog`、`./payloadfactory`、`./tunnel`、`./tools`、`./mcphttp`、`./cmd/ghoul`、`./agent`、`./session`、`./godzilla` 全通过；`server` 定向用例（MCP/设置/YAML/Catalog/注册表/Payload/suo5/Godzilla，含 D 的 12 项 Godzilla 测试）全通过；`web` `tsc --noEmit`+`build:static` 通过；冒烟（隔离 data/DB，`.cache/smoke-sophon-b0` 开启态 + `.cache/smoke-sophon-off` 关闭态）通过：`/api/health`=200、未认证新接口=401、settings 字段与 `sophon_env_overrides` 正确、Catalog 真实安装 chisel 1.13.1+verify 成功、运行期 PUT 开关切换工具出现/消失、关闭态默认不出现新工具且 catalog 只读可用；`ghoul doctor` 输出 JAR/JDK17/Catalog/YAML/模板检查正常。
- **环境与回滚**：JDK17 在 `.cache/jdk17`（不入 git，`scripts/install-jdk17.sh` 可重建）；`gsl5.jar` 在 `packaging/godzilla/`（由你确认官方 3.1.9.2）；`.cache/` 与 `.reference/` 被 ignore；未自动 commit；如需回滚，按批次回退对应文件/关开关即可（默认关闭态不影响旧功能）。
- **归档（已完成，2026-12-25）**：`.reference/Sophon`、`.reference/tmp/sophon-*.md`、`.reference/tmp/gsl5-README.md` 已删除；`.cache/jdk17` 保留；`.reference/article/` 保留作下一迭代设计输入。记录见 `docs/plans/merged-references-archive.md`。

### 归档记录（2026-12-25）

- `.reference/Sophon`（commit `c745f88`，1033 个跟踪文件）与 `.reference/tmp/sophon-*`、`gsl5-README.md` 已按用户确认清理；`.reference/article/` 保留为下一迭代计划的设计输入。记录见 `docs/plans/merged-references-archive.md`。
