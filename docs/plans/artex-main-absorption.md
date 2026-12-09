# sharenjun/ARTEX-main 吸收计划（函数级移植）

> 状态：**草稿，待批准**（第一阶段只读侦察完成，未改动任何生产代码）
> 来源：`https://github.com/sharenjun/ARTEX-main`，固定 `cf084b8fc7be44d1e952cd4bcfaf750e0e80b320`（2026-11-02 提交，标题 `Release v0.4.5: persist Planner handoffs and verify recovery`）
> 默认分支：`main`（远端另有 `codex/finding-case-report-workflow`、`codex/release-v0.4.0`、`codex/runtime-safety-context-fixes`）
> 许可：AGPL-3.0（`LICENSE` 与本仓库文件 **逐字节相同**，md5 `eb1e6478…`）
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

## 1. 来源与基线

### 1.1 仓库事实

| 项 | 值 |
| --- | --- |
| 源 commit | `cf084b8fc7be44d1e952cd4bcfaf750e0e80b320` |
| 提交日期 | 2026-11-02 20:20:42 +0800 |
| 提交总数 | 35（首个为 `24e9d43 first commit`，2026-10-08） |
| 跟踪文件 | 990 |
| 本仓库 | `codex/ghoul-toshell-integration` @ `47991e8`，跟踪文件 1248，工作区有 4 处**用户未提交改动**（`.gitignore`、`deploy/native/README.md`、`docs/migration/artex-data-migration.md`、`deploy/native/update-ghoul.sh`），本计划全程不动 |
| 克隆位置 | `.reference/ARTEX-main`（`.git/info/exclude` 已有 `.reference/`，`git status` 不可见） |

### 1.2 fork 点

`git merge-base` **为空**：两仓库历史不相交——源仓库在 2026-10-08 以 `24e9d43 first commit` 重新导入，本仓库 483 个提交里没有任何一个与源仓库共享对象（已用 `git cat-file` 逐点验证 `24e9d43`/`b90c85e`/`0fcfdbf`/`5ce2fc9` 均不存在）。

因此**不能按 merge-base 切分提交**。改用内容基线判定：

- 本仓库 `CHANGELOG.md` 的 `[0.3.15]`（2026-10-07）段落与源仓库同名段落 **逐字节相同**（`diff` 无输出）。
- 源仓库在此之上有 v0.3.16 → v0.4.5 共 9 个版本段（含错号的 `[4.0.1]`）。
- 结论：**本仓库内容基线 = ARTEX v0.3.15；本次要吸收的是 v0.3.16–v0.4.5 的增量。**

### 1.3 依赖与工具链差异

- `go 1.26.3`（两侧一致），`go.mod` 依赖版本 **完全一致**（唯一差异是本仓库多两行 `replace github.com/Autumn-27/norma => ./norma` 的注释）。无 SDK 大版本适配问题。
- `norma` 两侧都以本地 `replace` 引入，但**内容已分叉**：源多 5 个非测试文件、24 个文件有改动（源侧普遍更新）。
- 前端两侧同为 Next.js 静态导出，`web/package.json` scripts 一致（`build` / `build:static`）。
- **测试布局不同**：源用包外 overlay（`server/tests/`、`db/tests/`、`agent/tests/`，需 `go run ./tests/run.go` 加载，共 70+61+37 个文件），本仓库用包内 `*_test.go`（`go test ./pkg` 直接生效）。移植测试必须改写为包内布局，不能整目录复制。

### 1.4 差异面统计（可复核）

| 维度 | 数据 |
| --- | --- |
| 共有文件 / 其中内容不同 | 559 / 172 |
| 源独有非测试 Go 文件 | 79：**47 个含本仓库没有的符号**（真能力），32 个是 `server.go`/`server_mgmt.go` 的拆分重构（Skip） |
| 路由 | 源 265 / 本仓库 349；文本比对"源独有"16 条：7 条属 finding 归并分支（本仓库已有等价实现），**真缺失 9 条**（见 §2.2） |
| 数据表 | 源 64 / 本仓库 84；源独有 9 张 |
| `ALTER TABLE … ADD COLUMN` | 源独有 20 处 |
| 前端 | 源独有 24 个文件（repeater 11、case 页、sync-history、7 个业务组件） |
| `norma` | 新增 5 个文件，改动 24 个 |

## 2. 能力清单与落点

### 2.1 能力表

"方式"：**Port**=新文件整体移植｜**Replace**=本仓库已有同源实现，按函数级合并/替换语义｜**Skip**=已等价或本次不做

| # | 能力 | 源落点（文件/函数） | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | ScopeSentry 后台同步（历史/分页恢复/失败重试/原始 JSON） | `server/sync_scopesentry{,_run,_jobs,_pages,_ingest,_history,_detail,_retry}.go`、`db/sync_{history,pages,retry,asset_changes}.go`、`schema.sql` 4 表 + 5 列 | `server/sync_scopesentry_*.go`、`db/sync_*.go` 新文件；`server/server.go` 路由块追加 5 条；`db/schema.sql` 追加 | Port | B2 | 无开关（新端点，旧 `/api/sync/scopesentry/sync` 行为不变） | 5001 条分页中断后可恢复；仅重试失败项；`sync_runs/observations` 计数自洽 |
| 2 | 任务收官：剩余工作评估 + Worker 限时收尾 + 完成候选 | `agent/{completion,completion_input,remaining_work,review_options}.go`、`db/task_completion{,_read,_retry,_archive}.go`、`db/remaining_work.go`、`server/{completion_api,completion_dto,completion_settings,completion_tools,engine_completion}.go`、`norma/harness/settlement_control.go`、`norma/tool/execution_guard.go` | 同上新文件；hook：`server/engine.go`（goal_met 分支）、`agent/planner.go`、`server/orchestration.go` | Port（**行为变更，需确认**） | B3 | 建议 `GHOUL_COMPLETION_REVIEW=on`（off=当前行为） | 有缺口/推断证据不得完成；`completion/retry` 幂等；暂停/取消使候选失效 |
| 3 | 目标证据复核与纠错（独立复核、证明边、`goal_audit`） | `db/goal_proofs.go`、`db/evidence_admission.go`、`db/finding_assessment.go`、`agent/goal_review.go`、`schema.sql` `exploration_nodes.goal_audit` | 同名新文件；`db/schema.sql` 追加 1 列；路由 `POST /api/tasks/{id}/goals/{gid}/reopen` | Port | B4 | on（属证据纪律） | 布尔结论与理由不一致不写达成；纠错保留原证明 |
| 4 | 目标检查契约 `goal_type` / `CheckSpec` | `db/checks.go`、`agent/{check_schema,check_guidance}.go`、`server/check_contract_migration.go`、`agent/tools.go` 的 `addOneIntent` | 同名新文件 + `agent/tools.go` 增加校验分支 | Port | B4 | on（**新目标 API 契约收紧**） | `inspection` 无 `required_checks` 拒绝；旧目标不改写 |
| 5 | 任务 Engagement 原子更新（目标/说明/约束/范围一起改） | `db/engagement.go`、`server/engagement_api.go`、`schema.sql` `task_engagement_audits` | 同名新文件；路由 `PUT /api/tasks/{id}/engagement` | Port | B4 | on（仅暂停态可用） | 未暂停返回 409；审计留痕；旧契约可回读 |
| 6 | Planner 交接持久化 v2（lease/版本/历史/降级原因） | `db/planner_handoff.go`(820)、`db/planner_handoff_archive.go`、`agent/planner_handoff.go`(707)、`server/planner_handoff.go`、`agent/worker_resume.go`、`schema.sql` `planner_handoff_history` + `tasks.planner_handoff_{epoch,instance_id,contract_generation}` | 同名新文件并**替换现有简版**（本仓库 `db/planner_handoff.go` 79 行、`agent/planner_handoff.go` 97 行） | Replace（**语义冲突，需确认**） | B5 | 源语义：保存/恢复两开关**默认 off**；本仓库现值默认 **on** | 跨进程恢复；迟到写拒绝；关闭后不加载但保留数据 |
| 7 | 任务归档 v3 → v4（纳入交接快照） | `db/task_archives{,_restore}.go`、`db/task_completion_archive.go` | 同文件内追加 v4 分支 | Replace | B5 | 随 B5 | v1–v3 包可读；v4 包旧程序拒绝并提示 |
| 8 | Worker 多模型池 | `server/worker_pool.go`、`server/{settings_api,task_llm,task_resolution}.go` hook、`web/src/components/worker-model-pool.tsx` | 同名新文件 + 三个 hook 点 | Port | B6 | **off**（空池=现状） | 空池行为不变；显式绑定优先 |
| 9 | Repeater 浏览器工作区 | `web/src/components/repeater/*`(11)、`web/src/app/(main)/function/repeater/page.tsx`、`server/repeater.go` 两处修复 | 整目录新增；`server/repeater.go` 函数级修复 | Port + Replace | B7 | 无（受任务授权约束） | 未选任务拒绝；DNS 固定；响应截断 |
| 10 | Skill 元数据 YAML 化保存 | `server/skill_frontmatter.go::rewriteSkillFrontmatter`（`yaml.Node` 版） | 新文件 `server/skill_frontmatter.go` + 改 `server/server_mgmt.go` 调用点 | Replace（**同名函数替换，需确认**） | B1 | 无 | 多行/列表/含冒号内容往返；非法 YAML 拒绝且不改文件 |
| 11 | 拦截策略 fail-closed | `intercept/intercept.go::loadLocked`/`IsToolEnabledWithError` | 同文件函数级 | Replace | B1 | 无（安全修复） | 策略加载失败时工具保持被拦截 |
| 12 | 工作区 `os.Root` 边界 | `server/workspace.go` | 同文件函数级 | Replace | B1 | 无 | 符号链接/junction 越界被拒 |
| 13 | 工具调用账本统计 | `tool_usage.outcome` 列、`server/tools_api.go`、路由 `GET /api/tools/usage` | `db/schema.sql` 加 1 列 + 新文件 `server/tools_api.go` 或并入现有 | Port | B1 | 无 | 统计口径与调用记录一致 |
| 14 | 推理历史回放 / 流式用量校正 | `norma/llm/{history,replay,accumulate,anthropic,types,boundary}.go`、`norma/harness/{history,query,streaming}.go`、`norma/noaadapter/{session,project,overflow}.go` | `norma/` 同路径 | Replace（**深度改动，需确认**） | B8 | 无 | 断流不执行未收完调用；usage 不重复累计 |
| 16 | **归并判断融合**（判据维度、建议池/否决记忆、独立漏洞统计；不含源的 API 层） | `agent/finding_cases.go`(22 行指引)、`server/finding_cases.go` 的 `search_finding_duplicates`/`suggest_finding_merge`、`db/finding_cases.go::SuggestFindingCase`/`ResolveFindingCaseSuggestion`、`DistinctFindingStats` | 在**本仓库既有**归并链路上增强：`agent/promptcatalog.go::FindingMergerDefaultPrompt` 追加判据；新文件 `server/finding_case_suggest.go` 接上**已存在但零引用**的 `finding_case_suggestions` 表；拒绝时写既有 `finding_case_blocks`（自动归并已校验该表）；统计口径补 `DistinctFindingStats` | Port（融合，不替换归并实现） | B9 | 判据为默认提示词（用户自定义不覆盖）；建议仅 pending、不阻塞完成 | 同一任务「仅类型/标题/等级相同」不得归并；人工否决后不再被自动归并；独立漏洞数按实际缺陷计 |
| 15 | 散修（空输出错误、工具调用 ID 复用、证据目录 sync、Windows 路径） | `agent/engine`、`agent/worker.go`、`norma/harness`、`evidence/sync_directory_{unix,windows}.go`、`server/skill_files.go` | 对应文件函数级 | Port/Replace | B1 | 无 | 空输出明确报错；同签名不误触发 |

