# RuoJi6/ARTEX 吸收计划（函数/包级移植）

> 状态：**草稿，待批准**（第一阶段只读侦察完成；本文件是唯一新增产物，未改动任何业务代码）
> 来源：`https://github.com/RuoJi6/ARTEX`，固定 `c556195791832f207986059bbac46abf7737696e`
> 纪律：新文件整体移植；共享文件只加函数/类型/hook；schema 只追加；危险能力默认关闭；每批可独立编译、测试、回滚

## 0.0 决策记录（2026-12-12，用户已拍板）

| 决策项 | 结论 |
| --- | --- |
| 范围 | **不做 P7、P20、P22、P23、P24**；其余（P1–P6、P8–P19、P21、P25、P26）全部做 |
| 容器部署 | **不批准 Skip**：保留容器部署能力 → 沙箱 + 透明网关（P26）纳入范围，批次 **B7** |
| 默认值 | 按 §6 建议：UA 随机 on、Worker 热更新 on、AI 自动归并 off、无成果止损 off、MCP off、清理需显式 scope；**每项前端提供开关** |
| 英文界面 | 不做（P22 取消） |
| 批次 | 按推荐顺序重排为 B1–B7（原 B4 日历取消，原 B5→B4、B6→B5、B8→B6，新增 B7） |
| 测试库 | 已建 `ghoul_test`（bench 实例 `127.0.0.1:55432`，用户 `bench`），后续 DB 用例统一用它 |
| 落盘 | 每批直接写工作区等验收；**不 git commit** |

## 0. 侦察动作与证据边界

| 动作 | 结果 |
| --- | --- |
| clone | `.reference/ARTEX`（`.git` 18 MB，927 个跟踪文件，832 个提交） |
| 排除 | `.git/info/exclude` 已有 `.reference/` 与 `.cache/`，`git status --porcelain` = 0 行，工作区干净 |
| 历史对齐 | 在源仓库临时加本地 remote `ghoul` 后 fetch 本分支，`git merge-base c556195 codex/ghoul-toshell-integration` = `e6ec569` |
| 能力清单来源 | **README + CHANGELOG 为准**（用户指定优先范围），再按 tag/特性提交反查代码落点 |
| 缺失判定 | 符号级/文件级 grep 对照两侧（`BasicAuth`、`CalendarSchedule`、`NoResult`、`worker_count`、`mcp_server`、`annual_report`、`TUN/netstack` 等 28 个探针，结果见 `.reference/tmp/verify.txt`） |
| 基线编译 | `GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache go build ./agent/... ./cmd/... ./db/... ./server/... …` → **exit 0**（排除 `norma`/`toshell` 子模块与不可读的 `pgdata`） |
| 未验证项 | 逐函数语义差异、`norma` 本地副本与远端 `v0.4.3` 的内容差、前端页面级等价性 —— 标注为**推断/待复核**，不写入结论 |

## 1. 来源与基线

### 1.1 仓库事实（已核验）

| 项 | 值 |
| --- | --- |
| 源 commit | `c556195791832f207986059bbac46abf7737696e` |
| 提交日期 | 2026-12-09 14:18:36 +0800（作者 `ji ruo`，`fix(deploy): auto-backup and overwrite conflicting deploy scripts on git pull`） |
| 默认分支 | `main`（`refs/remotes/origin/HEAD -> origin/main`），远端另有 26 个分支，其中 13 个 `RuoJi6/*` 特性分支 |
| 许可 | AGPL-3.0，`LICENSE` 与本仓库 **逐字节相同**（md5 `eb1e647870add0502f8f010b19de32af`） |
| 版本 | tag `v0.3.15 … v0.3.39` 共 25 个（fork 点之后 24 个版本） |
| 上游关系 | 源 README 明示：Fork 自 `Autumn-27/ARTEX`，由 ChainReactors 维护，**保留原始提交历史** |
| 文档面 | `README.md`（53 KB）、`README_EN.md`（49 KB）、`CHANGELOG.md`（103 KB）；**无 `README-FORK`**；`docs/` 仅 2 个文件（`jev-integration-review.md`、`漏洞流量证据.md`）；`HTTP_USER_AGENT.md` 说明出站 UA 策略 |
| 本仓库 | 分支 `codex/ghoul-toshell-integration` @ `d3c811f`，484 个提交，1362 个跟踪文件，工作区干净 |

### 1.2 fork 点（不是重新导入）

`merge-base` = **`e6ec56999175509551a1e43a3ee3b053d0941bd9`（2026-10-07，"docs(changelog): 定版 0.3.15"）**。

- 两侧共享 457 个历史提交；本仓库 484 个提交中只有 **27 个**是自有提交（Ghoul/C2/共享空间等）。
- 因此**可以按提交切分特性**（与上一轮 `sharenjun/ARTEX-main` 那种 `git merge-base` 为空、只能按内容基线判定的情况不同）。
- 结论：本仓库内容基线 = ARTEX v0.3.15；本次要吸收的是 **v0.3.16–v0.3.39** 的增量。

### 1.3 增量规模（`git diff e6ec569 c556195`）

| 维度 | 数据 |
| --- | --- |
| 提交 | 375（其中 276 个非合并、99 个合并） |
| 文件 | 561（327 新增 / 234 修改），**+119207 / −8636** 行 |
| 仅源有 | 309 个文件；仅本仓库有 744 个（`norma` 214、`server` 84、`skills` 82、`agent` 51、`db` 45…） |
| 大块新增包 | `internal/{sandbox,toolguard,dockerproxy,httpidentity,webfetch}`、`cmd/artex-gateway`、`intercept/jev`、`traffic` 透明代理栈、`server/mcp_server*`、日历任务、年度总结 |

按版本（用于批次切分，均为「上一版 → 本版」）：v0.3.16 47 文件 +5471；v0.3.17 22 文件 +2515；v0.3.18 24 文件 +1236；**v0.3.18→v0.3.28 355 文件 +48759**（含 Repeater、Egress、拓扑、截图、Jev、代理池）；v0.3.29 40 文件 +2913；v0.3.30 48 文件 +5057；v0.3.31 55 文件 +6100；v0.3.32 108 文件 +5788；**v0.3.33 144 文件 +33377**（容器沙箱+透明网关）；v0.3.34–39 共 141 文件 +11737（部署链、年度总结、分页、临时目录）。

### 1.4 依赖与工具链差异

| 项 | 本仓库 | 源 |
| --- | --- | --- |
| Go 指令 | `go 1.26.3`（本机 1.26.4） | `go 1.26.10` |
| `go-mitmproxy` | v1.9.2 | **v1.9.5**（SOCKS5 上游握手 nil panic 修复，0.3.30） |
| `golang.org/x/{crypto,net,text}` | 0.55 / 0.58 / 0.41 | 0.58 / 0.61 / 0.43（+ 直接依赖 `sys` 0.49） |
| 新增依赖 | — | `gvisor.dev/gvisor`、`mvdan.cc/sh/v3`（透明网关 + shell 静态分析） |
| `norma` | 本地 `replace ./norma`（214 文件） | 模块 `v0.4.3`（无 replace） |
| 测试布局 | 包内 `*_test.go` + `internal/testdb` 守卫 | 同为包内测试（本仓库可直接 `go test`） |
| 前端 | Next.js 静态导出，`web/src` 255 文件 | 同栈，313 文件 |

> 本机 `GOMODCACHE`/`GOCACHE` 默认指向只读路径，**必须**用仓库内 `.cache/gomodcache`、`.cache/gocache`，否则 `go build` 报 `read-only file system`。

### 1.5 已有吸收造成的重叠（关键，决定 Replace 而非 Port）

本仓库前几轮已吸收 `sharenjun/ARTEX-main@cf084b8`、`artex-ymh`、`Pojun`、`artex-ld` 等，README「参考项目与来源声明」也已把 `RuoJi6/ARTEX` 列为 **Basic Auth / 日历任务 / 代理池 / Egress Probe / Finding 归并** 参考。实测重叠：

| 能力 | 本仓库现状 | 源现状 | 判定 |
| --- | --- | --- | --- |
| Finding 归并 | `db/finding_cases.go` 1080 行 + `server/finding_cases_api.go` 378 行 | `db/finding_cases.go` 1018 行 + 拆分文件 | 已有，仅合并判断层增量 |
| Repeater | `server/repeater.go` 367 行 | 567 行（原始 request-target 修复等） | **Replace** 增量 |
| Egress Probe | `server/egress_probe.go` 126 行 | 568 行 | **Replace**（源加固更多） |
| 审批旁路问答 | `server/side_questions.go` 586 行 | 1002 行 | **Replace** 增量 |
| 截图/证据 | 已有 `finding_evidence_api.go`、C2 截图 | 结构化复现截图 | 已有，核对字段 |
| Worker 多模型池 | `server/worker_pool.go` 198 行 | `engine_workers.go` 等 | 已有池，缺**热更新并发** |
| 代理池 / 拓扑 / 流量 ID | 均有（探针 3–11 文件） | 同 | 核对增量 |

## 2. 能力清单

### 2.1 特性提交 → 文件 → 能力（抽样，用于批次落点）

