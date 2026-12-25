# chu0119/Pojun 吸收计划（函数/包级移植）

> 状态：**草稿，待批准**（第一阶段只读侦察完成；本文件是唯一新增产物，未改动任何业务代码）
> 来源：`https://github.com/chu0119/Pojun`，固定 `53d480c98680e51fda45ec4bbe1b101fdeca43d9`
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

## 0. 三句话结论

1. **Pojun 是体量很大的独立二开平台，不能整体吸收。** 目标提交是 `v0.4.145`，仓库 1027 个提交、`v0.3.15` 之后 565 个提交、1549 个文件改动（+332,901/−14,918）；README 1563 行、CHANGELOG 5484 行。按你的指示，本轮把**非渗透能力**作为主范围，**重点只取截图/视觉、证据附件、文档预览与 Word 报告**，其余攻击面能力不按功能点重写。
2. **报告与截图能力大部分是“在当前实现上追加/合并”而不是整文件替换。** 当前仓库已经有 `report/docx*.go`、`BuildTaskDocx`/`BuildFindingDocx`、证据截图 (`capture_finding_screenshot`/`save_finding_screenshot`)、finding evidence 存储与报告契约；Pojun 明确缺少的增量是：`report/sanitize.go` 文本清洗、`report/goals.go` 目标达成情况、报告覆盖章节、`findingDocName`/图片压缩/docx 批量 zip、`task_artifacts` 证据附件与 `save_evidence`/`list_artifacts`、文档转图预览队列、`view_image` + `VisionGuard`、相关前端画廊/缩放/移动端下载修复。
3. **上游质量风险已被用户与 issue 证实。** 2026-12-20 GitHub API `open_issues_count=11`（含 PR），其中 #129「渗透能力下降了」（open，正文：任务测试 ARTEX 能出的漏洞 Pujun 出不来、能拿的 shell 出不来）、#165「对象漂移」仍开放；#147 曾要求自主推进默认关闭。**不吸收其 planner/worker/prompt/攻击链变更**，只取独立可验证的报告与证据/截图模块；每项默认开关、可回滚、单独测试。

## 1. 来源与基线

### 1.1 仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源仓库 | `https://github.com/chu0119/Pojun` |
| 目标 commit | `53d480c98680e51fda45ec4bbe1b101fdeca43d9` |
| 提交日期/标题 | `2026-12-20 11:56:13 +0800`，`chore(release): v0.4.145 变更清单落版——约束运行时同步/人工结束任务收口/goals 抽取修正/防竞态/reporter 下限/shell 纪律（批四全项，真机验证人工收口闭环）` |
| 默认分支 | `main`（`origin/HEAD -> origin/main`） |
| 许可 | AGPL-3.0；`LICENSE` sha256 与本仓库相同：`0d96a4ff68ad6d4b6f1f30f713b18d5184912ba8dd389f86aa7710db079abcb0` |
| 版本/标签 | 目标 `v0.4.145`；标签 `v0.3.15`…`v0.4.145`；clone 时 API size≈89,780 KB |
| 克隆位置 | `.reference/chu0119-Pojun`（`.git/info/exclude` 已排除 `.reference/`；clone 使用 `--filter=blob:none` 后 checkout 目标） |
| 仓库创建/规模 | GitHub API created `2026-10-09`；目标 1027 commits；当前 1620 个跟踪文件 |
| 文档面 | `README.md` 1563 行、`README.en/ja/ko/ru.md`、`CHANGELOG.md` 5484 行、`docs/`；**无 `README-FORK`** |
| 依赖/工具链 | 模块名 `github.com/chu0119/pojun`；Go `1.26.11`；`norma v0.4.3`；`go-mitmproxy v1.9.5`；`modernc.org/sqlite v1.52.0`；额外 `chromedp`、`go-acme/lego`、`yaml.v3`、`logrus`、OTel 等 |
| 本仓库对照 | 模块 `github.com/Autumn-27/artex`；Go `1.26.3`；本地 `./norma` v0.4.3；`go-mitmproxy v1.9.5`；`modernc.org/sqlite v1.52.0` |

### 1.2 fork 点与内容基线（已核验 + 推断标注）

- **没有可用 git merge-base**：在参考仓库临时 `git fetch /home/kali/Desktop/Ghoul HEAD` 后 `git merge-base FETCH_HEAD 53d480c` 为空。源仓库根提交 `f15953ea11d5fd5e782c18a64cb149ca387b28de`（`2026-07-26 chore: ARTEX 初始化`）与本仓库根 `0ef85614` 内容同源但 hash 不同，历史被重写/重新导入。
- **内容基线用 `v0.3.15` tag 对照**：源 `v0.3.15` = `08c9b479...`（2026-10-10，含 `docs: README 顶部增加仓库状态声明；镜像默认源切换至 Docker Hub`）。与当前仓库上游基线 `e6ec569`（v0.3.15）比较：双方都是 600 个文件；**460 个文件 blob 相同，140 个不同**；抽样 `agent/capture.go` 差异为 import 路径 `github.com/Autumn-27/artex` → `github.com/chu0119/artex`。**推断**：140 个差异主要来自模块改名与 fork 初始化/CI/文档提交，尚未逐文件归因；实现前以函数级 diff 复核。
- 源 `v0.3.15..53d480c` 共 **565 个提交**，`git diff --shortstat` = **1549 files changed, +332,901 insertions, −14,918 deletions**。
- 当前仓库不是纯上游 v0.3.15：已吸收 ARTEX-main/RuoJi6/artex-ld，报告、证据截图、finding evidence 已有自身实现；**Pojun 同名文件只做函数级增量合并，不能整文件覆盖**。

### 1.3 依赖差异与适配注意

| 项 | 本仓库 | 源 | 影响 |
| --- | --- | --- | --- |
| Go | 1.26.3 | 1.26.11 | 以当前工具链为准 |
| `norma` | 本地 `./norma` v0.4.3 | `v0.4.3` | 版本名义一致，但源为模块、本仓库为本地副本；调用面需逐项编译验证 |
| `go-mitmproxy` | v1.9.5 | v1.9.5 | 一致 |
| SQLite | v1.52.0 | v1.52.0 | 一致 |
| 新增依赖 | 无 | `chromedp`、`lego/v5`、`yaml.v3`、`logrus`、OTel 等 | **本轮不引入**：截图/视觉先复用现有浏览器/工具链，不把 Pojun 的 chromedp 依赖带入；按能力验证后再决定 |
| 前端 | Next.js 静态导出，中文 | 同栈，五语 i18n | 不移植五语字典/全站 i18n；只合并本次能力的组件片段 |

### 1.4 文档与 issue 证据