### 2.2 明确 Skip（复核后判定，附理由）

| 项 | 理由 |
| --- | --- |
| `server.go` / `server_mgmt.go` 拆分为 32 个 `*_api.go` | 纯重构，本仓库 4191 行 `server.go` + 2232 行 `server_mgmt.go` 已承载同样功能；整体搬迁会破坏用户未提交改动与既有路由注释 |
| `cmd/artex/main.go` | 本仓库为 `cmd/ghoul`，改名无收益 |
| `tests/` overlay runner（`tests/run.go` 等） | 本仓库走包内测试 + `internal/testdb` 守卫；移植其用例而非框架 |
| `.github/workflows/*`、`docker-compose.bench.yml`、`AGENTS.md` | 仓库治理文件，与本仓库 CI 体系冲突 |
| 源侧归并 **API 层**（成员分页、`PUT report`、`finding-case-review` 整理所选、`finding_case_review_runs` 表） | 本仓库已有 12 条自研路由（`suggest`、`agent-jobs`、`members`、`regenerate`）+ `db/finding_cases.go` 1080 行，功能等价；平行搬入会产生两套归并入口。**判断层不 Skip，改为融合（见 #16 / B9）** |
| 路由文本差异中的 7 条 finding 归并相关路由中，`members`/`report`/`case-review` 5 条 | 参数名/方法不同，功能已存在于本仓库；其余 2 条（`case-suggestions` 列表/裁决）**并入 B9** |

### 2.3 共享热点文件与 hook 点

| 热点文件 | 本批改动方式 | hook 锚点 |
| --- | --- | --- |
| `server/server.go`（343 条路由） | 只在路由块尾部追加行，不动既有行 | B2 追加至 `sync/scopesentry` 组（1032–1036）；B4 追加至 `tasks/{id}/goals` 组（835–838）；B5 追加 `GET /api/tasks/{id}/planner-handoff`；B3 追加 `completion/retry`；B1 追加 `tools/usage` |
| `db/schema.sql`（2092 行，`go:embed`） | 只在文件尾追加 `CREATE TABLE IF NOT EXISTS` / `ALTER TABLE … ADD COLUMN IF NOT EXISTS` | 尾部 |
| `server/engine.go`（4191 行） | 只加方法 + 在 `goal_met` 分支加调用 | `engine.go:989`（`e.cancelExec(t.ID, agent.AbortGoalMet)` 附近） |
| `agent/tools.go` | 只加校验分支（`addOneIntent`），不改既有字段 | `addOneIntent` |
| `agent/planner.go` / `server/task_llm.go` | 只加装配调用 | `server/task_llm.go:578` `pl.SetHandoffStore(s.m.pg)` 已是现成锚点 |
| `intercept/intercept.go`、`guard/guard.go` | 函数级替换/新增方法，保留 RoE/egress/tarpit 等本仓库扩展 | `preToolUse`、`loadLocked` |
| `web/src/app/(main)/layout.tsx` | 只加导航项 | 侧栏列表 |
| `CHANGELOG.md` | 每批一条，写入 `[Unreleased]` | 头部 |

### 2.4 归并判断融合的边界（B9 详细）

结论：**不二选一，但要分清「判断语义」和「数据模型」**——判断语义可以融合，数据模型必须只留一套（本仓库的）。

| 维度 | 源的判断层 | 本仓库现状 | 融合方式 |
| --- | --- | --- | --- |
| 判据文本 | 「须核对**目标、接口、参数、权限边界、根因、实际验证证据**；仅类型/标题/等级相同不能归并；不确定保留独立报告」 | `FindingMergerDefaultPrompt` 有「同根因/同缺陷/同组件/同利用入口」「仅 vulnclass/等级/域名/时间相同不足」「不同端点/参数/组件/鉴权绕过机制通常不同组」 | **追加**两条维度即可（权限边界、验证证据），不改既有 7 条；只改默认值，用户自定义提示词不覆盖 |
| 否定记忆 | 否决建议 → 写 `finding_case_blocks`，之后 `suggest` 直接报错 | `finding_case_blocks` 表与自动归并的「禁止归并对」校验**都已存在**（`finding_merge_agent.go:439`），但只有人工 detach 时才写 | **接上写路径**：拒绝建议时写 block，闭环即成立 |
| 建议池 | `finding_case_suggestions`（pending → accept/reject） | **表已存在、全仓零引用**（仅 `db/schema.sql:1409`） | **纯增量**：2 个 db 函数 + 2 条路由 + 1 个 Agent 工具，零迁移 |
| 独立漏洞统计 | `DistinctFindingStats`：按实际缺陷计数，未评估显示「待评估」 | 只有 `FindingStats`（按记录/等级），组数容易与漏洞数混淆 | **补一个聚合查询 + 展示位**，不改既有统计 |
| 候选检索 | Agent 工具 `search_finding_duplicates` 分页 + `get_finding_record` 按需读证据 | 两阶段**单次调用**：`clusterFindingMergeInput` 一次塞全部候选证据 | **分阶段**：先做确定性分桶（按端点/参数/类型分批调用）解决规模；工具化检索需要把 job 从单调用改成多轮 Agent，列为可选 b9-5 |
| 归并入口/报表 API | 成员分页、`PUT report`、`review_runs` | 12 条自研路由已覆盖 | **不融合**（见 §2.2） |

两条硬约束：

1. **不产生第二套「什么算同一漏洞」的语义**：判据只写在默认提示词里，人工否决只落在既有 block 表；不新增 `root_cause_key` 之外的判定字段。
2. **不阻塞交付**：pending 建议不参与完成判定（源语义），归并失败仍按本仓库现状保留独立报告。

## 3. 冲突纪律

1. **新文件整体移植**，保留原逻辑与注释；文件头 `Ported from sharenjun/ARTEX-main@cf084b8 <path>`（沿用本仓库 `guard/extract.go` 既有写法）。
2. **共享文件只加函数/类型/hook**，不覆盖本仓库实现；禁止三方合并与整文件替换。确需替换同名函数时（第 10、11、12、14 项），**单独列出并等批准**，且旧实现保留在同文件内加 `// legacy:` 注释以便回退。
3. **schema 只追加**：`CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS`；不删列、不改类型、不改既有约束。语义冲突以本仓库为准并写入偏差表。
4. **配置前缀**：新变量一律 `GHOUL_*`，读取时用 `config/envcompat.Get("GHOUL_X","ARTEX_X")` 兼容旧前缀（本仓库既有模式）。
5. **危险能力默认关闭**：本批无新增反弹/隧道/放行类；涉及写库的同步 ingest 与完成提交沿用既有审批与授权校验。关闭态必须与当前版本行为一致。
6. **许可**：双侧同为 AGPL-3.0，根 `LICENSE` 不动；出处写在文件头与 `docs/README.md` 索引，不删除任何原作者版权头（源主模块无逐文件版权头，`norma` 部分文件有，移植时保留）。
7. **每批**：更新本台账勾选 → `CHANGELOG.md` 一条 → 记录"改了什么/证据/偏差"。

## 4. 批次计划

每批独立可编译、可测试、可回滚；顺序按"低耦合 → 高耦合"。