| 提交 | 能力 | 关键文件（源） | 本仓库 |
| --- | --- | --- | --- |
| `04c8c54` | HTTP Basic Auth | `server/basic_auth.go`(252)、`auth.go`、`server.go` | 有（221 行，缺 #244 放行） |
| `24d4726` | 重复上报归并 | `db/finding_cases.go`、`agent/finding_cases.go`、29 文件 | 有 |
| `3254c90` | 日历式计划任务 | `server/{calendar_schedule,schedules,schedule_tools}.go`、`db/schedules.go`(535) | **无** |
| `9b0d1bd` | 审批脚本快照+旁路问答 | `intercept/{scripts,static_sed,review_context}.go`、`sidequestion/` | 部分（待逐文件 diff） |
| `997d2d9` | 无成果止损 | `db/task_no_result.go`(97)、`agent/cancelcause.go`、设置 | **无** |
| `62ed7db` | 任务只读文件浏览 | `server/{task_files,file_content,workspace}.go` | **无** |
| `8cf118e` | MCP 服务端 | `server/mcp_server{,_tools}.go`(2071)、`db/api_tokens.go` | **无**（只有 MCP 客户端） |
| `c6f7c29` | 一键备份与迁移 | `server/system_backup.go`、`db/backup.go`(1217)、`cmd/artex/main.go` | **无** |
| `bdd2da9` | 原生 Gemini | `agent/gemini.go`(1190)、`provider.go` | **无** |
| `e196a06` | 漏洞一键清理 | `db/findings.go`、`server/server.go`、前端 | **无** |
| `7d9c569` | Worker 并发热更新 | `server/engine_workers.go`、`db/tasks.go` | 部分（有池，无 `worker_count`） |
| `257b158` | AI 自动归并 | `agent/finding_cases.go`、`db/finding_case_reviews.go` | 有 suggest 版 |
| `835e289` | 漏洞备注与编辑 | `db/findings.go`、`server/dto.go`、`report/findings.go` | **无** |
| `f7bf75f` | 任务原地恢复 | `server/task_control.go`、`agent/{tools,mainagent,promptcatalog}.go` | **无** |
| `ea4377e` | 工具/容器资源上限 | `internal/toolguard/*`(1882) | **无** |
| `e1b42d6` | 任务临时目录隔离 | `internal/toolguard/env.go`、`agent/{runinfo,sandbox_tools}.go` | **无** |
| `d7fed02` | 列表服务端分页 | `server/assets.go`、`db/{conversation,companies,schedules}.go` | **无**（仅同步页分页） |
| `ea49ba0` | 审批轻量轮询 | `db/intercept.go`、`server/intercept.go` | **无** |
| `9c43e69` | 容器沙箱 | `internal/sandbox/*`、`Dockerfile.sandbox`、44 文件 | **无** |
| `03f9b7e` | 年度总结 | `server/annual_report.go`、`db/annual_report.go`(823)、`traffic/annual_count.go` | **无** |
| `9ccaa81` | 英文界面 | `web/src/i18n/*`（31 文件） | **无** |

### 2.2 移植清单（已核验本仓库缺失；方式 Port=整体移植，Replace=合并语义）

| # | 能力 | 源落点 | 目标落点 | 方式 | 批次 | 默认开关 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| P1 | 统一出站 HTTP 身份（20 条浏览器 UA，重定向/重试复用，env 与显式头可覆盖） | `internal/httpidentity/useragent.go`(67)、`traffic/useragent_test.go`、`agent/webfetch.go`、`internal/webfetch/webfetch.go` | 同路径新包 + `traffic`/`agent` hook | Port | B1 | `GHOUL_HTTP_IDENTITY=on`（兼容 `ARTEX_HTTP_IDENTITY`） | 同一请求重定向 UA 一致；显式头优先；`--version` 不泄露标识 |
| P2 | 工具/容器资源保护（#194）：内存、CPU、PID、超时，cgroup v2 优先/进程树采样回退 | `internal/toolguard/*.go` 19 文件 1882 行 | `internal/toolguard/` + bash/后台/自定义脚本/`python` hook | Port | B1 | `GHOUL_TOOL_GUARD=on`、`GHOUL_TOOL_MEM_MB=2048`、`GHOUL_TOOL_TIMEOUT=120s`；off=现状 | 超限被杀且错误可读；非 Linux 编译；`/api/system/metrics` 暴露限制 |
| P3 | `go-mitmproxy` v1.9.5（SOCKS5 上游握手 nil panic → 502） | `go.mod`/`go.sum` | `go.mod` 依赖升级 | Replace(依赖) | B1 | 无 | 上游 SOCKS5 失败返回 502 且触发回调，不 panic |
| P4 | Basic Auth 增量（#244：`/api/internal/*` 先清洗路径再放行；健康检查 401 视为就绪） | `server/basic_auth.go` 的 `isBasicAuthExemptInternalPath` | 同文件函数级追加（健康检查部分随 B8 部署链） | Replace | B1 | 沿用现有开关 | `/api/internal/../tasks` 仍被拦；`/api/internal/policy` 放行 |
| P5 | 拦截规则匹配解码后的嵌套字符串（换行/制表符/转义引号漏拦） | `intercept/intercept.go`、`server` 规则匹配 | 同文件函数级 | Replace | B1 | 无 | 新增用例：`echo "a\nb"` 形态危险命令被拦；非 JSON 输入行为不变 |
| P6 | 任务归档跳过 unix socket 等非普通文件（#199） | `db/task_archive*.go` | 同文件函数级 | Replace | B1 | 无 | 含 socket 的目录可打包，路径入日志，不中断 |
| P7 | OpenCode Go 配额耗尽识别（#184） | `agent/provider.go` 配额判定 | 同文件函数级 | Replace | B1 | 无 | `GoUsageLimitError`/`usage limit reached` 触发换号 |
| P8 | 任务 Worker 并发热更新（#171）：`worker_count` 0=跟随全局/1–50，增容立即补、缩容等当前意图 | `server/{engine_workers,task_metadata}.go`、`db/tasks.go`、前端 | `server/engine_workers.go` 新文件 + `db` 1 列 + 路由 | Port | B2 | `GHOUL_WORKER_MAX=50`；默认 0=跟随全局 | `worker_actual_count`/`worker_target_count` 自洽；重启恢复 |
| P9 | 任务原地恢复/追加目标意图（#196）：`resume_task`、`set_task_goals`、`add_task_intent`、`POST /api/tasks/{id}/resume`、MCP 同名工具 | `server/task_control.go`、`server/orchestration.go`、`agent/{tools,mainagent,promptcatalog}.go` | 同名新文件 + `agent/tools.go` 注册 + 路由 | Port | B2 | 无（显式调用） | 终态/暂停任务复活后保留图谱、漏洞、资产；重复调用幂等 |
| P10 | 无成果止损（0.3.29）：按时长/独立漏洞数/最低等级检查，未达标收尾 | `db/task_no_result.go`(97)、`server/engine_no_result*`、设置 | 同名新文件 + `server/engine.go` hook | Port | B2 | **`GHOUL_NO_RESULT_STOP=off`**（默认关，关闭=现状） | 暂停/排队/计划窗口外不计时；复活血重新计时；与漏洞写入串行 |
| P11 | 任务只读文件浏览（0.3.29）：目录导航、最近文件、文本/图片预览、单文件与目录 ZIP | `server/{task_files,file_content,workspace}.go`、前端 `files-tab.tsx` | 同名新文件 + 路由 + 前端页签 | Port | B2 | 只读；路径限定任务根 | 越界与符号链接逃逸拒绝；ZIP 下载可用 |
| P12 | 列表服务端分页（#237）：tasks/conversations/schedules/companies | `server/assets.go` 等 + `db/*` + 前端 | 在既有 handler 上加参数分支 | Replace | B2 | 无参数=旧行为（首页且非空） | 旧调用结构不变；分页/搜索/排序与作用域指标一致 |
| P13 | 任务级临时目录隔离（#239）：`TMPDIR/TEMP/TMP/GHOUL_TMPDIR`、文件工具限制在会话根 | `internal/toolguard/env.go`、`agent/{runinfo,sandbox_tools}.go` | `internal/toolguard` + `agent` hook | Replace | B2 | `GHOUL_TASK_TMP=on`；off=现状 | 任务 A 读不到任务 B 的临时文件；symlink 逃逸拦截 |
| P14 | 漏洞备注与编辑（#198）：PATCH 扩展标题/分类/等级/状态/摘要/证据/报告/备注 | `db/findings.go`、`server/dto.go`、`report/findings.go` | 同文件函数级 + 1 列 | Port | B3 | 无 | 全字段更新生效；备注进检索/归档/导出 |
| P15 | 漏洞一键清理（#157）：按全部/筛选/勾选原子删除 | `db/findings.go`、`server/server.go` `DELETE /api/exploration/findings` | 同名函数 + 路由 | Port | B3 | **危险写**：需显式 scope + 前端二次确认 | 关联节点/复测/归并一并删除；命中归档任务 409 |
| P16 | AI 自动归并（#189）：取消人工勾选待确认，结论收敛 `merged`/`independent` | `agent/finding_cases.go`、`db/finding_case_reviews.go`、`server/finding_case_reviews.go` | 在既有归并链路上合并判断层 | Replace | B3 | **`GHOUL_FINDING_AUTO_MERGE=off`**（关闭=现有 suggest 人工确认） | 无 `finding_ids` 也可排队；批量按筛选分批 |
| P17 | 审批脚本只读快照（路径/大小/SHA-256/源码；不完整强制人工）+ 旁路问答 | `intercept/{scripts,static_sed,review_context}.go`、`sidequestion/`、`server/side_questions.go` | 同文件函数级 + 新文件 | Replace | B3 | 模型判定默认 | 旁路不能执行工具或改审批状态；快照不完整转人工 |
| P18 | 审批列表轻量轮询（#186）：`GET /api/intercept/pending/summary` + 部分覆盖索引 | `server/intercept.go`、`db/intercept.go`、schema 索引 | 同名新文件 + 路由 + 索引 | Port | B3 | 无 | 大表不再全表 `COUNT(*)`；隐藏页签暂停轮询 |
| P19 | 外部 MCP 服务端（0.3.30）：`/mcp` Streamable HTTP，令牌 scope/企业/限额/有效期/吊销、来源白名单、审计 | `server/mcp_server{,_tools,_access}.go`(2071)、`db/api_tokens.go`、前端设置 | 同名新文件 + 路由 + 2 表 | Port | B4 | **默认 off**（关闭时 `/mcp` 404）；不走 Basic Auth | `read`/`task:create`/`task:control` 工具可见性正确；审计含失败；`Origin` 跨源 403 |
| P20 | 原生 Google Gemini 协议（#170） | `agent/gemini.go`(1190)、`agent/provider.go`、`server` 模型列表 | 同路径新文件 + provider 分发 | **不做（用户决策）** | B5 | 仅配置 `protocol=gemini` 时启用 | 流式/非流式；Base URL 归一化；模型列表拉取 |
| P21 | 一键备份与迁移（#160） | `server/system_backup.go`、`db/backup.go`(1217)、`cmd/*/main.go` 启动钩子 | 同名新文件 + 启动序列 hook | Port | B5 | 导出开；**恢复需 `GHOUL_RESTORE=on` + 显式确认** | 校验后重启替换；DB 事务失败保留原数据；`.restore-failed` |
| P22 | 英文界面（0.3.28） | `web/src/i18n/*`（31 文件、140 处引用） | `web/src/i18n/` + 页面接入 | **不做（用户决策）** | B7 | `GHOUL_UI_LANG=zh` 默认 | 中英切换覆盖任务/审批/设置/通知/计划；状态与错误码翻译 |
| P23 | 年度总结（0.3.36）：纯计数、8 屏、PNG/Markdown 导出、已阅持久化 | `server/annual_report.go`、`db/annual_report.go`(823)、`traffic/annual_count.go`、前端 8 屏 | 同名新文件 + 路由 | **不做（用户决策）** | B7 | 有数据自动弹一次；**不含域名/IP/企业/任务/漏洞标题** | 统计口径与流量索引一致；空数据静默 |
| P24 | 日历式计划任务（0.3.17/0.3.33）：月/周/日/年视图、服务端时钟、`@schedule`/`@task` 引用 | `server/{schedules,calendar_schedule,schedule_tools}.go`(1643)、`db/schedules.go`(535)、前端 `components/calendar` | 同名新文件 + 路由 + 1 表 | **不做（用户决策）** | B4 | 无（创建才生效）；与既有 `server/scheduler.go`（触发器）共存 | CRUD/启停/立即运行/日期范围/批量操作；窗口语义与暂停来源正确 |
| P25 | 部署脚本链（0.3.35–0.3.39）：摘要跳过拉取、健康检查 401、脚本自更新、`--tag` 固定、防火墙脚本 | `scripts/deploy-lib.sh`、`update.sh`、`install.sh`、`start.sh`、`docker-compose.yml`、`Dockerfile.gateway` | 同名文件函数级/段落级 | Replace | B6 | 依赖本仓库部署形态 | 见批次 B8 |

