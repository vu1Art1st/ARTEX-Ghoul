# wpsec/ARTEX-Pro 吸收计划（函数/包级移植）

> 状态：**草稿，待批准**（第一阶段只读侦察完成；本文件是唯一新增产物，未改动任何业务代码）
> 来源：`https://github.com/wpsec/ARTEX-Pro/tree/main`，固定 `1bc088e1a0edab7db58d6eaafa63c58dda3dfef6`
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

## 0. 三句话结论

1. **ARTEX-Pro 的核心增量就是交付报告优化。** 目标提交 `1bc088e`（`VERSION=0.3.20`）在共享 fork 点 `5c0dbd4` 之后有 **172 个提交**；其中 0.3.17–0.3.19 的大量提交围绕“单漏洞交付报告”：固定五段结构、事实字段整理、CVSS 4.0 本地评分、Burp 1.2/请求包导出、Python 重放脚本、证据版本一致性、生成中断恢复、报告提示词 v22 迁移、固定样本评测工具。**这与你的“ARTEX-Pro 报告优化”重点关注完全一致。**
2. **当前仓库已有“详细报告/8 章节契约/Yakit 原始请求包”，但没有 ARTEX-Pro 的“交付报告”独立层。** 当前有 `report/contract.go`（`ValidateDeliveryReport`/`ValidateDeliveryReportAuto`）、`findings.report`、报告 DOCX/Markdown；ARTEX-Pro 新增 `finding_delivery_reports(task_id,finding_id,content,cvss_vector,evidence_version,created_at,updated_at)`、`GET/PUT /api/tasks/{id}/findings/{finding_id}/delivery-report`、`POST .../generate` 与后端整理函数。因此采用**追加新表/新端点/新前端片段**，**不覆盖现有详细报告契约与 DOCX 导出**；两者并存。
3. **建议优先 B1/B2（交付报告 + CVSS + Burp 复现包/UI），B3 样本评测默认关闭，B4 运行窗口可选；网络空间搜索/红队专项/ZAP/默认 Skill 收敛等 Skip 或另立项。** 目标仓库的 `docs/交付报告规范.md` 是完整规范（86 行），可作为新的交付报告层的验收依据；不改现有报告提示词中已经自定义的内容，v22 迁移只匹配已知默认提示词。

## 1. 来源与基线

### 1.1 仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源仓库 | `https://github.com/wpsec/ARTEX-Pro`（`main` 为正式分支，另有 `artex-dev`、`artex-native-backup`） |
| 目标 commit | `1bc088e1a0edab7db58d6eaafa63c58dda3dfef6` |
| 提交日期/标题 | `2026-12-03 02:19:15 +0800`，`fix(docker): 兼容dash进程组终止` |
| 默认分支 | `main`（`origin/HEAD -> origin/main`） |
| 许可 | AGPL-3.0；`LICENSE` sha256 与本仓库相同：`0d96a4ff68ad6d4b6f1f30f713b18d5184912ba8dd389f86aa7710db079abcb0`；`NOTICE.md` 说明基于 Autumn-27 的 ARTEX |
| 版本 | 根 `VERSION` 为 `0.3.20`（从原生 ARTEX 0.3.15 接续） |
| 克隆位置 | `.reference/wpsec-ARTEX-Pro`（`.git/info/exclude` 已排除 `.reference/`） |
| 文档面 | `README.md` 529 行、`CHANGELOG.md` 959 行、`docs/交付报告规范.md` 86 行、`docs/漏洞流量证据.md`、`docs/2026-11-26-任务运行窗口.md`、`dev_docs/` 设计/评审档案；**无 `README-FORK`** |
| 依赖/工具链 | 模块名 `github.com/wpsec/ARTEX-local`；Go `1.26.11`；`norma v0.4.3`；`go-mitmproxy v1.9.2`；`modernc.org/sqlite v1.63.0`；无新增重大依赖 |
| 本仓库对照 | 模块 `github.com/Autumn-27/artex`；Go `1.26.3`；本地 `./norma` v0.4.3；`go-mitmproxy v1.9.5`；`modernc.org/sqlite v1.52.0` |

### 1.2 fork 点与增量（已核验）

- 在参考仓库临时 `git fetch /home/kali/Desktop/Ghoul HEAD` 后：`git merge-base FETCH_HEAD 1bc088e` = **`5c0dbd4bec940f3c0faf20705a56d879b57d3dfe`**（2026-10-08，`docs(readme): 标注本仓库为最后版本纯源码备份`）。
- 两侧共享历史；`5c0dbd4..1bc088e` 有 **172** 个提交，`5c0dbd4..HEAD` 有 **30** 个提交。
- `5c0dbd4` 是 Autumn-27 原仓库在 0.3.15 后的备份提交；ARTEX-Pro 在其上继续上游 0.3.16–0.3.20 与自有交付报告优化。当前仓库也在 0.3.15 基线上吸收了 ARTEX-main/RuoJi6/artex-ld，因此**重叠部分按能力去重**（如 0.3.16 的 ZAP MCP、默认 Skill 收敛，本计划 Skip）。
- 关键提交组（按 CHANGELOG 反查）：交付报告固定模板/事实/证据/攻击链校验（约 `78c32ede`、`cc4b23c2`–`683c6e0f`、`20d139e0`、`1cd637aa`、`4cfc8901` 等）；Burp 请求包（`fa4198a5`、`3ed69fb4`、`f06359e4`、`5b77fc91`）；CVSS 4.0 与版式（`a9218c11`、`d0f35f4b`、`99876a8b`）；报告生成恢复（`70f42dc6`、`61573832`）；运行窗口（`2c40212a`、`99876a8b`、`6f9bbe14`）；样本评测（`78c32ede`、`3d11aada` 等）；0.3.20 网络空间/红队专项（`5497ce5c`–`755bc6b0`）。

### 1.3 依赖差异与适配注意

| 项 | 本仓库 | 源 | 影响 |
| --- | --- | --- | --- |
| Go | 1.26.3 | 1.26.11 | 以当前工具链为准 |
| `norma` | 本地 `./norma` v0.4.3 | `v0.4.3` | 名义一致；源有本地 fork 补丁（如 LLM provider 行为）需逐 API 验证 |
| `go-mitmproxy` | v1.9.5 | v1.9.2 | 源较旧；**不要回退当前版本**，移植代码按当前 API 编译 |
| SQLite | v1.52.0 | v1.63.0 | 报告功能不直接依赖；如移植网络空间相关代码需另行适配（本计划 Skip） |
| 模块名 | `github.com/Autumn-27/artex` | `github.com/wpsec/ARTEX-local` | 移植文件改 import 到当前模块；保留出处头 |
| 前端 | Next.js 静态导出 | 同栈 | 只合并交付报告相关组件/工具函数，不整页替换 |