- README 第 12 节「交付：报告是产品，不是附件」明确：专业级 Word（封面/目录/页眉页脚/严重度着色/复测记录/流量证据/修复路线图，手写 OOXML 零外部依赖）、Markdown、一漏洞一 docx 批量 zip、目标达成情况、证据附件、报告版本。
- README 第 367 行：证据附件（截图 + Word/Excel/PPT/PDF 取样自动转图归档；任务内隔离、可归属漏洞）。
- CHANGELOG 关键报告/截图条目：v0.3.93/0.3.94（Word 结构升级）、v0.4.0（报告体验二期）、v0.4.20（单漏洞只嵌专属图）、v0.4.21–0.4.23（文档转图预览）、v0.4.24（漏洞详情现场证据支持文档）、v0.4.48（批量 Word 导出 docx-zip、图片缩放）、v0.4.53、报告导出乱码/UTF-8 修复、v0.4.145（reporter 下限等）。
- 2026-12-20 GitHub API：`open_issues_count=11`（含 PR）；#129 `渗透能力下降了`（open，2026-12-03）正文：『更新的太臃肿了。任务测试ARTEX能出的漏洞Pujun出不来。 ARTEX能拿的shell Pojun出不来。』；#147 `设置自主推进为默认关闭`（closed，担心长任务 token 费用）；#165 `对象漂移`（open）。
- **未验证项**：README/CHANGELOG 中报告/截图能力的每条细节未逐条对照最终代码；Pojun issue 与移植代码的因果未逐项复现；1500+ 文件增量未逐文件阅读（按用户指示不按整文件 diff 判断，只按能力/函数落点抽样核对）。

## 2. 能力清单与落点

### 2.1 建议纳入本轮（报告 / 截图 / 证据附件，非渗透重点）