### 2.3 已有等价实现（不重复移植，只核验增量）

| 能力 | 本仓库证据 | 处理 |
| --- | --- | --- |
| Finding 归并与统一报告 | `db/finding_cases.go` 1080 行、`server/finding_cases_api.go` 378 行、`agent/finding_cases.go` | Skip 主体；只做 P16 判断层 |
| Repeater 工作区 | `server/repeater.go` 367 行 | 合并 `#163` 原始 request-target 与编辑器增量 |
| Egress Probe | `server/egress_probe.go` 126 行 | 合并源 568 行的加固（SSRF/超时/持久化） |
| 审批旁路问答 | `server/side_questions.go` 586 行 | 合并 1002 行版本的摘要重试与失败细分 |
| 截图/证据 | `finding_evidence_api.go`、C2 截图链路 | 核对结构化复现截图字段 |
| Worker 多模型池 | `server/worker_pool.go` 198 行 | 只补 P8 热更新 |
| 流量 ID / 拓扑 / 代理池 | 均已有实现 | 仅核验，不移植 |

### 2.4 建议 Skip（**需你批准**，「明确排除：无」与工作量存在冲突）

| 项 | 体量 | 理由 |
| --- | --- | --- |
| 容器沙箱 + 透明代理网关（`internal/sandbox`、`internal/dockerproxy`、`cmd/artex-gateway`、`traffic` 透明栈、`server/sandbox_*`、三镜像 compose） | Go ≈ 12501 行 + 前端 ≈ 5K + 部署脚本 | 与本仓库「原生部署 + toshell sidecar + 本机 Go 运行时」拓扑冲突；引入 TUN/gVisor、docker-socket-proxy 令牌、防火墙脚本会改变现有部署与权限模型，且无法在本机隔离环境完整验收 |
| Vercel 在线 Demo（`web/vercel.json`、demo 工作流） | 小 | 与发布体系无关 |
| GitHub Actions / Release 工作流、`README_EN.md`、截图 | 小 | 仓库治理与文档，非能力 |
| `artex` 二进制改名与 `cmd/artex` | 小 | 本仓库为 `cmd/ghoul` |

## 3. 冲突纪律

1. **新文件整体移植**，保留原逻辑与注释；文件头 `Ported from RuoJi6/ARTEX@c556195 <path>`（沿用本仓库既有出处写法）。
2. **共享文件只加函数/类型/hook**，不覆盖本仓库实现；禁止三方合并与整文件替换。必须替换同名函数时（P4/P5/P6/P7/P12/P16/P17/P24/P25），逐函数列出并在批次说明中标注 `// legacy:` 保留旧实现以便回退。
3. **schema 只追加**：`CREATE TABLE IF NOT EXISTS` / `ALTER TABLE … ADD COLUMN IF NOT EXISTS` / `CREATE INDEX IF NOT EXISTS`；不删列、不改类型、不改既有约束；语义冲突以本仓库为准并写入偏差表。
4. **配置前缀**：新变量一律 `GHOUL_*`，读取用 `internal/envcompat.Get("GHOUL_X","ARTEX_X")` 兼容旧前缀（仓库既有模式）。
5. **危险能力默认关闭**：止损（P10）、自动归并（P16）、一键清理（P15）、备份恢复（P21）、MCP 服务端（P19）默认关闭或需显式确认；关闭态必须与当前版本行为一致。
6. **许可**：双侧同为 AGPL-3.0，根 `LICENSE` 不动；出处写入文件头与 `docs/README.md` 索引，不删除任何原作者版权头。
7. **每批**：更新本台账勾选 → `CHANGELOG.md` `[Unreleased]` 一条 → 记录「改了什么/证据/偏差」。

### 3.1 共享热点文件与 hook 点（本仓库实测）

| 热点文件 | 行数 | 改动方式 | 锚点 |
| --- | --- | --- | --- |
| `server/server.go` | 4266 | 只在相关路由组尾部追加 `mux.HandleFunc` | 任务组 783–784、企业 895、发现 903–909 |
| `db/schema.sql` | 2288 | 只在文件尾追加 DDL | 尾部 |
| `agent/tools.go` | 2151 | 只加工具注册与校验分支 | 工具表尾部 |
| `server/engine.go` | 1564 | 只加方法 + worker 循环 hook | worker 领取/意图完成处 |
| `agent/mainagent.go` / `promptcatalog.go` | 204 / — | 只加工具说明 | 工具清单尾部 |
| `server/worker_pool.go` | 198 | 加并发目标字段与方法 | 池结构体 |
| `server/basic_auth.go` | 221 | 函数级追加 | `wrap` 路径判定处 |
| `intercept/intercept.go` | — | 函数级替换匹配函数 | `preToolUse` |
| `web/src/app/(main)/layout.tsx`、`navigation/sidebar/sidebar-items.ts` | 86 / — | 只加导航项 | 侧栏列表 |
| `CHANGELOG.md` | — | 每批一条 | `[Unreleased]` |

## 4. 批次计划（每批独立可编译、可测试、可回滚）

| 批次 | 内容 | 源体量 | 关键风险 | 回滚 |
| --- | --- | --- | --- | --- |
| **B1** 运行时基座 | P1–P6：UA 身份、toolguard、mitmproxy 升级、Basic Auth 增量、拦截解码匹配、归档跳过 | ≈3.2K 行 + 依赖 | toolguard 影响所有命令执行路径；UA 改变出站指纹 | 删除新包 + 还原 `go.mod` + 保留旧函数 |
| **B2** 任务控制面 | P8–P13：并发热更新、恢复任务、止损、文件浏览、分页、临时目录 | ≈4K 行 | 分页改动 4 个列表 handler；临时目录改变文件工具边界 | 每项独立提交，schema 追加表可共存 |
| **B3** 发现与审批 | P14–P18：备注编辑、一键清理、自动归并、脚本快照、审批轮询 | ≈5K 行 | 清理与归并涉及删除语义；自动归并改默认行为 | 开关关闭即回旧行为；删除接口保留但需显式 scope |
| **B4** LLM 与 MCP | P19：MCP 服务端（P20 Gemini 不做） | ≈2.1K 行 | `/mcp` 暴露面；令牌与来源白名单 | 默认 404，开关关闭即回旧行为 |
| **B5** 备份迁移 | P21 | ≈1.3K 行 | 恢复会覆盖全部数据 | 默认关闭；失败保留原数据 |
| **B6** 部署链 | P25 | ≈3K 行脚本 | 影响升级路径 | 保留旧脚本副本 |
| **B7** 容器沙箱 + 透明网关 | P26：`internal/sandbox`、`internal/dockerproxy`、`cmd/artex-gateway`、`traffic` 透明栈、sandbox 路由与前端（P22/P23/P24 不做） | Go ≈12.5K + 前端 ≈5K | 需 Docker/NET_ADMIN/TUN；与原生部署共存 | 保留原生模式为默认；容器模式开关关闭 |

### 4.1 批次进度