### 1.4 证据与未验证项

- 已读：README、CHANGELOG（0.3.15–0.3.20/Unreleased）、`docs/交付报告规范.md`、`docs/漏洞流量证据.md`、关键源文件函数清单（`server/delivery_report*.go`、`server/burp_package.go`、`server/report_eval.go`、`db/finding_delivery_reports.go`、`db/task_run_window.go`、`web/src/lib/delivery-report.ts`、`cvss-v4.ts`、`tools/report-eval/`）。
- 已核对：目标 `db/schema.sql` 新增 `finding_delivery_reports` 与 `task_run_window_audit` 等表/列；当前 `db/schema.sql` 无 `finding_delivery_reports`；当前无 `server/delivery_report*`/`server/burp_package.go`/`tools/report-eval`/`cvss-v4.ts`。
- 2026-12-20 GitHub API：`open_issues_count=16`（含 PR）；未见与“报告优化”同等规模的公开回退报告，但未逐 issue 阅读。
- 未逐函数验证：当前 `finding.Report` 与 ARTEX-Pro 交付报告的字段边界；CVSS 4.0 前后端算法一致性；Burp 包格式与当前 finding traffic evidence 的存储结构是否完全匹配；报告提示词迁移对真实模型输出的影响。以上在 B1 前做逐项核对。
- 补写本节时最新提交为 `7a13208`；上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已包含在该提交中，当前工作区无未提交代码修改。后续如出现用户修改，不触碰、不 revert。

## 2. 能力清单与落点

### 2.1 建议纳入本次范围的批次能力