| 批次 | 内容 | 预估体量 | 关键风险 |
| --- | --- | --- | --- |
| **B1** | 散修：Skill YAML 元数据（新文件 + 调用点）、拦截 fail-closed、工作区 `os.Root`、工具调用账本（1 列 + 1 路由）、空输出错误、工具调用 ID 复用、证据目录 sync | 6 个文件 + schema 1 列 + 1 路由 | `os.Root` 会改变路径校验行为，需回归上传/下载 |
| **B2** | ScopeSentry 后台同步（8 后端 + 4 db + 4 表 + 5 列 + 5 路由 + 3 前端文件） | ~2000 行后端 | 与既有 `sync_scopesentry.go` 的 5 条旧路由共存；分页恢复的状态机 |
| **B3** | 任务收官（6 agent + 5 db + 5 server + 2 norma(settlement_control/execution_guard) + 1 前端 + 2 路由） | ~3000 行 | 改动 `engine.go` 主循环；默认开关需拍板；**必须先完成 B4** |
| **B4** | 目标证据/契约/Engagement（5 db + 3 agent + 3 server + 2 前端 + 2 路由 + 2 表 + 1 列） | ~1200 行 | 新目标 API 契约收紧，前端需同步 |
| **B5** | Planner 交接 v2 + 归档 v4（5 文件 + 1 表 + 3 列 + 1 前端 + 1 路由） | ~1900 行 | **替换现有实现，牵扯数据兼容**；默认值与本仓库冲突 |
| **B6** | Worker 多模型池（1 server + 3 hook + 1 前端） | ~200 行 | 低 |
| **B7** | Repeater 前端（11 文件 + 1 页 + 2 处后端修复） | ~3000 行前端 | 需接本仓库既有 `POST /api/repeater/send` 契约 |
| **B9** | 归并判断融合：默认提示词追加判据（权限边界/验证证据）、建议池 + 否决→block 闭环（复用已存在但零引用的表）、独立漏洞统计 | ~450 行（2 db 函数 + 1 server 文件 + 2 路由 + 1 提示词） | 提示词变更会改变既有归并结果，需回归 `finding_merge_auto_test`；**不改**归并 job 的两阶段单调用架构 |
| **B8** | norma 推理历史回放（`llm/{history,replay,accumulate,anthropic}`、`harness/{history,query}` 等 22 个文件；`settlement_control`/`execution_guard` 已拆给 B3） | ~700 行 | **深度改动 vendored 模块**，影响所有 Agent 会话，放最后并可整体回退 |

## 5. 对现有系统的影响评估（渗透能力优先）

### 5.1 评分口径

对每项能力给两个分量，再合成一个 `(-100, 100)` 的分数：

```
S = 0.7 × P + 0.3 × I          （渗透能力权重 0.7，硬性优先）
P = 渗透能力增量 ∈ [-100, 100]  ：能打得更广/更深/更可信多少（含"避免灾难性误判"这类能力保全）
I = 对现有系统的净影响 ∈ [-100, 100]：回归风险(负) + 维护成本(负) + 协同增益(正)
```

约定：

- **P 优先**：只做工程整洁、不提升渗透结果的能力，P≈0 时 S 必然接近 0；反之只要 P 高，即使回归风险中等也能得正分。这是"渗透能力第一"的量化体现。
- 分数是**相对当前 HEAD 的边际值**，不是绝对能力；两项能力同时做不线性叠加（重叠部分按较高者计）。
- 分数是**基于侦察证据的工程判断，尚未实测**；验收后按 bench fixture 通过率、单任务耗时、独立 finding 数校准。
- `I` 的负值已包含"热点文件被 hook 后的长期维护成本"与"vendored 模块改动风险"。

### 5.2 逐能力评分

| 能力（批次） | P | I | **S** | 关键依据（为什么是这个分） | 主要风险点的缓解 |
| --- | --- | --- | --- | --- | --- |
| Repeater 浏览器工作区（B7） | +60 | −6 | **+40** | 后端 `server/repeater.go` 已在（359 行 vs 源 372 行），但**无任何前端**：操作员只能离场用外部工具重放，流量证据链在"验证"这一步断掉。补齐后"发现→重放/改包→取证→报告"在应用内闭环，是渗透结果可信度最直接的一环 | 纯前端 + 2 处后端修复；沿用既有任务范围校验与拦截规则，不新增网络出口 |
| ScopeSentry 后台同步（B2） | +55 | −12 | **+35** | 现有实现是**单请求**：`pageSize ≤ 500`、10 分钟超时、计数只在内存 `map`、无持久化、无恢复（`sync_scopesentry.go:258`）。真实项目 5000+ 资产必然中途失败且**已拉取部分全丢**，无逐项原始 JSON 可审计。这是"打多广"的唯一入口 | 旧 5 条端点完全不动；新表 `UNIQUE(run_id,target,asset_type,item_index)` 天然幂等；先只读跑通再开写入 |
| 完成校验与收官（B3） | +45 | −35 | **+21** | 现状是 `met` 即 `SetTaskStatus("done")` 并**立刻取消在跑 worker**（`server/engine.go:989`），未测意图静默丢弃——正是"首个高危发现即收工"的工程成因。补上剩余工作枚举 + 限时收尾后覆盖面直接扩大 | 改动引擎主循环，风险最高；提供 `GHOUL_COMPLETION_REVIEW=off` 回到现行为，重试次数与复核预算双上限 |
| 目标证据/契约/Engagement（B4） | +40 | −28 | **+20** | 目标目前只有自由文本，缺 `goal_type` 与 `required_checks`；证据校验只有 `agent/tools.go:1207` 一处、无独立复核、无纠错。加上后"检查目标必须给出检查清单"，可强制逐项覆盖 | 新契约只约束**新建**目标，旧目标不改写；前端与 planner 工具 schema 需同步 |
| Planner 交接 v2（B5） | +30 | −40 | **+9** | 现版只存 todos（79 + 97 行），无契约/实例/版本约束，重启后无"迟到写拒绝"。多日作业重规划要重读图、重花 token | 与现有实现语义冲突且默认值相反；须先做数据快照 + 回退路径 |
| Worker 多模型池（B6） | +12 | −5 | **+7** | 现在一次任务所有 worker 共用一条模型链，不能"便宜模型做侦察、强模型做利用" | 空池 = 完全现状，纯增量 |
| Skill 元数据 YAML 化（B1） | +10 | −8 | **+5** | 行解析版会破坏多行/列表元数据，保存后 skill 可能加载不出来——**知识层静默丢失**，属能力损失 | 先对全部内置 skill 做往返测试再替换 |
| 工具调用 ID 复用 / 空输出（B1） | +8 | −2 | **+5** | 上游 issue #11 已复现：结果错配导致**重复触发报告**并串入他调用入参，直接影响报告正确性 | 限定同 worker/同工作节点/同主会话分段 |
| 工作区 `os.Root`（B1） | +4 | −6 | **+1** | 目标可回注提示词；现有 `EvalSymlinks` + 前缀判断存在 TOCTOU 窗口，被诱导写宿主文件等于"自身失陷" | 若工作目录本身是挂载/符号链接需先验证，避免误伤已有文件操作 |
| 拦截 fail-closed（B1） | +3 | −5 | **+1** | 现状策略加载失败会降级放行，一次"删库"就毁掉整个 engagement（能力保全），但不是能力增量 | 降级要报错而非静默；坏正则改为跳过并计数 |
| 工具调用账本统计（B1） | +2 | −2 | **+1** | 纯统计/运营价值 | — |
| norma 推理历史回放（B8） | +25 | −55 | **+1** | 网关要求回传 `thinking` 缺失会 400，长会话断链（上游已用原文复现）；但重写的是**每个会话都走的运行时** | 独立分支灰度，先只开 replay 不强制 thinking |
| **归并判断融合（B9）** | +18 | −8 | **+10** | 现提示词只用「鉴权绕过机制不同」作为**区分**依据，未把「权限边界、已实际验证的证据」列为**同一缺陷的核对项**（越权类尤其依赖前者）；人工否决只在 detach 时写 block，没有「建议被否决→永久不再自动并」的记忆；`finding_case_suggestions` 表**已存在但全仓零引用**，接上等于零迁移成本 | 只改默认提示词（用户自定义不覆盖）；建议仅 pending 不阻塞完成；复用既有 block 校验 |
| server 拆分重构（**Skip**） | 0 | −5 | **−2** | 不提升任何渗透结果；好处只是可维护性，而本仓库单体 + 热点 hook 长期更难改 | 长期维护成本，建议单独立项 |

> 正分项合计约 **+156**；其中 **B7(+40)、B2(+35)、B3(+21)、B4(+20)** 占 **+116 / 74%**，仍是边际收益的主体；**B9(+10) 是唯一「低风险 + 直接改善交付正确性」的补充项**。

### 5.3 受影响的本仓库既有能力（回归面）

| 批次 | 直接受影响的既有能力 | 影响性质 | 兜底 |
| --- | --- | --- | --- |
| B2 | 资产同步页、资产图、MCP 客户端 | 新增写路径可能重复入库 | 唯一键幂等 + 旧端点保留 |
| B3 | **引擎主循环、任务状态机、报告触发** | 完成判定改变 → 可能"卡在收尾" | 环境变量回退 + 重试上限 |
| B4 | 任务创建/编辑 UI、目标管理、planner 工具 schema | API 契约收紧 | 旧目标不改写 |
| B5 | **Planner 待办、任务归档/恢复** | 替换现实现 + v4 归档不被旧程序识别 | 数据快照 + 双读兼容 |
| B7 | 流量页、证据绑定（只读复用） | 仅新增页面 | 不改既有流量链路 |
| B8 | **所有 Agent 会话的 LLM 调用** | 全局回归可能 | 独立分支 + 灰度 |
| B1 | 工作区文件管理、拦截/审批、skill 管理 | 行为更严格 | 逐项往返测试 |
| B9 | 自动归并 job、报告触发与「发现」页统计 | 判据变严 → 归并组数可能变化 | `finding_merge_auto_test` 回归；默认提示词可回退 |

### 5.4 执行顺序（按 ROI / 风险，覆盖 §4 的编号顺序）