| 批次 | 状态 | 落地内容 | 验收证据 |
| --- | --- | --- | --- |
| B1 运行时基座 | ✅ 完成（待用户验收） | P1 `internal/httpidentity`+`internal/webfetch`+`agent/webfetch.go`（4 处会话入口改走 `newAgentSession`）+ 重放/探针/自定义 HTTP 补 UA；P2 `internal/toolguard`（14 文件，含 cgroup/RSS/后台 helper）+ `agent/toolguard.go` + `server/customtool.go` 命令/脚本改走 guard + `cmd/ghoul` helper 与启动日志；P3 mitmproxy 1.9.5；P4 `isBasicAuthExemptInternalPath`；P5 拦截解码匹配（`inputStrings`）；P6 归档非普通文件跳过（`unsupportedArchiveEntryKind`）；设置项 `http_identity_enabled`/`tool_guard_enabled`（默认开）+ 设置页开关 | `go build` 全包通过；`go vet ./agent ./server ./internal/toolguard ./internal/webfetch ./internal/httpidentity ./intercept ./cmd/ghoul` 通过；`go test ./internal/... ./intercept` 全绿；`go test ./agent` 失败 4 例（`TestWrapupSelfCheckWorker`、`TestWrapupSelfCheckTaskTimeoutVariant`、`TestGraphOverviewExpandsAssociatedCompanyScope`、`TestReportFindingAtomicContract`），已在 HEAD `d3c811f` 干净 worktree 逐一复现，均属既有问题；冒烟：`--ghoul-internal-background-tool` 输出 `guarded-helper-ok` 退出 0、UA 默认随机/`GHOUL_HTTP_USER_AGENT` 生效/`GHOUL_HTTP_IDENTITY=off` 不发 UA 头；`go test ./server`（隔离库 `ghoul_test`）通过；`web: tsc --noEmit` 通过 |

| B2 任务运行面 | ✅ 完成（待用户验收） | P13 任务级临时目录隔离：`internal/sandbox/path.go`（`ResolveConfined`/`CheckPathWithinRoot`/`CopyRegularFileSafe`/`HostToContainerPath`）+ `agent/sandbox_tools.go` 整文件 + `agent/tmpdir.go`（`GHOUL_TASK_TMP` 默认开，`<taskroot>/.tmp`，`isolateRunTools` 在 chat/mainagent/planner/worker 全入口接线，`RunInfo.WorkDir/TmpDir`、`BashEnv` 同步）；P8 worker 热更新：`tasks.worker_count`（schema 追加 `ADD COLUMN IF NOT EXISTS`）+ `Task.WorkerCount`/`TaskPatch.WorkerCount`（上限 50）+ `server/engine_workers.go`（workerSet 槽位、`ReconcileWorkers` 退役多余槽位、`finishWorkerSlot`、`ReconcileDefaultWorkers`、`WorkerCounts`）+ `PATCH /api/tasks/{id}` 校验 + 前端任务详情 `TaskWorkerControl` 弹层 + 列表/详情 `worker_target_count`/`worker_actual_count`；P10 无成果止损：schema 8 列（累计运行秒、运行段起点、阈值/最少达标数/等级、基线、检查时刻、停止原因）+ `db/task_no_result.go`（`NormalizeNoResultOptions`/`CountQualifyingFindings`/`CheckNoResultCheckpoint`）+ 运行段折叠（`SetPausedRuntime`/`StartTaskRunSegment`/`FinalizeTaskRunSegment`/`Enqueue`/`SetStatus`）+ `server/task_runtime.go` + 合并后的 deadline 协调器（`needsNoResultCoordinator`、`checkNoResultCheckpoint`、`settleTask`）+ 创建任务 API/编排 `spawn_task` 参数 + 前端创建页「无成果止损（累计运行分钟）」与状态徽标「无成果止损」；P11 只读任务文件浏览器：`server/task_files.go`（os.Root 限制、软链接/穿越拒绝、目录/最近文件列表、文本/图片预览、单文件下载、目录 ZIP）+ `server/file_content.go` + 6 条只读路由 + 前端「文件」页签；P12 列表分页：`server/list_page.go`（`parseListPageParams`，`page/limit/offset/size` 参数驱动）+ 任务列表筛选/排序/分页信封（`total`/`all_total`/`page`/`page_size`/`has_more`/`status_counts`）+ 会话与公司列表分页（`db.ListConversationsPage`）；P9 原地继续/重开：`server/task_control.go` `resumeOrReopenTask` + `POST /api/tasks/{id}/resume` + 编排工具 `resume_task`/`set_task_goals`/`add_task_intent`（`agent.ToolSet.SetGoalsTool/AddIntentTool` 导出）+ 一次性绑定与提示词迁移 + 前端终态任务「重新打开任务」 | `go build ./agent ./server ./db ./intercept ./cmd/ghoul ./internal/...` 退出 0；`go vet` 同集合退出 0；`go test ./internal/... ./intercept` 全绿（toolguard 3.85s、sandbox、httpidentity、webfetch）；`go test ./db` 在**全新隔离库** `ghoul_test_b2f2` 全绿（97.6s，含 P10 `TestNoResult*`、P8 `TestUpdateTaskWorkerCount`）；`go test ./server` 在 `ghoul_test_b2` 通过（241.9s，含 `TestTaskFiles*`、`TestParseListPageParams`、`TestListEndpointsPaginationAndLegacyCompat`、`TestConversationsPaginationAndLegacyCompat`、`TestCompaniesPaginationAndLegacyArray`、`TestResumeTaskEndpoint`、`TestNoResultRemaining`、`TestFinalizeTaskRunSeconds`、`TestResolveWorkerCount`）；`web: tsc --noEmit` 退出 0 |

| B3 发现与审批 | ✅ 完成（1 项按等价实现收口，见偏差） | P14 漏洞备注与编辑：`findings.remark`（schema 追加 `ADD COLUMN IF NOT EXISTS`）+ `db/findings.go`（`SetFindingSummary`/`SetFindingEvidence`/`SetFindingReport`/`SetFindingRemark`，备注 2000 字符上限 + 去空白）+ `server/dto.go`/`patchFinding` 扩展（摘要/证据/报告/备注指针字段，全空返回 400）+ 前端表格行内编辑四个文本域与报告懒加载回填；P15 一键清理：`db.DeleteFindings`（id 集合或筛选，证据事务内 `LockTaskEvidenceTx` 串行、`DELETE ... RETURNING node_id` 连带删探索节点）+ `DELETE /api/exploration/findings`（`scope=selected/all/filtered` 必填，非法 scope 400，命中归档/软删任务整批 409）+ 前端「清理」弹窗（范围单选 + 不可恢复勾选确认，默认不选「全部」）+ `FindingFilter.From/To`（RFC3339 时间边界）；P16 等价实现收口：本仓既有 `finding_auto_merge_enabled`（默认关，AI 直接给出 merged/independent 结论）+ `POST /api/exploration/finding-cases/agent-jobs`（历史整理入口，AI 决断不落人工建议），未重复移植源侧 `finding_case_review_runs`；P17 审批脚本只读快照：`intercept/{scripts,static_sed,shell_constants,shell_static,python_modules,python_shell_environment}.go` 整文件 + `ReviewInput` v5（`script_files`/`script_capture_status`）+ `applyIncompleteScriptPolicy`（快照不完整时 allow→ask）+ `mvdan.cc/sh/v3 v3.10.0` 直接依赖；P18 审批轻量轮询：`db/intercept_summary.go`（`CountPendingIntercepts`/`TaskPendingInterceptSummary`）+ `GET /api/intercept/pending/summary?task_id=` + 两个部分/复合索引 + 前端侧栏徽标与任务详情改轮询 summary 且页签隐藏时暂停 | `go build ./agent ./server ./db ./intercept ./cmd/ghoul ./internal/...` 退出 0；`go vet` 同集合退出 0；`go test ./db` 在**全新隔离库** `ghoul_test_b3db` 全绿（111.5s，含 `TestFindingEditableFields`、`TestDeleteFindings*`、`TestInterceptPendingSummary`）；`go test ./server` 在**全新隔离库** `ghoul_test_b3` 全绿（124.5s，含 `TestFindingTrafficAPIAndExport`、`TestTaskDocxEmbedsCaseMemberScreenshots`、`TestReviewCompletionSendsCurrentCallWithoutHistory`、`TestListEndpointsPaginationAndLegacyCompat`）；`go test ./internal/... ./intercept` 全绿（intercept 含 `TestCommandGeneratedScriptSnapshots`、`TestIncompleteScriptPolicy` 等快照用例）；`web: tsc --noEmit` 退出 0 |

**B2 已知偏差（如实记录）**：

1. **分页触发方式**：源侧无条件按默认 50 条分页；本仓前端（任务/会话/公司列表）没有分页 UI，若照搬会在不传参时静默截断，故改为**参数驱动**——不带 `page/limit/offset/size` 时返回全量（与移植前逐字节一致），带参数才返回 `page/page_size/has_more` 信封。这是为「关闭态与当前版本一致」做的显式偏离。
2. **日程（schedules）分页未移植**：本仓没有任务日程功能（无 `/api/schedules` 路由、无 `db.task_schedules`），P12 的该子项无落点；只落了任务/会话/公司三项。
3. **`GHOUL_TASK_TMP` 开关是本仓新增**：源侧任务临时目录恒开；这里加了总开关（默认开）便于回退，关闭时 `isolateRunTools` 返回原工具集与环境，行为等同移植前。
4. **P10 停止原因仅对 timeout 徽标生效**：`无成果止损` 徽标只在 `status=timeout && stop_reason=no_result` 时替换显示；`done/failed` 保留原徽标（避免改变既有语义）。
5. **P9 工具名采用源侧跨任务命名**（`resume_task`/`set_task_goals`/`add_task_intent`），任务内既有 `set_goals`/`add_intent` 原样保留；两者共用同一回调（`ToolSet.SetResumeTask`），不会出现两套复活逻辑。
6. **重建提示词迁移**：`reseedReopenPrompt` 仅在当前提示词不含 `resume_task` 时重刷为代码默认，已手工改过提示词且提及 resume 的库不会被覆盖。