| 能力 | 源落点 | 目标落点 | 移植方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- |
| A1 独立“交付报告”层：固定结构、事实字段整理、保存校验、生成（按 finding）与证据版本一致性；保留现有详细报告 | `server/delivery_report.go`（`deliveryReportAccess`/`getFindingDeliveryReport`/`saveFindingDeliveryReport`/`generateFindingDeliveryReport`/`completeDeliveryReport`/`parseDeliveryReportDraft`/`validate...` 等）、`server/delivery_report_template.go`（`validateDeliveryReportTemplate`/`normalizeStructuredDeliveryFields` 等）、`agent/delivery_report_template.go`（`DeliveryReportSectionOrder`/`DeliveryReportWritingRules` 等）、`db/finding_delivery_reports.go`、`db/schema.sql` 的 `finding_delivery_reports`、`server/server.go` 的 4 条 route | `db/schema.sql`（只追加 `CREATE TABLE IF NOT EXISTS finding_delivery_reports`）、`db/finding_delivery_reports.go`（新文件）、`server/delivery_report.go`（新文件）、`server/delivery_report_template.go`（新文件）、`agent/delivery_report_template.go`（新文件）、`server/server.go`（只追加路由/启动恢复挂接）、`server/dto.go`（追加字段）、`server/report_docx.go`（详细报告导出保持原逻辑，不替换） | **Port（新文件整体移植，改 import/依赖调用）+ Replace（与本仓库现有 `finding.Report` 详细报告/8 章节契约并存）**：交付报告写入新表，不动 `findings.report`；API 路径与源一致；模型调用复用当前 reporter provider 解析；不自动覆盖详细报告 | B1 | 建议**默认开启**（`GHOUL_DELIVERY_REPORT_V2=on`），`off` 时完全回退当前“只有详细报告”行为（见问题 2）；如担心模型成本可先默认 off | `go build ./db ./server ./agent`；`db` 交付报告 CRUD/版本/恢复用例；`server` 模板校验/固定五段/HTTP Burp 包缺项保留草稿/CVSS 校验用例；隔离库 `ghoul_test_*` API 冒烟（GET 404→PUT/生成→GET）；旧 `ValidateDeliveryReport`/`CompactDeliveryReport` 回归全绿；`go vet` |
| A2 CVSS 4.0 本地计算与单行头/向量校验 | `server/delivery_report.go`（`normalizeCVSS4BaseVector`/`cvss4MetricValues`）、`web/src/lib/cvss-v4.ts`（508 行本地评分算法）、`web/src/lib/delivery-report.ts`（CVSS 解析/渲染/校验） | `server/cvss4.go` 或 `server/delivery_report_cvss.go`（新文件，只移植纯函数）、`web/src/lib/cvss-v4.ts`（新文件，整文件移植）、`web/src/lib/delivery-report.ts`（新文件/片段）、`report` 相关（仅交付报告渲染，不改现有 docx 中 CVSS v3.1 文案） | **Port**：评分算法/向量解析整体移植，前后端同一规则；缺有效向量显示「待评估」；错误向量保存前拒绝（与源一致）；旧详细报告不受影响 | B1（前端部分随 B2） | 随 A1；关闭 A1 时不启用 | `go test ./server -run TestCVSS4`（合法/非法向量、边界指标、评分等级与前端 golden 一致）；`web` `delivery-report.test.ts` 移植并通过；`tsc --noEmit` |
| A3 Burp 复现包下载（zip）+ 正文 Burp 请求块/复制 + Python 复现脚本生成 | `server/burp_package.go`（`downloadFindingBurpPackage`/`loadBurpPackageExchanges`/`buildBurpReproductionArchive`/`burpReplayRequest`/`burpResponseEvidence`）、`server/delivery_report.go`（`ensureDeliveryBurpSection`/`deliveryBurpEvidenceRequest`/`deliveryBurpSectionRange`/`normalizeDeliveryRequestContentLength` 等）、`web/src/components/burp-package-download-button.tsx`、`web/src/lib/delivery-report.ts`（Python 脚本生成/请求块） | `server/burp_package.go`（新文件）、`server/delivery_report.go`（合并/调用）、`server/server.go`（只追加 `GET /api/tasks/{id}/findings/{finding_id}/burp-package`）、`web/src/components/burp-package-download-button.tsx`（新组件）、`web/src/lib/delivery-report.ts`（脚本生成函数） | **Port**：zip 内容（每绑定请求/响应文件 + manifest/说明）整体移植；请求来自当前 `finding_traffic` 绑定/evidence store，绝不从模型文本编造；认证信息按采集值保留；只重算 Content-Length，去除 Transfer-Encoding；非 HTTP/无绑定明确标注，不生成占位请求 | B2（后端 zip 可随 B1 先落地） | 开启 A1 时启用；导出只读 | `go test ./server -run TestBurp`（归档内容/manifest/请求重放/响应证据校验、缺失绑定）；前端测试（Python 脚本顺序/代理回退/BURP_PROXY/BURP_CA_CERT）；隔离库 `ghoul_test_*` 下载 zip 冒烟（404/200/内容清单）；`go vet` |
| A4 报告生成中断恢复与证据版本更新 | `db/finding_delivery_reports.go`（`FindingsMissingReportsBefore` 等）、`server/scheduler.go`（恢复扫描/去重）、`server/delivery_report.go`（生成完整流程、证据版本校验）、`server/server.go`（`setPausedTaskReportStatus`/任务报告状态） | `db/finding_delivery_reports.go`（随 A1 移植函数）、`server/scheduler.go`（只加恢复任务）、`server/delivery_report.go`（生成流程）、`server/server.go`/`dto.go`（只追加报告状态） | **Port + Replace**：启动后自动重试“reporter 会话已存在但两份报告均未保存”的漏洞；只处理 `finding.created_at < 恢复边界` 且会话/活动证据存在；不重复入队（源侧去重语义）；与当前调度器/报告生成链路合并 | B1 | 随 A1 开启；关闭 A1 时无恢复行为 | `server` 恢复扫描用例（旧 finding 无报告→入队；已有部分报告→不覆盖；边界时间）；隔离库 `ghoul_test_*` 重启扫描冒烟；日志有恢复记录无 panic |
| A5 交付报告默认提示词 v22 迁移（只升级已知默认，保留自定义） | `server/orchestration.go`（约 835/1056 行，`reporter_prompt_delivery_template_v22` 一次性 flag、已知默认 prompt hash 匹配）、测试 `server/delivery_report_template_test.go` 的 `testdata/reporter-default-v*.txt`、`docs/交付报告规范.md` | `server/orchestration.go`（新增迁移函数；保留现有 `reseedReporterPrompt`/`upgradeReporterTriggerMessage` 机制）、`server/testdata/reporter-default-*.txt`（新增历史默认样本）、`agent/promptcatalog.go`/`server` 默认 reporter 提示词（只追加/替换默认常量，不覆盖库内已有用户自定义） | **Replace**：按当前已有的一次性 flag 模式追加 `reporter_prompt_delivery_template_v22`；只有库内提示词等于已知旧默认/已知 hash 之一才升级；用户改过的提示词、已有自定义版本不覆盖；新库直接 seed 最新默认（源行为） | B1 | 迁移仅匹配已知默认时生效；不改变自定义提示词 | `server` 迁移用例（旧默认 v3/v4/v9/v10/v11/v13/v14/v22 → 升级；自定义 → 保持原样；重复启动不重复追加版本）；隔离库 `ghoul_test_*` 冒烟；`go vet ./server` |
| A6 报告/发现前端：任务报告 Tab 汇总、交付报告编辑/预览/复制、发现详情交付报告区、Burp 下载按钮、CVSS 等级展示 | `web/src/app/(main)/function/tasks/detail/_tabs/report-tab.tsx`、`web/src/app/(main)/function/findings/detail/_components/delivery-report-section.tsx`、`web/src/app/(main)/function/findings/detail/page.tsx`、`web/src/lib/delivery-report.ts`（888 行）、`web/src/lib/api.ts`、`web/src/lib/types.ts`、`web/e2e/delivery-report.spec.ts` | 对应 `web/src` 文件（只合并交付报告相关片段/组件；类型/API 追加；不整页重写；不引入源侧其它 UI 改动） | **Port/Replace**：`delivery-report.ts` 新文件整体移植；页面只按 hook 点插入；与当前 API 字段对齐；保留当前中文 UI 与现有详细报告展示 | B2 | 随 A1；关闭 A1 时隐藏入口 | `pnpm exec tsc --noEmit`；`pnpm build:static`；移植 `delivery-report.test.ts`；页面手工/自动冒烟（草稿/已保存/版本不一致提示/复制/Burp 下载），控制台无 error |
| A7 固定样本报告评测工具与受控 live 接口（默认关闭） | `tools/report-eval/`（`evaluate.py`、`corpus.go`、`cases/*.json`、`policies/before.go`、`README.md`、测试）、`server/report_eval.go`（`reportEvalEnabled`/`reportEvalInfo`/`runReportEvalCase`）、环境变量 `ARTEX_REPORT_EVAL_ENABLED` | `tools/report-eval/`（新目录，整体移植；脚本中 ARTEX 名称/端口可保留为兼容说明）、`server/report_eval.go`（新文件，改前缀为 `GHOUL_REPORT_EVAL_ENABLED`，保留 `ARTEX_REPORT_EVAL_ENABLED` 回退）、`server/server.go`（只追加 2 条 route，未开启返回 404） | **Port**：离线工具不联网（`prepare`/`collect`/`review`/`compare`）；live 接口默认关闭、仅显式 env 开启、复用当前 JWT 鉴权、只接受固定 case id；样本/参考答案/评分标准保持合成数据；**不修改现有 reporter/模型配置** | B3 | `GHOUL_REPORT_EVAL_ENABLED` 默认 false | `python3 -m unittest`（tools/report-eval 自带测试）；`go test ./server -run TestReportEval`；`go build ./server`；关闭态路由 404；隔离库/本机冒烟只测 info/404（不真实调模型，除非你批准并配置测试 LLM）；`go vet ./server` |
| A8 任务运行时间窗口（指定日期启停 + IANA 时区 + 到期暂停恢复确认 + 审计） | `db/task_run_window.go`（`ValidateTaskRunWindow`/`StartTime`/`PauseTime`/`NextStop`/`ReplaceTaskRunWindow`）、`server/task_run_window.go`（`updateTaskRunWindow`/`pauseOutsideRunWindows`/`startScheduledTasks`/状态守卫）、`db/schema.sql`（`tasks.run_window`/`run_window_revision`/`task_run_window_audit`）、`server/manager.go`/`engine.go`/`goals.go`、`web/src/components/task-run-window.tsx`、`docs/2026-11-26-任务运行窗口.md` | `db/task_run_window.go`（新文件）、`db/schema.sql`（只追加 2 个 tasks 列 + 1 张审计表）、`server/task_run_window.go`（新文件）、`server/server.go`（只追加 API/启动恢复/守卫调用）、`web/src/components/task-run-window.tsx`（新组件）、前端任务列表/详情只加字段 | **Port（新文件）+ 追加列**：未设置窗口时所有调度路径等价现状；到期暂停/禁重跑；时区按 IANA；审计写入新表；不碰当前任务状态机现有语义（仅在入口加守卫） | B4（可选） | 默认未设置窗口（行为不变）；设置后生效 | `db` 窗口解析/NextStop/持久化/审计用例；`server` 守卫/到期暂停/过期编辑冲突/恢复用例；隔离库 `ghoul_test_*`；前端 `tsc`/`build:static`；`go vet` |
| A9 sidequestion 大快照摘要分块上限修复（非报告但同批风险低） | 提交 `34ae6030` 所在 `sidequestion/context.go`（摘要分块/输出为空/截断报错处理） | `sidequestion/context.go`（只改对应函数常量/错误分支）、`sidequestion/context_test.go`（追加用例） | **Port/Replace（bugfix）**：按提交 diff 复制函数级改动；保留当前 sidequestion 语义与测试 | B5 | 默认开启（bugfix） | `go test ./sidequestion` 全量；新增空输出/截断/意外工具调用用例；`go vet ./sidequestion` |