| 能力 | 源落点 | 目标落点 | 移植方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- |
| P1 报告文本清洗与 UTF-8 安全：非法 UTF-8→U+FFFD、剔除 XML 控制字符、文件名/截断不劈汉字、下载头 RFC 5987 | `report/sanitize.go`（`cleanText`/`truncateUTF8`）、`report/docx.go`（`esc` 调用 `cleanText`）、`report/findings.go`（`FindingFilename`/导出文本）、`server/report_export.go`（`findingDocName`、`attachmentDisposition`） | `report/sanitize.go`（新文件）、`report/docx.go`（`esc` 改为 `cleanText` 后转义，只改函数实现）、`report/findings.go`、`server/report_docx.go`（导出名与 `Content-Disposition` 增强）、`server/server.go` 导出头（按需） | **Port**（新文件）+ **Replace**（当前 `esc`/命名/截断函数只改内部实现，不改导出契约；保留当前 8 章节报告校验） | B1 | 默认开启（纯 bugfix，无关闭副作用） | `go test ./report ./server` 新用例（非法 UTF-8/控制字符/OOXML 合法/中文文件名 RFC5987/不劈汉字）；`go build ./report ./server`；`go vet ./report ./server`；隔离库导出冒烟 |
| P2 任务目标达成情况（Goals）进入 Markdown/Word 报告 | `report/goals.go`（`GoalLine`/`GoalLines`/`GoalTally`）、`report/report.go`（`Input.Goals`、`Markdown` 段落）、`report/docx_build.go`（`TaskDocxInput.Goals`、`BuildTaskDocx` 段落）、`server/report_export.go`（读取 goal 节点并传入） | `report/goals.go`（新文件，文件头出处）、`report/report.go`（`Input` 追加字段）、`report/docx_build.go`（`TaskDocxInput` 追加字段、`BuildTaskDocx` 追加小节）、`server/report_docx.go`（导出时读取 goal 节点并传入；无 goal 节点时为 nil） | **Port**：`GoalLine`/`GoalLines`/`GoalTally` 原逻辑复制；报告字段 nil 时省略该节，因此旧任务报告不变 | B1 | 默认开启；无 goal 节点/旧任务自动省略，等价现状 | `report` 单测（有/无 goals、met/open 计数、未全部达成提示）；`server` 导出构造测试；隔离库任务含 goal 节点导出冒烟；`go vet ./report ./server` |
| P3 Word 导出增强：单漏洞文件名带标题（GHOUL 前缀、安全化、RFC5987）、大图压到 1600px JPEG、批量 Word `docx-zip`、移动端下载修复 | `server/report_export.go`（`findingDocName`、`shrinkDocxImage`）、`server/server.go`（`findingsExport` 的 `case "docx-zip"`、`zipDocxFiles`）、`web/src/app/(main)/function/findings/page.tsx`（导出面板/下载）、`web/src/components/task-run-window.tsx` 不相关 | `server/report_docx.go`（只追加 `findingDocName`/`shrinkDocxImage` 等价函数，命名改为 `ghoul-finding-...`）、`server/server.go`（只追加 `docx-zip` 分支与 `zipDocxFiles`）、`web/src/.../findings/page.tsx`（只追加格式选项与下载修复） | **Port**（新工具函数/分支整体移植）+ **Replace**（现有命名/导出路径按函数级改造，保留当前单文件导出与 `md-zip`/`csv`/`json`） | B2 | 默认开启（导出为只读；新增格式选项）；不改变现有 `md-single`/`md-zip` 输出 | `report`/`server` 单测：单漏洞命名安全化/长度、zip 内含每个 docx 且可解析、图片压缩失败回退原图、现有 `md-zip` 回归；前端 `tsc --noEmit`+`build:static`；隔离库导出冒烟 |
| P4 任务证据附件：`task_artifacts` 表、`save_evidence`/`list_artifacts` 工具、`report_finding` 回溯归属、附件 API/归属修改/扫描补登记、文档图片嵌入报告 | `db/task_artifacts.go`（`TaskArtifact`/`EnsureTaskArtifactsTable`/`InsertTaskArtifactWithinQuota`/`RetroBindIntentEvidence` 等）、`server/artifacts.go`（`RecordArtifact`/`recordArtifactAbs`/`scanTaskArtifactDir`/`writeThumbnail`/`artifactImageData`/`exportTaskArtifacts` 等）、`agent/tools_artifacts.go`（`saveEvidence`/`listArtifacts`）、`agent/finding_workflow.go`（提示与自动归属） | `db/schema.sql`（只追加 `task_artifacts` 表/索引）、`db/task_artifacts.go`（新文件）、`server/artifacts.go`（新文件）、`agent/tools_artifacts.go`（新文件）、`agent/tools.go`（只追加工具注册/开关）、`agent/finding_workflow.go`（只追加归属提示/调用）、`server/report_docx.go`/`report/docx.go`（在现有 `artifactImageResolver` 中合并 task_artifacts 图片，保留 finding_evidence 优先/隔离语义）、`server/server.go`（只追加路由） | **Port + Replace**：新表与现有 `finding_evidence` 共存，不迁移/删除旧证据；附件工具只在新开关开启时注册；`report_finding` 仅做同意图 `finding_id=0` 回溯归属（不抢占已归属其他 finding 的项） | B3 | **默认关闭**（`GHOUL_TASK_ARTIFACTS=off`）；关闭时工具列表/报告嵌入行为与现状一致；开启后 `save_evidence`/`list_artifacts`/附件 API 可用 | `go build ./db ./server ./agent`；`db` 附件配额/去重/归属/删除测试；`agent` 工具可用性与归属测试；隔离库 `ghoul_test_*` API 冒烟；`report` 嵌入解析器测试（跨任务/非图片/跨 finding 拒绝）；`go vet` |
| P5 文档转图预览与数据预览：doc/xls/ppt/pdf 前 3 页转 JPEG、异步队列（单 worker）、预览 sidecar、数据文件在线预览、`pojun-maint previews` | `server/artifact_preview.go`（`ensurePreviewWorker`/`enqueueArtifactPreview`/`generateArtifactPreview`/`serveArtifactPreview`/`regenerateArtifactPreview`/`recoverPendingPreviews`）、`server/artifact_data_preview.go`（`parseJSONPreview`/`parseCSVPreview`/`serveArtifactDataPreview` 等）、`server/artifact_autobind.go`（`autoBindArtifacts`）、`cmd/pojun-maint/main.go`（previews 子命令） | `server/artifact_preview.go`（新文件）、`server/artifact_data_preview.go`（新文件）、`server/artifact_autobind.go`（新文件）、`server/artifacts.go`（追加预览相关调用）、`cmd/ghoul-maint/main.go` 或现有维护命令（只新增子命令）、部署脚本/文档说明依赖（LibreOffice/poppler 可选）；**不改 Dockerfile 默认安装**（部署变更需单独批准） | **Port（新文件整体移植）**：保留源有界队列/启动恢复/失败 `preview_error`/单 worker 串行；缺 soffice/pdftoppm 时不 panic、写错误并降级；数据预览血缘与当前任务隔离一致 | B4 | **默认关闭**（`GHOUL_ARTIFACT_PREVIEW=off`）；开启后异步生成，失败不影响主流程 | `go build ./server ./cmd/...`；`server` 预览状态机/队列恢复/EXDEV/缺依赖用例；隔离库 API 冒烟（附件列表 `preview_state`、预览页返回 200/失败状态）；`go vet`；前端 `tsc` |
| P6 截图/视觉能力：`view_image` 工具、`VisionGuard`（非视觉模型剥离图片/限制图片数量）、视觉提示词与配置探测 | `agent/tools_image.go`（`SetVision`/`resolveTaskFile`/`sniffImageMediaType`/`viewImage`）、`agent/vision.go`（`VisionGuard`/`capImages`/`replaceImages` 等）、`agent/chat.go`（`SetVision` 接线/提示）、`agent/tools_insert.go`（仅注册点）、`server/server.go`（vision probe 路由/配置，按需） | `agent/tools_image.go`（新文件）、`agent/vision.go`（新文件）、`agent/chat.go`/`mainagent.go`/`planner.go`（只加 vision 开关接线）、`agent/tools.go`（只加工具注册点）、`server/server.go`/`agent/provider.go`（按需加配置/探测，默认关闭）、`web` 设置页（按需） | **Port**：新文件原逻辑复制；视觉能力默认关闭（`GHOUL_VISION=off`），非视觉配置下 `view_image` 不注册且 `VisionGuard` 剥离图片，保证与现状一致 | B5 | 默认关闭；开启后需模型支持图片 | `go test ./agent -run TestVision`（剥离/保留/cap/文件越界拒绝）；`go build ./agent ./server`；关闭态工具列表不变测试；`go vet ./agent ./server`；前端如有设置改动跑 `tsc` |
| P7 报告/证据前端体验：证据卡分块渲染、图片缩放（滚轮/拖拽/双击）、文档画廊/数据预览、移动端下载按钮 loading/延迟 revoke、报告 Tab 预览/复制 | `web/src/components/evidence-view.tsx`、`web/src/components/zoomable-image-dialog.tsx`、`web/src/components/artifact-data-viewer.tsx`、`web/src/components/traffic-evidence-viewer.tsx`、`web/src/app/(main)/function/tasks/detail/_tabs/report-tab.tsx`、`web/src/app/(main)/function/findings/detail/page.tsx`、`web/src/app/(main)/function/tasks/detail/_tabs/findings-tab.tsx`、`web/src/lib/{types,api,evidence-format}.ts` | 对应 `web/src` 文件（只合并本能力片段/组件；类型/API 追加；不整页重写；不引入五语 i18n 新键可先使用中文，后续另议） | **Port/Replace**：组件整体移植（新文件），现有页面只按 hook 点插入；与当前 evidence store/API 字段对齐；移动端下载修复为函数级替换 | B4/B5（随 P4-B5 后端落地） | 默认开启 UI 增强；仅在后端能力开启时显示对应入口 | `pnpm exec tsc --noEmit`；`pnpm build:static`；手工/自动页面冒烟（报告导出、证据图片预览、文档画廊、移动端按钮）；无 console error |
| P8 覆盖矩阵与报告「覆盖与排除」章节 | `agent/coverage_matrix.go`（`CoverageMatrixForTask`）、`agent/dimension.go`（`DimensionLabel`）、`server/report_export.go`（`reportCoverage`）、`report/report.go`（`CoverageSection`/`CoverageRow`）、`server/coverage_nudge.go`、`server/autopilot_extend.go`（只取矩阵供报告，不碰 autopilot） | `agent/coverage_matrix.go`（新文件）、`agent/dimension.go`（只追加函数/表，若当前已有等价则合并）、`report/report.go`/`docx_build.go` 追加 `Coverage`、`server/report_docx.go` 追加 `reportCoverage` 调用、`server/server.go` 覆盖 API（按需） | **Replace（与 BaaRai B4 去重；默认关闭）**：覆盖矩阵为只读计算；若 BaaRai 覆盖台账先落地则以台账为准，本项只保留报告渲染；否则以 Pojun 矩阵为先，默认 `GHOUL_COVERAGE_MATRIX=off`，避免改变 planner/nudge | B6 | 默认关闭；开启仅影响报告章节/只读 API | `go test ./agent -run TestCoverageMatrix`；`report` markdown/docx 覆盖章节用例；隔离库 `ghoul_test_*` 只读查询；关闭态报告不变；`go vet` |

### 2.2 明确 Skip / 延后项（与你的非渗透重点一致）