| B4 LLM 与 MCP | ✅ 完成（待用户验收） | P19 外部 MCP 服务端：`db/api_tokens.go` 整文件（`APIToken`/`HashAPIToken`/`NewAPITokenPlaintext`/`CreateAPIToken`/`ListAPITokens`/`APITokenByHash`/`TouchAPIToken`/`RevokeAPIToken`/`DeleteAPIToken`/`RecordAPITokenTask`/`APITokenTaskUsage`/`InsertMCPAudit`/`ListMCPAudit`，明文只返回一次、只存 SHA-256，审计保留 2 万条）+ schema 追加 `api_tokens`/`api_token_tasks`/`mcp_audit_log` 三表与索引 + `server/mcp_server.go`（无状态 Streamable HTTP `/mcp`：initialize/ping/tools/list/tools/call，协议版本协商，`Origin` 同源校验，Bearer 令牌鉴权，批量请求拒绝，审计含失败，默认关 → 404）+ `server/mcp_server_access.go`（IP/CIDR 来源白名单 + 可信代理下读 `X-Forwarded-For`，最多 200 条）+ `server/mcp_server_tools.go`（只读/建任务/控制三类工具白名单，按令牌 scope 过滤可见性，企业范围与并发/每小时限额）+ 管理面 7 条路由（设置/令牌签发吊销删除/审计）+ 前端「系统 → 设置 → MCP 服务端」卡片（开关、端点复制、来源白名单、令牌签发与一次性明文、吊销/删除确认、审计列表） | `go build ./agent ./server ./db ./intercept ./cmd/ghoul ./internal/...` 退出 0；`go vet` 同集合退出 0；`go test ./db` 在**全新隔离库** `ghoul_test_b4db` 全绿（107.9s，含 `TestAPITokenLifecycle`）；`go test ./server` 在**全新隔离库** `ghoul_test_b4` 全绿（83.5s，含 `TestMCPServerDisabledByDefault`、`TestMCPServerAuthentication`、`TestMCPServerBypassesBasicAuthGate`、`TestMCPServerTransportRules`、`TestMCPServerSourceAllowlist`、`TestNormalizeMCPAccessConfig`、`TestMCPServerInitializeNegotiatesVersion`、`TestMCPServerToolsFollowTokenScopes`、`TestNormalizeAPITokenInput`、`TestMCPServerPostgresEndToEnd`）；`go test ./internal/... ./intercept` 全绿；`web: tsc --noEmit` 退出 0 |