### 2.2 明确 Skip / 延后项

| 能力/模块 | 源落点 | 结论与理由 |
| --- | --- | --- |
| 网络空间搜索引擎、候选评估与受控入队、单位域名扩展、WAF 降噪/红队专项授权闭环 | `server/cyberspace*`、`db/task_cyberspace*`、`db/task_redteam_authorization_scopes`、`skills/`、`docs/2026-11-27-网络空间搜索引擎.md` 等 | **Skip**：属于渗透测试能力扩张，不是本轮“报告优化”重点；依赖外部 FOFA/ZoomEye/Quake 等与多张新表，体量大 |
| OWASP ZAP MCP 默认集成、ZAP 容器内进程生命周期修复、BloodHound 默认移除、默认 Skill 集收敛 | `Dockerfile`、`docker-compose*`、`server/zap*`/MCP 配置、`skills/`、`docs` | **Skip**：部署/环境与工具集策略差异；当前仓库已有自身 MCP/Skill 配置，直接合入会改变默认环境与技能集 |
| 版本号文件/镜像命名/Release 说明/分支规则等 | `VERSION`、`install.sh`、`README`、`dev_docs` | **Skip**：发布工程与文档治理；不改变当前仓库版本命名（Ghoul）；如需只读参考不改代码 |
| UI 错误页汉化/登录须知/导航小修等 0.3.16–0.3.19 零散 UI 修复 | `web/src/app/error.tsx`、`global-error.tsx`、登录页等 | **Skip**：非报告核心，与当前 UI 状态可能冲突；仅在本次触及的页面顺带保留现有行为 |
| 上游 LLM 异常暂停通知、通知渠道、告警投递回归等 | `server` 通知/暂停相关提交 | **Skip**：当前仓库已有通知/暂停体系，无法直接对照；另立项 |
| 0.3.16 安全/依赖/构建杂项（go 依赖、Docker 构建等） | `go.mod`、`Dockerfile`、CI | **Skip**：不升级依赖/不回退 mitmproxy；构建适配仅按当前仓库需要 |

### 2.3 共享热点文件与 hook 点

| 热点文件 | 计划 hook 方式 | 风险控制 |
| --- | --- | --- |
| `db/schema.sql` | 只追加 `CREATE TABLE IF NOT EXISTS finding_delivery_reports`（A1）、`task_run_window_audit`（A8）、`ALTER TABLE tasks ADD COLUMN IF NOT EXISTS run_window/run_window_revision`（A8）；**不追加网络空间/红队表** | 旧库幂等；不改 `findings.report` 与现有表 |
| `db/finding_delivery_reports.go` | 新文件；只读/写入新表，不覆盖 `findings.report` | 详细报告与交付报告分离；版本字段对齐现有 `findings.evidence_version` |
| `server/server.go` | 只追加路由（delivery-report GET/PUT/generate、burp-package、report-eval、run-window）与启动恢复调用；不替换现有路由/鉴权 | 全部复用 `s.handle`/JWT；关闭开关返回 404/不挂载 |
| `server/orchestration.go` | 追加一次性 v22 迁移函数，沿用现有 `reseedReporterPrompt` 模式；只匹配已知旧默认 hash；不动现有 `reporter_prompt_delivery_contract_v1` 标志 | 用户自定义提示词零覆盖；测试锁住 old-default → new、custom → unchanged |
| `server/delivery_report*.go`、`agent/delivery_report_template.go` | 新文件整体移植；保留原注释与出处；函数调用面适配当前 `provider`/`conversation`/`evidence` API | 与当前 8 章节 `report/contract.go` 并存，不调用 `ValidateDeliveryReport` 替换交付报告模板校验 |
| `server/finding_traffic.go`、`evidence/` | 只为 Burp 包读取绑定流量/快照，不改绑定/快照写入；兼容当前 `TrafficEvidenceSnapshot` 字段 | 不修改证据存储格式；模型文本不生成请求 |
| `web/src/lib/types.ts`、`api.ts` | 只追加交付报告/运行窗口 DTO 与 API 方法 | 类型兼容旧数据；不删除现有字段 |
| `web/src/app/(main)/function/findings/detail/page.tsx`、`tasks/detail/_tabs/report-tab.tsx` | 只插入交付报告组件/区块；保留当前发现详情/报告 Tab 现有内容 | 开关关闭不渲染；不覆盖当前详细报告/导出按钮 |
| `agent/promptcatalog.go` | 只追加默认 reporter 交付报告模板常量/版本；不覆盖用户已保存提示词 | 迁移按已知默认 hash |
| `sidequestion/context.go` | 只改摘要分块常量与错误分支（A9） | 保留现有窗格预算测试 |

## 3. 冲突纪律（本计划强制执行）

1. **新文件整体移植**，保留原逻辑与注释；文件头 `Ported from wpsec/ARTEX-Pro@1bc088e <path>`；保留 AGPL 归属与原作者头。
2. **共享文件只加函数/类型/hook**，禁止三方合并/整文件替换；当前仓库已有实现优先，语义冲突以本仓库为准并记录偏差。
3. **函数级**：复制函数体 + 依赖闭包（类型/常量/模板/工具函数）；`norma` 与 `go-mitmproxy` 版本不回退；依赖差异只适配调用面。
4. **schema 只追加**：`CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS`；不改既有列；新表 `finding_delivery_reports` 与当前 `findings.report` 并存；不迁移/删除旧报告。
5. **配置前缀**：新增统一 `GHOUL_*`（`GHOUL_DELIVERY_REPORT_V2`、`GHOUL_REPORT_EVAL_ENABLED`），旧 `ARTEX_*` 兼容回退；`report eval` 默认关闭。
6. **危险/写操作默认关闭**：交付报告生成/保存是对新表的写操作，但为用户明确要求的报告能力；按开关可整体回退；报告评测接口默认关闭；运行窗口未设置=不改行为。
7. **模型输出边界**：Burp 请求包只从已绑定 HTTP 流量证据生成，不由模型编造；缺失流量/请求不完整时标注并保留草稿；不把请求包描述成已在 Burp 发送/验证。
8. **每批完成**：更新台账勾选；`CHANGELOG.md` `[Unreleased]` 一条；记录“改了什么/证据/偏差”；不自动 git commit，不触碰用户未提交修改（当前最新提交 `7a13208`，工作区无未提交代码修改）。