| 能力/模块 | 源落点 | 结论与理由 |
| --- | --- | --- |
| 多 Agent 自主推进、planner/worker 提示词与攻击链、人工收口、约束运行时同步等 | `agent/planner.go`、`agent/worker.go`、`agent/mainagent.go`、`agent/promptcatalog.go`、`server/engine*` 等（v0.4.145 主体） | **Skip**：Pojun #129 明确反馈渗透能力下降；这些能力与当前仓库引擎语义强耦合，不按功能点重写，避免引入回归 |
| 微信小程序/APK/移动端、源码/JS/API 契约、AI/LLM/云/AD/中间件/无线/合约等攻击面 | `skills/`、`agent/` 相关工具、`payload/`、`listener/`、`port_oast/`、`c2/`、`hostd/` 等 | **Skip**：属于渗透测试能力扩张，非本轮重点；体量大、依赖外部工具链且与 issue 风险冲突 |
| C2/后渗透、代理池/Clash/SSH 跳板、出口回执 | `c2/`、`mihomo/`、`proxyprobe/`、`egress/`、`opsec/` 等 | **Skip**：属高危/外部基础设施，当前仓库已有 Toshell C2/网关；不叠加 |
| LLM 预设/三通道轮询/多语 i18n/价格/配额/遥测 | `llmpresets/`、`pricing/`、`i18n/`、`web/src/lib/i18n/`、`telemetry/` | **Skip**：平台治理大块，与当前仓库 LLM 配置模型不同；仅按需后续单独立项 |
| 漏洞情报（FOFA/ZoomEye/Quake/NVD）、靶场/评测 harness、skills/MCP 预设 | `vulnintel/`、`mcp-servers/`、`eval/`、`eval/` 等 | **Skip**：pentest/情报能力，本轮不移植 |
| 字体二进制嵌入（仿宋/楷体/方正小标宋 TTF） | `report/docx_fonts.go`、`report/fonts/*.ttf`（约 21 MB） | **Skip/条件待确认**：当前 `report/docx_fonts.go` 已明确注释“不因许可不明的字体随仓库再分发”；Pojun 注释称字体为用户提供，但许可未核实。**未获你确认前不把 TTF 纳入仓库/二进制**；保留当前引用字体名 + 接收端安装时正常渲染的降级 |
| 单漏洞/任务 Word 的字体嵌入默认开启行为 | `report/docx_fonts.go` | **Skip**（随字体项）；仅保留当前空实现桩 |
| 报告 eval、年度总结、任务归档 v4 等 | `eval/`、`docs/`、`db` 归档相关 | **Skip/后续**：不在本轮报告/截图重点内；任务归档格式如与当前冲突以本仓库为准 |
| 五语 README/UI 翻译、截图目录 | `README.*`、`screenshots/`、`web/src/lib/i18n/` | **Skip**：文档/界面本地化不属于能力移植；不复制图片资产 |

### 2.3 共享热点文件与 hook 点

| 热点文件 | 计划 hook 方式 | 风险控制 |
| --- | --- | --- |
| `report/report.go` | 只追加 `Goals`/`Coverage` 字段与对应输出段落；不改现有摘要/发现/合并逻辑 | nil 时输出不变；先落测试锁现状 |
| `report/docx_build.go` | 只追加 `Goals`/`Coverage` 段落与 `TaskDocxInput`/`FindingDocxInput` 字段；不覆盖现有封面/目录/遍历/样式 | 旧任务 nil 省略；不动 gongwen 编号 |
| `report/docx.go` | `esc` 内部改为先 `cleanText` 再 XML 转义；其余方法不动 | 新测试覆盖控制字符/非法 UTF-8；保持 OOXML 合法 |
| `report/findings.go` | `FindingFilename`/截断类函数改按 rune 边界；导出文本加清洗 | 回归现有文件名断言；不改变排序/字段语义 |
| `server/report_docx.go` | 只追加命名/压缩/附件解析调用；保留 `exportTaskDocx`/`exportFindingDocx` 现有契约 | 旧接口路径/鉴权不变；新增 `task_artifacts` 只在开启时可见 |
| `server/server.go` | 只追加 `docx-zip` 分支、附件路由、vision 配置路由；复用 `s.handle` 鉴权 | 不删改现有导出格式与 MCP/路由 |
| `db/schema.sql` | 只追加 `CREATE TABLE IF NOT EXISTS task_artifacts` 及索引；不改 `finding_evidence`/`findings`/`traffic` 表 | 旧库幂等；附件配额/预览状态列只在新表 |
| `agent/tools.go`、`agent/tools_insert.go` | 只追加 `save_evidence`/`list_artifacts`/`view_image` 的注册与开关；不删除现有工具 | 默认关闭时不改变工具列表；工具描述保留出处注释 |
| `agent/finding_workflow.go` | 只追加 `report_finding` 后同意图未归属附件回溯归属 | 不抢占已归属其他 finding；无 runDir/task 上下文时跳过 |
| `evidence/`、`server/finding_evidence_api.go` | 不覆盖现有 screenshot/finding_evidence；`task_artifacts` 作为新存储，报告 resolver 合并时保留现有可信度过滤 | 跨任务/跨 finding 一律拒绝；非图片/未授权不嵌报告 |
| `web/src/app/(main)/function/tasks/detail/_tabs/report-tab.tsx` 等 | 只追加导出选项/预览/画廊组件；保留现有 API 契约与中文文案结构 | 不整页重写；类型只追加 |
| 部署脚本/Dockerfile | **本计划不改**；文档预览若依赖 LibreOffice/poppler，只在 README/安装说明中标注可选依赖 | 需你另批准才改镜像/安装脚本 |

## 3. 冲突纪律（本计划强制执行）

1. **新文件整体移植**，保留原逻辑与注释，文件头 `Ported from chu0119/Pojun@53d480c <path>`；保留 AGPL 版权与原作者头；字体二进制不移植（见 P2.2）。
2. **共享文件只加函数/类型/hook**，禁止三方合并/整文件替换；当前仓库已有实现优先，冲突语义以本仓库为准并记录偏差。
3. **函数级**：复制函数体 + 依赖闭包（类型、常量、模板、工具函数）；依赖版本差异只适配调用面；`norma` 不升级（除非另行批准）。
4. **schema 只追加**：`CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS`；不改既有列；`task_artifacts` 与 `finding_evidence` 并存。
5. **配置前缀**：新增开关 `GHOUL_*` 优先、`ARTEX_*` 回退；默认关闭/未配置=现状的项：`GHOUL_TASK_ARTIFACTS=off`、`GHOUL_ARTIFACT_PREVIEW=off`、`GHOUL_VISION=off`、`GHOUL_COVERAGE_MATRIX=off`；纯 bugfix（P1）与只读导出增强（P2/P3）默认开启但可回退。
6. **只读/写操作边界**：`save_evidence` 等写工具仅在开关开启时注册；`view_image` 只读但开启才注册；`artifact_preview` 后台队列不得越出任务目录/配额，失败降级不 panic。
7. **每批完成**：更新台账勾选；`CHANGELOG.md` `[Unreleased]` 一条；记录“改了什么/证据/偏差”；不改用户未提交文件；不自动 git commit。