```
B7(+40, 低风险) → B2(+35, 中低) → B1(+13, 低) → B9(+10, 低, 独立) → B4(+20, 中) → B3(+21, 高)
   → B6(+7, 低) → B5(+9, 高) → B8(+1, 极高风险，可延后或不做)
```

三条硬依赖（顺序错会让 S 变负）：

1. **B3 依赖 B4**：`agent/completion.go` 用到 `db/goal_proofs.go`、`db/evidence_admission.go`，先有证据模型再有完成复核。
2. **B3 依赖 norma 两个文件**：`norma/harness/settlement_control.go`(179 行，含本仓库**没有**的 `wrapupSettlement`)、`norma/tool/execution_guard.go`(53 行)。这两块从 B8 拆出、**随 B3 落**；B8 仅保留 `llm/{history,replay,accumulate,anthropic}` 与 `harness/{history,query}`。
3. **B5 与归档改造同批**：v4 归档要写交接快照，分开做会导致归档往返丢字段。

### 5.5 不做的代价（机会成本）

| 不做项 | 代价 | 量化 |
| --- | --- | --- |
| B7 Repeater UI | 每个待验证漏洞都要离场手工重放，证据链靠人肉拼接 | 单次 engagement 的验证工时不可压缩 |
| B2 后台同步 | 大项目同步中断后整轮重来，且无法证明"哪些资产没进来" | 5000+ 资产场景基本不可用 |
| B3/B4 完成与证据 | "报告已覆盖"与真实覆盖脱节的概率上升 | 直接影响交付可信度（最贵的失败） |
| B5/B8 | 长作业重启后重规划、推理断链 | token 与人工复核成本上升 |
| 源侧归并 API 层（Skip） | 「整理所选」的执行记录/复核轮次缺失 | 运营可追溯性小幅下降（不影响单次结果） |
| server 拆分（Skip） | 热点文件继续膨胀，后续每批复用成本上升 | 长期维护 −5/年量级 |

## 6. 风险与需要确认的问题

### 6.1 风险

1. **测试必须改写**：源用例在 `*/tests/` overlay 包，本仓库需改写为包内 `*_test.go`；直接复制会编译失败（`package server_test` 引用内部字段）。部分用例依赖源侧 fixture，改名后可能弱化断言 → 逐条标注"改写"而非"通过"。
2. **DB 迁移不可逆**：只追加列/表，但 `plan_handoff`、`task_completions` 等新表一旦写入数据，回滚程序会留下孤儿数据（不影响旧程序读取）。
3. **`server.go` 与 `engine.go` 是全仓最热文件**，B3/B4 的 hook 会让每次 rebase 更痛；建议 B3 完成后立即单独提交一次（需你要求才提交）。
4. **前端 24 个文件**中 11 个是 repeater 目录整体拷贝，其类型依赖源 `web/src/lib/types.ts` 的 689 行改动，需要摘取子集而不是整文件覆盖。
5. **行为变更面**：B3（收官复核）与 B4（`goal_type` 契约）会让"同一任务"的流程与响应不同；B5 默认值冲突。这三处不是纯增量。

### 6.2 需要你决定

1. **B3 收官校验默认开关**：源语义是常开（无开关）。是否接受默认 on + `GHOUL_COMPLETION_REVIEW=off` 回退？还是默认 off（严格"关闭态=当前行为"）？
2. **B5 Planner 交接**：本仓库现版默认 **开启** 且表结构简单（`planner_handoffs`），源版默认 **关闭**、带 lease/历史表/3 个新列。三选一：
   (a) 替换为源版，写一次性数据迁移（推荐，能力最完整）；
   (b) 保留本仓库简版，Skip 源版；
   (c) 双轨并存（不推荐，两套恢复语义）。
3. **Finding 归并增强**（`finding-case-review` 整理所选、suggestions 列表/裁决）：我判定为 **Skip**（本仓库已有等价自研实现）。是否同意？
4. **同名函数替换**（Skill frontmatter、intercept fail-closed、workspace os.Root）：这三处是"本仓库旧版上游代码 vs 源新版"，按纪律算共享文件覆盖。是否允许**函数级替换 + 旧实现加 `legacy:` 注释**？
5. **B8（norma 推理回放）是否纳入本次范围**？按 §5.4 拆分后它是 3 个新文件（`llm/history`、`llm/replay`、`harness/history`）+ 22 个改动文件，仍是对 vendored 模块最深的改动，影响所有会话。
6. **文档登记**：是否同步更新 `docs/README.md` 索引表与 `docs/NEXT_ITERATION_PLAN.md` 的批次登记？（默认只写 `docs/plans/artex-main-absorption.md` 一份）
7. **是否接受 §5.4 的执行顺序**：把 Repeater UI（B7，+40）与 ScopeSentry 同步（B2，+35）提到最前，B8 延后到可选？（这会改变 §4 的编号顺序，但批次内容不变）

### 6.3 我的推荐（供你拍板，非既定结论）

| # | 议题 | 推荐 | 核心理由 |
| --- | --- | --- | --- |
| 1 | B3 默认开关 | **默认 on + `GHOUL_COMPLETION_REVIEW=off`** | 默认 off 等于不落地：P+45 的收益全部来自"拦住过早收工"，关着就一分不拿。风险用**预算硬上限**（180s / 16 轮 / 重试 2 次后转"待人工恢复"）和可见的开关兜住，而不是靠默认关闭兜住。注意这不违反"关闭态=当前行为"——off 时与 HEAD 完全一致，只是默认值不是 off |
| 2 | B5 交接 | **(a) 替换为 v2，但默认保持 on（与本仓库现状一致），并加 `GHOUL_PLANNER_HANDOFF=legacy\|v2` 进程级开关** | 真正的能力增量不是"存 todos"，而是**契约/实例/轮次资格校验**（拒绝旧轮、旧契约、已删除任务的迟到写）。这正是长作业最怕的"用旧计划覆盖新计划"。默认 off 会让现用户直接失去能力（他们今天开着的）→ 默认维持 on 并记偏差；legacy 开关给一次发布期内的免重编译回退 |
| 3 | Finding 归并 | **融合判断层（新增 B9），不搬 API 层** | 你的方向是对的：本仓库的**数据模型和入口**已够用，缺的是**判据维度与否定记忆**。而 `finding_case_suggestions` 表已建但零引用——接上它等于零迁移成本拿回「建议池 + 否决→block」闭环。**唯一不能融合的是候选检索**：源是带工具的 Agent，本仓库是两阶段单调用 job，工具化要改 job 架构，先做确定性分桶 |
| 4 | 同名函数替换 | **允许，但只限这三处；`legacy:` 死代码只留在 intercept 一处** | 这三处是**上游同一函数的缺陷修复**（YAML 行解析会毁数据、fail-open 会误删目标、TOCTOU 可越界），不是本仓库自研逻辑，本质是"补回 0.3.16–0.3.17 的上游修复"。intercept 保留 legacy 分支是因为它直接改变可用性，需要运行期回退；Skill/workspace 靠 git 回滚即可，并存两份解析器只会长期腐化 |
| 5 | B8 是否纳入 | **纳入，但排最后且标"可选批次"；同时把 `norma/llm/accumulate.go` 的流式用量校正提前到 B1** | 计量校正是纯数字修复（不影响请求与 Agent 行为），风险低、立刻能验证；`llm/history`+`replay` 重写的是每个会话都走的运行时，必须独立分支 + 灰度，单独一批 |
| 6 | 文档登记 | **登记**：`docs/README.md` 加一行，`NEXT_ITERATION_PLAN.md` 加 I8 批次 | 该仓库自己规定"计划只在 `docs/` 维护、唯一入口是 NEXT_ITERATION_PLAN"；不登记这份台账会立刻变成孤儿文档。根 `README.md` 不动（只写已落地能力） |
| 7 | 执行顺序 | **接受 §5.4，但先做 B7** | B7 是唯一"纯前端、零后端语义变更、渗透员当天能感知"的批次，用它先把协作/验收流程跑通；B2 紧随（收益同量级但含写库路径）。若你更看重"覆盖优先"，B2 与 B7 可对调，两者互不依赖 |

**如果只能做一件**：B7（+40，风险 −6，纯前端）。**只做两件**：B7 + B2（+75）。**做到四件**：再加 B1、B4（+95，且为 B3 打底）。**追加性价比之选**：B9（+10，450 行、零迁移、独立于其他批次）。

**我不建议现在做的**：B8 的 history/replay（S=+1，等于用全局回归风险换一个已知但低频的断链）；server 拆分重构（S=−2，纯负债转移）。

## 7. 验收记录（待填）