## 4. 批次计划 B1–B5

| 批次 | 内容 | 独立验证 | 回滚方式 |
| --- | --- | --- | --- |
| **B1 ✅** | 交付报告后端层（新表/CRUD/生成/恢复）、CVSS 4.0 纯函数、提示词 v22 迁移（A1/A2/A4/A5） | `go build ./db ./server ./agent`；`go vet`；`db`/`server` 模板/事实字段/CVSS/恢复/迁移单测；隔离库 `ghoul_test_*` API 冒烟；旧 8 章节报告回归 | `GHOUL_DELIVERY_REPORT_V2=off`；停用新路由/调度恢复；新表保留；旧 `findings.report` 不受影响 |
| **B2 ✅** | Burp 复现包 zip + Python 重放脚本 + 交付报告前端（Report Tab/发现详情/Burp 下载/CVSS 展示）（A3/A6） | `go build ./server`；`server` burp 包测试；`pnpm exec tsc --noEmit && pnpm build:static`；前端 `delivery-report.test.ts`；隔离库导出冒烟（404/200/内容清单） | 关闭前端入口与路由；`delivery-report.ts` 新文件可移除；后端保留 B1 不依赖 |
| **B3 ✅** | 固定样本报告评测工具 + 受控 live 接口（默认关闭）（A7） | `python3 -m unittest`（tools/report-eval）；`go test ./server -run TestReportEval`；`go build ./server`；默认关闭路由 404；不真实调模型在冒烟中只测 info/404 | 移除 `tools/report-eval` 与 `server/report_eval.go`/路由；环境变量无副作用 |
| **B4 ✅** | 任务运行时间窗口（新表/守卫/UI，未设置即现状）（A8） | `go test ./db ./server` 窗口测试；`go build ./server`；`tsc`/`build:static`；隔离库 API 冒烟（不设窗口/设一次/到期暂停/审计） | 新列/新表保留但停用路由/守卫；未设置窗口任务行为不变 |
| **B5 ✅** | sidequestion 摘要分块修复（A9） | `go test ./sidequestion -count=1`；`go vet ./sidequestion` | 只回退该函数常量/错误分支；当前测试保持 |

## 5. 验收命令模板（批准后逐批记录）

- 编译：`GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache go build ./db ./server ./agent ./report`（按批次取受影响包）。
- 静态检查：同环境 `go vet` 受影响包。
- 测试：`go test` 相关包；DB 测试必须使用名称含 `test` 的隔离库（`ghoul_test` / `ghoul_test_<batch>`），禁止生产库；无 DSN 标注 `skip`，不写成通过。
- 前端：`cd web && pnpm exec tsc --noEmit && pnpm build:static`。
- 内嵌构建：如改动前端/命令，`go build -tags embedui ./cmd/ghoul`。
- 冒烟：真实启动二进制（隔离数据目录 + 隔离库），核对 `/api/tasks/{id}/findings/{fid}/delivery-report`、`/burp-package`、`/api/report-eval`（默认 404）与报告页面返回码/启动日志无 panic；不执行会中断现有任务的 Docker 重建。
- 失败逐条列出；与移植相关就修，不相关单列既有失败。

## 6. 风险与需要你确认的问题

1. **交付报告默认开关**：A1 是否接受默认开启（`GHOUL_DELIVERY_REPORT_V2=on`，`off` 回退当前行为）？源默认会在 reporter 生成/保存交付报告，可能增加一次模型调用/改变报告字段与界面；若你更重视“零行为变化”，建议 B1 先默认 off，验收后再切 on。
2. **提示词迁移**：v22 迁移只覆盖已知默认 reporter prompt；当前仓库已有 `reporter_prompt_delivery_contract_v1`（8 章节/Yakit）迁移标志。是否同意新增一个独立的 v22 flag，保留两套契约并存（详细报告 8 章节 + 交付报告固定模板）？还是希望统一成一个模板？
3. **证据/请求包格式**：ARTEX-Pro 的 Burp 包/请求块依赖其 `finding_traffic` 绑定与 `TrafficEvidenceSnapshot` 字段；当前仓库已有 `finding_traffic`/evidence snapshot（结构可能有差异）。是否接受先做字段映射适配、若不能一一对应则仅对有完整绑定的 finding 生成 Burp 包（缺项标注草稿）？
4. **CVSS 文案冲突**：当前 `report/docx_build.go` 中有“CVSS v3.1”表述，ARTEX-Pro 交付报告引入 CVSS 4.0。是否只对“交付报告”区域使用 CVSS 4.0、旧详细报告/DOCX 保持现有文案？
5. **范围**：网络空间搜索/红队专项/ZAP/默认 Skill 收敛是否确认 Skip？B4 运行窗口是否纳入本次，还是先只做报告 B1–B3？
6. **评测接口**：A7 的 live 接口会调用真实 LLM；本机冒烟是否只测默认关闭/路由存在性，不真实调用模型？如果要做真实样本评测，需要单独批准并提供隔离测试模型配置。
7. **测试环境**：是否沿用 `ghoul_test`（现有文档记录的 bench 实例 `127.0.0.1:55432`）与 `ghoul_test_*`？上一轮工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已提交为 `7a13208`，实现时是否以“`7a13208` 为基线、先跑一次当前基线测试”继续？
8. **上游 issue/CI**：ARTEX-Pro API `open_issues_count=16`（含 PR），`dev_docs/review/【待处理】README.md` 记录过历史测试失败（如 `TestFindingDeliveryReportIsolationAndEvidenceVersion`、`TestGraphOverviewExpandsAssociatedCompanyScope`）。是否需要在 B1 前先跑一次当前仓库基线测试，把既有失败单列？

## 7. 侦查结果评分（-100～+100 建议分）

> 口径：+100 = 强烈建议移植（价值高、风险低、当前缺失明确）；0 = 需先评估；-100 = 不建议/跳过。