## 4. 批次计划 B1–B6

| 批次 | 内容 | 独立验证 | 回滚方式 |
| --- | --- | --- | --- |
| **B1 ✅** | 报告文本清洗/UTF-8/文件名 + Goals 章节（P1/P2） | `go build ./report ./server`；`go vet`；`report`/`server` 单测；隔离库 Markdown/docx 导出冒烟 | 还原 `esc`/截断函数；去掉 Goals 字段（nil 省略）；新增 `sanitize.go` 可回退 |
| **B2 ✅** | Word 导出增强：命名/小图压缩/docx-zip/移动端下载（P3） | `go build ./server`；`server`/前端单测+`tsc`/`build:static`；隔离库导出与 zip 解包验证 | 去掉 `docx-zip` 分支与命名函数调用，恢复原命名；前端移除选项 |
| **B3 ✅** | `task_artifacts` 附件表 + `save_evidence`/`list_artifacts` + 自动归属 + 报告 resolver 合并（P4） | `go build ./db ./server ./agent`；`go vet`；`db`/`agent`/`server` 新用例；隔离库附件 API 冒烟；开关关闭态不回退 | `GHOUL_TASK_ARTIFACTS=off`；新表保留；回退工具注册与 resolver 分支 |
| **B4 ✅** | 文档/数据预览队列 + 维护命令 + 前端文档画廊/数据预览（P5/P7 部分） | `go build ./server ./cmd/...`；`server` 预览用例（队列/恢复/缺依赖/EXDEV）；隔离库 API 冒烟；前端 `tsc`/`build:static` | `GHOUL_ARTIFACT_PREVIEW=off`；不安装依赖时自动降级；移除路由/组件入口 |
| **B5 ✅** | `view_image` + `VisionGuard` + 证据卡/图片缩放 UI + 截图相关前端（P6/P7） | `go build ./agent ./server`；`agent` vision 单测；关闭态工具列表不变；隔离库配置冒烟；前端 `tsc`/`build:static` | `GHOUL_VISION=off`；移除工具注册与接线；图片组件保留无副作用 |
| **B6 ✅** | 覆盖矩阵 + 报告覆盖章节（P8；与 BaaRai B4 协调） | `go build ./agent ./server ./report`；矩阵/报告单测；关闭态报告不变；`go vet` | `GHOUL_COVERAGE_MATRIX=off`；不调用矩阵即恢复旧报告 |

## 5. 验收命令模板（批准后逐批记录）

- 编译：`GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache go build ./report ./server ./db ./agent ./cmd/...`（按批次取受影响包）。
- 静态检查：同环境 `go vet` 受影响包。
- 测试：`go test` 相关包；DB 测试使用名称含 `test` 的隔离库（`ghoul_test` / `ghoul_test_<batch>`），禁止生产库；无 DSN 显示 `skip`，**不写成通过**。
- 前端：`cd web && pnpm exec tsc --noEmit && pnpm build:static`。
- 内嵌构建：若改动前端/命令，`go build -tags embedui ./cmd/ghoul`。
- 冒烟：真实启动二进制（隔离数据目录 + 隔离库），验证报告页、导出接口（md/docx/docx-zip）、证据图片/附件预览接口返回码与启动日志无 panic。
- 失败逐条列；与移植相关就修，不相关单列既有失败。

## 6. 风险与需要你确认的问题

1. **范围确认**：是否同意只取报告/截图/证据附件/文档预览/视觉，Skip Pojun 的大量攻击面与 planner/worker 改造？如果你希望连 Pojun 的渗透能力也移植，需要另立计划并先评估 issue #129 的回归风险。
2. **字体许可**：`report/fonts/*.ttf` 约 21 MB，当前仓库已明确注释“不随仓库再分发许可不明字体”。是否维持不移植？若你有字体许可/来源证明，可改为可选开关（默认关闭）随 Release 分发。
3. **默认开关**：`task_artifacts`、文档预览、vision、coverage 矩阵是否接受默认关闭、经 `GHOUL_*` 或设置页开启？还是要求 `task_artifacts`/vision 默认开启？
4. **文档预览外部依赖**：是否接受依赖主机已安装 LibreOffice/poppler（不做 Docker/install 脚本变更，缺失时降级）？还是需要后续单独一个部署批次？
5. **覆盖去重**：Pojun 覆盖矩阵与 BaaRai 覆盖台账都涉及覆盖；是否接受二选一/合并由先落地者定主实现？
6. **上游 issue 风险**：Pojun #129 反馈能力下降、#165 对象漂移；本计划只取报告/证据/截图，是否还需要在批准前逐项核对相关 issue 的修复状态？
7. **测试环境与基线**：是否沿用 `ghoul_test`（现有文档记录 bench 实例 `127.0.0.1:55432`）及 `ghoul_test_*`？上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已提交为 `7a13208`，实现时是否以“`7a13208` 为基线、先跑一次当前基线测试”继续？
8. **前端语言**：不移植 Pojun 五语 i18n；本计划的新增 UI 是否只写中文（与当前仓库一致）？

## 7. 侦查结果评分（-100～+100 建议分）

> 口径：+100 = 强烈建议移植（价值高、风险低、当前缺失明确）；0 = 需先评估；-100 = 不建议/跳过。

| 侦查结果 | 评分 | 置信度 | 说明 |
| --- | --- | --- | --- |
| 报告文本清洗/UTF-8/文件名（P1） | +90 | 高 | 当前 `esc` 无控制字符清洗，bugfix 价值高、风险低 |
| 目标达成情况章节（P2） | +75 | 高 | 当前缺失，nil 省略不破坏旧报告 |
| 单漏洞命名/图片压缩/docx-zip（P3） | +75 | 高 | 用户明确关注的 Word 报告体验；导出只读 |
| task_artifacts 证据附件（P4） | +80 | 高 | 当前缺任务级附件库；需默认关闭并处理与 finding_evidence 共存 |
| 文档转图/数据预览（P5） | +65 | 中 | 非渗透价值高，但依赖 LibreOffice/poppler、后台队列与前端；默认关闭 |
| view_image + VisionGuard（P6） | +65 | 中 | 截图/验证码可看是用户点名能力；需默认关闭与 provider 兼容测试 |
| 前端证据/文档画廊/缩放/移动端下载（P7） | +55 | 中 | 体验价值高，依赖后端开关；不整页重写 |
| 覆盖矩阵 + 报告覆盖章节（P8） | +45 | 中 | 与 BaaRai 覆盖台账重叠；只读但涉及 planner/nudge 语义，默认关闭 |
| 字体二进制嵌入 | -40 | 高 | 当前仓库已明确拒绝许可不明字体再分发；未确认许可前不移植 |
| Pojun 渗透能力/planner/worker/prompt 改造 | -70 | 高 | issue #129 明确能力下降；体量大、与当前引擎冲突、非本轮重点 |
| 小程序/APK/C2/情报/LLM 预设/i18n 等 | -70 | 中 | 非本轮非渗透重点；不按功能点重写 |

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