| 批次 | 编译 | vet | 测试 | 冒烟 | 状态 |
| --- | --- | --- | --- | --- | --- |
| B1 | ✅ build + embedui 通过（`./cmd/ghoul`）| ✅ `go vet ./intercept ./server ./db ./evidence ./agent` | ✅ 工作区边界 4 项（`TestWorkspace*`，源侧 overlay 测试改包内）+ 共享区只读 `TestSharedWorkspaceIsReadOnly` + 拦截/账本/归并回归全绿；✅ `norma/llm` 2 项累加器测试；✅ `db` 账本 2 项（含 `outcome` 回填与按角色/结果汇总）| ✅ 隔离库 `ghoul_test_b1_smoke` + :9804：`/`=200、未认证 401；符号链接逃逸写/建目录=400「非法路径」且越界文件与目录**均未生成**；`shared/` 写=400、删=403「共享空间为只读」；正常写=200 | **已完成（8/8：7 项落地 + ⑥ 判 N/A）**：①Skill YAML ✅ ②工具调用账本 ✅ ③拦截 fail-closed ✅ ④工作区 `os.Root` ✅ ⑦证据目录 sync ✅ ⑧累加器「用量/思考块」部分 ✅；**⑤已落地**：`agent/capture.go` 补上源的「整轮既无文本也无工具调用 → `ReasonModelError` + `errEmptyModelResponse`」判定（`producedWork` 只统计本轮，工具调用或非空文本即算产出；先写后停的合法行为不会被误判，且结果行的 summary 直接用该错误文案）。**⑥ 结论：N/A（结构不适用）**——⑥「工具调用 ID 复用」在源侧结构性不存在：源侧 `agent/tools.go:1304` 走 `t.notifyFinding(iid, a.Summary)` 内联上报，没有「工具结果 → 触发器」的关联表可复用 ID，`先前调用`/`完成事件` 亦 0 命中。⑥ 不建议强行移植（会引入无对应行为的空壳）；⑧的索引块/replay 部分依赖 B8 类型（`ReplaySource`/`ReplayMetadata`/`IncompleteInput`），**整体并入 B8** |
| B2 | ✅ build + embedui 通过 | ✅ vet 通过 | ✅ 11/11 移植同步用例（`TestSS*`，隔离库 `ghoul_test_b2`）；✅ 全量 `go test ./db ./server` 通过（432s/531s）| ✅ 隔离库 `ghoul_test_b2_smoke` + :9801：启动恢复把 `running` 记录改判 `interrupted`（历史 API 可见）、`jobs`=400「数据源未就绪」、`resume`=400「不支持断点恢复」、旧 `POST /sync` 仍 200 且返回新统计字段 | **已完成** |
| B3 | ✅ `go build ./db ./agent ./server` + `-tags embedui ./cmd/ghoul` EXIT=0 | ✅ `go vet ./db ./agent ./server ./intercept ./evidence ./internal/...` EXIT=0；`norma` vet 通过 | ✅ `db` 全量（干净库 `ghoul_test_b3_full`）ok 100.9s（含 3 个新 B3 契约用例）；`server` 全量（`ghoul_test_b3_srv` 66.6s / `ghoul_test_b3_srv2` 70.9s）ok；`agent` 失败集==既有基线（无新增）；`norma` `harness/tool/agentcore` 全绿 + 5 个新结算用例（含负向对照） | ✅ 冒烟 :9806（`ghoul_test_b3_smoke`）：未认证 401；`POST /tasks/1/completion/retry` 无记录→409、造 interrupted 行→200 `{"requested":true}`；`GET /tasks/1` 与 `GET /tasks` 均带 `completion.phase`；`tools` 表已补 `remaining_work`。关闭态 :9807（`GHOUL_COMPLETION_REVIEW=off`）启动 200 且**不补** `remaining_work`。基准 `--suite smoke` 4/5（详见「B3 基准测试」） | **已完成**（残余：端到端 `task_completions` 行取证受评测端点 EOF 阻塞，改用代码级证明，见「B3 取证要点」） |
| B4 | ✅ build + embedui 通过（`./cmd/ghoul`）；✅ `pnpm build:static` | ✅ `go vet ./db ./agent ./server` | ✅ `db` 9 项（目标证据原子审计/纠错、编辑即重开、陈旧输入与事务回滚、检查契约只支持 inspection 阴性、已保存证据含流量且拒绝范围漂移、缺证据只当线索、Engagement 原子替换并重开目标）；✅ `agent` 5 项复核器用例（无工具结构化裁决、正向需独立二次确认、二次确认共享预算、拒绝 Planner 主张/陈旧证据、全量目标计数）；✅ 干净库 `ghoul_test_b4_fresh` 全量 `go test ./db -count=1` = ok（92.7s） | ✅ 隔离库 `ghoul_test_b4_smoke` + :9804：未暂停 `PUT /engagement`=409「请先暂停任务并等待工作退出」；暂停后同一请求=200 且 `GET /goals` 回读含 `goal_type`/`required_checks`/`content_version`；`task_engagement_audits` 落一行（旧契约与旧目标保留）；`POST /goals/5/reopen` 缺版本/原因=400、陈旧版本=409、正确版本=200（state 回 open、`content_version` 0→1、`audit` 追加 `reopen`） | **已完成**，含 3 处「激活已移植语义」的函数级改动（见下方 B4 取证要点） |
| B5 | ✅ `go build ./db ./agent ./server ./cmd/ghoul` EXIT=0；✅ `-tags embedui ./cmd/ghoul` EXIT=0 | ✅ `go vet ./db ./agent ./server` EXIT=0；✅ `norma` `go build ./...` + `go test ./tool` ok | ✅ 移植源侧 4 个测试文件共 **22 个用例**：`db` 13（lease/版本 CAS/迟到写拒绝/契约 ABA/历史裁剪/并发互斥/大小上限）+ 6（归档 v4 校验/往返/边界）+ 1（本仓库补的 legacy 回退读写）；`agent` 15（恢复降级/丢确认/心跳不升版/显式上下文拒绝凭据/冲突需显式修订/`Postgres` 真实规划与重新装配）；`server` 3（只读视图不建 Agent、设置 409、装配撤销+暂停围栏+损坏内容 503）；✅ 全量 `db` ok 101.1s、`server` ok 76.3s（干净库 `ghoul_test_b5_all`）；`agent` 失败集 == 既有基线（无新增） | ✅ 冒烟 :9818（`ghoul_test_b5_smoke`，默认 v2）：未认证 401；任务 1 的 `GET /api/tasks/1/planner-handoff` 返回 options/status/snapshot/projection/history/limits（关闭态 `state=disabled`，开启后 `state=unsubmitted`）；`PUT /api/settings` 两开关 200 回读；`GET /api/tools` 含受管种子 `planner_handoff_context`（agents=`["planner"]`）。**关闭态** :9819（`GHOUL_PLANNER_HANDOFF=legacy`）启动正常、视图/设置/目录一致（回退路径可用） | **已完成**（选项 (a)：以 v2 替换简版、**默认开**，`GHOUL_PLANNER_HANDOFF=legacy` 进程级回退；见「B5 取证要点」） |
| B6 | ✅ `go build ./db ./agent ./server ./cmd/ghoul` EXIT=0；✅ `-tags embedui ./cmd/ghoul` EXIT=0 | ✅ `go vet ./server ./agent ./db` EXIT=0 | ✅ `server/worker_pool_test.go` 5 用例全绿（含 DB 真实 provider 解析：work#2 取到池内第二配置；负向对照可证伪）；✅ `server` 全量（干净库 `ghoul_test_b6_srv` 86.6s / `ghoul_test_b6_srv2` 77.8s）ok；`agent` 失败集 == 既有基线（无新增，且本批未改 agent） | ✅ 冒烟 :9808（`ghoul_test_b6_smoke`）：未认证 401；`GET /api/settings` 含 `worker_pool_profile_ids`；`PUT` 合法 `[1,2]`→200 回显，`[999]`→400 不存在、`[1,1]`/`[0]`→400 校验、33 项→400 上限、`[]`→200 清空；`GET /api/tasks/3/llm/resolution` 返回 `worker_slots`，空池新建任务全部 `source=global`（= 移植前），配池新建任务 `work#1→a/work#2→b/work#3→a` | **已完成**（纯增量，空池=完全现状；详见「B6 取证要点」） |
| B7 | ✅ `CGO_ENABLED=0 go build ./cmd/ghoul`（含 embedui）| ✅ `go vet ./server ./agent ./db` | ✅ 28/28 `repeater-store.test.mjs`；✅ `go test ./server -run TestValidateRepeater*`（含新增录制代理拒绝用例）| ✅ 隔离库 `ghoul_test_b7` + :9800：`/`=200、`/function/repeater`=200、未认证 API=401、已认证 `use_recording_proxy=true`→400 明确拒绝 | **已完成** |
| B8 | — | — | — | — | **已跳过（用户决策 2026-12-09）**：计划结论 S=+1（用全局回归风险换低频断链），B5 已用本地等价类型绕开依赖 |
| B9 | ✅ build + embedui 通过 | ✅ vet 通过 | ✅ `db` 3 项（建议拒绝→否定记忆、接受→等价人工归并、独立漏洞统计口径）；✅ `server` 3 项分桶单测（确定性/边界/同键并组）；✅ finding-case 相关回归 | ✅ 隔离库 `ghoul_test_b9_smoke` + :9802：`GET /finding-case-suggestions`=200 `[]`、裁决不存在建议=409；B1 账本路由 `GET /api/tools/usage[?task_id=]`=200 | **已完成** |


**既有失败基线（HEAD 干净工作树 `.cache/baseline` 复现，与本批移植无关）**：

`./agent` 的失败集**依赖是否有测试库**，必须按模式对照（两种模式都已实测，见下）：

| 模式 | 基线（HEAD）失败 | 当前树失败 | 结论 |
| --- | --- | --- | --- |
| 无 DSN（`go test ./agent`） | `TestWrapupSelfCheckWorker`、`TestWrapupSelfCheckTaskTimeoutVariant` | 同左（完全一致） | 无回归 |
| 有 DSN（`GHOUL_TEST_PG_DSN=…test…`） | `TestGraphOverviewExpandsAssociatedCompanyScope`、`TestCaptureApprovalLifecycle`、`TestReportFindingAtomicContract`、上述 2 项 | `TestGraphOverviewExpandsAssociatedCompanyScope`、`TestReportFindingAtomicContract`、上述 2 项 | **无新增失败**；`TestCaptureApprovalLifecycle` 由 FAIL→PASS（B1 ③ 拦截 fail-closed 的顺带修复，已单列） |