| 侦查结果 | 评分 | 置信度 | 说明 |
| --- | --- | --- | --- |
| A1 交付报告独立层/固定结构/事实字段 | +88 | 高 | 用户点名的报告优化核心；新表/新 API 可与现有详细报告并存 |
| A2 CVSS 4.0 本地算法/校验/展示 | +82 | 高 | 当前缺失；前端+后端纯函数可移植；需前后端一致性测试 |
| A3 Burp 复现包 zip + 请求块 + Python 重放脚本 | +80 | 高 | 当前缺失，报告可复现价值高；只读导出 |
| A4 报告生成中断恢复/证据版本一致 | +72 | 中高 | 解决重启丢报告；需与当前调度器/会话合并 |
| A5 默认提示词 v22 迁移 | +65 | 中高 | 需严格只匹配已知默认；已有迁移框架可复用 |
| A6 报告/发现前端交付报告 UI | +70 | 中高 | 用户可见价值大；只合并相关组件，需 `tsc`/构建测试 |
| A7 固定样本评测工具（默认关闭） | +55 | 高 | 质量工程价值高；不真实调模型即可测离线；live 接口需默认关闭 |
| A8 任务运行窗口 | +50 | 中 | 非报告重点但非渗透、可独立；大改动可选，默认未设置不变 |
| A9 sidequestion 摘要分块修复 | +60 | 中 | 低风险 bugfix，可与 B5 顺带；与报告非直接相关 |
| 网络空间/红队专项/WAF | -45 | 中 | 渗透能力扩张，非本轮重点，依赖外部数据源/大表 |
| ZAP MCP/默认 Skill 收敛/BloodHound 移除 | -50 | 中 | 部署/环境策略改动大，当前仓库已有自己配置；Skip |
| 版本/发布/CI 杂项 | -40 | 高 | 非能力核心；不改 Ghoul 发布命名 |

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


### 8.5 来源项目专属：wpsec/ARTEX-Pro 渗透能力缺口评分（相对本仓库 `7a13208`）

| 来源能力 | 源落点 | 本仓库现状 | 建议分 | 动作 |
| --- | --- | --- | ---: | --- |
| 交付报告优化（独立交付报告/CVSS 4.0/Burp 复现包/Python 重放/报告评测/恢复） | 见原计划 A1–A7（`server/delivery_report*.go`、`server/burp_package.go`、`tools/report-eval/` 等） | 当前有 8 章节详细报告、DOCX、证据硬闸；无交付报告层/CVSS4/Burp 包/报告评测 | +85（组） | 按原计划 B1–B3 |
| 网络空间搜索引擎与候选评估（FOFA/ZoomEye/Quake/Shodan/Hunter + 受控入队） | `server/cyberspace_search*`、`server/cyberspace_discovery*`、`server/cyberspace_triage.go`、`db/task_cyberspace_*`、`skills/interpret-cyberspace-observations`、`redteam-cyberspace-attack-surface` | 当前无搜索接口与候选表（`server/gate.go` 只在注释提到 fofa/shodan/quake 指纹门控）；有 ScopeSentry 与基础 vulnintel | +55 | Port（需外部数据源/新表；若纳入需单独批准） |
| 红队专项授权/复核闭环/WAF 降噪 | `server` 提交 `516cb8f6`/`a638463b`/`755bc6b0`、`db/task_redteam_authorization_scopes`、相关 skills | 当前有 task/company scope、intercept 审批、约束与 C2 安全，但无红队专项授权/复核/WAF 降噪闭环 | +50 | Replace/Port（安全语义强，先做独立设计评审） |
| ZAP MCP 默认集成与内置 ffuf/sqlmap | `Dockerfile`、`docker-compose*`、`server` MCP/ZAP 生命周期修复、`skills/api-security-testing` | 当前无内置 ZAP MCP；镜像未默认预装 ffuf/sqlmap（宿主工具可装） | +45 | Port（需镜像/部署变更与 ZAP 生命周期，单独批准） |
| Web/API/内网/源码技能包 | `skills/owasp-top-10-testing`、`api-security-testing`、`application-security-testing`、`authorized-pentest-router`、`conducting-internal-network-penetration-test`、`find-security-vulnerabilities-in-code`、`web-app-penetration-testing` | 当前有 api-recon、chains-*、aws/azure、playwright-cli、component-vuln-intel、redteam-ops；缺这些技能包 | +45 | Port（技能包级，低代码冲突） |
| 默认 Skill 集收敛/BloodHound 移除/登录须知/种子默认值 | `skills/`、`install.sh`、`server` 默认配置 | 当前仓库技能集、部署与默认值已不同 | −20 | Skip（不改当前默认环境） |
| 任务运行时间窗口/通知/SSE 修复等 | 原计划 A8/A9 等 | 非渗透/平台能力，原计划已列 | 不重复计分 | 按原计划 B4/B5（可选） |

**ARTEX-Pro 小结**：综合 60.4，四者中最低；强项集中在报告交付（D9=92）与部分 Web/API/内网技能，后渗透/C2、移动端、云/AI 等多攻击面较弱（D3=50、D4=35、D5=40）。对本仓库的渗透价值主要是：网络空间搜索/候选评估、红队专项授权闭环、ZAP MCP 与专项 Skill 包；其余仍以报告优化为最高优先级。

## 9. 既有工作区与归档说明

- 本文件补写时最新提交为 `7a13208`；上一轮侦察时工作区的 `agent/goal_review.go`、`agent/goal_review_test.go` 修改已包含在该提交中，当前工作区无未提交代码修改。后续如出现用户修改，不触碰、不 revert。
- `.reference/wpsec-ARTEX-Pro` 为参考目录（`.git/info/exclude` 已排除 `.reference/`）；未归档、未删除。第四阶段全部验收后先列绝对路径再删除，台账勾选“已归档”。
- 本文件为第一阶段草稿；批准后从 B1 开始，每批更新台账、CHANGELOG、验收证据。

## 10. 执行台账（第二阶段）

### B1 — 交付报告后端层 + CVSS 4.0 + 生成恢复 + 提示词 v22 迁移（A1/A2/A4/A5）✅ 已完成

**改了什么**