### 8.5 来源项目专属：chu0119/Pojun 渗透能力缺口评分（相对本仓库 `7a13208`）

| 来源能力 | 源落点 | 本仓库现状 | 建议分 | 动作 |
| --- | --- | --- | ---: | --- |
| 微信小程序渗透完整链路（解包/审计/云开发/A-B 越权） | `skills/mini-program`、`miniapp_audit` 工具、相关脚本与 Playbook | 仅 `skills/chains-app` 有方法论/refs，无 `miniapp` 解包、审计工具与闭环 | +60 | Port（高价值缺口；需评估 #129/#165 与 range） |
| JS/sourcemap/API 契约与响应比对 | `js_audit`、`api_contract`、`diff_responses` 工具，`skills/api-security-testing`、`source-code-hunting` 等 | 无这些专用工具；当前有 api-recon、chains-web/recon 方法论与 WebFetch | +55 | Port（工具函数级，先做只读） |
| APK/移动端/二进制逆向与动态验证 | `skills/apk-reverse`、`binary-mobile-reversing`、`rea-binary-reversing`、jadx/apktool/frida/adb/objection 集成 | 只有 chains-app 规划与 refs，无 APK 解包/重打包/Frida 执行面 | +55 | Port（依赖宿主工具链，默认关闭） |
| 网络空间搜索/FOFA MCP/漏洞情报运营 | `vulnintel/`、`mcp-servers/`、`server/fofa_probe.go`、`POST /api/mcp/fofa/test`、`skills/...` | 当前已有 `vulnintel`、`search_vulns`/`get_vuln`/`get_poc`、`scan_with_nuclei`；缺 FOFA/ZoomEye/Quake 搜索与按时间流运营 | +45 | Replace/追加（与现有 vulnintel 合并） |
| 92 项宿主工具/协议库、16 个 Playbook、13 个 MCP 预设 | `hosttools/`、`skills/`、`mcp-servers/`、`resource/`、README 内置资产清单 | 当前 `hosttools/` 目录较小，无 16 Playbook/13 MCP 预设；有共享运行时与部分 hostd 能力 | +55 | Port（按需分批；工具安装面需隔离/审批） |
| C2 三形态/Clash(mihomo)/SSH 跳板/代理池/出口回执 | `c2/`、`mihomo/`、`proxyprobe/`、`egress/`、`opsec/`、`vault/` | 当前有 Toshell sidecar 只读 MCP + 10 个原生 `c2_*` 工具、全局代理/出口探测；无 Clash/SSH 跳板与多形态 C2 | +35 | Replace（保留 Toshell 为唯一 C2，不引入冲突后端） |
| 云/AI/中间件/无线/合约/CN OA 技能面 | `skills/cloud-attack-methods`、`cloud-k8s-hunting`、`ai-llm-app-attack`、`java-middleware-hunting`、`wireless-hardware-attack`、`smart-contract-audit`、`cn-oa-hunting`、`business-fraud-testing` | 当前只有 aws-iam-policy-analysis、azure-ad-attack、chains-* 等，缺上述专项 | +45 | Port（技能包级；依赖的宿主工具另批） |
| 自主推进/autopilot/planner/worker/prompt 体系 | `agent/`、`server/engine*`、`docs/`、CHANGELOG v0.4.x 主体 | 当前已有自身 planner/worker/completion/审核闸门；源侧 #129 反馈“渗透能力下降了”、#165 对象漂移 | −35 | Skip（不按功能点重写；继续观察上游修复） |
| 报告/截图/证据附件/文档预览/Word | 见原计划 P1–P8 | 已在原计划单独评分（P1 +90、P4 +80 等） | 不重复计分 | 按原计划 B1–B6 |
| LLM 预设/价格/配额/五语 i18n/OTel 遥测 | `llmpresets/`、`pricing/`、`i18n/`、`telemetry/` | 非渗透运营能力，当前仓库模型/UI 体系不同 | +15 | Skip/后续 |

**Pojun 小结**：名义渗透广度最高（90.5），尤其是移动端/小程序（92）、多攻击面技能（95）、执行面（94）与 Web/API 工具（92）；但质量修正 −15（#129 能力下降、#165 对象漂移、#147 自主推进 token 成本），综合 75.5。对本仓库最值得优先评估的是 miniapp、js_audit/api_contract/diff_responses、APK 工具链与 hosttools/playbooks/MCP 预设；**不建议整体移植其 planner/worker/prompt 体系**。

## 9. 既有工作区与归档说明

- 本文件补写时最新提交为 `7a13208`；上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已包含在该提交中，当前工作区无未提交代码修改。后续如出现用户修改，不触碰、不 revert。
- `.reference/chu0119-Pojun` 为参考目录，`.git/info/exclude` 已排除；未归档、未删除。第四阶段全部验收后先列绝对路径再删除，台账勾选“已归档”。
- 本文件为第一阶段草稿；批准后从 B1 开始，每批更新台账、CHANGELOG、验收证据。

## 10. 执行台账（第二阶段）

### B1 — 报告文本清洗/UTF-8/文件名 + 目标达成情况章节（P1/P2）✅ 已完成

**改了什么**