| B5 备份迁移 | ✅ 完成（待用户验收） | P21 一键备份与恢复：`db/backup.go` 整文件（`BackupTable`/`RestoreTable`/`PathPrefixMove`、`CountActiveTasks`、`DumpTables`（REPEATABLE READ 只读快照逐表 COPY TO）、`CheckRestoreTables`（比对当前 schema，拒绝更新版本的备份）、`RestoreTables`（单事务：临时删外键 + 关用户触发器 + TRUNCATE + COPY FROM + 归档路径改写 + 强制暂停未完成任务 + 重建外键 + 重置序列）、`resetSequences`）+ schema 无需新增 + `server/system_backup.go` 整文件（`GET /api/system/backup/status`、`GET|HEAD /api/system/backup/export`（tar.zst：db/*.copy 分片 8MiB、files/ 数据目录、skills/、manifest.json；有运行中/排队任务时 409 `backup_active_tasks`）、`POST /api/system/backup/restore`（先解包到 `.restore-upload-*`、校验 manifest 与表结构、原子换入 `.restore-pending`，再请求重启）、`ApplyPendingRestore`（启动前替换，DB 事务失败整包移入 `.restore-failed` 且原数据不动）+ `traffic.SnapshotIndex`（`VACUUM INTO` 快照流量索引）+ `cmd/ghoul` 启动钩子（`NewManager` 之前执行）+ `server/product_errors.go`（机器可读错误码信封）+ `server/system_backup_gate.go`（**`GHOUL_RESTORE=on`（兼容 `ARTEX_RESTORE`）+ 请求带 `confirm=restore` 才受理**）+ 前端设置页「备份与迁移」卡片（下载备份、上传恢复前的勾选确认、上次恢复结果） | `go build ./agent ./server ./db ./intercept ./cmd/ghoul ./internal/... ./traffic` 退出 0；`go vet` 同集合退出 0；`go test ./db ./traffic` 在**全新隔离库** `ghoul_test_b5db` 全绿（db 110.8s、traffic 2.0s）；`go test ./server` 在**全新隔离库** `ghoul_test_b5` 全绿（98.4s，含 `TestBackupExportRestoreRoundTrip`（导出→分片 COPY→恢复→任务/设置/文件/序列/流量索引校验、失败批次不落地）、`TestBackupRestoreRejectsForeignPackage`、`TestBackupRestoreGate`）；`go test ./internal/... ./intercept` 全绿；`web: tsc --noEmit` 退出 0 |

| B6 部署脚本 | ✅ 完成（待用户验收，防火墙脚本并入 B7） | P25 部署脚本链增量：新增 `scripts/deploy-lib.sh`（**部分移植**，只搬本仓部署形态需要的函数）——`docker_target_platform`、`local_image_repo_digests`、`remote_image_digests`（buildx imagetools 优先、`docker manifest inspect -v` 回退、多平台挑本机清单）、`image_is_up_to_date`、`pull_image_if_changed`（**摘要未变跳过拉取**）、`wait_for_health`（**认 401 为健康**、`--noproxy '*'` 绕宿主机代理、容器 exited/dead 立即失败、`GHOUL_SKIP_HEALTH`）、`reexec_if_scripts_changed`（**脚本自更新**：git pull 后若 update.sh/install.sh/scripts/deploy-lib.sh 变化，用新版脚本按原参数重执行一次，`GHOUL_UPDATE_REEXEC=1` 防循环）；`update.sh` 增加 `--pull`（不本地构建、改拉远端镜像，摘要未变自动跳过）、`--force-pull`、`--skip-health`，`--no-build` 路径改为 `pull_image_if_changed`，重启后等健康检查，`sync_repo` 记录完整 commit 并触发脚本自更新（保留 `ORIG_ARGS` 原参数透传）；`install.sh` 启动后等健康检查；`--tag` 固定沿用既有 `GHOUL_TAG` → compose `${GHOUL_IMAGE}:${GHOUL_TAG}` 链路 | `bash -n` 全部脚本通过；`./update.sh --help` 正常（含新参数）；**健康检查实测**：本地桩站返回 401 → `wait_for_health` 通过并打印「已启用认证，HTTP 401」，返回 500 → 3s 超时判失败；**摘要跳过实测**：`mongo:7.0.28`/`mysql:8.0.37`/`redis:7.2.4` 本机摘要与远端一致 → 输出「镜像摘要未变，跳过拉取」，`alpine:3.20`（本机无此 tag）→ 保守判定需拉取；`remote_image_digests` 实测能取到 `manifest:sha256:…`（linux/amd64 与顶层清单）；**脚本自更新实测**：临时 git 仓库两次提交间修改 update.sh → 新脚本以 `--no-pull`、`GHOUL_UPDATE_REEXEC=1` 重执行一次；`go build`/`go vet` 同集合退出 0（本批未改 Go 代码，确认无回归） |

| B7 容器沙箱 + 透明网关（P26） | ✅ 已完成 | **A 库层与网关**：`internal/sandbox`（整包：`types.go`/`docker_client.go`/`manager.go`/`path.go`+测试；`Mode`/`Scope`/`Target`/`Config`、容器命名与标签、Docker API 客户端（unix socket / TCP + token）、工作区挂载与文件搬运、路径收敛、健康等待与生命周期）+ `internal/dockerproxy`（整包 1067：Docker API 只读子集代理）+ `cmd/ghoul-gateway`（整包：TUN/gVisor netstack 接管沙箱出站、iptables 重定向、事件批量上报）+ `traffic` 透明栈（新增 `transparent.go`/`netstack.go`/`gateway_protocol.go`/`proxy_router.go`/`origdst_*.go`/`netflow_store.go`/`sniff.go`/`attribution.go`/`egress_blacklist.go`/`ssrf_guard.go`/`ca_bundle.go` 及测试；`Traffic` 补网关状态字段、sink 补 `Requestheaders`/`Client|ServerConnected`/`Disconnected`/`RequestError`/`HTTPConnectError`、`Open` 接 SSRF+黑名单+来源归属、`exchanges` 幂等补 6 个归属列与索引、`net_flows`/`dns_queries` 建表、`Tools()` 支持 `protocol=tcp/tls/udp/dns` 与 `action=block`）。**B 服务端接线**：`server/sandbox_api.go`(669)、`server/sandbox_attachments.go`(205)、`server/conversation_sandbox.go`(128)、`server/egress_blacklist.go`(410)、`server/gateway_api.go`（策略下发/事件入库/内嵌网关，去除按容器路由部分）+ 22 条路由 + `initSandbox()` 启动装配 + `db.SetConversationSandbox`/schema `conversations.sandbox_scope|sandbox_owner_id` + agent 四个运行入口（chat/mainagent/planner/worker）的沙箱分支（`agent/sandbox_run.go`、`wrapSandboxFileTools`、容器内路径显示、代理 env、按来源归属的 web_fetch）+ 建任务/`spawn_task` 的附件迁移 + `internal/toolguard` 的容器执行/后台容器 helper 分支 + `ghoul docker-proxy` 子命令。**C 部署与前端**：`Dockerfile.sandbox`、`Dockerfile.gateway`、`docker-compose.sandbox.yml`（叠加式，默认不启用）、`scripts/ghoul-sandbox-firewall.sh`、网关/沙箱环境变量统一 `GHOUL_*`（`ARTEX_*` 回退）、设置页「容器沙箱」卡片（启用开关 + 镜像/内存/CPU/pids/shm/空闲停机 + 容器启停/重建/删除/清理） | `go build`（含 `./cmd/ghoul-gateway`、`./cmd/ghoul docker-proxy`）退出 0；`go vet ./agent ./server ./db ./traffic ./internal/... ./cmd/ghoul-gateway` 退出 0；`go test ./traffic` `ok 7.8s`（透明 TCP/UDP/DNS、netstack、SSRF、黑名单、来源归属与任务隔离、净流落库）；`go test ./internal/... ./intercept ./cmd/ghoul-gateway` 全绿；`go test ./db`（全新库 `ghoul_test_b7g`）`ok 99.7s`；`go test ./server`（全新库 `ghoul_test_b7h`）`ok 83.7s`；`go test ./agent` 仅剩 2 个在干净 HEAD 上同样失败的既有用例（`TestWrapupSelfCheckWorker`/`TestWrapupSelfCheckTaskTimeoutVariant`，已在临时 worktree 上复现）；`web: npx tsc --noEmit` 退出 0；`docker compose -f docker-compose.yml -f docker-compose.sandbox.yml config` 退出 0；`sh -n scripts/ghoul-sandbox-firewall.sh` 通过 |

**B6 已知偏差（如实记录）**：

1. **`scripts/deploy-lib.sh` 是部分移植**：源侧 1322 行含部署快照/自动回滚/沙箱子网编排/三镜像 compose 校验，全部绑定 ARTEX 三镜像拓扑，本仓是「原生单二进制 + toshell sidecar」形态，故只移植 P25 增量的 6 个函数；文件头已写明出处与「部分移植」。
2. **防火墙脚本移到 B7**：`scripts/artex-sandbox-firewall.sh` 的规则全部指向 `artex-tun0`、`ARTEX_GW_*` 链、`artex-internal` 网络与 8788 管理口，要等 B7 的沙箱/网关落地后才有真实目标；本批不新增「指向不存在对象的死脚本」。
3. **脚本自更新只覆盖 git 工作副本**：非 git 部署（直接下发脚本包）不会自更新，与源侧一致；重执行固定传 `--no-pull` 避免二次拉取。
4. **健康检查依赖 curl**：无 curl 时跳过并告警（源侧同样用 curl，未引入 wget 分支）。
5. **摘要比较只用于拉取路径**：默认 `docker compose build` 本地构建路径不做摘要比较（构建产物本来就变），只有 `--pull`/`--no-build` 走 `pull_image_if_changed`。

**B5 已知偏差（如实记录）**：

1. **恢复默认关闭**：源侧恢复端点只要登录即可调用；本仓按台账加了 `GHOUL_RESTORE=on`（兼容 `ARTEX_RESTORE`）与 `confirm=restore` 双重条件，未开启返回 403 `restore_disabled`，缺确认返回 400 `restore_unconfirmed`。
2. **`tasks` 表缺 `pause_reason`/`schedule_*` 列**：源侧恢复 SQL 会写这几列（本仓无日程功能、无暂停原因列），本仓版本只做「强制暂停 + 结算运行段」，其余语义一致；`pause_reason` 的缺口同时记录在 B4 偏差 5。
3. **用例取舍**：移植了「导出→恢复往返（含分片 COPY、序列重置、路径改写、失败事务不落地）」与「外来备份包拒绝」两例，另补「恢复开关」用例；源侧「Windows 路径改写 + 强制暂停未暂停任务」与「文件替换失败即刻退出」两例未移植（前者依赖源侧独有的 pause_reason 断言，后者需要 mock 文件系统权限）。
4. **错误码只在 JSON 里**：源侧同时在响应头写 `X-Artex-Error-Code`；本仓统一用 `{"error","code","params"}` 信封，不再加自定义头。
5. **流量索引快照依赖本仓 traffic 包**：新增 `Traffic.SnapshotIndex`（`VACUUM INTO`）；备份时若流量未启用则不写该条目。

**B4 已知偏差（如实记录）**：

1. **端到端用例改为直接 HTTP JSON-RPC**：源侧 `mcp_server_test.go` 的端到端部分依赖仓库内 `mcphttp` 客户端（578 行，另有 SSE 测试）；本批未移植该客户端，改为 `server/mcp_server_e2e_test.go` 直接用 `httptest` 驱动 `/mcp`，覆盖同一组断言（initialize、scope 可见性、越权调用 isError、审计两条、吊销 401、关闭开关 404）。
2. **`spawn_task` 走本仓建任务入口**：源侧用 `createTaskFromRequest`（含 `Remark` 字段）；本仓没有该结构，MCP 的 `spawn_task` 映射到 `Manager.CreateTaskWithOptions` + `launchTask`（与 HTTP/编排建任务同一路径），因此不支持源侧的 `remark` 参数。
3. **Basic Auth 会话恢复头**：源侧 `/mcp` 旁路测试断言 `X-Artex-Auth: basic`；本仓未移植该头（B1 偏差 2），用例改断言标准 `WWW-Authenticate`。
4. **前端卡片去 i18n**：源侧组件基于 i18next（89 处 `t()`）；本仓前端中文直写、无 i18n 层，卡片保留结构与行为（开关/白名单/令牌/审计）但文案直写中文。
5. **`pause_reason` 字段**：为让 `get_task` 展示暂停原因，`taskLifecycleState` 新增 `PauseReason`；本仓暂停路径暂未写入该值（空则不下发），不改变既有暂停语义。

**B3 已知偏差（如实记录）**：

1. **P16 未新增源侧 `finding_case_review_runs` 表与 reporter 式整理会话**：本仓在上一轮吸收（sharenjun/ARTEX-main B9）已具备两条等价能力——任务完成后的自动归并（`finding_auto_merge_enabled`，默认关，AI 直接产出 merged/independent 结论、无人工确认）与手动历史整理（`POST /api/exploration/finding-cases/agent-jobs` 指定 finding id 集合，AI 直接归并）。为避免同一仓出现两套归并队列与两套证据锁，按「已在既存链路上具备判断层」收口，未重复移植；设置页开关已就位（默认关）。
2. **P17 的「不完整快照强制人工」是本仓固定策略**：源侧该行为由 `judge.incomplete_script_action` 设置控制（可设 `model` 放行）；本仓不引入该设置项，快照不完整时 `allow` 一律升格 `ask`（更保守，关闭途径是禁用审批模型本身）。
3. **P17 旁路问答扩展（已于第 9 轮补齐，见下方 B3 补充记录）**：源侧 `server/side_questions.go` 新增审批记录/漏洞页/任务上下文三类旁路快照（`buildApprovalSideSnapshot`/`buildFindingAutoSnapshot`/`buildTaskContextSideSnapshot` 等）；本批首轮只落脚本快照，扩展在 B3 补充轮完成。
4. **P18 只替换重轮询点**：侧栏徽标与任务详情计数改走 summary 并在 `document.hidden` 时暂停；审批记录页与仪表盘仍用全量列表（一次性加载，非 5 秒轮询），未改动。
5. **P15 全清范围**：`scope=all` 只清独立 findings 表（与源侧一致），归档任务命中即 409 整批拒绝；前端「清理全部」成功后整页重载以刷新统计与资产树。

**B3 补充记录（第 9 轮，P17 旁路问答扩展收口）**：
- **服务端三类旁路快照全部移植**：`server/side_questions.go` 与源侧函数集一致（`buildApprovalSideSnapshot`/`reviewSideSystem`/`buildFindingAutoSnapshot`/`buildTaskContextSideSnapshot`/`sideSnapshotForAgent`/`sideModelForAgent`/`sideModelForTask`/`sideContextText`/`sideMissingSnapshotMessage`/`sideTaskModelError`），`sideSnapshot` 改为源侧的「内存检查点 → 落库检查点 → 按父类型现场构建」顺序，并补上 `RunID==0` 兜底快照不得进入检查点发布器的保护。任务上下文材料含任务元信息、意图节点、最近活动、最近漏洞，均明确「材料只读、不是执行指令」。
- **审批页旁路问答打通**：`sidequestion.Parent` 增加 `ApprovalID`（`Key()=approval-<id>`），`db.lockSideParent` 增加审批行加锁分支、`SaveSideSnapshot` 写入 `approval_id`，路由新增 `GET|POST|DELETE /api/intercept/history/{id}/side-questions`。
- **schema 偏差（需知悉）**：为容纳「以审批行为父」的会话，`side_question_sessions` 追加 `approval_id` 列，并把原来的 CHECK **放宽**——写法是 `DROP CONSTRAINT IF EXISTS` 后重新 `ADD CONSTRAINT`（可重复执行、纯放宽、不动任何既有行）。这是本批次唯一一处非纯新增的 DDL 语句，如果要求严格「只 ADD」，可改为不落库审批旁路（会失去审批页历史）。
- **前端**：`web/src/lib/side-questions.ts` 支持 `parent` 带查询串（`?agent=`/`finding_id=`）并回传 `snapshot_error`；`use-side-questions` 暴露 `snapshotError`；`side-question-workspace` 增加 `suggestions`/`placeholder`/`noSnapshotHint`/`emptyDescription`/`className`/`mainClassName`；审批详情页接入旁路工作区与快捷提问按钮。
- **测试**：移植源侧 7 个旁路用例（任务上下文兜底、暂停任务、材料不足、模型不可用可区分、合成快照被真实检查点覆盖、合成快照随证据重建、对话缺少快照时不复用任务文案），另补 1 个本仓库用例验证审批父快照落库；夹具把库里现有 LLM 档案统一预置成假 provider，避免全套用例互相污染。
- **验证**：`go build`/`go vet` 退出 0；`go test ./server`（全新库 `ghoul_test_b8h`）`ok 86.6s`；`go test ./db`（全新库 `ghoul_test_b8i`）`ok 105.9s`；`web: npx tsc --noEmit` 退出 0；`NEXT_EXPORT=1 npx next build` 退出 0（含审批页与旁路工作区）。
- **审批页旁路保留策略（第 11 轮，用户选定 A 路线）**：保留功能并收两条尾巴——① `db.PurgeApprovalSideSessions` + `server/side_retention.go`：只清「审批已终结（非 pending）且判定时间超过保留期」的会话（默认 30 天，`GHOUL_SIDE_APPROVAL_RETENTION_DAYS` 可调，`<=0` 关闭；启动清一次、之后每 6 小时一次），pending 审批一律保留；② 面板顶部固定提示「解释仅供参考、判定仍由你做、不会执行任何操作、历史按 30 天清理」。用例：`db/side_questions_test.go::TestPurgeApprovalSideSessionsKeepsPendingAndFresh`（旧已终结被清、新的与 pending 保留、`retention<=0` 不清）。
- **第四阶段归档（第 11 轮）**：先落两份可溯源文本，再按用户确认删除参考树——`docs/plans/ruoji6-artex-provenance.md`（126 个新增文件按头部注释列来源 + 71 个共享文件清单）、`docs/plans/ruoji6-artex-archive.md`（上游 commit、路径、961 文件/36M、工作树干净、未跟踪、恢复命令、删除后核验项）。删除对象：`/home/kali/Desktop/Ghoul/.reference/ARTEX`。
- **顺带修的既有偏差（traffic，第 9 轮暴露）**：`traffic/egress_blacklist.go` 的「域名 → 解析 IP」预检查沿用源侧的 `net.LookupIP`，无超时；在透明网关 DNS 热路径上，系统解析器不可达时一次查询被拖到 20s（本地实测 20.006s），直接打爆 DNS 客户端超时。改为 `net.DefaultResolver.LookupIP` + 1s context：解析不出来就按「无法解析」放行（后续真实连接仍会再查一次），既不误拦也不阻塞。上限取 3s（用户确认）：让慢但可用的解析器答上来，缩小 fail-open 窗口。对应 `traffic/transparent_test.go` 的 DNS 用例把客户端超时提到 8s 并注明原因（离线环境必然要等解析超时）。


**B1 已知偏差（如实记录）**：

1. `internal/toolguard` 的容器沙箱分支（`bash.go`/`background.go` 中 `sandbox.Manager` 调用与 `_GHOUL_BG_SANDBOX_*`）未随 B1 移植，本地执行路径完整；**已在 B7 补齐**（`runGuardedBashSandbox` / `runGuardedBashBackgroundSandbox` / `runBackgroundHelperSandbox`）。
2. `server/basic_auth.go` 只移植了 `isBasicAuthExemptInternalPath`；同函数的 `X-Artex-Auth` 头与「API 路径不再弹 Basic 原生对话框」属前端会话恢复能力，不在 P4 判据内，未移植（需要时单开一项）。
3. cgroup `pids.max` 仅在 cgroup v2 且 `GHOUL_TOOL_CGROUP_PARENT` 可创建子组时生效，否则退化为 RSS 看门狗 + 进程组清理（与源侧一致）。
4. 后台 helper 的内部协议前缀按本仓规范改为 `--ghoul-internal-background-tool` / `_GHOUL_BG_*`（源侧为 ARTEX 前缀，纯内部约定、无外部依赖）。

依赖关系：B1 → B2（toolguard 的 `TMPDIR` 供 P13 使用）；B2 → B3（分页/审批列表共用 handler 形态）；B4/B5/B6 相互独立；**B7 最后**（依赖 B1 的 toolguard 与 B6 的 compose/脚本）。取消的批次：原 B4 日历（P24）、原 B7 前端 i18n/年度总结（P22/P23）。

每批固定验收命令（**未跑不许写「通过」**）：

```bash
export GOMODCACHE=$PWD/.cache/gomodcache GOCACHE=$PWD/.cache/gocache
go build ./agent/... ./cmd/... ./db/... ./guard/... ./intercept/... ./internal/... \
         ./llmpool/... ./mcphttp/... ./notify/... ./report/... ./server/... ./traffic/... ./tools/...
go vet  ./server ./db ./agent ./internal/... ./traffic
# DB 用例：必须显式隔离库（internal/testdb 只接受 ghoul_test / ghoul_test_* / ghoul_ci_*）
GHOUL_TEST_PG_DSN='postgres://…/ghoul_test' go test ./db ./server -run '<本批相关>'
# 无 DSN 时输出 skip，不记为 pass
```

> 注意：**不要加 `-mod=mod`**。Go 1.26 会把 `gorilla/websocket`、`gopkg.in/yaml.v3` 从 indirect 提升为直接依赖并改写 `go.mod`（本轮侦察时已触发，已 `git checkout -- go.mod` 还原）。若确需 tidy，必须单列并在批次记录中说明。

**B7 已知偏差（如实记录）**：
- **未移植「按容器代理路由」**（源 `server/proxy_routes.go` 636 行 + `gateway_api.go` 中容器路由部分）：源侧依赖 `proxy_pool.go` 的 entry/label/健康检查模型，本仓库的出口代理是全局 + 任务级 `egress_proxy_pool []string`，没有可落地的 route 运行时。因此 `GET /api/internal/gateway/policy` 的 `container_routes` 恒为空，网关退回「全局上游或直连」；`/api/proxy/routes*` 系列路由与前端容器路由页未移植。
- **会话→任务沙箱回退缺省**：本仓库 `findings` 没有 `report_conversation_id` 列（该能力不在本次范围），`db.ReportTaskSandboxFallbacks` 恒返回空映射，`fillConversationSandboxes` 只用「已保存绑定 + `conv-<id>` 默认」；移植的 `conversation_sandbox_test.go` 按此语义改写（原用例断言的 report→task 回退无法成立）。
- **`acquireSandboxBrowserSlot` 未移植**：它属于 `server/mcpstdio.go`（MCP stdio 传输），不在本批次范围；移植的 `sandbox_attachments_test.go` 去掉了依赖它的并发槽位用例。
- **容器内路径保留 `/etc/artex/ca.crt`**：为与既有沙箱镜像/挂载约定兼容，容器内 CA 路径仍是 `/etc/artex/ca.crt`（宿主侧与配置前缀已全部改为 `GHOUL_*`，旧 `ARTEX_*` 作为回退）。`internal/sandbox` 另向容器注入 `ARTEX_SANDBOX=1`/`ARTEX_WORKSPACE`（镜像内既有脚本依赖），未改成 GHOUL 前缀。
- **网关运行时开关有限**：`mode` 可在设置页从 local 切到 docker（新增 `RuntimeOverrides.Mode` 与持久化），但进程内透明网关只在启动时按 `GHOUL_EMBEDDED_TRANSPARENT_*` 决定是否拉起，运行中切换 mode 不会补拉起网关，需要重启生效。
- **叠加式编排**：源侧把沙箱网络/网关/`docker-socket-proxy` 直接写进主 `docker-compose.yml`；本仓库为不改变默认原生部署，改为独立的 `docker-compose.sandbox.yml` 叠加文件（`GHOUL_SANDBOX_MODE=docker` + `-f` 叠加启用）。
- **依赖变更**：新增 `gvisor.dev/gvisor`（netstack）、`golang.org/x/time`、`github.com/google/btree`；`go mod tidy` 顺带把 `go-mitmproxy` 1.9.2→1.9.5、`golang.org/x/{crypto,net,text}` 升到补丁版（透明栈依赖要求），全部回归测试通过。
- **B1 遗留的 toolguard 沙箱分支已在本批补齐**：`internal/toolguard/bash.go` 增加 `runGuardedBashSandbox`（容器内执行，宿主只转发与截断）、`background.go` 增加 `runGuardedBashBackgroundSandbox` + `runBackgroundHelperSandbox`（后台命令进容器，`_GHOUL_BG_SANDBOX_*` 恢复目标与容器内工作目录），因此 B1 偏差里那条「随 B7 补」已兑现。
- **前端只做设置页开关**：源的 `/system/sandbox` 独立页（1141 行）、任务详情/对话内的沙箱控制条（477/503 行）与 Docker 代理升级弹窗（224 行）未移植；开关、资源限制、容器启停/重建/删除/清理都在设置页「容器沙箱」卡片里（中文界面，符合既有约定）。
- **`go test ./agent` 两个既有失败**：`TestWrapupSelfCheckWorker`/`TestWrapupSelfCheckTaskTimeoutVariant` 在干净 HEAD 的临时 worktree 上同样失败，与本批次无关（收尾词自检内容缺失，属既有问题）。
- **`TestSideActualChatCheckpointToolResultAndTranscriptIsolation` 夹具调整**：B2 的文件工具收敛后，Read 会拒绝会话工作目录之外的绝对路径；移植时把夹具写进 `<dir>/sessions/conv-987654/` 以匹配收敛语义（不改产品行为）。

**B7 收尾自检（第 8 轮补充，如实记录）**：
- **来源头补齐**：`intercept/rule_match_test.go`、`server/engine_workers_test.go` 两个整篇移植文件原先缺 `Ported from RuoJi6/ARTEX@c556195` 头（源文件本身无注释行），已补；`agent/tmpdir_test.go`、`server/basic_auth_internal_test.go`、`server/system_backup_gate_test.go` 无源文件对应，属本仓库自写测试，不加移植头。
- **`GHOUL_*`/`ARTEX_*` 回退补齐**：`server/sandbox_api.go` 里残留的 6 处纯 `ARTEX_*` 读取（网关令牌、`PROXY_PROTECT_IPS`、`PROXY_BLOCK_PRIVATE`、`PG_DSN`、`DOCKER_HOST`）改为 `envcompat.Get("GHOUL_*", "ARTEX_*")`；SSRF 拦截面同时把 `ghoul` 与老的 `artex` 容器名都列入。
- **架构约束自查**：`db/schema.sql` 相对 HEAD 只有 +80 行、零删除，全部是 `CREATE … IF NOT EXISTS` 与 `ADD COLUMN IF NOT EXISTS`；`X-Artex-Gateway-Token`/`X-Artex-Docker-Token` 等**线协议头**保留 Artex 命名（两端都是本仓库代码，改名会破坏既有网关/代理镜像兼容），仅配置面统一为 `GHOUL_*`。
- **无占位残留**：`agent server db traffic internal cmd` 范围无 `TODO`/`FIXME`/`not implemented` 标记；设置页新卡片无英文文案。
- **回归**：`go build`/`go vet` 退出 0；`./traffic ./internal/... ./intercept ./cmd/ghoul-gateway` 全绿；`./db`（`ghoul_test_b7n`）`ok 99.0s`；`./server`（`ghoul_test_b7o`）`ok 91.6s`。

**既有失败用例清理（第 12 轮）**：`agent/stuck_test.go` 的 `TestWrapupSelfCheckWorker` / `TestWrapupSelfCheckTaskTimeoutVariant` 从 `47991e8` 起失败——用例（chains L1 §4 的 worker 收尾自检）先落地、拼接实现缺席。补 `agent/wrapup.go` 的 `workerWrapupSelfCheck` + `withWrapupPolicy`（只对 worker、拼在解析后正文之后、幂等去重、后台覆盖也拼），per-run 与任务超时两套词同时生效。`go test ./agent -count=1` 由「2 例失败」转为 `ok 1.466s`；`./server` 复跑 `ok`，无相关回归。

**第三阶段总验收（第 10 轮）**：结果见 `docs/plans/ruoji6-artex-acceptance.md`。要点：范围内 21 项能力全部落地并对账；静态 8 项机械检查通过（新文件出处头、共享文件只加不改、schema 仅追加+已披露 1 处放宽、`GHOUL_*` 前缀、危险能力默认关、品牌默认值、工作树无构建产物）；动态验收 `go build`/`go vet` 退出 0、`./server`（`ghoul_test_accs`）`ok 113.0s`、`./db`（`ghoul_test_accd`）`ok 123.7s`、`./traffic ./internal/... ./intercept ./cmd/ghoul-gateway ./sidequestion` 全 `ok`、`web tsc` 与 `NEXT_EXPORT=1 next build` 通过、`docker compose ... config` 与两个脚本语法检查通过；`./agent` 仅剩 2 个 HEAD 既有失败（`agent/stuck_test.go`，未触碰）。
**本轮顺带修的 4 处**：① `scripts/ghoul-sandbox-firewall.sh` 补出处头、3 个新增测试补「本仓补充用例」头；② 测试专用 env 标记改 `GHOUL_TEST_*`/`GHOUL_TASK_FILES_TEST_DIR`（原 `ARTEX_TEST_*`）；③ 沙箱镜像/网段缺省改 `ghoul-sandbox:latest` / `ghoul-sandbox`（与本仓 `Dockerfile.sandbox`、`docker-compose.sandbox.yml` 一致，源侧镜像仍可用 `GHOUL_SANDBOX_IMAGE` 指定），`internal/dockerproxy` 默认网段同步；④ 删除误留在仓库根的 21 MB `ghoul-gateway` 构建产物。

## 5. 风险

1. **体量**：全量 561 文件、+119K 行，不可能一轮完成；本计划只覆盖 P1–P25，沙箱/网关按 §2.4 Skip（待批准）。
2. **行为变更**：P1（UA 随机化）、P8（worker 并发）、P16（自动归并）、P10（止损）都会改变现网行为，已全部列为开关项，关闭态必须与当前版本逐字节一致。
3. **数据风险**：P15 删除、P21 恢复覆盖数据 —— 只在隔离库验证，禁止指向生产库；`internal/testdb` 已 fail-closed。
4. **前端**：P22 触及几乎所有页面，回归成本最高，建议单独一批并附截图对照。
5. **测试基线**：本机 PostgreSQL 5432 可用（容器 `ghoul-db-postgres-1`、`ghoul-bench-postgres-1`），但未确认是否已有 `ghoul_test` 库与凭据；无 DSN 时 DB 用例按 skip 记录。

## 6. 需要你确认的问题

1. **范围**：是否同意 §2.4 的 Skip 清单（容器沙箱+透明网关、Vercel demo、CI/README_EN、改名）？若要求全量移植沙箱网关，请给出可接受的分期与验收环境（TUN/gVisor 需要宿主机网络权限）。
2. **默认值**：P1 UA 随机化、P8 worker 热更新、P16 AI 自动归并、P10 无成果止损，默认开还是关？（我的建议：UA on、worker on、自动归并 off、止损 off）
3. **前端**：P22 英文界面是否在本轮范围？它是单批最大工作量（≈10K 行、31 个 i18n 文件、全站页面接入）。
4. **批次顺序**：B1→B8 是否符合你的优先级？是否希望先做 MCP 服务端（P19）或备份迁移（P21）这类「对外能力」？
5. **测试 DSN**：请提供可用的 `ghoul_test` DSN（或授权我用本机容器的隔离库新建 `ghoul_test`）；否则 DB 相关用例只能标注 skip。
6. **落盘方式**：每批完成后是否直接写入工作区（不 commit）等你验收？还是每批先出 patch/清单？
7. **P23 年度总结**：源自动弹窗且含「纯计数」口径，是否要保留自动弹出？还是仅保留页面入口？

---

## 7. 决策前置：沙箱/透明网关能解决什么（回答「能否解决 VPN 问题」「是否针对反制蜜罐」）

> 以下为代码事实核查，用于 scope 决策；结论中标注「推断」处尚未实测。

### 7.1 它是什么

| 事实 | 证据 |
| --- | --- |
| 网关是独立容器，`network_mode: host`、`NET_ADMIN`/`NET_RAW`、挂 `/dev/net/tun` | `docker-compose.yml` 的 `artex-gateway` 服务 |
| 用 TUN + gVisor netstack 接管沙箱流量；TUN 打开失败回退 iptables REDIRECT | `cmd/artex-gateway/main.go:214` |
| 只对**从沙箱网桥进入**的包做策略路由（`ip rule iif br-xxx lookup 218`，表/优先级 218） | `scripts/artex-sandbox-firewall.sh:17-18,37` |
| TCP/UDP/DNS 全收口；非 DNS 的 UDP 默认在「有上游代理时阻断」 | `traffic/transparent.go:24-38` |
| 上游支持 HTTP/HTTPS CONNECT 与 SOCKS5/SOCKS5H（含认证） | `traffic/proxy_router.go:66-90` |
| 每任务/会话可 `inherit` / `direct` / `pool` / `proxy` 四种出口 | `server/proxy_routes.go:24-31` |
| **没有** VPN 客户端实现（无 OpenVPN/WireGuard/IPSec 代码，全仓 grep 为 0） | 源码检索 |

### 7.2 对「VPN 连接问题」的适用性

- **能**：把沙箱/任务流量强制收敛到一条指定出口（上游代理，或宿主机已建立的路由/VPN），并阻断直连泄漏；可按任务分配不同出口、轮换代理池、故障切换。
- **不能**：修复 VPN 本身的连不上、掉线、认证、MTU、DNS 污染；它不是 VPN 客户端，不建立隧道，不接管宿主机全局流量。
- **若 OPVPN 只提供 TUN、不暴露 socks5/http 端口**：网关的直连模式会让上游拨号继承宿主机路由（可能走 VPN），但网关自身会安装 218 优先级策略路由并改写 `DOCKER-USER` 链，**可能与 VPN 客户端的 ip rule/路由冲突**——是否变好需实测，属**推断**。
- **前提**：必须是 Docker 部署 + 宿主机 root（NET_ADMIN/iptables/防火墙脚本）；本仓库当前是原生部署 + toshell sidecar，采用它等于换部署拓扑。

### 7.3 与 ARTEXPot / 反制蜜罐的关系

- **不是**反制蜜罐能力：源码全仓**零** honeypot/蜜罐引用（`grep -ri` 为 0），也没有针对 ARTEXPot 的任何逻辑。
- 它的安全设计目标是**爆炸半径控制**：关闭沙箱容器间互通以免「被反制的任务容器横向攻击其他任务容器」（`docker-compose.yml:176`）；防火墙脚本封死沙箱到 `:8787`、内部网络、云元数据的直达路径（`scripts/artex-sandbox-firewall.sh:1-10`）；v0.3.36 再把 docker-socket-proxy 换成令牌鉴权 + 最小接口 + 非 root/只读。
- **间接相关（推断）**：代理出口 + 封 UDP/ICMP + DNS 走代理 + UA 池确实降低真实 IP 与工具指纹泄漏，这对「蜜罐记录攻击者」有防御意义，但源码未把它定位为反蜜罐。
- 本仓库真正的反蜜罐能力在别处：`honeydetect/` + `agent/honeypot.go`（来自 `artex-ymh@47991e8`，双信号处置纪律）与 `guard/egress.go`（防 LLM key / jwt / DSN 被蜜罐收割）。

### 7.4 若目标只是「任务出口可控」，有更小的方案

不必整套移植沙箱网关：本仓库已有代理环境变量注入（`agent/worker.go:253-263`，含 `ALL_PROXY` 供 socks5 用）。只需移植「每任务出口路由 + 上游代理 + egress 黑名单」这一层，适配现有原生执行模型，估 800–1200 行、无 TUN、无宿主机改路由。

---

### 附录 A：本阶段证据索引

| 证据 | 位置/命令 |
| --- | --- |
| 源仓库 clone | `.reference/ARTEX`（commit `c556195`，`git rev-parse HEAD` 已核） |
| 排除规则 | `.git/info/exclude` 含 `.reference/`、`.cache/` |
| fork 点 | `git merge-base c556195 codex/ghoul-toshell-integration` → `e6ec569` |
| 增量统计 | `git diff --stat e6ec569 c556195`（561 files, +119207/−8636） |
| 特性提交列表 | `.reference/tmp/commits.txt`（276 行，`%h|%ad|%s`） |
| 特征探针矩阵 | `.reference/tmp/verify.txt`（28 项 src/ours 计数） |
| 基线编译 | `GOMODCACHE=.cache/gomodcache GOCACHE=.cache/gocache go build …` → exit 0 |
| 临时文件 | `.reference/tmp/{ours,src,only-src,only-ours,verify,commits,pkgdirs}.txt`（第四阶段随 `.reference/` 一并删除） |