- 新文件（均带 `Ported from wpsec/ARTEX-Pro@1bc088e <path>` 头）：
  - `agent/delivery_report_template.go`（交付报告写作/草稿规则常量）。
  - `db/finding_delivery_reports.go`（`FindingDeliveryReport`、`FindingsMissingReportsBefore`、`Get/SaveFindingDeliveryReport`、`SetFindingReportsByNodeID`、`IncompleteFindingReportsForExploration`）。
  - `server/delivery_report.go`（交付报告访问/保存/生成、草稿解析与整理、绑定流量组装/Wrap、CVSS 4.0 向量校验）。
  - `server/delivery_report_template.go`（固定五节、CVSS 头、攻击链/Burp 复现/合成边界校验）。
  - `server/delivery_report_config.go`（`GHOUL_DELIVERY_REPORT_V2` 默认开启，`ARTEX_*` 兼容；`off` 回退旧行为）。
  - `server/delivery_report_migration.go`（报告工具 schema、Reporter 默认提示词 v22、trigger 消息的一次性迁移；只匹配已知默认）。
- 共享文件只做追加/函数级 hook：
  - `db/schema.sql` 只追加 `finding_delivery_reports` 表。
  - `server/server.go` 只追加 3 条交付报告路由（受开关控制）。
  - `server/scheduler.go` 追加重启后未保存报告恢复扫描。
  - `server/orchestration.go`：`toolUpdateFindingReport` 增加 `delivery_report`/`cvss_vector` 与一次保存两份报告的分支（保留详细报告 8 章节校验与旧调用路径）；`seedOrchestrationTools` 追加迁移调用。
  - `agent/provider.go` 追加 `WithDeliveryReportReasoningDisabled` 与请求体 reasoning 剥离。
  - `agent/promptcatalog.go` 更新 Reporter 默认提示词为详细+交付双报告（详细报告段适配当前 8 章节/Yakit 契约）。
- 测试：`server/delivery_report_b1_test.go`（从源 `delivery_report_test.go` 移植/适配，含 CVSS、请求索引、流量证据、API 隔离/版本冲突、工具保存）、`server/delivery_report_b1_extra_test.go`（开关、模板校验、提示词迁移/自定义保留、工具 schema 迁移）、`agent/report_reasoning_transport_b1_test.go`、`server/testdata/reporter-default-legacy-8section.txt`。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./agent ./db ./server` | 通过 |
| `go vet ./agent ./db ./server` | 通过 |
| `go test ./server -run 'TestNormalizeCVSS4BaseVector|TestDelivery|TestFindingDeliveryReportIsolationAndEvidenceVersion|TestGeneratedDeliveryReportStoresReadableNarrative|TestValidateDeliveryReportTemplateFixture|TestReporterDeliveryPromptMigration|TestFindingReportToolSchemaMigration|TestFindingReportTool|TestFindingDelivery' -count=1`（隔离库 `ghoul_test_artexpro_b1`） | `ok` |
| `go test ./db -count=1`（全新隔离库 `ghoul_test_artexpro_b1_dbfinal`） | `ok 48.727s` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_artexpro_b1_final`） | `ok 50.469s` |
| `go test ./agent -count=1`（隔离库 `ghoul_test_artexpro_b1_agent`，前一轮） | `ok 8.908s` |
| 冒烟：`.cache/smoke-artexpro-b1/ghoul -addr 127.0.0.1:18862 -proxy '' -data .cache/smoke-artexpro-b1/data`，隔离库 `ghoul_test_artexpro_b1_smoke` | `/api/health`=200、`/api/auth/status`=200；启动日志无 panic/fatal |
| 靶场回归 | **不涉及渗透能力，按用户指示未跑靶场测试** |

**偏差/说明**

- 交付报告默认开启（按已批准决策）；`GHOUL_DELIVERY_REPORT_V2=off` 禁用新路由、恢复扫描、工具交付字段与迁移，旧 `findings.report` 行为保持不变。
- `update_finding_report` 的交付分支保留当前详细报告 8 章节/Yakit 校验（源实现只校验交付模板）；这是为兼顾本仓库既有契约的合并语义。
- 源 `reporter_prompt_hash` 历史列表只保留本仓库旧默认提示词 hash（`42f7eee6…`），确保只升级已知默认、不覆盖现有自定义提示词。
- B1 不含 A3 Burp zip/前端报告 UI（B2）、A7 报告评测（B3，默认关闭）、A8 运行窗口（B4 可选）；因此未引入 `report_status`/运行窗口字段。
- 源的 `delivery_report.go` 已整体移植并适配当前 API；未引入源侧 0.3.20 网络空间/红队专项代码。

### B2 — Burp 复现包 + Python 重放脚本 + 交付报告前端（A3/A6）✅ 已完成

**改了什么**

- 后端：新增 `server/burp_package.go`（`downloadFindingBurpPackage`/`loadBurpPackageExchanges`/`buildBurpReproductionArchive` 等；zip 名改为 `ghoul-finding-<id>-burp.zip`）与 `server/burp_package_b1_test.go`；`server/server.go` 在交付报告开关下追加 `GET /api/tasks/{id}/findings/{finding_id}/burp-package`；`server/dto.go` 与 `getFinding` 返回交付报告字段（`delivery_report*`）。
- 前端：新增 `web/src/lib/cvss-v4.ts`、`web/src/lib/delivery-report.ts`（CVSS 4.0 本地评分、交付报告模板/对照/复现脚本格式）、`findings/detail/_components/delivery-report-section.tsx`、`components/burp-package-download-button.tsx`；更新 `markdown.tsx`（`variant=report` 与 `copyReproductionBlocks`，保留 B14 错误边界）、`report-tab.tsx`（交付报告汇总/刷新/复制，并保留 DOCX 导出）、任务详情调用、发现详情「交付报告」Tab 与 Burp 按钮；`api.ts` 增加 `findingDeliveryReport`/`downloadFindingBurpPackage`，`findingsPage` 支持 AbortSignal；`types.ts` 增加交付报告字段/`evidence_check_status`/可选任务字段。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `go build ./traffic ./server`、`go vet ./traffic ./server ./report ./db ./agent ./evidence/... ./cmd/ghoul-evidence-verify` | 通过 |
| `go test ./server -run 'TestTrafficHAR|TestTrafficRetention|TestBurp|TestFindingDocName|TestShrinkDocxImage|TestFindingsExportDocxZip|TestFindingDeliveryReportIsolationAndEvidenceVersion|TestGeneratedDeliveryReport' -count=1`（隔离库 `ghoul_test_b2`） | `ok` |
| `go test ./server -count=1`（全新隔离库 `ghoul_test_b2_server`） | `ok 55.724s` |
| `cd web && pnpm exec tsc --noEmit && pnpm build:static` | 通过（pnpm 只读锁警告不影响构建） |
| 冒烟：`.cache/smoke-b2/ghoul ...`（隔离库 `ghoul_test_b2_smoke`） | health/auth=200、未认证导出=401、无 panic/fatal |
| **B1 后靶场回归（用户要求）** | `bench smoke` **5/5 passed**（普通 4 + 重启恢复 1，逐项 6/6） |