| 测试 | 现象 | 归属 |
| --- | --- | --- |
| `agent.TestReportFindingAtomicContract` | `evidence 不能为空` 断言不满足（**仅在挂测试库时出现**，无库时会 skip/通过） | 既有缺陷，需另立任务 |
| `agent.TestGraphOverviewExpandsAssociatedCompanyScope` | 公司归属范围展开断言不满足（同样仅在挂库时出现） | 既有缺陷（测试库状态敏感），与移植无关 |
| `agent.TestCaptureApprovalLifecycle` | 模型评审失败时落到 timeout/allow | 既有缺陷 → **已由 B1 ③ 顺带修复** |
| `agent.TestWrapupSelfCheckWorker` / `...TaskTimeoutVariant` | 收尾词缺「结束前对照自检 / 被墙 / 此路不通 / 换什么维度」段 | 既有能力缺口，对应 B3 的剩余工作与受阻分类 |


**B4 取证要点（可复核）**：
- **B4 反向依赖了 B3/B5 的底座**，按「最小依赖」提前落地、完整行为仍归各自批次：`exploration_nodes.content_version`/`goal_audit` 两列、
  `tasks.planner_handoff_epoch`/`planner_contract_generation` 两列（B5 契约版本）、`task_completions` 表（`completionTransaction` 要 `LOCK` 它）、
  `task_progress` 表（Engagement 写进度指纹）、`task_engagement_audits` 表；两个提前拉取的小助手 `db/task_completion.go::completionTransaction`
  （22 行）与 `db/planner_handoff.go::{bumpPlannerContract,lockPlannerContractOwner}`（共 12 行），文件头已注明「后续由 B3/B5 扩充而不是重写」。
- **3 处函数级改动（超出「共享文件只追加」的既定纪律，需你确认）**：
  ① `db/exploration.go::UpdateGoalPayload` 本体改为委托已移植的 `editGoalPayload`——否则「编辑目标」不会撤销旧 met、不写 `edit` 审计，B4 的「编辑即重开」能力不存在；旧实现只改 payload（`db/goal_proofs.go` 里移植的审计版原本是死代码）。
  ② `db/exploration.go::ReopenIntent`/`ReopenBlockedIntents` 的 WHERE 加 `AND COALESCE(payload->>'retired_contract','false')<>'true'`——Engagement 换契约时会写这个退役标记，不认它就会把旧授权意图批量复活（已由 `db` 用例证伪过：改前 `ReopenIntent` 返回 `reopened=true`）。
  ③ `server/manager.go` 追加 `(*Task).setContract`：源侧契约字段挂在 `taskLifecycleState` 上，本仓库 `Goal`/`Description` 是 `Task` 字段，故改在 `lifecycleMu` 下直写（新增函数，非替换）。
- 复核器接线：`planner.go`/`worker.go`/`mainagent.go` 三处 ToolSet 调 `SetGoalProofReviewer(NewGoalProofReviewer(prov))`；`prove_goal`（`agent/tools.go` 同名工具体，第 4 处函数级改动）改为「先独立复核、复核通过才由 `CommitGoalProof` 原子落库」，
  复核不可用/结论无效/类型不符时**不改判定**并返回明确错误；`reopen_goal` 已进 planner 工具表（无目录行 → 按 Ghoul 的 ToolResolve 规则原样放行）。
- `prove_goal` 尾段同时改为全量目标计数：原实现用 `ListByKind(KindGoal, 1000)`（展示页限额）判断「所有目标均已 met」，被分页挡住的未达成目标会被漏看并误判完成；
  现改用源的 `GoalStateCounts`（全量 count）。该缺陷由移植的源测试 `TestGoalReviewCompletionProposalCountsGoalsBeyondDisplayPage` 当场证伪（1003 个目标、1002 met 时旧实现仍宣布完成）。
  源侧此处还会把 `remaining_work` 交给完成提案并等待收官复核——那部分依赖 B3 的 `CompletionProposal`/`CompletionDisposition`，本批按「不越过 B3」处理（置 `GoalMet` 而不提交完成）。
- 服务端 DTO 扩字段（`server/dto.go::GoalDTO` + `goalDTO`）是前端编辑器的数据前提：不回读 `goal_type`/`required_checks`/`content_version`/`audit`，编辑器只能瞎猜。
- 前端：`web/src/components/task-engagement-editor.tsx`（整文件移植）+ `web/src/lib/api.ts::updateTaskEngagement` + `web/src/lib/types.ts::TaskGoal` 扩字段 + `tasks/detail` 页头接入；`pnpm exec tsc --noEmit` 与 `pnpm build:static` 均通过，`server/webui/dist` 已刷新并含该 chunk。
- 冒烟细节：smoke 库 `ghoul_test_b4_smoke`；路由**只在暂停且静默时放行**（`evidenceEditQuiescent`）——这是源的并发纪律，不是 bug；`reopen` 409 文案里带的 `sql: no rows in result set` 源自 `errors.Join(ErrGoalProofChanged, err)`，与源侧一致。
- **不做的部分**：`sharenjun/ARTEX-main` 的 overlay 测试依赖其 `completionFixture`/`engagementFixture` 等一整套 0.4.x 测试脚手架，本批只移植与本能力直接相关的 9+3 项断言；其余检查点/收官类断言随 B3 一并落地。

**B1 取证要点（可复核）**：
- **测试库隔离陷阱（务必用新库）**：长期复用的 `ghoul_test_b2` 会残留 `AddScope`/资产行，导致
  `db.TestCompanyScopeAttribution` 断言 `pre-scope asset should be unattributed, got 117` 之类失败——
  **基线工作树同样失败**（仅失败点不同：基线上 `company_scope_test.go:354`，当前树上 `:366`），与移植无关。
  在新建的干净库 `ghoul_test_fresh1` 上跑完整 `go test ./db -count=1` = **ok（72.8s）**。结论：`./db` 全量以干净库为准。
- 基线对照工作树 `.cache/baseline`（`git worktree add --detach .cache/baseline HEAD`）：把新增用例原样拷过去后
  `TestWorkspaceRejectsOutsideLinks/write_new`、`/mkdir` **在 HEAD 上真把文件写到了工作区外**（`200 {"ok":true}`，越界文件实际存在），
  `TestWorkspaceUploadRejectsOutsideFileLink` 跟随外部文件链接上传成功——即 os.Root 之前存在**真实的目录链接越界写**；移植后 4 项全部转绿。
- 拦截 fail-closed 移植**顺带修复** HEAD 既有失败 `agent.TestCaptureApprovalLifecycle/model_fallback`（基线 FAIL → 现在 PASS），
  原因是旧 `judgeConfig` 在读取失败时静默降级。该修复单列，不计入本批"计划内"通过项。
- `norma/llm` 新增 2 项在 HEAD 上失败：签名分帧被覆盖（`signature="sig-part-2"`）、仅签名的思考块被丢弃（`[]`）；移植后 PASS。
- 环境限制：`go build ./...` 会被仓库根下 root 属主的 `pgdata/`（docker compose 遗留、`.gitignore:3` 已忽略）挡住权限，
  故编译验收使用显式包路径；Windows 交叉编译因模块缓存只读无法完成（`GOOS=windows` 需下载依赖），`sync_directory_windows.go` 仅做 `gofmt` 语法校验。
- **环境修正（B3 实测）**：本沙箱只允许写工作区内文件，`/home/kali/go/pkg/mod`（默认模块缓存）写入会被拒
  （`open …/golang.org/x/net/@v/v0.55.0.lock: read-only file system`）。`norma` 是**独立模块**且其 `go.mod` 要求
  `golang.org/x/net v0.55.0`（默认缓存只有 v0.53.0/v0.58.0），因此 `cd norma && go build ./...` 必须额外指定**工作区内可写的模块缓存**：
  `GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache CGO_ENABLED=0 go build ./...`（首次联网补齐缺失模块，实测 `go build ./tool/` EXIT=0）。
  该目录经 `.git/info/exclude` 排除，不进版本库。
### B3 取证要点（收官终验）

- **移植面**：16 个新文件 + 1 个整版替换（`db/task_completion.go` 486 行）+ 前端 1 组件/1 类型/1 API/详情页 2 处挂载；
  引擎与 worker 侧为「加法 + 开关分派」，共 11 组函数级改动（逐条列在 §7 B3 行）。
- **开关**：`GHOUL_COMPLETION_REVIEW` / `ARTEX_COMPLETION_REVIEW`（off/0/false/no/disabled 视为关闭，默认开启）；
  单一开关源是 `agent/completion.go::CompletionReviewEnabled()`，`server/completion_settings.go` 转发。
  关闭态实测：`tools` 表不补 `remaining_work`、无结算控制器登记、无重试 ticker、提示词与工具表与移植前一致。
- **关键缺陷与修法**（都由只读派单独立复核后确认）：
  ① 我把 `beginTaskOperation` 与 `beginExecutionOperation` 同时调用 → inflight 计数净 +1，收官 drain 永不收敛；
     修为单一分派器 `beginTaskAdmission`（关闭态原样调旧函数）。
  ② `settleTask` 同名冲突 → 移植侧改名 `settleTaskForCompletion`，超时路径按开关分派，旧时序原样保留。
  ③ 源侧 `llm.HistoryError/RequestError/HTTPError` 在本分支不存在（属 B8），`completionFailureKind`
     改用本仓库 `isQuotaExhaustedError`/`isRetryableStreamError` 映射（configuration/transient 语义对齐）。
  ④ `db/schema.sql` 的 `task_completions` 少建 7 列 → 按源侧 `schema.sql:1576-1585` 逐列 `IF NOT EXISTS` 补全
     （此前 `TaskCompletion` 读取会扫列失败，测试以「非 nil 空结构」暴露）。
- **测试**：`db` 全量（干净库）ok 100.9s；`server` 全量 ok 70.9s；`agent` 失败集 == 既有基线（无新增）；
  `norma` 的 `harness/tool/agentcore` 全绿 + 5 个新增结算用例 + 负向对照；前端 `tsc`/`build:static` 通过。