- 新增 `report/sanitize.go`（`cleanText`/`truncateUTF8`，`Ported from chu0119/Pojun@53d480c`）。
- `report/docx.go`：`esc` 先 `cleanText` 再 XML 转义（函数级替换，保留现有全部 DOCX 版式）。
- `report/findings.go`：`FindingsMarkdown`/`SingleFindingMarkdown` 出口清洗；`FindingFilename` 使用 `cleanText` 与按 rune 边界截断（不再按字节劈汉字）。
- 新增 `report/goals.go`（`GoalLine`/`GoalLines`/`GoalTally`）；`report/report.go` `Input.Goals` 与 Markdown「目标达成情况」；`report/docx_build.go` `TaskDocxInput.Goals` 与 DOCX「目标达成情况」表；`server/report_docx.go` 与 `server/server.go` 导出/Markdown 报告读取 goal 节点传入。
- 新增 `server/http_names.go`（`attachmentDisposition`，RFC 5987 `filename*`），`server/report_docx.go` 任务/单漏洞导出的 `Content-Disposition` 使用它。
- 新增测试：`report/pojun_b1_test.go`、`server/pojun_b1_test.go`。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `gofmt -w`（受影响 Go 文件） | 通过 |
| `go build ./report ./server` | 通过 |
| `go vet ./report ./server` | 通过 |
| `go test ./report -count=1` | `ok github.com/Autumn-27/artex/report 0.014s` |
| `go test ./server -run 'TestAttachmentDisposition|TestReportContract' -count=1` | `ok` |
| `GHOUL_TEST_PG_DSN='postgres://bench:***@127.0.0.1:55432/ghoul_test_pojun_b1?sslmode=disable' go test ./server -count=1` | `ok 44.350s` |
| 冒烟：`.cache/smoke-pojun-b1/ghoul -addr 127.0.0.1:18861 -proxy '' -data .cache/smoke-pojun-b1/data`，隔离库 `ghoul_test_pojun_b1_smoke` | `/api/health`=200、`/api/auth/status`=200；启动日志无 panic/fatal |
| 靶场回归 | **不涉及渗透能力，按用户指示未跑靶场测试** |

**偏差/说明**

- 按已批准决策：**不引入 Pojun 字体二进制**（`report/fonts/*.ttf` 未加入仓库，`embedGongwenFonts` 保持空实现）。
- Goals 在现有报告结构中的插入位置为「摘要」后/详细报告前（Markdown）与「二、测试范围与方法论 → 任务目标」后（DOCX）；nil 时完全省略，旧报告输出不变。
- Pojun 的 `findings.go` 额外字段（如发现者）不在 B1 范围，未移植；后续如该字段进入协议变更需单批处理。

### B2 — Word 导出增强：文件命名/小图压缩/docx-zip/移动端下载（P3）✅ 已完成

**改了什么**

- `server/report_docx.go`：新增 `findingDocName`（`ghoul-finding-<id>-<安全化标题>.docx`，空名回退日期）、`shrinkDocxImage`（>2MiB 图片缩到 1600px JPEG，失败回退原图）；`artifactImageResolver` 接入压缩；`exportFindingDocx` 使用 `findingDocName`。
- 新增 `server/image_thumb.go`（从源 `server/artifacts.go` 函数级移植 `writeThumbnail`/`findImageMagick`/`writeThumbnailGo`）。
- 新增 `server/report_docx_batch.go`（`buildFindingReportDocx`/`exportFindingsDocxZip`/`zipDocxFiles`）；`server/server.go` 的 `findingsExport` 追加 `docx-zip` 分支。
- 前端：`web/src/lib/api.ts` 增加移动端兼容 `triggerBlobDownload`（挂 DOM、30s 延迟 revoke），用于 `downloadFile`/发现导出/证据报文下载；`exportFindings` 格式加 `docx-zip`；发现页导出对话框加「Word 批量导出（一漏洞一 .docx,打包 .zip）」。
- 测试：`server/pojun_b2_test.go`（`TestFindingDocName`/`TestShrinkDocxImage`/`TestFindingsExportDocxZip`）。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./traffic ./server`、`go vet ./traffic ./server ./report ./db ./agent ./evidence/... ./cmd/ghoul-evidence-verify` | 通过 |
| `go test ./traffic ./report ./evidence/exportverify ./cmd/ghoul-evidence-verify -count=1` | 全部 `ok`（traffic `63.259s`） |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_b2_server`） | `ok 55.724s`（含 Pojun B2 测试与其余两批 B2 测试） |
| `go test ./agent -count=1`（隔离库 `ghoul_test_b2_agent`） | `ok 9.814s` |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | 通过（pnpm 只读锁警告不影响构建） |
| 冒烟：`.cache/smoke-b2/ghoul -addr 127.0.0.1:18864 -proxy '' -data .cache/smoke-b2/data`，隔离库 `ghoul_test_b2_smoke` | `/api/health`=200、`/api/auth/status`=200、未认证 `/api/traffic/export/har`=401；无 panic/fatal |
| **B1 后靶场回归（用户要求）** | `python3 bench/runner/run.py run --suite smoke --tag b1-regression`：**5/5 passed**（webapp-sqli 普通/重启、webapp-traversal、webapp-upload、juice-view-basket；6/6 检查项全部通过） |

**偏差/说明**

- 图片压缩 helper 只从源 `server/artifacts.go` 取出函数依赖，未移植整个 task_artifacts 存储/预览（P5 到 B4）。
- `server/report_docx_batch.go` 对每条漏洞复用当前 `artifactImageResolver` 与 `attachEvidenceArtifacts`，不引入 Pojun 的 task_artifacts 附件；Word 批量导出默认可用，仍保留现有 `md-single`/`md-zip`/`csv`/`json`。
- 字体二进制仍不引入；移动端下载修复通过通用 `triggerBlobDownload` 覆盖既有下载路径。

### B3 — task_artifacts 证据附件 + save_evidence/list_artifacts + 自动归属 + resolver 合并（P4）✅ 已完成

**改了什么**