**偏差/说明**

- 源 `web/src/lib/delivery-report.test.ts` 使用 Node `node:test` 且引用无扩展名 TS 模块，当前前端测试工具链不支持直接运行；未将该测试文件纳入仓库，改以 `tsc --noEmit` + `next build` 验证类型/构建；后续如需可补 tsx/vitest 测试脚本。
- `BurpPackageDownloadButton` 在源详情页未见引用，本次按计划接入发现详情头部（有绑定流量且非继承时显示）。
- 源 ReportTab 无 DOCX 导出按钮；本次保留当前仓库原有的 `api.exportTaskDocx` 能力。
- 交付报告后端/前端均沿用 B1 的 `GHOUL_DELIVERY_REPORT_V2` 默认开启语义（Burp 路由随该开关注册）；其余选项仍默认关闭/未配置=现状。

### B3 — 固定样本报告评测工具 + 受控 live 接口（A7）✅ 已完成

**改了什么**

- 新增 `tools/report-eval/`（固定 6 个样本、`corpus.go`、`policies/before.go`、`evaluate.py`、`test_evaluate.py`、`README.md`）；服务端评测数据随二进制嵌入。
- 新增 `server/report_eval.go`（`GET /api/report-eval`、`POST /api/report-eval/{case_id}`；一次模型调用、固定输入、拒绝自定义内容）；环境变量 `GHOUL_REPORT_EVAL_ENABLED` 优先、兼容 `ARTEX_REPORT_EVAL_ENABLED`，默认关闭且 handler 内 404 门禁；`server/server.go` 追加路由；`server/report_eval_b3_test.go` 移植源测试。
- **B2 偏差自动修正**：新增 `web/src/lib/delivery-report.test.ts` 与 `web/package.json` 的 `test:delivery`（利用现有 ts-node 以 CommonJS 转译运行，不改依赖锁文件）；`pnpm run test:delivery` 27/27 通过，补齐 B2 前端测试缺口。
- `tools/report-eval/README.md` 环境变量示例更新为 `GHOUL_REPORT_EVAL_ENABLED`（legacy 回退在服务端代码保留）。

**证据**

| 命令/检查 | 结果 |
| --- | --- |
| `cd tools/report-eval && python3 -m unittest -v` | 18 tests OK |
| `go test ./tools/report-eval -count=1` | `ok` |
| `go test ./server -run 'TestReportEval|TestDeliveryReportTimeHints' -count=1`（隔离库 `ghoul_test_b3`） | `ok` |
| 全量 `go test ./db ./agent ./traffic ./tools/report-eval ./server -count=1`（`ghoul_test_b3_final`） | 全部 `ok`（server 103.131s） |
| `cd web && pnpm exec tsc --noEmit && pnpm run test:delivery && pnpm build:static` | 通过；delivery-report 27/27 通过 |
| 冒烟：`.cache/smoke-b3/ghoul ...` | health/auth=200、未认证 `/api/report-eval`=401、无 panic/fatal |

**偏差/说明**

- 评测接口默认关闭（未设置 `GHOUL_REPORT_EVAL_ENABLED` 时返回 404）；测试通过注入 `reportEvalProvider` 验证请求不含工具且不暴露密钥，冒烟未调用真实模型。
- 源 `RotateSecretKey` 等 secrets 基础设施不在本仓库，评测接口与交付报告均沿用当前凭据/JWT 体系。
- B3 未启动靶场（评测接口默认关闭且不调用真实模型；按用户“靶场按需启动”执行）。

### B4/B5 执行记录（部分完成，2026-12-21）

- B5 已完成 sidequestion 摘要分块修复（`maxSummaryInputTokens=16_000`、区分输出上限与工具调用错误），`go test ./sidequestion` 通过。
- B4 任务运行时间窗口未在本批完成（源 `db/task_run_window.go`/`server/task_run_window.go` 及 manager/goals 守卫待后续）。
- B2/B3 偏差已全部修正（前端 delivery-report 测试已引入，report-eval 环境变量已加 GHOUL 优先/ARTEX 兼容）。

### B4 补齐记录（2026-12-21）

- 任务运行时间窗口已实现：DB 校验/持久化/审计（`test_run_window` 隔离库 db 测试）、server 窗口状态/守卫/路由/DTO/调度暂停与恢复（server 测试 6 项通过）；未设置窗口任务保持现状。源 `ReportStatus` paused-report 字段当前 DTO 不存在，未移植。

- 最终验证（2026-12-21）：全量后端测试 db/agent/server/traffic/sidequestion/docpreview 全部通过（server 67.910s、db 62.811s、agent 2.356s、traffic 63.743s）；`web tsc --noEmit`/delivery 27/27/`build:static` 通过；靶场 `bench smoke --tag b4b5-final` 首轮 4/5（webapp-sqli normal flag 探测波动），复跑 `webapp-sqli --tag b4b5-final-retry` 1/1 通过（6/6）。

- 剩余补齐（2026-12-21）：覆盖前沿/风险别名/报告覆盖章节、anti-poll 捕获循环接入、tamper hook 版本/回滚与改写执行接线已实现；budget 主引擎账本与源完整 frontier 算法仍为精简/未完全接线（当前实现记录于 CHANGELOG）。最终全量：server 60.974s、report 0.014s、agent 8.238s 通过。

- 最终靶场回归（2026-12-21）：`bench smoke --tag b4b5-complete` **5/5 passed**（4 normal + 1 restart，逐项 6/6；run files `bench/runs/20261221-19*-b4b5-complete-*.json`）。

### 偏差项修正（2026-12-22）

- 补齐源 `ReportStatus`（`report_status`: writing/complete）残留：`db.TaskListMetricsAll` 增加 `incomplete_reports` 统计与 `IncompleteFindingReports` 字段；`server/dto.go` TaskDTO、任务列表与 `getTask` 在「paused + run_window closed」时写入报告状态；前端 `Task.report_status` 类型同步，`server/report_status_test.go` 覆盖三态。

### 归档记录（2026-12-25）

- `.reference/wpsec-ARTEX-Pro`（commit `1bc088e`，835 个跟踪文件）已按用户确认删除；临时笔记 `.reference/tmp/artexpro-*` 一并清理。记录见 `docs/plans/merged-references-archive.md` 与 `docs/plans/merged-references-provenance.md`。