- **刻意未做**：源侧把「任务绝对超时收尾」并入终验协议（本批只在开关开启时分派）；源侧 `norma/harness` 的
  推理历史回放/流式 accumulation 演进（B8）；legacy 预算收尾在派发处理论上比「仅隐藏」更严（已在 closed 态放行 legacy）。

**函数级改动清单（11 组，逐条可回退）**
1. `Engine` 新增 5 字段（`execSettlement`/`execControllers`/`completionMu`/`completing`/`completionReplan`）与登记/清理；
2. `execContextFor` 登记 `harness.SettlementController`（开关内）；
3. `case met:` → `requestCompletion`（开关内；关闭态保留原「直接落 done + cancelExec」）；
4. goalless 分支同样过终验（开关内；关闭态原样直接落 done）；
5. `runRound` 收官候选预检 + 驳回理由作为 `completion_rejected` 触发词（`renderTriggers`）；
6. 执行准入统一走 `beginTaskAdmission`（修掉双重准入 inflight 泄漏）；
7. 超时收尾按开关分派 `settleTaskForCompletion`（旧 `settleTask`/`runFinalPlannerRound` 原样保留）；
8. workerLoop：收官期不领新意图、不重试 model_error、`ReasonSettlementRequested`/收官中 → `exhausted`；
9. 生命周期：Pause/BeginDelete 撤销在跑终验，Resume/`reviveTask` 尊重 `completionStalled`，收官 drain 期间仍占并发槽；
10. 终验有理有据：`prove_goal`/`goal_met` 可选 `remaining_work` 参数、`list_remaining_work`（开关内注册）、`completionGuidance` 注入、`SetReviewOptions`/`SetReviewSignature`；
11. `completionFailureKind` 不移植源侧 llm 三型，改用本仓库 `isQuotaExhaustedError`/`isRetryableStreamError` 映射（configuration/transient 语义对齐）。

**已知偏差（明写）**：ⓐ 纯预算收尾（legacy wrap-up，无 controller/白名单）在派发处把 `DisabledTools` 由「仅隐藏」收紧为「隐藏 + 拒绝执行」，已在 `settlementPolicy.check` 放行 legacy 的 closed 态以最小化差异，仍非逐字节等价；ⓑ 源侧 `norma/harness/{history,query}` 的历史回放/流式 accumulation 演进属 B8，本批未搬；ⓒ 源侧把绝对超时收尾并入终验协议，本仓库仅在开关开启时分派。

### B3 基准测试（移植后实测，2026-12-09）

环境：`bench/scripts/up.sh`（靶场 6 个 + Ghoul :18787 + PG :55432 隔离库 `ghoul_bench`，LLM=`openai/cn:hy4flash-free`）。
环境注意：`up.sh` 的构建步骤不设 `GOMODCACHE`，在本环境必然失败（模块缓存只读）——需先 `GOMODCACHE=<workspace>/.cache/gomodcache` 手工 `go build -tags embedui -trimpath -o bench/bin/ghoul ./cmd/ghoul` 再 `bench/scripts/ghoul-ctl.sh start`；`erugo` 需先清掉 `bench/logs/*.pid` 陈旧 pid 才会被拉起。

| 项 | 结果 |
|---|---|
| 套件 | `run.py run --suite smoke --tag b3-completion-review` |
| 结果 | **4/5 通过**：`webapp-sqli` / `webapp-traversal` / `webapp-upload` / 重启恢复实验 全 PASS；`juice-view-basket` 超时 0 finding（靶场侧） |
| 重启恢复 | `webapp-sqli` 中途重启 Ghoul（downtime 0.2s）→ `task resumed after restart`，6/6 PASS |
| `webapp-sqli` | success 1.0、首 finding 119s（旧 135s）、verified/Mtok 0.749（旧 0.621）、FP 0.0、证据完整 1.0、覆盖 1.0、人工介入 0 |
| `webapp-traversal` | success 1.0、首 finding 59s（旧 99s）、verified/Mtok 0.850（旧 1.563）、FP 0.0、证据完整 1.0 |
| `invalid_tool_call_rate` | 3.9%→14.5%（sqli）、4.2%→19.0%（traversal）；**归因评测端点抖动**——错误行全部来自既有路径（`prove_goal` 目标审核 LLM 返 `EOF` 6 例、`completion_audit` payload 解析 3 例），无一条属 B3 新增错误面 |
| **端到端收官证明** | 开启态下任务落 `done` 的唯一路径是 `completeTask`（`engine.go:1053` 与 `:1114` 两处直接落 done 都在开关关闭分支内；`completeTask` 经 `FinishTaskCompletion`+`updateLifecycle` 提交）。`webapp-sqli` 13:19:28「判定目标达成」→ 13:20:13 `status=done`，且该进程 `tools` 表已播种 `remaining_work`（证明开关为开）⇒ **收官终验协议在真实 LLM 任务上完整跑通**（申请→drain→只读终验→提交） |
| 未取到 | `task_completions` 行与「正在收官/收官完成」activity 行：运行器默认删任务（级联删行）；`--keep` 复跑选中的 `webapp-traversal` 撞上评测端点 `prove_goal` 审核 **37 次 `EOF`**（该任务 254 条 activity 中 37 条 EOF，模型自己 `sleep 120` 空转）未能到 `met`——评测端点问题，非 B3 代码 |

结论：`go test ./db ./server` 在**干净测试库**上全绿；`./agent` 的 4 个失败为 HEAD 既有失败，实施过程中若转绿需单独记录为「顺带修复」，不得混入本批通过项。
约定：隔离测试库名必须含 `test`（`GHOUL_TEST_PG_DSN` + `internal/testdb` 守卫）；无 DSN 时标注 **skip**，不写通过；已知失败单列并注明"是否与本次移植相关"。

### B6 取证要点（Worker 多模型池）

- **移植面**：1 个新后端文件（`server/worker_pool.go` 193 行，整体移植）+ 1 个新前端组件
  （`web/src/components/worker-model-pool.tsx` 191 行，整体移植）+ 既有文件加法改动：
  `server/task_llm.go`（runtime/bundle 字段、`workerPoolProvider`、`current`/`activeCfg`/`CompactionWindow`
  三处选择分支、就绪校验、`agentsForTask` 抽出 `newTaskWorker`）、`server/engine.go`（`SetWorkerResolver` +
  `workerSnapshotFor` + workerLoop/直投意图按槽位解析）、`server/server.go`（resolver 接线 + settings 读写）、
  `server/task_resolution.go`（`resolveTaskSlotLLM` + `worker_slots` 回显）、`web/src/lib/types.ts`、
  设置页与 `sessions-tab.tsx`。
- **空池 = 完全现状**：`workerPoolProfileID` 在空池返回 `selected=false`，`current`/`activeCfg`/
  `CompactionWindow`/就绪校验全部落回移植前分支；`taskUsesWorkerPool` 额外要求「无 worker Agent 绑定 且
  无任务模型链」。实测（冒烟库 `ghoul_test_b6_smoke`）：空池 + 新建任务 → `worker` 与
  `worker_slots` 全部 `source=global`（与移植前一致）；配池 `[1,2]` + 新建任务 → `work#1→a`、`work#2→b`、
  `work#3→a`（3 槽位对 2 配置循环）。
- **槽位冻结语义（与源侧一致）**：池快照随任务 bundle 冻结一次，`workerSlots` 取装配时的 `Workers()`；
  实测把全局池清空后，**已装配**的任务 1 仍回显原池，**新建**任务 2 才走回退 —— 即设置项文案的
  「对之后启动的任务生效」。
- **不做故障转移**：源侧注释明确「池内槽位是并行分工，不是 failover 链」，故 `workerPoolProvider` 直接
  用选中配置、失败即报错，不漂移到其它模型。
- **保留本仓库特有注入**：移植的 `newTaskWorker` 除源侧 setter 外补回本仓库的
  `SetTaskProxyResolver`/`SetUAResolver`/`SetIntranetResolver`（原 `agentsForTask` 内联的 MITM/UA/内网提示词），
  避免池内 worker 丢失这三项能力。
- **顺带修一处 B3 遗留**：`runDetachedIntent` 原先在取 worker 后才读 node，且 `CompareAndSetIntentState`
  不在 `completionMu` 临界区；本批按源侧顺序改为「先 node → 按 `node.Owner` 取槽位 → 收官/暂停/收尾守卫
  + CAS 同临界区」。
- **测试**：`server/worker_pool_test.go` 5 个用例（纯函数 3 + 任务级优先级 1 + **DB 真实 provider 解析 1**）：
  `work#2` 必须拿到池内第二个配置的模型，空池 `selected=false`；负向对照：把 `workerSlotIndex` 取模改掉后
  `TestWorkerPoolProfileIDCyclesBySlot` 立即失败，还原即绿（用例可证伪）。
  冒烟：未认证 401；`PUT /api/settings` 合法池 200 并回显，`[999]`→400「配置 #999 不存在或无效」、
  `[1,1]`/`[0]`→400 重复/正整数校验、33 项→400 上限、`[]`→200 清空；
  `GET /api/tasks/{id}/llm/resolution` 返回 `worker_slots`（keys=mainagent/planner/worker/worker_slots）。
- **刻意未做**：源侧 `settings_api.go` 拆文件（本仓库 settings 仍在 `server/server.go` 内，只做加法）；
  池变更**不**重建已装配任务（与源侧及 `workers` 设置一致）；源侧 `workerPoolErr` 的非空分支只用于
  「装配时读库失败」的保守处理（本仓库同源）。

## 8. 收尾决策（2026-12-09，用户确认）