- 新增 `db/task_artifacts.go`（配额/去重/归属/删除/扫描/预览状态列/`RetroBindIntentEvidence`），`db/schema.sql` 追加 `task_artifacts` 表与索引。
- 新增 `server/artifacts.go`（`RecordArtifact`/`recordArtifactAbs`/`scanTaskArtifactDir`/附件 API/导出 zip/缩略图），删除 B2 的 `server/image_thumb.go`（缩略图由完整 `artifacts.go` 提供，修正 B2 仅函数级移植的偏差）；文档预览队列推迟到 B4，未引入 `docpreview`/preview 路由。
- 新增 `agent/tools_artifacts.go`（`save_evidence`/`list_artifacts`/`artifactGuidance`/`TaskArtifactsEnabled`）；`agent/tools.go`、`agent/worker.go`、`agent/tools_insert.go` 增加附件工具按开关注册、`SetRunDir`/`SetArtifactRecorder`、worker 提示注入、`report_finding` 后同意图回溯归属。
- 新增开关 `GHOUL_TASK_ARTIFACTS`（默认 off，`ARTEX_TASK_ARTIFACTS` 兼容回退）；默认关闭时工具列表、worker 提示与报告嵌入行为不变。
- 服务端接入：`server/server.go` 仅在开关开启时注册 `/api/tasks/{id}/artifacts*` 路由并创建表；`server/assembly.go` 注入 `ListTaskArtifacts`/`TaskArtifactQuota`/`FindingTaskID` 并在开启时给 reporter 绑定 `list_artifacts`；`server/worker_pool.go` 注入 `ArtifactRecorder`；`server/report_docx.go`/`server/report_docx_batch.go` 的 `artifactImageResolver` 合并任务附件（保留 finding_evidence 优先与跨任务/跨 finding 拒绝，任务级报告可嵌任务级附件，单漏洞报告只嵌绑定该 finding 的附件）。
- 测试：`db/pojun_b3_test.go`、`agent/pojun_b3_test.go`、`agent/pojun_b3_gate_test.go`、`server/pojun_b3_artifacts_test.go`、`server/pojun_b3_artifacts_path_test.go`、`server/pojun_b3_artifacts_quota_test.go`、`server/pojun_b3_resolver_test.go`。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./db ./agent ./server`、`go vet ./db ./agent ./server ./traffic ./tools/report-eval` | 通过 |
| `go test ./db ./agent ./traffic ./tools/report-eval ./server -count=1`（全新隔离库 `ghoul_test_b3_final`） | 全部 `ok`（db 62.144s、agent 9.419s、traffic 63.193s、tools 0.006s、server 103.131s） |
| 附件定向用例（配额/去重/删除/扫描/并发/resolver 跨任务与跨 finding/路由默认关闭 404） | 通过 |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | 通过 |
| 冒烟：`GHOUL_TASK_ARTIFACTS=on .cache/smoke-b3/ghoul ...`（`ghoul_test_b3_smoke`） | `/api/health`=200、`/api/auth/status`=200、未认证 `/api/tasks/1/artifacts`=401、无 panic/fatal |

**偏差/说明**

- B2 偏差自动修正：图片缩略图不再停留在单独函数 helper，完整 `server/artifacts.go` 已移植并接入附件 API/导出；字体二进制仍按既定决策不引入。
- B3 不含文档预览队列/数据预览/`artifact_autobind` 主机自动关联（按计划 B4）；`task_artifacts` 表保留 preview 状态列供 B4 使用；未引入 `artifact_max_count/bytes` 设置页 UI（读取 settings 已有配额覆盖能力）。
- `report_finding` 的回溯归属仅在开关开启时执行，且不会抢占已归属其他 finding 的附件。
- B3 未启动靶场（用户指示靶场按需启动；本批为证据附件/非渗透能力，默认关闭）。

### B4/B5 执行记录（部分完成，2026-12-21）

- B4 已移植 `docpreview/`、`server/artifact_preview.go`、`server/artifact_data_preview.go`、`server/artifact_autobind.go` 并恢复 `artifacts.go` 预览 hook；预览/数据预览/auto-bind 路由按 `artifact_preview_enabled`（默认 off）门禁；未引入前端画廊/数据预览 UI 与维护命令。
- B5 已移植 `agent/vision.go`、`agent/tools_image.go`，新增 `Config.Vision`/`VisionGuard`、norma image block 与 OpenAI `image_url` 编码、`view_image` 按 `vision_enabled`（默认 off）注册、worker 视觉门禁；证据卡/图片缩放前端未移植。
- 设置页新增实验功能开关（`task_artifacts_enabled`/`artifact_preview_enabled`/`vision_enabled`/覆盖台账/噪声/边界/anti-poll/流量改写，全部默认关闭，env 优先）。

- B4/B5 阶段靶场回归（Planner/工具变更）：`bench smoke --tag b4b5` **5/5 passed**（4 normal + 1 restart，run files `bench/runs/20261221-16*-b4b5-*.json`）。

### B4/B5 补齐记录（2026-12-21）

- B4：`artifact-gallery`/`artifact-data-viewer`/`zoomable-image-dialog` 组件已接入任务详情「证据」Tab，`cmd/ghoul-maint previews` 已实现；`go build ./cmd/ghoul-maint ./server`、`web tsc --noEmit`、`build:static` 通过。
- B5：LLM profile 增加 `vision` 三态（`llm_profiles.vision`: ""/on/off），`profileVisionEnabled` 映射 `agent.Config.Vision`，未设置跟随全局 `vision_enabled`；`VisionGuard`/`view_image` 已接入，vision 单测通过。

- 最终验证（2026-12-21）：全量后端测试 db/agent/server/traffic/sidequestion/docpreview 全部通过（server 67.910s、db 62.811s、agent 2.356s、traffic 63.743s）；`web tsc --noEmit`/delivery 27/27/`build:static` 通过；靶场 `bench smoke --tag b4b5-final` 首轮 4/5（webapp-sqli normal flag 探测波动），复跑 `webapp-sqli --tag b4b5-final-retry` 1/1 通过（6/6）。

- 剩余补齐（2026-12-21）：覆盖前沿/风险别名/报告覆盖章节、anti-poll 捕获循环接入、tamper hook 版本/回滚与改写执行接线已实现；budget 主引擎账本与源完整 frontier 算法仍为精简/未完全接线（当前实现记录于 CHANGELOG）。最终全量：server 60.974s、report 0.014s、agent 8.238s 通过。

- 最终靶场回归（2026-12-21）：`bench smoke --tag b4b5-complete` **5/5 passed**（4 normal + 1 restart，逐项 6/6；run files `bench/runs/20261221-19*-b4b5-complete-*.json`）。

### 范围决定（2026-12-21）

- 用户明确 **Pojun 移动端下载不做**；B2 已合入的 `triggerBlobDownload` 修复保留现网兼容，但不再追加移动端下载相关工作。

### B4/B5/B6 完成与偏差修正（2026-12-22）

- B4/B5 已完整实现并标记；源 Pojun B6 覆盖矩阵按完整文件移植：`db/coverage_matrix_data.go`、`agent/coverage_matrix.go`、`agent/dimension.go`、`report` 的「覆盖与排除」Markdown/DOCX 章节、`server/coverage_matrix.go`（`reportCoverage` + 只读 `/api/tasks/{id}/coverage-matrix`），由 `coverage_matrix_enabled` 设置 / `GHOUL_COVERAGE_MATRIX` 控制，默认关闭；与 BaaRai B4 覆盖台账并存（BaaRai 台账为主，Pojun 矩阵只负责报告渲染/只读 API）。
- 新增测试：`agent/pojun_coverage_matrix_test.go`、`report/pojun_coverage_test.go`、`server/pojun_coverage_matrix_test.go`；关闭态不导入矩阵、报告不含「覆盖与排除」。
- Pojun 移动端下载维持用户决定不做。

### 归档记录（2026-12-25）

- `.reference/chu0119-Pojun`（commit `53d480c`，1719 个跟踪文件）已按用户确认删除；临时笔记 `.reference/tmp/lead-*` 一并清理。记录见 `docs/plans/merged-references-archive.md` 与 `docs/plans/merged-references-provenance.md`。