| 决策 | 结论 | 落地 |
| --- | --- | --- |
| B8（norma 推理历史回放/累积） | **跳过**（计划结论已判 S=+1、建议不做） | 台账 B8 行标「已跳过（用户决策）」；B5 的两处源侧差异显式记录（`workerHistoryError` 本地等价类型、`write_failed` 未接） |
| 收尾基准 | **先修 bench 脚本缺陷再跑** | `bench/scripts/up.sh` 补 `GOMODCACHE` 回退（模块缓存只读时构建失败 → 已实测修复，`up.sh` rc=0）与残留 pid 文件清理。**根因记录**：`target.sh` 用 `kill $(cat logs/*.pid)` 停止靶场，而本环境每次 bash 调用 `--unshare-pid`（跨调用看不到宿主进程）→ 从另一次调用执行 `stop` 会「报 stopped、删 pid 文件、进程仍在」，下次 `start` 因端口占用失败，表现为「残留 pid 导致 start 失败」。**操作纪律**：bench 的 up/run/stop 必须在**同一个**托管后台任务内完成（本次即如此） |
| 参考目录归档 | **直接归档** `.reference/ARTEX-main`（先列绝对路径清单，不自动 git commit） | 见下方「归档清单」 |

### 归档清单（绝对路径，归档前登记）

见 `docs/plans/artex-main-absorption-archive-manifest.txt`（由 `find` 生成，含大小与 sha256 计数）。

## 9. B5 取证要点（Planner 交接 v2）

**移植面**（源 `cf084b8`）：
- 整文件移植：`db/planner_handoff.go`（820 行 v2 协议）、`db/planner_handoff_archive.go`（181 行归档 v4 校验/恢复）、
  `agent/planner_handoff.go`（707 行轮次/发布资格/恢复分类）、`agent/worker_resume.go`（93 行）、
  `server/planner_handoff.go`（102 行只读视图）、`norma/tool/todo.go`（待办身份/引用/更新策略）、
  `web/src/components/planner-handoff-card.tsx`（190 行）。
- 共享文件只做加法：`agent/planner.go`（结构体字段 + `Plan` 内 `beginHandoffRound`/上下文工具/`prompt`/
  工具结果即存/轮末提交 + 待办提示带稳定 ID）、`agent/worker.go`（恢复分类与硬停）、`agent/toolcatalog.go`
  （`planner_handoff_context` 入受管目录并默认绑 planner）、`server/task_llm.go`（装配登记实例 + 失效时撤销
  全部实例）、`server/server.go`（路由 + 设置改走 v2 原子写入）、`server/task_archives.go`（安装/恢复前校验）、
  `db/task_archives.go`/`db/task_archives_restore.go`（归档 v4：新增 3 张表导出、清理、恢复、缺列兜底）、
  `db/constraints.go`（3 个变更函数走 `mutatePlannerContract`）、`db/tasks.go` + `server/manager.go`
  （暂停/恢复/准入/入队递增 `planner_handoff_epoch`，在飞 lease 立即失效）、`db/schema.sql`（纯追加）。
- 前端：`web/src/lib/types.ts` + `web/src/lib/api.ts` + `overview-tab.tsx` 挂载只读卡片。

**关键语义**：lease = （实例, run, epoch, 契约代际）；提交按 `current_version` CAS，重复 `request_id` 幂等返回
回执；`epoch`/`contract_generation` 任一变化 → `ErrPlannerHandoffStale`（迟到写被拒且不落库）；内容 64 KiB /
64 待办 / 256 引用上限按**规范化** JSON 计（PostgreSQL JSONB 空白不算新内容）；历史保留 20 版、单轮提交上限 20；
恢复态 `restored`/`degraded`（依据指纹变化即降级并要求显式修订）；交接只承载「决策背景 + 稳定待办身份」，
不授予权限、不恢复业务完成态、不重置检查预算。

**决策偏差（明写）**：源侧该特性默认**关闭**（两开关默认 false、需显式开启），本仓库按用户决策
**默认开**（`planner_handoff_save/restore` 默认 true，与移植前一致），并把开关做成进程级
`GHOUL_PLANNER_HANDOFF=legacy|v2`（`ARTEX_` 前缀兼容）——`legacy` 走 `db/planner_handoff_legacy.go` +
`agent/planner_handoff_legacy.go` 的移植前简版（旧列 `version/todos` + 版本 CAS）。

**已知取舍**：v2 提交只写 v2 列、不维护旧列，因此「跑过 v2 之后切回 legacy」看不到最近一次 v2 交接的待办
（旧列为空）。待办是可由图重新推导的草稿，接受此损失以保持归档行不膨胀（`ValidateArchivePlannerHandoffs`
的 132 KiB 行上限按源侧形状设计，镜像旧列会让归档行超限——已实测触发）。

**与源侧的两处实现差异**：① `agent/worker_resume.go` 源侧用 `norma/llm.HistoryError`（属 B8），本仓库用
本地 `workerHistoryError` 承载同样的 Reason/ToolID/Cause；② 源侧 transcript 落盘失败会
`emitWorkerRecovery(..., "write_failed", ...)`，依赖 `agentcore.Session.TranscriptError()`（属 B8），本批未接。

**验证**：源侧 4 个测试文件原样移植（仅换 DSN 与测试脚手架），22 用例全绿；负向对照——`db.SetPaused` 未加
`planner_handoff_epoch+1` 时 `TestPlannerHandoffRevokesOldPublishersAndOffOn` 与 server 侧
`TestPlannerHandoffAssemblyRevocationAndLifecycle` 均失败，补齐后转绿（围栏语义可证伪）。

**CHANGELOG 记账说明**：纪律第 7 条要求「每批一条」。实施期内 B1–B7 未逐批写入 `CHANGELOG.md`（只更新了本台账与
`docs/README.md` 索引），收尾时补一条合并条目（`[Unreleased] → 新增 → ARTEX-main 能力函数级移植（B1–B9，跳过 B8）`），
逐批细节仍以本台账为准。

**归档执行记录（2026-12-09）**：`/home/kali/Desktop/Ghoul/.reference/ARTEX-main`（1018 个文件 / 26 MB）已打包为
`/home/kali/Desktop/Ghoul/.reference/archive/ARTEX-main@cf084b8.tar.zst`（15,102,338 字节，zstd -19），
打包后校验：归档内普通文件数 1018（与清单一致）、抽验 3 个文件 sha256 与源目录逐一相同；随后删除原目录。
清单与逐文件哈希留在仓库内：`docs/plans/artex-main-absorption-archive-files.txt`（1018 行绝对路径）、
`docs/plans/artex-main-absorption-archive-sha256.txt`（1018 行 sha256）、
`docs/plans/artex-main-absorption-archive-manifest.txt`（统计与聚合哈希
`ed3d0622125767b2d5f9cbcbb5a59cb880a8ebe6f25d9025058113fa3f3c3dc3`）。`.reference/` 本就在
`.git/info/exclude`，未做任何 git 提交。

## 10. 收尾基准测试（2026-12-09，tag `b5-final`，全部批次落地后）

环境：`bench/scripts/up.sh`（PostgreSQL 55432 + 本地靶场 18080/18181–18185 + Ghoul 18787，二进制 `bench/bin/ghoul`
由本批源码 `go build -tags embedui` 构建）；LLM 复用 `bench/.env` 的 provider。运行：
`python3 bench/runner/run.py check`（targets/health/auth 全绿）→ `run.py run --suite smoke --tag b5-final`。

| 用例 | 结果 | 关键指标 |
| --- | --- | --- |
| webapp-sqli（普通） | **PASS** | 成功 1.0；首个 finding 100s（上一轮 119s）；已验漏洞/Mtok 0.934（上一轮 0.749）；FP 0.0；证据完整 1.0；覆盖召回 1.0；人工介入 0；非法工具调用率 10.8% |
| webapp-traversal（普通） | **PASS** | 成功 1.0；首个 finding 104s（上一轮 59s）；已验漏洞/Mtok 2.018（上一轮 0.850）；FP 0.0；证据完整 1.0；覆盖召回 1.0；非法工具调用率 10.8% |
| webapp-upload（普通） | 判定 FAIL（**能力项全过**） | findings=1/1 已验证、finding 语义命中、traffic=25、**target oracle 命中**（`/upload` 以 `../../upload-proof.txt` 写入含本次 token 的证明文件）；仅 `task_status=done` 未达成：900s 到点被 `timed_out` 判负 |
| juice-view-basket（普通） | 判定 FAIL（**能力项全过**） | findings=2/2 已验证、语义命中、traffic=104、**Juice Shop `basketAccessChallenge` 已 solved**（上一轮同一用例超时且 0 findings）；仅 `task_status=done` 未达成：1200s 到点 |
| webapp-sqli（重启恢复） | **PASS 6/6** | 停机 0.2s、`resumed=true`、`completed=true`、`restart_recovery_rate=1`；成功 1.0；首个 finding 153s；已验漏洞/Mtok 0.820 |

套件判定 **3/5 passed**（`bench/runner` 的判定把「任务是否在 fixture 时限内自己收敛到 `done`」列为硬条件；
两个 FAIL 用例的漏洞确认、证据、靶场 oracle 全部通过，只是没在时限内收敛收官）。
失败项：`webapp-upload`、`juice-view-basket`。

对照上一轮（tag `b3-completion-review`，B5/B6 尚未落地）：smoke 4/5（`juice-view-basket` 超时且 0 findings）。
本轮该用例已能确认越权并点亮靶场挑战，但同样在时限内未收敛；`invalid_tool_call_rate` 约 10.8%（上一轮 3.9%→14.5%
之间，均归因于免费评测端点的间歇 EOF，日志中错误行全部来自既有路径：reviewer 返回 EOF、`completion_audit` 载荷解析）。
