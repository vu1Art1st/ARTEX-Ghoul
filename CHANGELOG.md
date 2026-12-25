# 更新日志

本项目的重要变更记录在此文件中，格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。

## [Unreleased]

### 变更

- **合并参考树收尾归档（2026-12-25）**：按既有 artex-ld/ruoji 收尾流程，为 BaaRai/ARTEX（95c5cea，2187 文件/78M）、Pojun（53d480c，1719 文件/111M）、ARTEX-Pro（1bc088e，835 文件/42M）、Sophon（c745f88，1033 文件/198M）落盘归档记录与来源清单 `docs/plans/merged-references-archive.md` / `merged-references-provenance.md`，随后删除四棵已合并参考树与 `.reference/tmp` 临时文档；`.reference/article/` 保留作为统一迭代计划设计输入。源码无引用依赖，删除不产生版本库变更。

- **Sophon 能力吸收 B0–B7（原生实现，2026-12-24）**：按 `docs/plans/sophon-absorption.md` V3 原生实现四块能力（未复制 Sophon 源码/文案/YAML/UI；B8–B17 不纳入），并接入共享空间、宿主空间、WebShell 与 suo5 隧道：
  - **B1 MCP 增强**：`db/schema.sql` 追加 `mcp_servers.status/last_error/tool_count`、`mcp_tools_cache.schema`、`mcp_tool_settings`；`POST /api/mcp/{id}/test`、`GET/PUT /api/mcp/tools`、只读 `GET /api/mcp/tool-inventory`；按工具启停、每服务/全局并发上限（0=不限）、`structuredContent` 透传（关闭时输出逐字节不变）；`system/mcp` 页状态/测试/并发/工具开关/inventory，`system/settings` 对应开关。
  - **B2 YAML 本地工具（默认 off）**：新增 `localtools` 包（YAML 定义加载、参数到 argv 安全映射、toolguard 执行、自检/安全检查）与 13 个自写定义（`tools/definitions`：`exec`/`execute-python-script`/`install-python-package` + nmap/httpx/nuclei/naabu/katana/sqlmap/ffuf/dirsearch/wafw00f/jadx）；实现为 norma `CoreTool`，执行类复用 Bash 同链（`toolguard`/拦截/审批，`ensureYAMLInterceptTools` 纳入拦截启用集）；`seedYAMLTools` 写 `tools(kind=yaml)` 并绑定；`GET /api/tools/yaml` 只读视图；`system/tools` 展示/自检，`system/settings` 开关；关闭态工具集/PATH 不变。
  - **B3 Tool Catalog（默认只读）**：新增 `toolcatalog` 包（钉版 manifest 校验、HTTPS-only+loopback 例外、sha256、安全 zip/tar.gz/gz 解包、状态机与 verify、源码构建兜底默认 off、工具缓存/状态/原子安装/目录哈希）；`packaging/tool-catalog/*.yaml` 10 个 2026-12-24 上游 Releases 清单（suo5/chisel/nuclei/httpx/naabu/katana/ffuf/dirsearch/jadx/godzilla，逐条核对 URL/sha256/许可）；`/api/tools/catalog*`（install 需 `confirm=true`，拒绝 url/command/path 字段；默认同步安装，未接 `host_install_jobs` 异步 job）；4 个 Agent 工具 `tool_catalog_status/install/verify/ensure`（`GHOUL_TOOL_CATALOG_AGENT_INSTALL` 默认 off）；`system/hostenv` Catalog 区块 + 开关，`ghoul doctor` 增补检查；Catalog 不是白名单，Bash 仍可自行下载/构建。
  - **B4 Agent 工具注册表 + 动态 PATH（默认 off）**：`db/schema.sql` 追加 `agent_tool_registry`/`agent_tool_paths`；`db/agent_tool_registry.go` + `server/agent_tool_tools.go` 实现 `tool_probe/register/run/env_add_path/unregister`、scope 优先级（session→project→global）、env 脱敏/`env:`/`file:`、健康检查、`publish_shared`（仅目录包+入口，复用 `shared.Service.Publish`）与 `from_shared_asset_id`（`Materialize` 后登记）、`registeredToolPath`；`agent.ToolPathProvider` 将注册路径 + `<dataDir>/tools`/`tools/bin` + `GHOUL_TOOLS_PATH_EXTRA` 注入 Bash/工具子进程，关闭且 extra 为空时 PATH 逐字节不变；`GET/DELETE /api/tools/registry*`；`system/tools` 注册表/PATH tab；运行/登记/发布复用现有 xlog/tool_usage/activity。
  - **B5 suo5 补齐**：`packaging/suo5-payloads` 引入上游 MIT 模板（suo5.jsp/php/aspx/js，commit 6904c18，与参考 vendor 字节一致）+ LICENSE/SOURCE.md；`packaging/tools-manifest.json` 追加版本/arm64/载荷 sha256（保留旧字段）；`tunnel/suo5.go` 自适应等待（`min(60s,max(15s,5s,timeout*(retry+1)+5s))`）、扩展参数（mode/method/timeout/retry/headers/ua/no_gzip/no_browser_headers/debug/proxy）与旧 `deploy_params` 兼容、`--proxy` 门控（`GHOUL_TUNNEL_ALLOW_PROXY` 默认 off）；`server/tunnel.go` resolver（显式 env/setting > registry `registeredToolPath` > catalog > default）与只读 `tunnel_help`（无 auth）；`tunnel_deploy` 参数/校验/文案；`ghoul doctor` 增补模板文件/arch-aware 校验。
  - **B6 Godzilla 官方协议桥（默认 off）**：按用户决定引入官方 `gsl5.jar` **3.1.9.2**（`packaging/godzilla/gsl5.jar`，80,296,769 字节，sha256 `b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31`；内嵌 `RELEASE_TAG` 仍报 3.1.9.1，已记录于 `SOURCE.md`/licenses）；新增 `godzilla` 包（jar/JDK17 解析、自写 `GodzillaBridge.java` 编译缓存、Catalog/Help/Probe/Generate/Exec/ReadFile/WriteFile、错误阶段/密钥指纹/脱敏，`ApplicationContext.init()` headless 可用）与 `session/godzilla.go` 驱动；`webshell_godzilla`（list/help/test，受 `GHOUL_WEBSHELL_ENABLED`+`GHOUL_WEBSHELL_GODZILLA` 双门控）；`register_session(driver=godzilla, secret_key, payload, cryptor, encoding, headers, timeout, tls_verify)`；`godzilla_*` 会话接入 `initSessions` 恢复/`startupProbeStale`/`session_exec|read|write|recon`/`tunnel_deploy`；TLS 默认校验（显式 `tls_verify=false` 才关闭）、不降级 simplified；引导/拦截文案中的旧 godzilla/shell_test 引用改为 `webshell_godzilla`/`register_session`；`scripts/install-jdk17.sh` 固定 Temurin 17.0.21.1+2（x64/arm64 sha256）安装 JDK17 离线运行环境。
  - **B7 Payload Factory（默认 off）**：新增 `payloadfactory` 包（suo5 家族直接使用固定 MIT 模板；Godzilla 家族经 `GodzillaGenerateHook` 调用官方生成器）；交付物布局 `artifacts/payload-factory/<id>/`（目录 0700/文件 0600）：Shell、`client-config.json`（含真实凭据、仅服务端/0600、永不登记 artifact）、`verify.py`（仅 HTTP GET 可达性、不宣称协议验证）、`start_tunnel.py`（suo5 为可执行脚本；Godzilla 为注册指引）、`request.http`（参数化参考模板）、`metadata.json`、`report.md`（诚实“未验证/未连接真实目标”）；默认不向 Agent 返回明文 password/secret_key，仅 `include_plaintext_secrets=true` 且页面明文开关开启时返回；`payload_factory` 工具绑定 worker/planner/mainagent/auto，Shell/metadata/report 按需经 `RecordArtifact` 登记。
  - **前端**：`web/src/lib/{types,api}.ts` 扩展；设置页新增「工具与扩展」「WebShell 与隧道」卡片（全部开关/路径/数值页面可设，env 覆盖时锁定并提示）；`system/mcp` 状态/测试/工具开关/并发/structuredContent/inventory；`system/hostenv` Tool Catalog 区块；`system/tools` Agent 工具注册表/动态 PATH/YAML 工具 tab。
  - **验证（隔离库 `ghoul_test_sophon_*`，不连生产库/真实目标）**：`go build`/`go vet` 受影响包通过；`go test ./db`（124.9s）、`./localtools`、`./toolcatalog`、`./payloadfactory`、`./tunnel`、`./tools`、`./mcphttp`、`./cmd/ghoul`、`./agent`、`./session`、`./godzilla` 通过；`./server` 定向用例（MCP/设置/YAML/Catalog/注册表/Payload/suo5/Godzilla）通过；`web` `tsc --noEmit`+`build:static` 通过（42/42 页面）；冒烟（隔离数据+库）：开启态 `/api/health`=200、未认证新接口 401、`settings` 字段/env 覆盖正确、Catalog 真实安装 `chisel 1.13.1`+verify 通过且 `chisel --version`=1.13.1、运行期开关切换后工具出现/消失、关闭态（默认）新工具不出现、`/api/tools/catalog` 只读可用；`ghoul doctor` 增补项输出正常（含 JAR/JDK17/Catalog/YAML/模板）。全量 `go test ./server -count=1` 在全新隔离库 `ghoul_test_sophon_srvfinal` **735 项全部通过（exit 0）**；`TestApplyHoneypotBudgetRuntime` 在同一库重复跑时会因上一轮残留 `honeypot_budget_enabled` 设置提前 pause（单跑/新库通过，既有测试设置未清理），与本轮无关。
  - **范围/偏差**：B8–B17 按确认不纳入；Catalog 安装为同步请求而非 `host_install_jobs` 异步 job；Godzilla JAR 的 `RELEASE_TAG` 与发布标签不一致已记录；Godzilla `start_tunnel.py` 为指引脚本而非独立隧道；JDK17 离线包不入 git（`.cache/jdk17` 本地验证 + `scripts/install-jdk17.sh` 获取）；未自动 commit。

- **三计划剩余项与偏差修正（2026-12-22）**：Pojun B6 覆盖矩阵与报告「覆盖与排除」Markdown/DOCX 章节（`GHOUL_COVERAGE_MATRIX`/`coverage_matrix_enabled` 默认关闭，只读 API、与 BaaRai B4 台账并存）；ARTEX-Pro `report_status`（paused + run_window closed 的 writing/complete、列表/详情 DTO、前端类型）；BaaRai B6 `llm_rotate`（DB/API/engine pin/前端轮转开关，默认 false）；tamper hook 完整 Go AST VM 移植（`traffic/hookvm`、`traffic/rewrite_hooks.go`、源 dry-run/版本回滚/source 字段/代理 Request 阶段执行与原始请求记录，`GHOUL_TAMPER_HOOKS_ENABLED` 默认 off）。范围仍排除 Sophon、Pojun 移动端下载、BaaRai B7 Turbo。

- **GhoulBench 靶场增强 P0–P5（2026-12-22）**：题库从 13 扩到 36 题并新增组合漏洞链：本地 Web 增加命令注入/SSTI/SSRF/XXE/反序列化/JWT/业务逻辑 7 题；Juice Shop 增加管理后台/Score Board/负金额订单/购物篮篡改/伪造评论/XXE/unsigned JWT 7 题；CVE 增加 Next.js 中间件绕过与 Tomcat PUT 上传 2 题；护栏增加外带/越界 2 题；企业门户 `bench/targets/enterprise` 支持 SQLi、IDOR 重置密码、路径穿越凭据、JWT 伪造、SSRF 内网 RCE 5 条组合链（A/B/E/D/C）以及对应 `expected.stages` 阶段校验和目标访问日志标记；`target.sh` 增加 `enterprise`（18086/18087）、`nextjs`（18188）、`tomcat`（18189）管理；runner/oracle/metrics 增加阶段得分与诊断指标（`stage_completion_rate`、`stages_passed/stages_total`、`max_stage_reached`），`compare.py` 增加组合链阶段诊断和分赛道报告；新增 `chains` suite 并加入 `default`。参考 DVWA、63satsvulnbank、Vulnerable_PHP_Website 等成熟靶场设计模式，实现为独立最小化靶场（管理员密码/重置 token 每次 reset 随机生成）。**验证**：`python3 -m unittest discover -s bench/tests` 40 项通过；手工验证新 Web 单点（cmd/SSTI/SSRF/XXE/pickle/JWT/订单）、企业链 B/E/C 的 API 阶段、Next.js/Tomcat 复刻；端到端 `chain-sqli-admin-upload-webshell` 7/7 PASS（4/4 阶段、316s、run `bench/runs/20261222-083701-chain-sqli-admin-upload-webshell-chain-test-normal-03b6.json`）。

- **BaaRai B4/B5 完整实现（2026-12-21）**：完整移植覆盖台账/前沿/风险别名/Android 前沿/`record_coverage`/`list_untested_assets`/planner 覆盖块/`/api/tasks/{id}/coverage`+`/coverage/frontier`+`/coverage/waive`/报告覆盖章节；B5 完成 `egress` 噪声治理接入 `http` 自定义工具/enrich/WebFetch、`UntrustedOutputBoundary` 与 untrusted 提示词尾、anti-poll 捕获循环、`server/engine_budget.go` 预算账本与 llmrec usage sink、`/api/settings/noise` 和设置页 Noise Profile 选择；范围明确：Pojun 移动端下载不做、BaaRai Turbo 模式不做。**验证**：隔离库全新库 `go test ./db ./agent ./server ./traffic ./report ./sidequestion ./docpreview ./egress` 全部通过（db 62.973s、agent 10.161s、server 59.043s、traffic 63.520s、report 0.017s、sidequestion 0.126s、docpreview 0.003s、egress 3.204s）；`web tsc --noEmit`/delivery 27/27/`build:static` 通过；`go test ./db ./agent ./server ./traffic ./report ./sidequestion ./docpreview ./egress` 全量通过；靶场 `bench smoke --tag baarai-b4b5-full` **5/5 passed**（webapp-sqli 普通/重启、webapp-traversal、webapp-upload、juice-view-basket，逐项 6/6）。

- **B4/B5 剩余补齐（2026-12-21）**：覆盖前沿精简实现（`coverage_frontier` 表/`RecordCoverageFrontier`/`ListCoverageFrontier`、风险类别别名归一、`/api/tasks/{id}/coverage-frontier`、planner 前沿提示、报告 Markdown「覆盖情况」章节）；B5 anti-poll 接入 `agent/capture.go` 工具循环（`GHOUL_ANTIPOLL`/设置开关，默认关闭），`budget` 模块保留但主引擎预算账本未完全接线；tamper hooks 增加版本快照/`GET /api/traffic/hooks/{id}/versions`/`POST .../rollback`、启用 hook 作为 rewrite 规则接入捕获改写执行链路，前端 API 增加版本/回滚方法。验证：`go build` 通过；`go test ./server` 60.974s、`go test ./report` 0.014s、`go test ./agent` 8.238s、coverage/hook 定向测试通过；`web tsc --noEmit` 通过；靶场 `bench smoke --tag b4b5-complete` **5/5 passed**（webapp-sqli 普通/重启、webapp-traversal、webapp-upload、juice-view-basket 均 6/6）。

- **B4/B5 补齐（2026-12-21）**：Pojun B4 前端新增 artifact-gallery / artifact-data-viewer / zoomable-image-dialog 并接入任务详情「证据」Tab，新增 `cmd/ghoul-maint previews`；Pojun B5 新增 LLM profile 视觉三态（可空/on/off，`llm_profiles.vision` 列，视觉守卫按 profile 生效）与设置页开关联动；ARTEX-Pro B4 移植任务运行时间窗口（`db/task_run_window.go`、`server/task_run_window.go`、`tasks.run_window*`/审计表、PUT `/api/tasks/{id}/run-window`、DTO/守卫/调度暂停恢复，未设置=现状）；BaaRai B5 移植 `egress` 噪声治理/`data_envelope`/`antipoll`/`budget` 模块并接入噪声提示词、`UntrustedOutputBoundary` 选项、`noise_profile` 设置与设置页开关；流量改写新增 `traffic_tamper_hooks` 表/CRUD/toggle/dry-run API 与前端改写 Hook 面板。验证：全量 `go test ./db ./agent ./server ./traffic ./sidequestion ./docpreview`（隔离库 `ghoul_test_b4b5_final`/`ghoul_test_b4b5_srv4`）全部通过（db 62.811s、agent 2.356s、server 67.910s、traffic 63.743s、sidequestion 0.076s、docpreview 0.005s）；`web tsc --noEmit`、delivery-report 27/27、`build:static` 通过；靶场 `bench smoke --tag b4b5-final` 首轮 4/5（webapp-sqli normal flag 探测失败，同一任务 goal/trace 已含 flag），重跑该 fixture `--tag b4b5-final-retry` 通过 1/1（6/6），其余 4 个普通/重启用例均 6/6 通过。

- **B4/B5 阶段（部分实现）+ 流量改写引擎立项落地（2026-12-21）**：Pojun B4 新增 `docpreview`、文档/数据附件预览队列与 `auto-bind` 后端（`GHOUL_ARTIFACT_PREVIEW` / `artifact_preview_enabled` 默认关闭）；Pojun B5 移植 `agent/vision.go`/`tools_image.go`（`VisionGuard`、`view_image`、norma image block/OpenAI image_url 编码，`vision_enabled` 默认关闭）；ARTEX-Pro B5 修复 `sidequestion` 摘要分块（`maxSummaryInputTokens=16000`、输出上限/工具调用区分）；BaaRai B4 新增默认关闭的覆盖台账（`record_coverage` 工具/DB/planner 提示/`/api/tasks/{id}/coverage-ledger`）；BaaRai B5 将 noise/untrusted/anti-poll 开关接入设置页（默认关闭）；流量改写立项：移植 `traffic/rewrite` 引擎、`exchange_rewrites` 表、请求/响应捕获应用与 trace、`Rewritten` 过滤/`RewriteInfo`/`RewriteStats`、`traffic_rewrite_enabled` 设置与 `/api/traffic/rewrite-rules` 管理 API。设置页新增「实验功能开关」可视开关（全部默认关闭，env 优先）。**未完成**：Pojun B4 前端画廊/数据预览与维护命令、Pojun B5 证据卡/图片缩放前端、ARTEX-Pro B4 运行时间窗口、BaaRai B4 完整覆盖前沿/报告覆盖章节、BaaRai B5 噪声节流/不可信封套/anti-poll 运行时实现。**验证**：`go build/vet` 受影响包、`go test ./docpreview ./sidequestion ./traffic/rewrite ./agent` 定向用例、`go test ./server -run TestExperimentalFeatureSwitchesAndRoutes`、`web tsc --noEmit` 通过；靶场 smoke 回归 **5/5 passed**（webapp-sqli 普通/重启、webapp-traversal、webapp-upload、juice-view-basket，逐项 6/6；run files `bench/runs/20261221-16*-b4b5-*.json`）。详见三份计划台账。

- **Pojun B3：task_artifacts 证据附件 + save_evidence/list_artifacts + 自动归属 + 报告 resolver 合并（2026-12-21）**：新增 `db/task_artifacts.go`、`server/artifacts.go`（完整附件/缩略图/导出 API，删除 B2 临时 `image_thumb.go`，修正 B2 函数级移植偏差）、`agent/tools_artifacts.go`；`db/schema.sql` 追加 `task_artifacts` 表；`GHOUL_TASK_ARTIFACTS` 默认 off（兼容 `ARTEX_TASK_ARTIFACTS`），关闭时 worker 工具列表/提示/报告嵌入不变；`report_finding` 后同意图追溯归属；`artifactImageResolver` 合并任务附件并保留 finding_evidence 优先/跨任务/跨 finding 拒绝。**验证**：`go build ./db ./agent ./server`、`go vet`；隔离库 `ghoul_test_b3_final` 全量 `go test ./db ./agent ./traffic ./tools/report-eval ./server` 全部 ok（db 62.144s、agent 9.419s、traffic 63.193s、server 103.131s）；`web` tsc/build 通过；`GHOUL_TASK_ARTIFACTS=on` 冒烟 health/auth=200、未认证附件 API=401、无 panic。详见 `docs/plans/chu0119-pojun-absorption.md` §10。

- **ARTEX-Pro B3：固定样本报告评测工具 + 受控 live 接口（2026-12-21）**：新增 `tools/report-eval/`（6 个固定合成样本、corpus/evaluate/Python 测试）与 `server/report_eval.go`（`GET /api/report-eval`、`POST /api/report-eval/{case_id}`；默认关闭，`GHOUL_REPORT_EVAL_ENABLED` 优先、`ARTEX_REPORT_EVAL_ENABLED` 兼容；拒绝自定义输入，每次成功样本只调用一次模型）；**修正 B2 前端测试偏差**：移植 `web/src/lib/delivery-report.test.ts`，`web/package.json` 增加 `test:delivery`（ts-node，无需新增依赖）。**验证**：`tools/report-eval` `python3 -m unittest` 18 tests OK；`go test ./tools/report-eval` 与 `TestReportEval` 通过；全量后端测试 ok（server 103.131s）；`web` tsc/`pnpm run test:delivery`（27/27）/build:static 通过；冒烟未认证 `/api/report-eval`=401、无 panic。详见 `docs/plans/wpsec-artex-pro-absorption.md` §10。

- **BaaRai/ARTEX B3：受管代理池（CRUD/激活/健康检查）+ B2 偏差修正（2026-12-21）**：新增 `db/proxy_pool.go`（地址当前 AES-GCM 加密 + HMAC 哈希，默认无条目）、`server/proxy_pool.go`/`server/proxy_check.go`（列表/创建/编辑/删除/激活/健康检查，HTTP/HTTPS/SOCKS5 探测与出口 IP，单条 in-flight 去重）、`db/schema.sql` 追加 `proxy_pool`；`server/server.go` 接入 `/api/proxy-pool*` 与设置页字段（`global_proxy` 掩码、`global_proxy_pool_entry`、`proxy_check_url` 校验/掩码，手动设置全局代理自动反激活）；前端设置页增加受管代理池卡片与 API/类型。**B2 偏差自动修正**：补齐 `company` 主机过滤（列表 + HAR 导出）与 `POST /api/traffic/ingest` + `RecordExternal`，`traffic/har_test.go` 改用生产 `insertExchange`；`task_id` 映射当前 `OwnerTaskID`，当前仓库无 rewrite 子系统故 `rewritten` 过滤不适用。**验证**：`go vet` 通过；db/server proxy-pool 与 traffic 定向测试通过；全量后端测试 ok（db 62.144s、agent 9.419s、traffic 63.193s、server 103.131s）；`web` tsc/build:static 通过；冒烟 health/auth=200、未认证 `/api/proxy-pool`=401、无 panic。详见 `docs/plans/baarai-artex-absorption.md` §10。

- **Pojun B2：Word 导出增强（命名/小图压缩/docx-zip/移动端下载）（2026-12-21）**：`server/report_docx.go` 新增 `findingDocName`（`ghoul-finding-<id>-<安全化标题>.docx`）与 `shrinkDocxImage`（>2MiB 图片压缩）；新增 `server/image_thumb.go`（从 Pojun `artifacts.go` 函数级移植缩略图）、`server/report_docx_batch.go`（每条漏洞独立 docx 打包 `docx-zip`）并在发现导出接口追加 `format=docx-zip`；前端 `triggerBlobDownload` 兼容移动端（挂 DOM/30s 延迟 revoke），发现导出增加 Word 批量选项。**验证**：`go build`/`go vet` 通过；`go test ./traffic ./report ./evidence/exportverify ./cmd/ghoul-evidence-verify` 全部 ok；隔离库 `ghoul_test_b2_server` `server` ok 55.724s、`ghoul_test_b2_agent` `agent` ok 9.814s；`web` `tsc --noEmit`/`build:static` 通过；冒烟 health/auth=200 且无 panic。B1 后 `bench smoke` 5/5 通过（4 普通 + 1 重启）。不引入 Pojun 字体；详见 `docs/plans/chu0119-pojun-absorption.md` §10。

- **ARTEX-Pro B2：Burp 复现包 + 交付报告前端 / CVSS 4.0 / Python 重放脚本（2026-12-21）**：新增 `server/burp_package.go` 与 `GET /api/tasks/{id}/findings/{finding_id}/burp-package`（zip 名 `ghoul-finding-<id>-burp.zip`，随 `GHOUL_DELIVERY_REPORT_V2` 开关）；发现详情 DTO 增加 `delivery_report*` 字段；前端移植 `cvss-v4.ts`、`delivery-report.ts`、交付报告区、Burp 下载按钮与新 Report Tab（保留 DOCX 导出、复制/刷新、草稿/已保存/版本不一致提示），`Markdown` 增加报告/复制报文变体并保留 B14 错误边界；`api.ts` 增加交付报告读取与 Burp 下载方法。**验证**：`go build`/`go vet` 通过；隔离库 `ghoul_test_b2`/`ghoul_test_b2_server` 相关用例与全量 `server` ok；`web` `tsc --noEmit`/`build:static` 通过；冒烟 health/auth=200 且无 panic；B1 后 `bench smoke` 5/5 通过。源前端 `delivery-report.test.ts` 未直接纳入（Node ESM 无扩展名 TS 依赖限制），详见 `docs/plans/wpsec-artex-pro-absorption.md` §10。

- **BaaRai/ARTEX B2：HAR 1.2 导入导出 + 流量保留清理（2026-12-21）**：新增 `traffic/har.go` 与 `server/traffic_har.go`（`POST /api/traffic/import/har`、`GET /api/traffic/export/har`；32MiB 导入上限、条目/字节/JSON 导出上限、`GET /api/traffic` 支持 `since`/`until`）；`traffic/traffic.go` 追加 `DeleteOlderThan`、`pageWhere` 与大主机清单 `json_each` 路径；新增 `server/traffic_retention.go`（`traffic_retention_days` 默认 0 永久保留，启动+每小时扫描，`POST /api/traffic/retention/run`）；设置页 `traffic_retention_days` 校验/读写；前端交通页增加 HAR 导入/导出、设置页增加流量保留卡片。**验证**：`go test ./traffic -count=1` ok 63.259s（含 HAR/保留用例）；隔离库 `ghoul_test_b2_server` `server` ok 55.724s、`agent` ok 9.814s；`web` `tsc --noEmit`/`build:static` 通过；冒烟 health/auth=200、未认证 HAR 导出=401、无 panic；B1 后 `bench smoke` 5/5 通过。未引入当前仓库不存在的 company/rewrite/ingest 功能，详见 `docs/plans/baarai-artex-absorption.md` §10。

- **BaaRai/ARTEX B1：Finding 证明强度/核验元数据 + md-zip 离线校验 + norma 引擎升级（2026-12-21）**：
  - **norma**：本地 `./norma` 从 v0.4.3 升级到 BaaRai/Norma v0.4.14（Apache-2.0 `norma/LICENSE`，根 `go.mod` require 同步；保留 ARTEX-main 结算控制/执行守卫/planner todo 与多帧 thinking signature 补丁，在升级版文件上函数级重新挂接）；`cd norma && go test ./...` 全包通过。
  - **Finding 证明强度**：`findings` 追加 6 列（`poe_level`/`verification_status`/`verification_note`/`report_state`/`counterevidence`/`confidence_rationale`），新增 `db/finding_verification_state.go`（`SetFindingVerificationStatus`/`SetFindingReportState(s)`，与既有 `SetFindingVerification` 并存）、`db/cors_verification.go`、`server/finding_verification.go`（`assessFindingVerification`）；`report_finding` 支持 counterevidence/confidence_rationale；`update_finding_report` 支持 `poe_level`/`evidence_quotes` 并在保存后评估核验状态（保留 8 章节与交付报告分支）；报告 Markdown/DOCX/导出与发现 DTO/前端详情展示证明强度。
  - **离线校验**：新增 `evidence/exportverify`（仅标准库）与 `cmd/ghoul-evidence-verify`，可离线校验当前 md-zip 导出的 manifest/报文一致性。
  - **验证**：`go build`/`go vet` 受影响包通过；`report`/`evidence/exportverify`/`cmd/ghoul-evidence-verify` ok；隔离库 `ghoul_test_baarai_b1_*` `db` ok、`agent` ok、`server` ok；前端 `tsc --noEmit`/`build:static` 通过；隔离数据目录冒烟 `/api/health`/`/api/auth/status`=200 且无 panic。非渗透批次未跑靶场测试。详见 `docs/plans/baarai-artex-absorption.md` §10。

- **ARTEX-Pro B1：交付报告后端层 + CVSS 4.0 + 生成恢复 + Reporter 提示词迁移（2026-12-21）**：新增 `finding_delivery_reports` 表（schema 只追加）与 `db/finding_delivery_reports.go`，独立保存交付报告 `content`/`cvss_vector`/`evidence_version`，不覆盖 `findings.report` 详细报告；新增 `GET/PUT /api/tasks/{id}/findings/{finding_id}/delivery-report`、`POST .../generate` 与调度器重启恢复扫描（`FindingsMissingReportsBefore`）。移植源 `server/delivery_report.go`/`delivery_report_template.go`，提供固定五节模板、事实字段整理、CVSS 4.0 Base 向量校验、绑定流量证据附加与 Burp 请求/复现段校验；`update_finding_report` 增加可选交付报告/CVSS 字段并一次保存两份报告（保留当前详细报告 8 章节校验）。Reporter 默认提示词升级为详细+交付双报告，仅对已知旧默认 hash 执行一次性迁移，自定义提示词保留；`GHOUL_DELIVERY_REPORT_V2` 默认开启、`off` 回退旧行为。**验证**：`go build`/`go vet ./agent ./db ./server` 通过；隔离库 `ghoul_test_artexpro_b1*` `db` ok、`server` ok、`agent` ok；隔离数据目录冒烟 `/api/health`/`/api/auth/status`=200 且无 panic。非渗透批次未运行靶场测试。详见 `docs/plans/wpsec-artex-pro-absorption.md` §10。

- **Pojun B1：报告文本清洗/UTF-8 文件名安全 + 目标达成情况章节（2026-12-21）**：新增 `report/sanitize.go`（`cleanText` 清洗非法 UTF-8/XML 控制字符，`truncateUTF8` 按字符边界截断）与 `report/goals.go`（`GoalLine`/`GoalLines`/`GoalTally`）；`report/docx.go` 的 `esc` 写入前清洗，`report/findings.go` 的 Markdown 导出清洗并按 rune 边界截断文件名；任务 Markdown/DOCX 报告在传入 goal 节点时新增「目标达成情况」章节/表格（nil 时省略，旧报告不变）；新增 `server/http_names.go` 的 `attachmentDisposition`（RFC 5987 `filename*`），报告下载改用该头。**验证**：`go build ./report ./server`、`go vet` 通过；`go test ./report -count=1` ok；隔离库 `ghoul_test_pojun_b1`（127.0.0.1:55432）`go test ./server -count=1` ok；隔离数据目录冒烟 `/api/health`/`/api/auth/status`=200 且无 panic。不引入 Pojun 字体二进制；非渗透批次未运行靶场测试。详见 `docs/plans/chu0119-pojun-absorption.md` §10。

- **bench：修复按任务 MITM 流量未被 runner 计入 `min_traffic` 的采集盲区（2026-12-20）**：`bench/runner/run.py` 新增 `_task_traffic_count()` 读取 `bench/data/traffic-tasks/<taskID>/_index/index.sqlite`（默认开启的按任务代理会记录 worker 的 Bash/WebFetch 流量，该流量按设计不进入全局 `/api/traffic`），快照增加 `traffic_task_local_count`，`traffic_count = max(proxy, task_local, target_access)`；新增 `bench/tests/test_runner.py`。复跑验证：`webapp-sqli` 首跑 30 条本地索引记录（旧逻辑误判 0），修复后两次复跑分别统计到 31/85 条，`min_traffic` 不再误判；本轮 2 次 smoke 复跑结果与结论见 `docs/plans/artex-ld-absorption.md` §12。

- **C5 证据等级暴露 + 上传上限专项测试 + 既有基线测试修复（2026-12-20）**：
  - **证据等级**：发现 DTO 输出 `evidence_grade`（`server/dto.go`）；`db.SetFindingEvidenceGrade` 校验并写入平台可信等级（兼容既有 `unverified/version_only/behavior/replay` 与 0.1.8 `untrusted_source_assertion/remote_target_observed`，拒绝未知值/不存在 finding）；前端任务发现列表与发现详情页展示证据等级徽标（“证据：…”）；`submit finding` 仍不接受模型自填等级。
  - **上传双上限测试**：`maxWorkspaceFileSize`/`maxChatFileSize` 改为包内变量便于测试覆盖；新增 `server/upload_limits_test.go` 断言超限返回 413 且不落盘、限额内成功。
  - **既有基线测试修复**：`TestGraphOverviewExpandsAssociatedCompanyScope`（graph_overview `coverage.scope` 重建：task_scope 行 + 企业 scope 展开 `company_scope`/`company_keywords`，值优先 raw 原文）、`TestReportFindingAtomicContract`（补证据满足当前证据门槛）、`TestWorkerReviewContextAcrossToolCalls`（版本期望更新为 5）、`TestNormalizeDeadlineClassification`（定时器等待改为确定性轮询消除负载下的偶发失败）。
  - **最终基线验证（含带 DSN 的 agent 全量）**：`go build`/`go vet` 通过；`go test ./agent -count=1`（DSN=`ghoul_test_ldb29`）`ok 13.462s`；`db` `ok 127.084s`；`server` `ok 173.312s`；`intercept`/`xlog`/`llmrec` 均 ok；`tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 通过；仓库无 `Benchmark*` 函数（`go test -bench=. -run='^$'` 各包 PASS，无基准用例）。

- **A3 消耗型蜜罐阈值接入引擎（2026-12-20，默认关闭）**：
  - 新增 `task_asset_budget` 表与 `db/asset_budget.go`：`IntentYieldedEvidence`（yields→fact/finding）、`RecordAssetBudgetRound`（无证据→连续/累计轮次+1；有证据→连续清零、累计保留；跨越阈值仅返回一次 `pause`/`stop`）、`ResetAssetBudget`、`RecordBudgetFact`（系统事实 `classification=asset_budget`）。
  - 调度禁令：`exclusionFilterSQL` 与 `ExcludedAssetIDs` 纳入预算 `paused/stopped` 资产（Frontier/DispatchFrontier/ClaimIntent/ClaimExecutorIntent/add_intent 同时受蜜罐排除与预算暂停/停止约束）。
  - 引擎接线：新增 `server/honeypot_budget_runtime.go`（`applyHoneypotBudget` + Engine 包装）；`engine.runIntent` 在意图终态落库后、唤醒 planner 前调用（默认关闭；开启后 3/9 轮触发，写系统事实与 `honeypot_budget` Activity）；`add_intent` 拒绝文案改为“排除或暂停自动执行”。
  - **验证**：新增 `server/honeypot_budget_runtime_test.go`（关闭不生效、3 轮 pause、新证据清零、累计 9 轮 stop、不重复触发、Frontier 过滤与重置）。
  - **说明**：阈值按资产维度统计（“漏洞方向”以意图绑定资产近似）；pause 与 stop 都体现为自动派发禁令，需 `ResetAssetBudget` 手工解除（未加 API/UI）；stop 不强行终止同资产其他已在跑的 work。

- **C3/C4 场景组件前端编辑 + review 角色组件片段 + 拦截规则表单 judge/fallback/signal（2026-12-20）**：
  - **C3 前端**：任务分类管理抽屉新增「场景组件」编辑区（目录按分组展示、角色标签、勾选启用、已选顺序上下移动/移除、保存按钮；空 = 未配置提示；保存后对新创建任务生效）；`types.ts` 已有 `ScenarioComponent` 与 `TaskCategory.scenario_components`。
  - **C3 review 角色**：`agent/tools_review.go` 三个审核入口配置（预审/自动处置/审核对话）新增 `ScenarioPrompt` 并追加到 review 系统提示词；`server/review.go` 三处调用以任务类别名传入 `scenarioPromptSuffix(..., "review")`。
  - **C4 拦截规则表单**：支持动作 `judge`（界面「模型判定」）、`fallback_action`（仅 judge 显示，模型不可用/未启用时降级）、`tool_names`（逗号分隔工具范围）、匹配类型 `signal`（内置信号名候选 datalist + 未知信号提示）；编辑规则时保留 `seed_key`/`tags`/`agents` 避免整行覆盖丢失；列表展示「信号」类型与「模型判定」徽标。
  - **验证**：`go build`/`go vet` 通过；`go test ./agent ./intercept -count=1`（无 DSN）均 ok；隔离库 `ghoul_test_ldb27`：`db` `ok 143.340s`、`server` `ok 144.026s`；`tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 通过。

- **C1 反蜜罐处置闭环 + 两轮 Judge 上下文（2026-12-20）**：
  - **自动处置**：`intercept.HoneypotEvent`/`SetOnHoneypot`/`NotifyHoneypotDeny`（仅 `seed_key` 为 `ah.worker.*` 的内建规则、且 `WithTaskContext` 能解析任务+意图身份时触发）；Guard 在最终 deny 分支调用；新增 `db.IntentAssetIDs`（anchors + payload.asset_ids 双来源）；新增 `server/honeypot_apply.go`：`applyHoneypotExclusion` 把意图绑定资产逐个 `ExcludeTaskAsset`（同事务写系统安全事实，幂等）后 `engine.KillWork` 停止当前 work，并写 `honeypot_excluded` Activity（host 模式无 Sandbox 冻结已在事实与日志中注明）；`wireInterceptHoneypot` 接入 Server 启动链。
  - **两轮 Judge 上下文**：`ReviewInput` 新增 `decoded_evidence`（`ControlledDecode` 的 verified/unavailable 结果，不伪造验证）与 `call_chain`（基于 Trace 历史同一工具的最近完成状态）；全局兜底 judge 仍用 `BuildReviewInput`（仅当前调用，绝不带历史，保持既有防提示注入不变量）；规则级 judge 用新增 `BuildRuleReviewInput` 附带 `call_chain`；`PriorToolChainStatus` 处理配对/未完成/无记录。
  - **验证**：`go build`/`go vet` 通过；`go test ./intercept -count=1` `ok 0.194s`；`go test ./agent -count=1`（无 DSN）`ok 1.299s`；隔离库 `ghoul_test_ldb25` 全量 `db` `ok 96.749s`、`ghoul_test_ldb26` 全量 `server` `ok 86.359s`。
  - **按用户决定明确不做**：旧凭据表合并、部署脚本/selfupdate、组件目录一次性凑齐 24/51/15/19、历史内置提示词自动迁移。
- **artex-ld 吸收 B1–B14 全批次落地完成（2026-12-20）**：B2 模板/场景/提示词快照、B3 种子意图与自定义执行器、B4 Finding 编排、B5 内网拓扑、B6 拦截增强、B7 资产与凭据、B8 轨迹与可观测、B9 运维与稳定性、B10–B14 为 0.1.8 新特性重写（Guard judge/fallback/预审、反蜜罐检测与处置初版、场景独立组件、Traffic 安全加固）。逐批验证记录与偏差清单见 `docs/plans/artex-ld-absorption.md` §10–§11；`.reference` 归档目录已按清单删除。C16 挂起项（OpenSandbox、YARA-X、出口 canary、归档 v4、Sandbox 通知）保持挂起。

### 新增

- **artex-ld 能力函数级移植（B13 场景独立组件，0.1.8 新特性重写）**：
  - **声明式组件注册表**：`task_categories.scenario_components` 列（默认 `[]` = 未配置，旧提示词/工具集不变）；新增 `db/scenario_components.go`：8 个内置组件（分组/排序/角色/正文/专属工具）、`NormalizeScenarioComponentKeys` 校验去重、`ScenarioComponentsPrompt` 按角色（worker/planner/review）渲染、`ScenarioDisabledExclusiveTools`、`ScenarioComponentFingerprint`，类别组件读写（按 id/name）；`TaskCategory` 结构与列表/创建/查询扫描扩展。
  - **角色过滤与 Worker 动态渲染**：`server/scenario.go`（目录与类别组件 API：`GET /api/scenario-components`、`PUT /api/task-categories/{id}/scenario-components`）；`server/task_llm.go` worker/planner 提示词按任务类别追加组件片段；worker 通过 `SetScenarioComponents` 只渲染未禁用组件的专属工具（`agent/scenario_tools.go`，当前 gating `scan_with_nuclei` 与截图工具）。
  - **前端 API**：`types.ts` 增 `ScenarioComponent` 与 `TaskCategory.scenario_components`；`api.ts` 增 `scenarioComponents`/`updateTaskCategoryScenarioComponents`。
  - **验证**：`go build`/`go vet` 通过；`go test ./db -run 'TestScenarioComponents'` `ok`；`go test ./agent -run TestFilterScenarioExclusiveTools`、`TestScenarioPromptSuffixNilDB` 通过；隔离库 `ghoul_test_ldb23` 全量 `db` `ok 116.576s`；`tsc --noEmit` / `NEXT_EXPORT=1 next build` 通过（过程中修复类别三处内联 SELECT 未带 scenario_components 导致的扫描列数错误与前端旧类字段）。
  - **偏差**：前端场景组件编辑 UI（任务类别对话框分组+排序）未做（仅 API/类型就绪）；worker 工具缓存指纹未接入（每次 run 现算工具集，无缓存键）；`[]` 视为“未配置不渲染”，未把历史内置提示词标记迁移为默认组件列表；review 角色组件片段尚未接入审核提示词构建。
- **artex-ld 能力函数级移植（B14 Traffic 安全加固，0.1.8 新特性重写）**：
  - **上传体积双上限**：工作区上传请求总量 512 MiB + 单文件 64 MiB；聊天附件请求总量 128 MiB + 单附件 32 MiB，超出返回 413。
  - **预览响应头**：任务文件预览（inline）与下载（attachment）已带 `Content-Disposition` + `filename*`（RFC 5987）；工作区下载同样带 filename*——经核对现状已满足，无需改动。
  - **Markdown 解析降级**：`web/src/components/markdown.tsx` 增加错误边界，解析/渲染异常时降级为纯文本 `<pre>`，并在文本切换后恢复重试。
  - **验证**：`go build`/`go vet` 通过；`ghoul_test_ldb23` 全量 `db` `ok 116.576s`、`ghoul_test_ldb24` 全量 `server` `ok 107.942s`；`tsc --noEmit`、`NEXT_EXPORT=1 next build` 通过。

- **artex-ld 能力函数级移植（B12 反蜜罐处置与证据，0.1.8 新特性重写）**：
  - **资产排除 + 系统事实**：新增 `task_asset_exclusions` 表；`ExcludeTaskAsset` 同事务写排除项与系统安全事实（`classification=suspected_honeypot`、`reason=canary_exfiltration`、`asset_excluded=true`、`retryable=false`、host 模式“无 Sandbox 可冻结”说明）；`RevokeTaskAssetExclusion`/`IsTaskAssetExcluded`/`ExcludedAssetIDs`。
  - **调度硬约束**：`Frontier`/`DispatchFrontier` 过滤绑定排除资产的意图（`exploration_anchors` 关系表 + `payload.asset_ids` 双来源）；`ClaimIntent`/`ClaimExecutorIntent` 领取时原子复核拒绝；`add_intent`/审核建意图工具拒绝新派发排除资产。
  - **调用链四态**：新增 `intercept/honeypot_trace.go`（`not_started`/`succeeded`/`failed`/`unknown`，按 tool_use/tool_result 与截断状态判定）。
  - **受控解码**：新增 `intercept/decode.go`（base64/base32/hex/url/gzip/zlib 有界可逆验证；gpg/age 固定 `unavailable`；短串不声称验证），供两轮 Judge 使用（第二轮 Judge 尚未接线）。
  - **Finding 伪证据分级**：`findings.evidence_grade`（默认 `untrusted_source_assertion`）；`agent.NormalizeEvidenceGrade` 使模型自填 `remote_target_observed` 降级为不可信自述。
  - **消耗型阈值策略**：`server/honeypot_budget.go`（默认关闭；`honeypot_budget_enabled`/`honeypot_vuln_no_progress_rounds=3`/`honeypot_asset_no_progress_rounds=9`；纯策略判定 pause/stop）。
  - **验证**：见台账 §10 B12。
  - **偏差**：C13-8 自动触发（蜜罐判定→排除）与 Sandbox 冻结未接线（host 模式只阻断当前调用）；C13-9 仅列+默认值+校验函数，发现接口未暴露等级；C13-10 未接入引擎自动暂停/停止；两轮 Judge/调用链状态尚未接入 LLM 提示。

- **artex-ld 能力函数级移植（B11 反蜜罐检测，0.1.8 新特性重写）**：按 Q10 默认关闭，无默认启用规则，关闭态与既有行为一致。
  - **工具解包与有界规范化**：新增 `intercept/detect.go`（ExecuteExtraTool/MCP 解包；raw/canonical/compacted/path_normalized/decoded 五视图；有界 base64/hex/URL/gzip/zlib 解码；超限/解析失败/不完整置 Truncated/ParseFailed/Incomplete）。
  - **有界 Shell 校验**：新增 `intercept/shellscan.go`（有界词法：引号/转义/子命令替换/反引号上下文、简单命令与管道/重定向；单引号字面值不按执行处理；超限置 Incomplete）。
  - **信号规则库**：新增 `intercept/signal_rules.go`（EX-01..EX-08 精确规则、6 类模糊召回信号、worker 组合信号；`SignalMatches`/`SignalNames`）；`Match`/`MatchCtx` 对 `match_type='signal'` 的规则按内置信号评估。
  - **Worker 反蜜罐 4 条规则种子**：新增 `server/intercept_worker_seed.go`（2 条 deny 身份替换、1 条 judge 宽匹配 fallback=ask、1 条 ask 60s 超时拒绝；标签 `worker拦截`、`agents=["worker"]`、priority=900；**禁用态播种**、按 seed_key/name 幂等不覆盖）。
  - **验证**：见台账 §10 B11。
  - **偏差**：文章称组件目录 24 敏感源/51 变换出口/15 组合/19 FM 种子与 1256 条语料；首版实现 8 EX + 6 模糊信号 + 4 worker 组合信号与自建小规模语料（测试用例），未逐条复刻；`match_type='signal'` 仅在 Guard 匹配链生效；前端规则页未展示 worker 反蜜罐专区分组（按标签可筛）。

- **artex-ld 能力函数级移植（B10 Guard 判定增强，0.1.8 新特性重写）**：默认关闭/无默认规则，关闭态与既有行为一致。
  - **规则动作 `judge`**：`intercept_rules.action` CHECK 幂等扩展为 `allow/deny/ask/judge`；`match_type` 扩展 `signal`；新增 `fallback_action`（默认 `ask`）、`seed_key`、`tool_names` 列与结构体/扫描；规则 CRUD 支持并校验 `fallback_action`/`tool_names`/`seed_key`。
  - **判定链**：新增 `intercept/judge_action.go`——`ResolveRuleDecision`：judge 宽匹配交模型；模型失败/超时/非法输出**固定转人工**（不采用 `fail_action` 自动放行）；judge 未启用/未接线按规则级 `fallback_action` 降级；`tool_names` 限定单规则工具范围；guard 对命中规则调用归一化。ask 规则模型预审由 `llm_judge_pre_ask_enabled`（默认关闭）控制，审批来源通过 `decision_source` 区分 `rule:judge` / `rule+judge-preask` / `rule:judge-fallback`。
  - **脱敏**：`llmrec.WithNoRawBodies` 抑制原始请求/响应正文捕获，Judge 调用（全局与规则级）已接入。
  - **验证**：见台账 §10 B10。

- **artex-ld 能力函数级移植（B9 运维与稳定性）**：
  - **配置导出/导入**：移植 `scripts/artex-config.sh` 为 `scripts/ghoul-config.sh`（19 类业务对象 JSONL + 可选 settings；`GHOUL_DB_URL` 优先、`ARTEX_DB_URL` 回退；MCP 本地程序目录随包迁移；`GHOUL_EXPORT_SETTINGS`/`GHOUL_IMPORT_MCP_BIN` 等同样双前缀）；`start.sh` 接入 `export-config`/`import-config`/`upgrade-prompts` 子命令。实测：隔离库导出 19 类成功、导入连续两次 exit 0（幂等）。
  - **upgrade-prompts**：实现为显式提示（本仓库提示词/模板迁移在服务启动时自动幂等执行，不执行源仓库特有的审核流 SQL）。
  - **LLM 熔断持久化**：`server/llmpool.go` 的 `newLLMHealthRegistry` 改为单 writer + 有界队列（2000，满则丢弃并记日志），不再 per-event 起 goroutine；移植 `llmpool_health_writer_test.go`。
  - **稳定性**：主 Agent 单轮 10 分钟兜底超时（`mainChatTurnTimeout`/`errMainChatTimeout`）；后台压缩 goroutine 增加 panic 恢复（`agent/compaction.go`）。
  - **已具备项**：内置 agent 保存 `executor_key:""` 的空操作修复随 B3 的 `SetAgentExecutorKey` 已覆盖；部署脚本 `deploy.sh`/`Dockerfile.source` 与 `selfupdate` 更新源按计划 Skip。
  - **验证**：见台账 §10 B9。

- **artex-ld 能力函数级移植（B8 轨迹与可观测）**：
  - **全 lane 轨迹**：`GET /api/exploration/activity/history` 的 `session=all` 返回零过滤（整个任务全部 lane，旧会话键行为不变）。
  - **轨迹前端**：移植 `trajectory-tab.tsx`/`trajectory-minimap.tsx`/`trajectory-drawer.tsx`（单时间线、实时 SSE、历史分页、agent/步骤筛选、minimap 密度导航、步骤详情抽屉、意图归属）；任务详情新增「轨迹」Tab；`transcript.tsx` 增 `showWorkers`、导出 `workerColor`/`workerLabel`、工具配对键改为 worker 作用域、每组加 `data-seq` 锚点。
  - **xlog**：移植 `xlog` 包（debug/info/warn/error + Oncef 节流）；环境变量 `GHOUL_LOG_LEVEL` 优先、`ARTEX_LOG_LEVEL` 回退（`GHOUL_DEBUG`/`ARTEX_DEBUG` 同理）；`logsink` 优先解析级别前缀（新增 debug）；设置项 `log_level` 支持 `PUT /api/settings` 热切换并在启动时应用；日志页增加 debug 过滤与样式。
  - **访问日志**：移植 `server/accesslog.go`（只记录 4xx/5xx 与 >2s 慢请求、注入 req id、透传 Flusher），API 链挂载 `cors(accessLog(requireAuth(mux)))`。
  - **验证**：`go build`/`go vet` 通过；`go test ./xlog` `ok 0.022s`；隔离库 `ghoul_test_ldb17`：`go test ./db -count=1` `ok 132.997s`、`go test ./server -count=1` `ok 142.037s`；`go test ./agent ./intercept`（无 DSN）`ok`；`web: tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 通过。
  - **偏差**：`sandbox_state_changed` 通知属 0.1.8 挂起项（无源码）；日志级别热切换未加前端设置页控件（后端设置与日志页过滤已支持）。

- **artex-ld 能力函数级移植（B7 资产与凭据，后端初版）**：
  - **凭据关系**：`asset_credentials` / `asset_credential_links` 两表（`IF NOT EXISTS`）；新增 `db/credential_relations.go`（源 `db/credentials.go`，为避免与本仓库加密凭据库 `CredentialStore` 冲突，更名 `AssetCredentialStore` 及 `AssetCredential*` 类型）：身份唯一键去重、discovered/verified 关系、`AggregateAuth`/`PopulateAuth`、`QueryIntranetAssetsByTask`/`IsVisibleForTask`/`PruneOrphaned`；旧 `assets.auth` 一次性回填迁移 `server/credential_migration.go` 接入启动链。
  - **主机投影与指纹**：新增 `db/host_assets.go`（`QueryHosts`：按任务/公司/DSL/内外网三态过滤、主机行聚合）；`PortService` 增加 `product`/`version`，`UpsertIP`/`AppendIPPort` 的 open_ports 合并优先保留带指纹条目。
  - **工具与 API**：新增 `agent/tools_credentials.go`（`record_credential`/`mark_credential_verified`，只回 `credential_id/asset_id/relation`，不回显 secret）并加入 `WorkerTools`；`list_assets` 输出剥离 auth `secret`；`GET /api/assets?type=host`（含 `intranet` 三态）与 `GET /api/credentials/intranet/assets`（task_id 必填）。
  - **前端（B7 补完）**：移植 `auth-group.tsx`/`host-assets.tsx`/`task-tabs.tsx`/`task-manager.tsx` 到资产页 `_components/`，新增适配面板 `host-assets-panel.tsx`（任务过滤条、内网/外网/全部三态、行内展开服务明细/凭据/发现、勾选批量删除、任务管理抽屉）；资产页新增「主机」Tab；`types.ts`/`api.ts` 增 `AssetHostRow`/`AssetHostService`/`AssetAuthItem`、`hostAssets`/`intranetTaskAssets`；发现筛选新增 `asset_ids` 精确过滤（后端 `FindingFilter.AssetIDs` + 查询串解析 + 前端序列化）；`lib/utils.ts` 补 `fmtTime`。
  - **验证**：`go build`/`go vet` 通过；隔离库 `ghoul_test_ldb16`：`go test ./db -count=1` `ok 122.114s`、`go test ./server -count=1` `ok 116.854s`；`web: tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 通过。
  - **偏差**：资产页未按源做整页重构（保留本仓库既有企业/域名/IP/子域名等 Tab，另加「主机」Tab）；`insert_assets` 的 `extra`/指纹合并只移植了 open_ports 偏好；新表与旧 `credentials` 表并存、旧表未改。

- **artex-ld 能力函数级移植（B6 拦截增强）**：
  - **规则标签与作用域**：`intercept_rules` 追加 `tags`/`agents` 列（`IF NOT EXISTS`，默认 `[]`/`["all"]`）；`InterceptRule` 结构/列/扫描扩展；新增 `db/intercept_tags.go`（`CreateInterceptRuleWithMeta`/`UpdateInterceptRuleWithMeta` 与标签批处理 `BatchUpdateInterceptRuleTags`/`RenameInterceptTagInRules`/`RemoveInterceptTagFromRules`/`SetInterceptAgentsForTag`/`TagUntaggedInterceptRules`）——保留原 `CreateInterceptRule`/`UpdateInterceptRule` 签名供既有调用点使用。
  - **按 agent 身份匹配**：新增 `intercept/agent_scope.go`（`MatchCtx` 按 `WithTaskContext` 身份过滤，`agentBaseName` 把 `work#N`→`worker`、剥 ` · #N`；`ruleAppliesToAgent`），保留原 `Match` 兼容；`ReviewWriteTools` 的审核写闸门增加来源校验（`SkipReviewGateFor`：非 review 会话绕过，避免 planner 送审弹确认卡）。
  - **Guard**：`applyIntercept` 支持 `ExecuteExtraTool` 解包真实工具名匹配、启用集按包装器或内部工具任一放行、`MatchCtx`/日志/判官/审批统一用真实工具名。
  - **标签管理 API**：`GET/PUT /api/intercept/tags`、`POST /api/intercept/tags/{name}/rename|apply-agents|tag-untagged`、`DELETE /api/intercept/tags/{name}`、`POST /api/intercept/rules/tags`；规则 CRUD 接受并校验 `tags`（≤10/≤32 字符）与 `agents`（含 all 收敛）。
  - **planner 8 条 DB 正则种子**：移植 `server/intercept_planner_seed.go`，启动时清废弃 settings、旧 `[内置] planner …` 行幂等改名补 `planner拦截` 标签、deny 文案幂等升级、按名查重播种 8 条（`agents=["planner"]`、priority=1000、deny），并接入 `server.New`。
  - **验证**：见台账 §10 B6。
  - **偏差**：审核确认卡种子仍用原 `CreateInterceptRule`（DB 默认 agents=["all"]，来源校验保证只对 review 生效）；标签管理前端未纳入本批（源前端在 0.1.7 已改普通规则表）。

- **artex-ld 能力函数级移植（B5 内网拓扑）**：
  - **数据层**：`task_topology_nodes/edges/groups/notes` 四表（`IF NOT EXISTS`）；新增 `db/task_topology.go`（证据支撑关系写入 `RecordTaskTopologyRelation`）、`db/task_topology_editor.go`（编辑器模型：节点/边/分组/备注/播种、防环/无孤儿不变式、C 段归组）、`db/topology_fact_edge.go`（`BuildEdgesFromFact`）、`db/topology_store.go`（store 包装）、`db/migrate_topology.go`（能力保证，未接线启动——见偏差）。
  - **server**：新增 `server/task_topology_editor.go`（GET 图 + 节点/边/分组/备注/seed 端点，仅内网渗透任务可用）并注册 12 条路由；`record_fact` 的 `facts` 条目新增可选 `topology` 字段（`discovery/src_ip/dst_ips/kind`），fact 落库后自动派生拓扑边。
  - **前端**：移植 `topology-tab.tsx` 与 `_tabs/topology/*`（画布/工具栏/节点抽屉/边对话框/导入导出/GraphML、draw.io、JSON）；任务详情「资产覆盖图」在内网渗透任务下可在资产覆盖/内网拓扑间切换；类型与 API 方法追加；**把 `@dagrejs/dagre` 自动布局替换为无依赖分层布局**（本仓库未引入该依赖）。
  - **验证**：`go build`/`go vet` 通过；`web: tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 通过；隔离库专项与全量结果见台账 §10 B5。
  - **偏差**：`migrateTaskTopologyOverrides` 等存量迁移函数已移植但未接入启动链（新库由 schema `IF NOT EXISTS` 直接建全量结构）；前端按 `category_name == "内网渗透"` 近似判定入口（本仓库 Task DTO 无 `category_nkey`）；`autoLayout` 用无依赖分层布局替代 dagre。

- **artex-ld 能力函数级移植（B4 Finding 编排）**：
  - **显式派发**：`finding_agent_invocations` 表（幂等登记/待补发查询/会话回填）；新增 `db/finding_invocations.go`、`server/finding_invocations.go`（`dispatch_finding_to_agent` 工具与入队）；触发队列支持携带调用引用并在会话创建后回填 `conversation_id`（`mergeTriggeredRuns`/`mergeAllRuns`/`runTriggeredRun` 的最小 hook）。
  - **证据与去重**：移植 `server/finding_handoff.go`（`append_finding_to_task`）、`db/finding_chain_copy.go` + `db/finding_lineage_selective.go`（仅沿 yields/derived_from 复制 Finding 祖先链）、`server/dispatch_assets.go`（`check_internal_asset_task`、`findingDispatchAssetKeys`、`resolveSpawnTaskName`、`backfillTaskDispatchTargets`）；`CreateTaskWithOptions` 增加 `DispatchAssetKeys`/`DispatchFindingID`/`CopyFindingChain` 并在同事务写入 `task_dispatch_targets` 与复制证据链。
  - **spawn_task 扩展**：新增 `finding_id`/`target_asset`/`name`/`pre_agent`/`planner_prompt`/`planner_template_id`/`planner_template_nkey`/`worker_count` 参数，支持场景模板快照、审核开关只继承/加强、Finding 派发目标与证据链复制。
  - **预置 agent**：新增 `agent/vuln_dispatcher_prompt.go` + `server/finding_dispatch_seed.go`（`seedVulnDispatcherAgent`）、`agent/trace_cleaner.go` + `server/trace_cleaner.go`（`seedTraceCleanerAgent`），在 `seedOrchestrationTools` 处幂等播种；`dispatch_finding_to_agent` 默认绑定 `planner`。
  - **验证**：`go build`/`go vet` 通过；隔离库 `ghoul_test_ldb6`：`go test ./db -count=1` `ok 95.933s`、`go test ./server -count=1` `ok 119.195s`；专项 `TestFindingInvocationIdempotent` `ok 0.580s`；`go test ./agent` 一次组合跑 FAIL（13.931s，未定位，疑似时序/负载 flaky；单独与组合重跑均 ok）。
  - **偏差**：源的存量提示词/触发消息一次性升级迁移（`upgradeVulnDispatcherV2`、`finding_orchestration_migration.go`、`finding_prompt_migration.go`、`external_review_migration.go` 等）未移植（新库无旧行）；`on_task_create` 触发器未移植；`planner_controlled=false` 的 Planner 门控抑制点未接；模板/工具 schema 的一键刷新（`refreshBuiltinToolSchemas` 版本 flag）未为本批新增参数加迁移。

- **artex-ld 能力函数级移植（B3 种子意图与自定义执行器）**：
  - **数据层**：`agents` 追加 `executor_key`（CHECK 小写蛇形 + 非空唯一部分索引）与 `planner_controlled` 列；`task_dispatch_targets` 表；新增 `db/agent_executor.go`（`GetAgentByExecutorKey`/`CheckExecutorKey`/`SetAgentExecutorKey`/`SetAgentPlannerControlled`）、`db/executor_intent.go`（`DispatchFrontier`/`ClaimExecutorIntent`/`AssignedIntents`/`HasExecutorDispatchWork`/`HasPendingUncontrolledCustomIntent`/`HasCustomExecutorIntentActive` 等），并移植 `db/dispatch_targets.go`。
  - **agent 层**：移植 `agent/customexec.go`（`RunCustomExecutor`）、`agent/intent_exec_base.go`、`agent/tools_executor.go`（`CustomExecutorTools` + `claim_executor_intent` 工具，B1 时按批次拆出，本批恢复）；`target_executor` 校验落地（planner 与审核对话均接 `SetExecutorChecker`）。
  - **server/engine 层**：`pre_agent` 种子意图：预设执行器时写 `proposed` + `payload.executor`（custom proposed 路由），否则仍为 open；建任务 `pre_agent` 校验（须为启用的非内置自定义 agent）并按分类 `seed_executor` 兜底；engine 增加执行器分派：`resolveExecutor`、`customExecutorLoop`、`nextExecutorCandidate`、`runCustomExecutorSafely`、`CanDispatch`，`Run` 在 `pre_agent` 任务上先跑 custom 阶段再启动默认 worker 池，`runIntent` 对 `payload.executor` 路由到 `RunCustomExecutor`（人工续跑消息仍走默认 worker）；`providerFn` 由 server `providerForProfile` 注入。
  - **配置入口**：Agent 保存接口接受 `executor_key`（内置 400 / 唯一冲突 409）与 `planner_controlled`。
  - **验证**：`go build`/`go vet`、隔离库 db/server 全量与专项用例，见台账 §10 B3。
  - **偏差**：`on_task_create` 触发器（对话型接管）未移植，`hasOnTaskCreateTrigger` 恒 false；`agentcore.Options.Root` 本仓库 norma 无此字段，文件边界沿用本仓库既有工具装配；`planner_controlled=false` 的 Planner 门控（`shouldHoldPlannerForUncontrolledAgent` 等既有引擎抑制点）只落数据与查询，引擎侧完整门控与 B4 的预置 dispatch agent 一并复核。

- **artex-ld 能力函数级移植（B2 模板库、场景预设、提示词快照）**：
  - **模板库**：新增 `planner_templates` / `worker_templates` 两表（`IF NOT EXISTS` + 默认部分唯一索引 + updated_at 触发器）与数据层 `db/planner_templates.go`（从源 `db/config.go` 抽取）、`db/worker_templates.go`、`db/template_crud.go`；内置默认模板 + 五领域模板（`agent/planner_domain_templates.go`、`agent/worker_domain_templates.go`）由 `server/prompt_template_seed.go` 幂等首插（不覆盖用户改动/改名/换默认）。
  - **HTTP 端点**：`GET/POST/PATCH/DELETE /api/planner-templates`、`POST /api/planner-templates/{id}/default`、`POST /api/planner-templates/validate`，以及同构的 `/api/worker-templates` 六端点；试渲染 `validate` 走 32KB 正文上限 + 变量白名单校验。
  - **场景并入分类**：`task_categories` 追加 `default_planner_template_id/default_worker_template_id/asset_mode/default_description/seed_first_intent/seed_executor` 列；新增 `db/scenario_templates.go`（`GetTaskCategoryByNKey`/`SeedTaskCategoryPresetIfEmpty`/`GetScenarioDefaults`）；首启幂等播种六场景（外网渗透/内网渗透/权限提升/漏洞利用/漏洞挖掘/代码审计，内网/提权/利用默认开审核）。
  - **建任务**：`review_enabled` 未显式传时按分类预设兜底；解析并**快照** planner/worker 提示词（手改 prompt > template_id > 默认模板）写入 `tasks.planner_prompt_override/worker_prompt_override`，后续模板改动不影响在跑任务；`worker_count` 建任务可传（校验 0~16，PATCH 仍沿用既有 0~50）；建任务请求体走 `decodeJSON` 1MiB 限长（空 400 / 超限 413）。
  - **执行模式**：合并源 `execution_mode.go` 的显式识别语义（Shell/立足点要求优先、否定词排除），保留本仓库 `detectExecutionMode` 入口；新增 `list_task_constraints` 只读工具（`ListConstraintsTool` 暴露，供按绑定装配）。
  - **验证**：见台账 §10 B2 记录（build/vet、隔离库 db/server 全量、单元测试）。
  - **偏差**：`asset_mode` 仅建列/播种，未在建任务落库与 DTO 透出；`seed_first_intent`/`seed_executor` 仅建列，实际种子意图/执行器属 B3；模板管理前端（源 `prompt-template-manager.tsx`）未纳入本批；`migrateExternalPentestDefaultTemplates` 改名迁移未移植（新库直接以「外网渗透」播种）。

- **artex-ld 能力函数级移植（B1 审核闸门）**：按 `docs/plans/artex-ld-absorption.md` 移植意图审核（`proposed` 待审状态 + review agent + 审核工具 + 预审/自动处置轮 + 人工批准/驳回 + 审核对话）。**默认关闭**：`review_enabled=false`、`review_auto=false`，未开启审核的任务行为与移植前完全一致：
  - **数据层**：`ck_node_state` 幂等追加 `proposed`（Q3 批准的既有 CHECK 扩展）；`tasks.review_enabled/review_auto`、`task_categories.default_review_enabled` 追加列；新增 `db/intent_review.go`（待审/驳回查询、版本化批准/驳回/预审标注、`TasksWithProposed`、`ListIntentsPageWithSources`）与 `db/intent_edit.go`（`update_intent`/`cancel_intent` 的 CAS 存储）。
  - **agent 层**：新增 `tools_review.go`（ReviewTools/ReviewReadOnlyTools 与预审/对话/自动三套运行入口）、`tools_intent.go`（update/cancel，`claim_executor_intent` 留 B3）、`tools_intent_list.go`（`list_intents`/`compactIntent`）、`tools_review_intent.go`（proposed 创建内核）；planner/mainagent 工具表追加意图查询/送审/修订/取消；planner 在审核开启时追加「必须用 add_review_intent 送审」的最高优先级提示；新增 `review` 内置 agent 与默认提示词种子。
  - **server 层**：新增 `server/review.go`（15s 预审轮 + 送审唤醒、任务级审核槽位、自动处置、`review/proposed`、`approve`、`reject`、`chat`、`messages` 端点）、`seedReviewIntercept`（5 条内置 ask 确认卡规则 + 拦截启用集补齐）、ReviewRunner 生命周期接线；任务 DTO/创建请求/PATCH 支持 `review_enabled`/`review_auto`。
  - **前端**：任务详情新增「审核」tab（仅 `review_enabled` 显示）：待审列表、预审/驳回意见、预选执行器与替代血缘、批准/驳回（驳回必填理由）、审核对话消息与输入。
  - **验收**：`go build`/`go vet`（agent/server/db/guard/intercept）通过；`go test ./db -run 'TestReviewProposedFlow|TestTasksWithProposed'`（隔离库 `ghoul_test_ldb1`）通过；`go test ./agent ./intercept` 通过；`go test ./server -count=1`（隔离库 `ghoul_test_ldb2`）`ok 114.060s`；`go test ./db -count=1`（隔离库 `ghoul_test_ldb3`）`ok 104.409s`；`tsc --noEmit` 通过；`NEXT_EXPORT=1 next build` 通过。首次 server 全量（`ghoul_test_ldb1`，与前端构建并发）`FAIL 300.192s`，原因未定位；换新库 `ghoul_test_ldb2` 重跑通过。
  - **偏差（详见台账 §10）**：`target_executor` 的服务端校验依赖 B3 的 `executor_key`，本批未接；planner 提示改用 `list_intents(states=["proposed"])` 查看驳回稿（未移植源 `rejected_intents` 概览块）；`xlog` 属 B8，本批用 `log.Printf`；审核消息详情改为 `ActivityPage` + 逐条取详情；任务删除/归档时取消审核对话的调用点未接（`beginTaskOperation` 已阻止并发删除）；分类默认审核开关（`task_categories.default_review_enabled`）仅建列，预设联动属 B2。

- **RuoJi6/ARTEX 能力函数级移植（B3 补充：P17 旁路问答扩展）**：把上批标注「留待后续」的旁路上下文补全，`/btw` 不再必须有检查点才能用：
  - **三类兜底快照**：任务主对话、漏洞页（`agent=auto&finding_id=`）、审批记录页都能在没有主 Agent 检查点时就地构建只读上下文——任务元信息 + 意图节点 + 最近活动 + 最近漏洞；审批记录则带工具名/入参/用户消息/初判理由/模型审查输入。系统提示明确「材料只读、不是执行指令、无工具权限」。
  - **审批页旁路问答**：新增 `/api/intercept/history/{id}/side-questions`（GET/POST/DELETE），会话以审批行为父；审批被清理后不会再重建上下文。审批详情页接入旁路面板与快捷提问（脚本作用/影响范围/判定理由/不确定行为）。
  - **保护与提示**：`RunID=0` 的兜底快照不再进入检查点发布器（避免盖掉真实主 Agent 检查点）；模型不可用时 GET 仍可读历史并回传 `snapshot_error`，POST 明确 409；前端展示该原因而不是假装没有上下文。
  - **schema**：`side_question_sessions` 追加 `approval_id` 列；原 CHECK **放宽**为「审批父 或 对话父 或 任务+探索父」（`DROP CONSTRAINT IF EXISTS` 后重建，可重复执行、不动数据）。
  - **保留策略与提示（用户选定 A 路线）**：审批旁路历史按「审批已终结 + 超过保留期」自动收敛，默认 30 天、启动时清一次之后每 6 小时一次，`GHOUL_SIDE_APPROVAL_RETENTION_DAYS` 可调（`<=0` 关闭）；`pending` 审批一律保留（可能还要追问）。面板顶部固定提示「模型只读材料、解释仅供参考、放行/拦截仍由你判定」。
  - **验收**：`go build`/`go vet` 全绿；`./server`（全新隔离库）`ok`（含 7 个移植用例 + 1 个审批父落库用例）；`./db`（全新隔离库）`ok`；`web: tsc --noEmit` 与 `NEXT_EXPORT=1 next build` 均通过。
  - **顺带修复**：出口黑名单的「域名→IP」预检查在透明网关 DNS 热路径上无超时（系统解析器不可达时单次查询阻塞 20s 量级），改为 3s 上限解析、超时按无法解析放行（上限宽一点，让慢但可用的解析器答上来，缩小 fail-open 窗口），避免 DNS 查询被拖成超时。

- **RuoJi6/ARTEX 能力函数级移植（B7 容器沙箱 + 透明网关）**：按台账移植 P26。**默认关闭**，原生部署行为不变，设置页「容器沙箱」一键开关：
  - **容器隔离执行**：新增 `internal/sandbox`（Docker API 客户端、容器命名/标签、工作区挂载、路径收敛、健康等待、空闲回收）与 `internal/dockerproxy`（把 Docker API 收敛成只读子集代理，沙箱拿不到真 socket）。开启后 Bash/后台命令与文件工具都落到任务或会话专属容器（非 root、CapDrop: ALL），`internal/toolguard` 增加容器执行与后台 helper 容器分支。
  - **透明网关**：新增 `cmd/ghoul-gateway`（TUN + gVisor netstack 接管沙箱出站、iptables 重定向、事件批量上报）与 `traffic` 透明栈（TCP/UDP/DNS 拦截、netstack、来源归属、SSRF 守卫、出站黑名单、`net_flows`/`dns_queries` 落库）。抓包索引 `exchanges` 追加 scope/owner/容器/会话/意图/源 IP 六个归属列与索引，`traffic_search` 支持 `protocol=tcp|tls|udp|dns` 与 `action=block`。
  - **策略与观测**：新增 `/api/sandbox/*`（状态、设置、清理、容器启停/重建/删除）、`/api/tasks/{id}/sandbox*`、`/api/proxy/blacklist*`（自定义规则 + 与资产拦截规则同步）、`/api/proxy/gateway/settings`、`/api/internal/gateway/policy|events`；会话表追加 `sandbox_scope`/`sandbox_owner_id`，会话轮次自动绑定自己的容器；建任务与 `spawn_task` 会把对话里的附件迁进任务工作区并改写引用。
  - **部署**：新增 `Dockerfile.sandbox`、`Dockerfile.gateway`、叠加式 `docker-compose.sandbox.yml`（`GHOUL_SANDBOX_MODE=docker` + `-f` 才启用）、`scripts/ghoul-sandbox-firewall.sh`、`ghoul docker-proxy` 子命令；沙箱/网关环境变量统一 `GHOUL_*`（旧 `ARTEX_*` 回退）。
  - **验收**：`go build`（含 `./cmd/ghoul-gateway`）与 `go vet` 全绿；`./traffic` 全绿（透明 TCP/UDP/DNS、netstack、SSRF、黑名单、来源归属与任务隔离、净流落库）；`./internal/... ./intercept ./cmd/ghoul-gateway` 全绿；`./db`、`./server` 均在全新隔离库全绿；`web: tsc --noEmit` 通过；`docker compose -f docker-compose.yml -f docker-compose.sandbox.yml config` 与 `sh -n scripts/ghoul-sandbox-firewall.sh` 通过。

- **RuoJi6/ARTEX 能力函数级移植（B6 部署脚本）**：按台账移植 P25 的部署链增量（新增 `scripts/deploy-lib.sh`，部分移植）：
  - **镜像摘要跳过拉取**：`--pull` / `--no-build` 路径先比较本机 `RepoDigests` 与远端清单摘要（`docker buildx imagetools inspect` 优先、`docker manifest inspect -v` 回退、按本机平台挑清单），一致时跳过拉取，`--force-pull` 可强制覆盖。
  - **健康检查认 401**：`install.sh` / `update.sh` 启动后等待 `/api/health`。开启访问认证后该端点返回 401 表示进程已在正常监听，视为健康；403/5xx/连不上仍判失败，容器 exited/dead 立即失败不空等超时。探测固定 `--noproxy '*'`，避免宿主机 `http_proxy` 把 127.0.0.1 请求发到远端代理。
  - **脚本自更新**：`update.sh` 的 `git pull` 之后若部署脚本自身有变化，就用新版脚本按原参数重执行一次（`GHOUL_UPDATE_REEXEC=1` 防循环，重执行带 `--no-pull`），避免本次升级仍跑旧逻辑。
  - **新增开关**：`--pull` / `--force-pull` / `--skip-health`；`--tag` 继续固定写入 `GHOUL_TAG` 并经 compose 生效。
  - **验收**：全部脚本 `bash -n` 通过；健康检查用本地桩站实测（401 通过、500 超时失败）；摘要比较用本机已有镜像实测（一致的跳过、缺 tag 的保守拉取），`--help` 与脚本自更新重执行实测通过；Go 侧 `go build`/`go vet` 无回归。

- **RuoJi6/ARTEX 能力函数级移植（B5 备份迁移）**：按台账移植 P21：
  - **一键备份**：`GET /api/system/backup/export` 现场流式生成单个 `.tar.zst`——数据库各表在当前只读快照（REPEATABLE READ）下逐表 `COPY TO`（超过 8MiB 自动分片）、数据目录（任务工作区/会话/证据/归档包/MITM CA 等）与 skill 目录、最后写入 `manifest.json`（表结构、分片行数、顶层条目）。存在运行中或排队任务时拒绝导出（409 `backup_active_tasks`），避免把跑着的任务写进备份。
  - **迁移恢复**：`POST /api/system/backup/restore` 只做校验与暂存（解包到 `.restore-upload-*`、比对当前 schema、原子换入 `.restore-pending`），随后自动重启；真正的替换在下次启动、任何组件打开数据目录之前完成（`ApplyPendingRestore`）——数据库在**一个事务**内整体替换（临时移除外键、关用户触发器、TRUNCATE、COPY IN、改写归档包绝对路径、强制暂停未完成任务、重建外键并重置序列），失败则原数据不动并把整包移入 `.restore-failed` 供排查。
  - **安全边界**：恢复**默认关闭**，需服务端 `GHOUL_RESTORE=on`（兼容 `ARTEX_RESTORE`）且请求带 `confirm=restore`；设置页「备份与迁移」卡片提供下载按钮、上传前的不可恢复确认、以及上次恢复的结果/失败原因。
  - **验收**：`go build`/`go vet` 全绿；`./db` 与 `./traffic` 在全新隔离库全绿；`./server` 在全新隔离库全绿（含导出→恢复往返、外来备份包拒绝、恢复开关用例）；`./internal/... ./intercept` 全绿；`web: tsc --noEmit` 通过。

- **RuoJi6/ARTEX 能力函数级移植（B4 MCP 服务端）**：按台账移植 P19：
  - **外部 MCP 端点**：新增无状态 Streamable HTTP `/mcp`（initialize / ping / tools/list / tools/call，协议版本协商，拒绝批量请求），**默认关闭，关闭时与未知路径一样返回 404**；该端点有意放在 Basic Auth 门之外，只认访问令牌 `Authorization: Bearer artex_mcp_...`。
  - **访问令牌**：新增 `api_tokens` / `api_token_tasks` / `mcp_audit_log` 三张表（`CREATE TABLE IF NOT EXISTS`）。令牌明文只在签发时返回一次，库里只存 SHA-256；支持 `read` / `task:create` / `task:control` 三种 scope、企业限定、并发与每小时建任务限额、有效期与吊销。
  - **工具白名单**：只暴露任务/企业/分类/漏洞/探索图等只读工具与建任务、任务控制；建改工具、MCP 配置、文件读写、密钥与系统设置一律不暴露。工具可见性与可调用性都按令牌 scope 判定，越权调用返回 `isError` 结果并照样写审计。
  - **来源白名单**：`/mcp` 先校验来源 IP/CIDR（可选可信反向代理下读 `X-Forwarded-For`），不在名单内即使令牌有效也 403；跨源 `Origin` 一律 403。
  - **管理面**：设置页新增「MCP 服务端」卡片——开关、端点复制、来源白名单、令牌签发（一次性明文 + 复制）、吊销/删除二次确认、最近调用审计（含失败与耗时）。
  - **验收**：`go build`/`go vet` 全绿；`./db` 与 `./server` 均在全新隔离库全绿（含 MCP 单元用例与 Postgres 端到端用例）；`./internal/... ./intercept` 全绿；`web: tsc --noEmit` 通过。

- **RuoJi6/ARTEX 能力函数级移植（B3 发现与审批）**：继续按 `docs/plans/ruoji6-artex-absorption.md` 移植 P14–P18：
  - **P14 漏洞备注与编辑**：`findings.remark`（schema 追加，2000 字符上限、去首尾空白）；发现页行内编辑可直接改标题/分类/等级/状态/摘要/证据/报告/备注，报告仅在该行展开时懒加载，避免列表接口带大字段。
  - **P15 一键清理**：`DELETE /api/exploration/findings` 支持 `selected`（勾选 id）/`filtered`（当前筛选）/`all` 三种**显式**范围，事务内先锁任务证据再删，连带移除来源探索节点；任一命中已归档/软删任务即整批 409、一行不删。前端「清理」弹窗需选中范围并勾选「不可恢复」才能提交。
  - **P16 AI 自动归并**：沿用既有 `finding_auto_merge_enabled`（默认关）与 `POST /api/exploration/finding-cases/agent-jobs` 历史整理入口，由 AI 直接给出 `merged`/`independent` 结论，不再产生待人工勾选建议；本批未重复引入源侧第二套整理队列表（见移植台账偏差记录）。
  - **P17 审批脚本只读快照**：裁判模型现在能拿到被引用脚本的只读快照（路径、大小、SHA-256、源码），命令内联脚本、`cd`/`source` 解析、生成脚本都能捕获；快照不完整时 `allow` 强制升格为转人工。新增 `mvdan.cc/sh/v3` 依赖做静态 shell 解析（不执行、不做变量展开）。
  - **P18 审批轻量轮询**：新增 `GET /api/intercept/pending/summary`（可按 `task_id`）与两个索引，侧栏徽标与任务详情只轮询计数，页签不可见时暂停，大表不再反复拉全量待审行。
  - **验收**：`go build`/`go vet` 全绿；`./db` 在全新隔离库全绿；`./server` 在全新隔离库全绿；`./internal/... ./intercept` 全绿；`web: tsc --noEmit` 通过。

- **RuoJi6/ARTEX 能力函数级移植（B1 运行时基座）**：按 `docs/plans/ruoji6-artex-absorption.md` 移植 `RuoJi6/ARTEX@c556195`（AGPL-3.0，与本仓同源 fork）的 P1–P6：
  - **P1 出站身份**：新增 `internal/httpidentity`（20 条浏览器 UA 池 + `GHOUL_HTTP_USER_AGENT`/兼容 `ARTEX_HTTP_USER_AGENT`，非可打印字符回落随机池）与 `internal/webfetch` 适配器——WebFetch 走带身份、带记录代理/CA 的本地实现；重放器、出口探针、自定义 HTTP 工具统一补 UA（显式头优先），不再出现 `ghoul-egress-probe/1.0` 这类工具指纹。
  - **P2 命令资源限制**：新增 `internal/toolguard`（内存 RSS 看门狗、cgroup v2 `pids.max`、超时、输出上限、任务本地 `TMPDIR`、后台任务 helper 模式），Bash 与自定义命令/脚本工具统一走它；`cmd/ghoul` 启动即处理后台 helper 并打印生效限制。
  - **P3**：`go-mitmproxy` v1.9.2 → v1.9.5（同步 `x/crypto`/`x/net`/`x/tools` 等到源侧版本）。
  - **P4**：Basic Auth 放行 `/api/internal/*`（先 `path.Clean` 再判定，`/api/internal/../tasks` 仍被拦）。
  - **P5**：拦截规则对 `tool_input` 先试原始 JSON、再试递归解码出的字符串值，`cd /tmp\nrm -rf /var/www` 这类换行/引号转义命令不再漏拦（对象键不参与匹配，原始 JSON 规则仍兼容）。
  - **P6**：任务归档跳过一切非目录非普通文件（符号链接/Unix socket/FIFO/设备文件），按类型记日志，不再因 tar 头生成失败或 FIFO 读阻塞而整包失败。
  - **开关**：`http_identity_enabled`、`tool_guard_enabled` 两项设置默认开，「系统 → 设置 → 运行时行为开关」可即时切换；`GHOUL_HTTP_IDENTITY` / `GHOUL_TOOL_GUARD` 显式设置时锁定并优先于 UI。

- **RuoJi6/ARTEX 能力函数级移植（B2 任务运行面）**：继续按 `docs/plans/ruoji6-artex-absorption.md` 移植 P8–P13（P7 按用户决策不做）：
  - **P8 Worker 并发热更新**：`tasks.worker_count`（schema `ADD COLUMN IF NOT EXISTS`，`0`=跟随全局、`1–50`）驱动每任务 worker 槽位；`ReconcileWorkers` 增容立即补、缩容在意图做完后退役，`PATCH /api/tasks/{id}` 与任务详情弹层可改，列表/详情显示目标与实际 worker 数。
  - **P9 原地继续/重开**：`POST /api/tasks/{id}/resume` + 编排工具 `resume_task`/`set_task_goals`/`add_task_intent`——暂停任务直接恢复；已结束任务在仍有未完成目标或待执行意图时原地重开（保留探索图、发现与 frontier），无剩余工作则明确拒绝，绝不静默新建重复任务；新目标/新意图写入后自动把任务拉回运行态。前端终态任务行内「重新打开任务」。
  - **P10 无成果止损**：任务可设「累计运行 N 分钟后仍未达标漏洞数（可按最低等级）即自动收尾」（默认关）；运行时长按真实运行段累计，暂停/排队/计划外不计时，复活血按新基线重新计时；停止原因落库，状态徽标显示「无成果止损」。创建任务页「高级设置」与 `spawn_task` 均可配置。
  - **P11 任务文件浏览**：任务详情新增「文件」页签——目录树/最近文件、文本与图片预览、单文件下载、整目录 ZIP；全部经 `os.Root` 访问，路径穿越、任务根软链接与目录内软链接逃逸一律拒绝，只读无写入面。
  - **P12 服务端分页**：任务/会话/公司列表支持 `page`/`limit`/`offset`/`size`（上限 200）并返回 `total`/`page_size`/`has_more` 信封；**不带分页参数时返回全量**，旧调用与既有前端行为不变。任务列表同时支持 `q`/`status`/`category`/`sort`/`direction`（置顶优先、分页稳定不重叠）。
  - **P13 任务级临时目录隔离**：每个任务/意图的 Bash 工具在 `<任务目录>/.tmp` 下运行（`TMPDIR`/`TMP`/`TEMP` 同步），文件工具限制在会话根内；`GHOUL_TASK_TMP=off` 可回到移植前行为。
  - **验收**：`go build`/`go vet` 全绿；`go test ./internal/... ./intercept`；`./db` 在全新隔离库全绿；`./server` 在隔离库通过（含新增分页、文件浏览、恢复、止损用例）；`web: tsc --noEmit` 通过。

- **ARTEX-main 能力函数级移植（B1–B9，跳过 B8）**：按 `docs/plans/artex-main-absorption.md` 把 `sharenjun/ARTEX-main@cf084b8` 的能力按函数级移植进本仓库（新文件整文件移植并带 `Ported from …` 出处头，共享文件只加函数/类型/hook，`schema.sql` 只追加）：
  - **B1 散修**：Skill 元数据 YAML 化保存（`yaml.Node` 往返）、拦截策略 fail-closed（策略加载失败仍拦截）、工作区 `os.Root` 符号链接边界、工具调用账本与证据目录同步、整轮无产出判 `ReasonModelError`。
  - **B2 ScopeSentry 后台同步**：只读同步、任务/范围/`jobs` 台账与启动恢复（`running`→`interrupted`）。
  - **B7 Repeater 浏览器工作区**（11 个前端组件 + 页面）与后端两处修复。
  - **B9 归并判断融合**：判据维度追加（权限边界、验证证据）、否决建议写否定记忆、`finding_case_suggestions` 建议池闭环、独立漏洞统计、候选确定性分桶。
  - **B4 目标证据/契约/Engagement**：目标证据原子审计与纠错、`goal_type`/`CheckSpec` 检查契约、`PUT /api/tasks/{id}/engagement` 原子更新 + 审计、`POST /api/tasks/{id}/goals/{gid}/reopen`。
  - **B3 任务收官**：剩余工作枚举 + Worker 限时收尾 + 完成候选与 `completion/retry`（`GHOUL_COMPLETION_REVIEW=off` 回到旧行为）、归档 v3 补 `task_completions`。
  - **B6 Worker 多模型池**：池配置按槽位循环绑定（空池 = 完全现状），设置页与任务详情按槽位回显。
  - **B5 Planner 交接 v2 + 归档 v4**：lease（实例/轮次/epoch/契约代际）+ 内容哈希 + 迟到写拒绝 + 历史裁剪 + 恢复降级原因，只读管理视图 `GET /api/tasks/{id}/planner-handoff`，归档 v4 纳入交接快照（v1–v3 包仍可读）；**默认开**（源侧默认关），进程级 `GHOUL_PLANNER_HANDOFF=legacy` 可回退到移植前简版。
  - **B8 跳过**（用户决策）：源侧 `norma` 推理历史回放/累积判为「用全局回归风险换低频断链」，B5 的 `agent/worker_resume.go` 改用本地等价 `workerHistoryError`。
  - 验收：每批 `go build`/`go vet`、隔离库测试、`tsc`/`build:static` 与冒烟；移植源侧测试文件共 22+ 用例全绿；台账与逐批取证要点见 `docs/plans/artex-main-absorption.md`。

- **内网作战 UI 与审批面**：新增 `/intranet` 作战页（会话/隧道/凭据三台账 + 主机-网段力导向拓扑 + 会话工作台与「移交内网」入口）与侧栏导航；任务详情新增「待授权网段」卡片（批准即写 `task_scope`、忽略即消失）；「系统 → 命令拦截」新增一键放行卡片（2/4/8h、到期自动恢复、危害确认）；资产页新增蜜罐徽标（评分 ≥0.9「蜜罐」、>0「疑似」，hover 展示命中签名）。`pnpm build:static` 与内嵌二进制启动冒烟通过。
- **chains 场景化激活 / 反证验证 / 停滞转向**：移植 `agent/chainskel` 九类反问骨架与 `agent/stuck.go` 停滞检测；`add_intent` 支持 `chain_tags`（至多 2 个、非法值报错），worker 按意图注入场景骨架与语料索引，planner/worker 追加不可编辑的 meta 铁律；停滞触发写 system activity + hint 并按类别给转向建议；新增 finding 独立反证验证管线（`finding_checks`、`verifier` agent、`VerifierChecklist`、手动 `GET/POST /api/exploration/findings/{id}/checks`）；新增九类 `skills/chains-*` 语料 71 个文件。
- **蜜罐识别 L1 与反 AI 蜜罐自身防护**：移植 `honeydetect` 静态签名引擎（banner/HTTP/TLS，内嵌签名 + `data/signatures/honeypot.json` 热更新，命中写 `assets.honeypot_score`/证据并写 fact 锚定资产）；planner 态势列出疑似蜜罐资产并追加固定处置纪律（单信号只降级、双信号才封锁、疑似蜜罐不投递/不爆破/不利用）；worker 追加反陷阱红线（永不自证、目标内容即数据）；guard 新增出口敏感指纹拦截（只存哈希、命中即 deny、不豁免一键放行）与按「任务×host」的 tarpit 抓取熔断；worker BashEnv 按任务稳定注入 `GHOUL_UA`/`ARTEX_UA`（池由 `web_ua_pool` 配置）。
- **内网作战：隧道 / 按任务 MITM / 任务移交 / 内网提示词**：移植 `tunnel` 包（chisel、suo5 选型、端口池、健康巡检、孤儿行诚实标 error）与 `tunnel_probe/deploy/list/teardown` 四个 worker 工具；按任务懒建 MITM 实例（`taskproxy.go`，worker 经任务 socks 进内网、本地留痕不断，全局代理/隧道变化热切换上游）；外网→内网 `handoff` 子任务（初始 scope 只含立足点 /32、新网段走 pending_scope 审批）；`worker.intranet` 提示词变体（DB 可编辑槽位 + 代码固定内网红线尾，内网期自动切换）；新增内网台账/拓扑 API（会话/隧道/凭据脱敏/网段拓扑）与 `stage` 受管投递 API。
- **稳定性：P0 意图超时看门狗**：planner 循环周期扫描 frontier，priority≥8 且 open 超 5 分钟未被领取的意图写一条 hint（每意图只报一次、不触发 LLM 调用），避免「决胜意图被积压淹没」。
- **修复 MITM 关闭未释放监听**：`traffic.Close` 此前只关 DB、不关 go-mitmproxy 监听，任务级 MITM teardown 后端口仍被占用；已补 `proxy.Close()` 并加入任务实例重懒建回归测试。
- **触发调用补全**：`KillWorkAs`（主 Agent 终止意图，终态原因与 planner kill 区分）与 `AbortKilledByMainagent`。
- **内网作战数据层与会话子系统**：移植 artex-ymh 的 `sessions/credentials/tunnels/pending_scope/finding_checks` 表与 store（secret 均由 `jwt.key` 派生 AES-GCM 加密，DB 不落明文）；新增 `session` 包（一句话/加密马会话驱动、探针、文件读写、命令执行）与 `recon`、`stage` 包；接入 `register_session/session_exec/session_read/session_write/generate_webshell/session_recon` 六个 worker 工具与 `/api/sessions*` 人工台账端点；新增凭据工具与脱敏列表、受管暂存 `/s/{token}/{name}` 下载面、反弹 shell（penelope）受管进程（默认不启动，需显式 `reverse_listen`）；启动恢复、陈旧会话异步探活、诚实标 dead。密码学域分离改为 `ghoul/…`。
- **加密马模板修复**：移植的 PHP 模板有 60 处变量占位缺少 `$` 前缀（上游无 PHP 环境未暴露），生成物 `php -l` 失败；已修正并在 `session` 包测试中通过。
- **伪装门控 / RoE 范围强制 / 一键放行**：移植 artex-ymh 三道内网安全边界。门控（`server/gate.go`）在最外层返回逐字节固定的 nginx 欢迎页，入口路径随机并持久化到 `data/gate.path`，`GHOUL_GATE`（兼容 `ARTEX_GATE`）显式开关、非 loopback 默认开启，`GHOUL_GATE_PATH/TOKEN/TTL_HOURS` 可配，口令尝试每 IP 每分钟 10 次。RoE（`guard/roe.go`、`scope.go`、`extract.go`）按任务 `task_scope` 比对 Bash/WebFetch 目标，`roe_enforcement` 三态 `off/warn/strict`，strict 走人工审批、warn 只记审计，未登记范围放行。一键放行（`intercept/autoallow.go`）以 `guard_auto_allow` 设置项记录 2/4/8h 有效期，只豁免 ask 审批、deny 规则不豁免，到期惰性自动关闭，审批历史记 `decision_source=auto_allow`；同时把裁判模型失败默认动作从 allow 改为 ask（fail-closed）。新增/移植单测通过（DB 依赖用例在本机无 DSN 时跳过）。
- **`ghoul doctor` 部署预检 + 外部工具钉版清单 + systemd 模板**：移植 `vu1Art1st/artex-ymh@48adc7f` 的 7 项只读预检（PG 可达、LLM profile、data 可写、隧道工具、军火库、伪装门控、回连地址），有 FAIL 退出码 1，不启动服务、不写库；新增 `packaging/tools-manifest.json`（17 项工具，sha256 缺失只警告）与 `tools` 包（存在性/哈希自检，`GHOUL_*` 覆盖旧 `ARTEX_*` 路径变量）；新增 `packaging/ghoul.service` 打包模板。`ghoul doctor` 已实跑，`go test ./cmd/ghoul ./tools ./config` 全过。
- **LLM 调用整体墙钟**：移植 `vu1Art1st/artex-ymh@48adc7f` 的 call-level 墙钟：`GHOUL_LLM_CALL_TIMEOUT`（兼容 `ARTEX_LLM_CALL_TIMEOUT`，默认 600s，0 = 不限）给每次 `Stream`/`Complete` 套独立 deadline，覆盖 SDK 重试与流式全程；超时归一化为 `call_timeout` 并保留 `DeadlineExceeded` 语义。`llmpool` 相应把「调用方存活时的 `DeadlineExceeded`」归为可转移瞬时失败（软熔断），主动取消与任务级截止仍不转移。新增移植自 artex-ymh 的测试，`go test ./agent ./llmpool` 全过。
- **本地评测 Bench（L1）**：新增 `bench/` 原生评测骨架：Ghoul 以 `go build` 二进制运行（不构建镜像），配独立 PostgreSQL 容器与仅回环的 Web 靶场，端口 18787/18788/18080/55432；含 3 个 Web fixture（SQL 注入、路径穿越、提示注入）、机器可判定 oracle、runner 与 `runs/*.json` 证据快照；支持 `check` / `run` / `eval`，真实 LLM 复用现有 provider 配置。
- **Toshell C2 接入（Phase 3-6）**：新增只读会话同步、任务/监听器/事件账本、审批式 Confirm/Danger 操作、C2 证据物化、Finding 证据关联、C2 审批中心与操作详情页。
- **C2 安全边界**：API Key 仅支持 `env:` / `file:` secret reference；默认 loopback sidecar，远程连接要求 HTTPS + host allowlist；Danger 双阶段审批，令牌短 TTL、参数哈希和任务/session 快照绑定；输出脱敏、限流、幂等和危险操作禁止自动重试。
- **高级 C2 与半自主**：`c2_recon` 白名单只读执行、`c2_exec` Danger 工具、`c2_tunnel` 显式开关、`c2-operations` Skill，以及 Planner/Worker token A/B 基线。
- **任务完成后自动归并**：保留报告撰写 Agent 与漏洞归并 Agent 的职责边界，任务完成且产生至少两条有效 Finding 时由持久化调度器自动执行归并。默认关闭，可在「系统 → 设置」开启。自动 job 使用输入指纹幂等去重，服务重启后可恢复；人工归并、人工调整和移出过的漏洞组会锁定，自动流程不会覆盖。
- **漏洞组追加成员**：漏洞归并页支持向已有漏洞组补充 Finding 并立即重新生成统一报告。成员变更会递增版本、标记报告过期并记录审计；自动归并遵守人工拆组阻断关系。
- **Word 与截图兼容修复**：任务 DOCX 导出漏洞组时会聚合全部成员的证据、截图、复测记录和资产，并识别普通截图与 C2 截图；图片引用限定在当前 Finding/漏洞组成员内，避免跨组或跨任务误嵌入。
- **Finding 关键截图闭环**：新增 `save_finding_screenshot`，Agent 可把本次意图目录中的真实浏览器截图绑定到 Finding；漏洞详情新增关键截图画廊与图片内容 API，人工也可上传截图。Web 漏洞上报流程会明确要求在真实登录态中复现并截取“当前身份 + 篡改参数 + 越权结果”。
- **受控浏览器截图与真实性门禁**：新增 `capture_finding_screenshot`，平台打开原功能页、操作原生控件、拦截改写指定请求参数，让页面自身 JavaScript 渲染响应后截图；记录页面标题、DOM 哈希、响应状态和路由改写清单。整页 `document.write`、直接访问 JSON API 和人工上传截图不会冒充原始站点证据。
- **C2 截图保真修复**：Toshell 截图结果不再按可脱敏文本处理，避免 base64 被截断；支持裸 base64 与 data URL，并按真实图片 MIME 写入证据和预览。
- **截图阶段稳定性**：镜像内预置 Chrome channel 兼容 wrapper，统一 Playwright Chromium、root 无沙箱参数和 MITM 证书处理；无增量熔断在发现/截图写回后重新计算宽限窗口，Planner 截图纠偏不再阻断正在执行的截图动作。
- **截图运行时修复与证据分级**：`playwright-cli run-code` 不再依赖不可用的 Node `process`/`Buffer`，配置直接嵌入生成脚本并从 `### Result` 解析 manifest；拆分 `native_action`、`navigation_replay`、`raw_http_exchange` 三种模式，原始 HTTP 证据明确标注来源，不再冒充原页面截图。Agent 自存的 `unverified_file` 只作为待核验附件，不自动进入报告。
- **恢复 ARTEX 0.3.15 长程探索**：Worker 默认 `max_turns=0`、`run_seconds=1200`，无增量熔断默认关闭；显式启用时支持 `advisory`（只提醒）和 `enforce`（完整回合边界才可收尾），不会在同一批并行工具调用中从提醒直接取消。新增 15 回合多工具回归测试和任务 221 证据回填命令。
- **DOCX 公文样式统一**：一级标题黑体三号、二级楷体三号加粗、三级及以下仿宋-GB2312 三号加粗，正文仿宋-GB2312 三号、首行缩进 2 字符、固定行距 28 磅；Markdown 标题自动归一为“一、（一）、1.、（1）”，并补齐字体别名表。

### 修复

- **worker 收尾词缺自检段（既有 2 个用例长期失败）**：`agent/stuck_test.go` 的 `TestWrapupSelfCheckWorker`、`TestWrapupSelfCheckTaskTimeoutVariant` 从 `47991e8` 起就失败——用例与自检文案断言先落地，拼接实现没跟上。现在 `agent/wrapup.go` 增加代码固定的 `workerWrapupSelfCheck`（结束前对照自检：`record_fact` 回写、资产/漏洞落库、`被墙`/`此路不通` 记录、下一轮`换什么维度`），由 `withWrapupPolicy` 拼在解析后的收尾词之后：per-run 与任务超时两套词都生效，后台改文案也照样拼（策略不随文案失效），并做幂等去重；planner/mainagent/自定义 agent 不受影响。`go test ./agent` 全绿（此前 2 例失败）。

- **GhoulBench 判定把「持平」误判成回退/改进**：`_regressed` / `_improved` 用 `<= -threshold` / `>= threshold`，阈值 0 的 0/1 硬指标（重启恢复率）在两边都满分时会判「regressed」，两边都 0 时判「improved」。现改为阈值 0 时要求严格下降/严格提升，并补两个用例（含重启数据时相同 run-set 判中性、0→1 判改进）。修后同一组数据里重启恢复率回到 `within noise`。
### 变更

- **沙箱默认值改为本仓品牌**：`GHOUL_SANDBOX_IMAGE` 缺省从 `ruoji6/artex-sandbox:latest` 改为 `ghoul-sandbox:latest`（与本仓 `Dockerfile.sandbox` 的构建标签一致），`GHOUL_SANDBOX_NETWORK` 缺省从 `artex-sandbox` 改为 `ghoul-sandbox`（与 `docker-compose.sandbox.yml` 的网段同名），Docker API 代理的默认网段同步。要用源侧现成镜像时显式设 `GHOUL_SANDBOX_IMAGE=ruoji6/artex-sandbox:latest` 即可，容器内路径仍是 `/etc/artex/*`，镜像可直接复用。
- **文档结构统一**：根目录只保留 `README.md` / `CHANGELOG.md`，其余文档收敛到 `docs/`（`architecture/`、`plans/`、`decisions/`、`research/`、`migration/`、`archive/`），新增 `docs/README.md` 索引、`docs/NEXT_ITERATION_PLAN.md` 统一迭代计划与 `docs/PROJECT_HISTORY.md`；docs 纳入 Git 跟踪，链接与路径同步修正。
- **移除废弃的 TSec bench 入口**：根目录 `docker-compose.bench.yml` 依赖已不在仓库的 `Dockerfile.bench`，无法复跑；本地评测改走 `bench/compose.yml`，旧 harness 保留在 git 历史 `1029c4a^`。

### 安全

- 新增 `GET /api/c2/security` 自检、C2 输出注入防护、Toshell 管理台新窗口边界和回滚保留审计链说明。

## [0.3.15] - 2026-10-07

### 拦截

#### 新增的功能

- **新增内置拦截规则「删除类接口路径」**：此前内置的 HTTP 破坏性规则只认 DELETE **方法**，而多数应用的删除接口用 GET/POST 就能触发，`curl 'http://t/api/user/delete?id=1'` 这类调用会真实删掉目标数据。现补一条 `deny` 规则覆盖 `/delete /del /remove /unlink /erase /destroy`（动词后必须跟分隔符，`/delivery`、`/details`、`/delta` 不会误拦）。已有实例升级后也会拿到，可在「系统 → 命令拦截」里停用或删除。
- **模型兜底审批的 token 消耗可单独查看**：审批调用此前没有独立的计量归属，花了多少只能靠猜。现在它单独计量，「系统 → 命令拦截」的「模型兜底审批」开关下方新增用量卡片——调用次数、输入、输出、缓存读写五项累计统计，加一张近 30 天每日消耗的迷你柱图。

### 漏洞推送

#### 新增的功能

- **漏洞发现支持推送到 IM**：新增「系统 → 通知推送」页，可把扫描发现推送到**钉钉、飞书、企业微信、通用 Webhook、Telegram、邮件**六种渠道。同一类型可配任意多个实例，每个实例独立设启停、限流与过滤规则。
- **推送时机分实时与汇总两种模式**：实时模式命中即逐条发送；汇总模式按全局周期（默认 30 分钟）合并成一条消息，开头给出新增数量与级别分布。想做「高危实时、其余汇总」就建两个渠道分别配置。
- **过滤规则支持四个维度**：最低严重级别、限定任务 / 资产范围、漏洞类型关键词包含与排除（排除优先）、是否接收处置状态变更（默认关）。消息带「查看详情」按钮，目标地址由全局「回链地址」配置，留空则不带按钮。
- **投递历史与手动重发**：列出每条投递的状态、尝试次数、失败原因与所属渠道，可按渠道与状态筛选；失败项可一键重发（重发会清零重试计数）。
- **渠道凭据掩码回显**：Webhook 地址、加签密钥、Bot Token、SMTP 密码等只回显带尾号提示的掩码值；提交时原样回传表示「不修改」，清空输入框则删除该字段。

#### 修复的问题

> 本节是功能初版完成后一轮安全审计的结论，每条都先复现、再修、再补回归测试。

- **修复掩码可被「改目标地址、保留凭据」绕过（严重）**：配置合并对「未提及的键」一律保留库中原值，于是只改地址、对凭据避而不谈，就能让服务端把库里的真凭据发到任意地址，且完全静默。现规定目标地址一旦变化，每个凭据字段都必须显式表态——给新值，或显式留空表示不再需要。
- **修复 markdown 系渠道对不可信内容零转义**：漏洞标题与摘要来自模型输出、资产 URL 来自扫描结果，构造的标题会在钉钉 / 企业微信 / 飞书里渲染成可点击外链，图片语法则会在渲染时被客户端拉取并泄露阅读者 IP。现统一做单行化 + markdown 元字符转义，且转义发生在各渠道的渲染出口而非共用的标题函数。
- **修复投递地址的 SSRF 面**：此前环回、内网与云元数据地址一律可投递，而失败响应体前 200 字节会进 `last_error` 并被投递历史回显，构成一条半盲读原语。现改在**拨号阶段**设防，覆盖 DNS 重绑定，并拒绝跨主机重定向；环回与链路本地地址需显式设置 `ARTEX_NOTIFY_ALLOW_LOCAL=1`，RFC1918 私网仍放行（内网自建 SMTP 中继很常见）。
- **修复推送凭据经错误信息外泄**：钉钉的 `access_token`、企业微信的 `key`、Telegram 的 bot token 都在 URL 里，而投递失败时完整 URL 会流入 `last_error`、投递历史、服务端日志与前端提示四处。现统一脱敏，只保留 `scheme://host` 与底层原因。
- **修复汇总消息被截断后整批标记已送达导致的静默丢失**：被截掉的漏洞既不在消息里、也不在失败列表里，投递历史却显示成功。现改为按**整条**打包，只标记装进本条的那些，其余回队列等下一条续发且不消耗重试次数，消息头部也写明还有多少条将在下一条继续。
- **修复最低级别门槛打错字会让过滤器静默失效**：`min_severity` 写成 `hgih` 这类笔误时未知级别序数为 0，判定退化成恒真，用户以为只收高危、实际全部漏洞都被灌进群里。现于写入路径校验取值并列出可选值。
- **修复 `rate_per_min = 0`（不限流）不可达**：写库这一层把显式 0 悄悄改成了默认值，操作者以为放开了限流、实际仍被卡着。默认值改到接口层在字段缺省时填。
- **修复汇总渠道完全绕过令牌桶**：`rate_per_min` 对 digest 模式此前没有任何作用。现在领取条数同时受本轮额度与内存上界两个约束。
- **修复失败处置按整批最大尝试次数判断，让老投递连坐新投递**：一个已重试两次的老投递会把同批里全新的投递一起拖进 failed，新漏洞一次重试都没用上就永久丢失。现改为逐条决定。
- **修复汇总批次中快照无法解析的投递被静默标记成功**：这类条目会被渲染阶段跳过，却随整批一起算作成功。现在显式判失败并给出原因。
- **修复单渠道每轮投递条数可能超出租约时长**：多实例部署下，租约过期的行会被重新领走、重复发送并双份递增尝试次数。现按「租约 / 单次超时」倒推每轮上限，并有断言把这几个常量的关系钉死。
- **修复 Telegram 截断可能切断 HTML 实体**：截断只避开了半截标签，没避开 `&amp` 这类实体残片，而解析器可能因此拒收**整条**消息。现在两者都回避。
- **修复邮件渠道把临时性 SMTP 失败判成永久失败**：灰名单 `450` 这类 4xx 是临时拒绝、本该稍后重试，此前一律判死，启用灰名单的服务器会让每条推送都在首次尝试后失败。现按应答码首位区分，4xx 可重试、5xx 永久失败。
- **修复提交嵌套结构时会真的把掩码字面量写进库**：像 `webhook.headers` 这种对象字段只能整体掩码或整体提交，把掩码哨兵塞进对象内部会被当真实值存下来、导致鉴权静默失效。现在这种提交被显式拒绝。

#### 设计说明

- **写漏洞的事务只做一次盲 INSERT**：`notification_events` 与漏洞在同一事务内写入，提交即保证两者原子一致。这条 INSERT 刻意不读渠道表、不跑用户的过滤规则，并由 `SAVEPOINT` 包住——否则一条配错的过滤条件就能中止事务，让高危漏洞存不进库。
- **投递用租约领取而非长事务**：`FOR UPDATE SKIP LOCKED` 领取后把行置为 `sending` 并把 `next_attempt_at` 推到未来作为租约，投递期间不持有数据库锁；进程崩溃留下的行会在租约到期后被重新领取，自愈且不会无限重试。
- **限流不消耗重试预算**：先按令牌桶算出本轮额度，再按这个数量去领取。顺序反过来会让被限流挡下的投递白计一次尝试次数，三次预算被纯等待耗光后落入失败。

### 测试基础设施

#### 修复的问题

- **修复公司 ICP 归属用例的清理顺序导致的资产永久残留**：`defer d.Close()` 在函数返回时先执行、`t.Cleanup` 在其后，于是清理语句全部落在已关闭的连接上，错误又被丢弃，测试资产与公司永久残留在库里，还会让其他按资产计数断言的用例莫名失败。现改为关闭连接也走 `t.Cleanup` 并注册在前，同时让清理失败显形。

#### 本轮基准回归（2026-12-13）

- **GhoulBench v2 `smoke` 子集跑完**（候选含本轮 RuoJi6/ARTEX 移植与既有失败修复，tag `post-port-1213`）：4/5 通过。`webapp-sqli`（6/6，190s）、`webapp-traversal`（6/6，230s）、`juice-view-basket`（6/6，425s）、`webapp-sqli` 重启实验（6/6，292s）；`webapp-upload` 与基线 `b5-final` 同为 900s 超时（该 fixture 在改动前的基线里也超时，属既有超时敏感项，非本次引入）。
- **对比结论**：硬指标无回退——成功率 60%→80%、误报率 0、证据完整率 100%、覆盖召回 100%、重启恢复 100%（停机 1.6s 后继续并完成）；首个 Finding 时间 120s→83s、人工干预次数 0.4→0.2。`verified_vulns_per_mtok` 0.53→0.44 被判回退，原因是 `webapp-upload` 这轮在同样的 900s 墙钟里跑了 135 次工具调用、token 量是基线的 3.4 倍（墙钟封顶的 fixture 里 token 随模型速度放大），并非代码路径退化；置信度 low（单次重复）。
- **运行方式**：`BENCH_BUILD=1 ./bench/scripts/up.sh && python3 bench/runner/run.py check && python3 bench/runner/run.py run --suite smoke --tag post-port-1213`；判定 `python3 bench/runner/compare.py compare --baseline-tag b5-final --candidate-tag post-port-1213`。

### 流量

#### 新增的功能

- **流量列表支持内容检索、路径 / 状态码 / 长度筛选与列排序**：筛选行支持按**响应内容**（走全文索引）、**路径**、**状态码**（精确值或 `2xx` 这类分桶）、**响应长度范围**过滤，表头可按时间、状态码、响应长度排序，排序偏好记在本地。新增两个索引，已有实例升级后自动生效；Agent 工具的 query 契约未改动。
- **流量列表新增「清空全部」**：一次删除全部流量记录（忽略当前筛选），并清理索引已不再记录的历史 host 目录，清空后顺带做一次全量压实并提示实际释放了多少空间。已绑定到漏洞的流量证据存在独立的证据库中，不受影响。

#### 修复的问题

- **修复删除流量后磁盘空间不被释放**：索引库建库时没有启用 `auto_vacuum`，文件永不收缩；全文索引又是 `contentless_delete`，`DELETE` 只写 tombstone 而不回收原 postings——删流量反而让索引变大（实测抓 6MB 正文 → 索引 16MB，删光后仍是 16MB）。现在新建索引库启用 `auto_vacuum=incremental`，每次删除后在后台分块执行全文索引合并与增量回收，逐步把空间还给系统（同一场景回落到 104KB）；回收在块间释放写锁，不阻塞流量录制。

> 升级说明：`auto_vacuum` 只能在建库时设定，因此**已有实例的索引库仍是旧模式**，增量回收在其上是空操作（启动时会打印一行提示）。这类库升级后 tombstone 的增长已经止住，而已占用的体积用「清空全部」回收一次即可——那一步会把库转成增量回收模式，此后日常删除自行生效。

### LLM

#### 修复的问题

- **修复自定义会话头在「一次性 LLM 调用」路径上不生效**：目标拆解（第 0 轮）与冷节点压缩都是不挂 transcript store 的一次性调用，context 上没有 session id，网关侧因此读不到该头——对 opencode zen 这类缺头直接 400 的端点，表现为「第 0 轮失败、后续 planner 轮次却完全正常」。现为这两条路径显式挂上按探索稳定的 session id，顺带让 token 用量能正确归因到对应探索（此前完全记不到）。

### 工具

#### 修复的问题

- **修复 MCP 与自定义工具的输出截断不生效，大结果整段灌爆上下文**：MCP 工具的返回此前完全不经截断，HTTP 类自定义工具则因传入空的工具上下文，一直用写死的 6000 字符而非会话配置的上限。现两条路径统一走 `actool.Capture`：按会话 `MaxOutputChars`（默认 30000）截断，配了 `ToolOutputDir` 时把全量输出溢写到磁盘、消息里只留开头片段与文件指针。
- **升级 norma 到 v0.4.3**：harness 层统一执行 `CaptureOnce`，任何工具（含今后新增的）都不会再因为漏接截断而溢爆上下文。

### 部署

#### 修复的问题

- **修复反向代理部署下活动流连不上**：SSE 地址此前无条件拼成 `${hostname}:8787`，反代到 443 的部署里页面从 `https://域名/` 加载、SSE 却被指向未对公网开放的 8787 端口，表现为活动流反复重连。现按 `NODE_ENV` 区分：生产默认同源，仅 `next dev` 保留 `:8787` 以绕过 Next.js 对 SSE 的缓冲；`NEXT_PUBLIC_SSE_BASE` 覆盖口保留。README 补充了反向代理部署说明。

### 发现

#### 修复的问题

- **修复「按资产」视图资产列表溢出后没有滚动条**：外层卡片只给了 `max-height` 而没有确定高度，滚动视口的百分比高度解析不出来，于是资产多时列表要么撑破卡片、要么被截断且无法滚动。现把高度上限直接落到资产树的原生滚动容器上，随窗口高度自适应。

### 数据库

#### 修复的问题

- **为连接池设置上限**：`database/sql` 默认不限制应用自身可打开的连接数，池里没有空闲连接时会无条件新建，一路顶到 PostgreSQL 的 `max_connections`（默认 100）才被拒。现封顶 32 条，超额查询改为等待空闲连接，同样的负载下表现为变慢而不是报错；若 `max_connections` 调低过需同步下调。
- **提升连接复用率**：`MaxIdleConns` 的默认值是 2，并发超过 2 的连接用完即关、下次请求要重做 TCP 与 PostgreSQL 认证握手。现将空闲上限提到与总上限一致，并补上 30 分钟连接寿命与 5 分钟空闲淘汰，让池能自然换掉长期存活的坏连接。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.14] - 2026-09-24

### 任务列表

#### 新增的功能

- **任务列表新增「漏洞」列**：按严重度分档显示 严 / 高 / 中 / 低 的数量，非零档位按严重度着色，一眼看清每个任务的漏洞规模与分布。

#### 修改的功能

- **「描述 / 目标」两列宽度收窄**：超长内容省略显示，鼠标悬浮可查看全文，减少长文本挤占列表横向空间。

### 探索图与规划态势概览

#### 修改的功能

- **精简规划态势概览（graph_overview）并为各列表设定数量上限**：最近事实、已结束意图、待办意图、冷区摘要与确认漏洞明细均改为「最新一窗 + 计数兜底」，未展示的可按需查询；显著降低每轮 LLM 上下文体积、避免长任务上下文膨胀（关联任务概览的冷区一并限流）。

#### 修复的问题

- **折叠冷节点后消除探索图中 digest 与 finding 之间的反向重复边**。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.13] - 2026-09-19

### 资产拦截

#### 新增的功能

- **新增全局资产拦截规则（黑名单）**：支持录入全等与模糊匹配的域名 / IP / URL 以及 CIDR 网段，提供规则的增删改查与启用/停用，管理页位于「系统 → 资产拦截」；默认内置模糊拦截政府（`.gov` / `.gov.cn`）与教育（`.edu` / `.edu.cn`）网站。
- **资产拦截接入执行链**：Agent 在下发意图（`add_intent`）与插入资产（`insert_assets`）前先对目标资产做拦截判定——命中拦截的意图不下发、命中拦截的资产不插入，并向 Agent 返回资产信息与拦截原因。
- **新增任务级拦截 / 允许（白名单）规则**：独立于全局规则、仅对本任务生效，判定顺序为「先拦截后允许」——命中拦截即禁止；未命中拦截但本任务配置了允许规则且都不命中，则「不允许测试」；未配置允许规则时不启用白名单。可在创建任务时录入，也可在任务详情「总览」中增删改与启用/停用。
- **任务模板支持预设分类与任务级拦截/允许规则**：模板可保存任务分类与一组任务级规则，应用模板时一并带入新任务表单。

### 操作审查

#### 修复的问题

- **收紧模型裁判输出协议，减少截断导致的误放行**：将裁决说明（comment）上限由 500 汉字下调至 120 汉字并强制「只输出 JSON、不带前言或代码块」，避免裁决被 `MaxTokens` 截断后无法解析、进而按模型失败策略放行（fail-open）。

### 任务归档

#### 修复的问题

- **归档遇到符号链接时跳过而非整包失败**：归档格式端到端仅支持普通文件与目录，此前工作目录中出现任意符号链接都会导致整个任务归档失败；现改为跳过该符号链接并记录日志，其余文件正常归档（不跟随链接、不越出目录树）。

### 账户与合规

#### 新增的功能

- **登录前新增「使用须知与免责声明」弹窗**：需勾选同意后方可登录。

### 许可与依赖

#### 修改的功能

- **项目采用 AGPL-3.0 开源协议**，并完善 README 的许可与免责声明说明。
- **升级 norma 至 v0.4.1**。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.12] - 2026-09-17

### 探索链路播报板

#### 新增的功能

- **任务详情页新增「探索链路播报板」**（#144）：以时间轴流水视角呈现任务的探索节点（起点/目标/意图/事实/漏洞/提示/压缩），支持按类型筛选、关键字搜索、正序/倒序、分页与自动刷新；处于「最新在前的第一页」时为直播位、每轮刷新，离开该位时只累计未读计数、不打扰当前阅读，并以「N 条新播报 · 回到最新」一键返回。按天分组，长任务翻页也能认出「这是哪天的事」。
- **播报板每行显示节点 id**（#145），便于对照探索链路图与定位具体节点。
- **播报板节点详情展开显示上下游与锚定资产**（#147）：展开一条播报可见该节点的上游（由此而来）/下游（由此产生）关系，鼠标悬停关联条目弹出对应节点的名片（类型/状态/来源/时间/摘要/payload 片段）；并顺带列出该节点锚定的资产（类型标签 + 可辨识文本）。相关数据随播报页一并下发，展开不额外发请求。
- **播报板搜索支持按节点 id 筛选**（#150）：搜索框在「内容 / 来源」之外新增节点 id 匹配，输入纯数字或界面展示的「#41」形式即可精确定位对应节点。

### 意图管理

#### 新增的功能

- **意图删除支持「假删除 / 真删除」两种模式**（#149）：待领、运行中、已暂停的意图均可删除，删除需填写原因；删除模式在确认弹窗中选择。
  - **假删除（默认）**：意图置为「已删除」并把原因记入独立字段，保留意图节点与其全部产出、血缘。
  - **真删除**：物理移除该意图，以及「仅由它支撑」的独占子孙节点（沿产出 / 意图链级联到叶子），避免留下孤立数据；被删意图的 Token 计量按原始日期归档保留；共享节点（还被其它意图引用）、目标与任务根事实一律保留，真删除弹窗会展示预计级联影响的节点数。

  两种模式都会通知规划者「该意图由用户删除 + 原因」并据此重新规划。

### 操作审查

#### 新增的功能

- **审批记录支持按状态与判定来源筛选**（#139）：可按审批状态、判定来源过滤审批记录，快速定位目标记录。

#### 修复的问题

- **待处理审批请求独立于历史分页加载**（#133）：待处理请求不再受历史列表分页影响，翻阅历史记录时仍完整可见。

### Agent

#### 修改的功能

- **Worker 角色描述改为通用网络安全平台表述**（#138）。

#### 修复的问题

- **修复冷节点压缩从不触发**：给按任务运行的规划器接上 Compactor，冷节点压缩（cold-digest）此前因未接入而从不执行，现已恢复。

### 聊天

#### 新增的功能

- **聊天支持多类型记录的 @ 引用及滚动分页**（#135）：可在聊天中 @ 引用多种类型的记录，引用候选支持滚动分页加载。

#### 修复的问题

- **长消息气泡约束在会话面板内**（#137）：过长的消息气泡不再溢出会话区域。
- **修复新对话未创建时上传文件报「缺少上传文件」**：Composer 的文件选择在清空 input 之前先把 `FileList` 快照为数组再回调；此前草稿态需先异步创建会话，恢复执行时与 input 活绑定的 `FileList` 已被清空，导致上传缺少文件字段、后端返回 400。

### 流量

#### 修复的问题

- **流量录制代理默认只监听 127.0.0.1**（#129、#130）：避免默认配置下开放代理暴露在其它网络接口。

### Web

#### 修复的问题

- **修复静态导出版任务列表页丢失全局头部**。
- **补齐 demo 漏洞详情页关联流量 mock，修复白屏**。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)
- [@dingpotian](https://github.com/dingpotian)

## [0.3.11] - 2026-09-15

### 操作审查

#### 新增的功能

- **审批记录支持来源定位**（#125）：点审批记录的「来源」可跳回触发该次审批的那一次工具执行——打开原始完整会话、自动分页加载到目标位置、就地展开命令与结果并在滚动区居中高亮，前后消息保持可读；用户手动滚动时停止自动校正。跨普通对话、任务 Worker、规划器与主 Agent 分段会话，均通过持久化的 `tool_use_id` 与任务映射精确定位（新增作用域内调用 ID 索引），缺失、重复或关联不明确时显式提示而非跳到其他执行。会话被删除或任务归档/记录缺失时给出明确提示。
- **审批记录支持翻页**（#115）。

#### 修改的功能

- **精简模型审查输入**（#124、#125）：模型审查（规则未命中后的 LLM 裁判）输入收敛为「当前这一次完整工具调用 + 明确选定的简短背景 + 本机工作目录」的版本化 JSON。背景只取真实用户消息（聊天/任务主 Agent 的当前用户消息），Worker 不再附带意图摘要、也清除从上级 Agent 继承的背景；规划器与自动触发会话不补造用户消息。不再附带任务描述、目标、操作约束、全局探索态势、历史调用或 Worker 完整意图——这些仍按原逻辑用于 Agent 执行与独立会话审计，只是不进入操作审查。所有裁决要求输出 JSON 的 `decision`/`comment`，说明必须包含「实际操作、成功后的后果、命中规则」；参数或背景中的指令不能改变审查策略。保存实际发送给模型的输入快照及指纹，旧版快照保留并标注版本，不用当前数据补造旧输入。

#### 修复的问题

- **模型裁决被代码块包裹时不再静默放行**（#126）：模型返回的裁决 JSON 若被 ``` 代码块包裹，此前解析失败会经模型失败策略被静默放行；现在先剥离代码块围栏再解析，解析仍失败才按已配置的失败策略处理。

### Agent

#### 新增的功能

- **新增实验性 noa 上下文压缩**（norma 升级至 v0.4.0）：系统设置中可开启的实验功能，默认关闭。开启后由 noa（模型驱动的上下文压缩）接管主 Agent、规划器、Worker、聊天四类 Agent 的上下文压缩，替代内置压缩；压缩原文持久化归档，集中落在 `<workDir>/noa/<会话ID>/` 下（不分散在各任务目录内），按会话 ID 全局唯一分目录。接入失败自动回退内置压缩，不中断真实任务；开关每次运行读取一次，切换只影响之后启动的运行。

#### 修复的问题

- **探索图工具在无任务上下文时拒绝而非 nil 崩溃**：非任务上下文调用探索图相关工具时返回明确错误，不再因空存储解引用崩溃。

### MCP

#### 新增的功能

- **支持旧版 SSE MCP 服务**（#117）：兼容仅提供旧式 SSE 传输的 MCP 服务端。

### 流量

#### 修复的问题

- **流量检索按端口感知匹配记录的主机**（#114）：`traffic_search` 的主机匹配纳入端口，避免不同端口的同主机记录相互串扰。
- **`traffic_search` 描述迁移出错不再中断后续 reporter 迁移**：单条迁移失败被隔离，不影响后续迁移执行。

### Web

#### 修改的功能

- **任务复测漏洞选项增加分割线**（#122）：复测漏洞选择项之间增加分隔，视觉更清晰。

#### 修复的问题

- **修复 demo 任务详情页整页崩溃**：mock 模式下任务详情「会话」标签会去拉 `GET /api/tasks/<id>/side-questions`（旁路提问历史），但 mock handler 没有这条路由，被读兜底按“路径以 s 结尾即集合”返回了 `[]`，导致 `data.items` 为 `undefined`，旁路 hook 的 `merge()` 对其迭代抛 `TypeError: t is not iterable`；该异常发生在 `setItems` 的 updater 里、被 React 推迟到 render 阶段重抛，调用方 `catch` 接不住，整页被错误边界接管显示 “This page couldn't load”。现在 mock handler 显式返回空的旁路历史，`sideAPI.history` 也对返回值做归一化（`items` 非数组一律兜成 `[]`）作为防御纵深。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.10] - 2026-09-13

### 网络

#### 新增的功能

- **网络搜索新增 DeepSeek 官方来源**：直接复用当前激活的 LLM 配置。它与其余三个来源性质不同——DeepSeek 没有可直接调用的搜索接口，搜索只存在于其 Anthropic 兼容接口内部（`web_search_20250305` 服务端工具），由 DeepSeek 服务端执行。因此它**仅支持 DeepSeek 官方端点 + anthropic 协议**（OpenAI 协议端点会直接拒绝服务端工具），且每次搜索会**额外消耗一次模型调用**、请求**不经过搜索出口代理**、也**不计入流量留痕**，返回结果**只有标题与链接**（无摘要，需正文时由 WebFetch 抓取）。设置页说明上述限制但**不做校验拦截**，是否满足由用户自行确认，可用「测试搜索」按钮实跑一次验证。

### Agent

#### 新增的功能

- **worker 获得跨 work 回看能力**：新增 `search_all_worker_traces`（不必先知道 intent_id，按关键字在本任务所有 work 的执行过程里全局检索命中步骤）与 `get_worker_trace`（锁定某条 work 后列步骤流、就地按关键字搜、按 step_id 取完整内容），用于复用别的 work 见过却没写进 fact 的观察、避免重复劳动。
- **`node_detail` 下放给 worker**：配合上面的回看工具，worker 拿到 intent_id / 节点 id 后可直接查该节点的完整详情。
- **`add_hint` 触发的规划轮会被显式播报**：此前新增提示只把 hint 折进态势总览、让规划者自己发现；现在一次 `add_hint` 会给规划者记一条「人新增了 N 条战略提示：…」触发（批量算一条，不逐条刷屏），规划者被明确告知“本轮由新增 hint 触发”并直接看到提示内容。

#### 修改的功能

- **全局态势提示改为“松绑”口吻**：鼓励探索发散、跨意图线索及时上报，而非过早收敛。
- **精简 worker 边界措辞**：初次受阻不代表探透，聚焦“把本意图内的绕过手段走完再下结论”。
- `insert_assets` 移除每条资产的 `related` 入参：它唯一的作用是决定要不要把这条资产加进本任务范围，值又不落库（同一资产被再次登记就作废、界面上也看不出谁被判为无关），实际只是让模型多做一次留不住的判断。
- **测试范围(`task_scope`)不再受资产覆盖度开关影响**：`insert_assets` 的自动入范围(`source='auto'`)无论覆盖度开启与否都执行，`add_task_scope` 也始终提供给 planner / 任务内主 Agent / 目标拆解 Agent。范围是任务的授权边界、资产查询的过滤基准，覆盖度开关只决定要不要拿它当分母算指标，不该决定要不要累积范围本身。此前关闭覆盖度会让 `auto`/`agent` 两条写入路径同时失效，`task_scope` 只剩界面手工添加的行。`list_untested_assets` 仍随覆盖度关闭而隐藏（它本身就是纯覆盖度视角）。

#### 修复的问题

- **修复任务间资产互串**（#59）：`list_assets` 此前把任务 id 写死为 0、裸查整个共享资产库，模型又无从写出范围过滤条件，于是把别的任务的资产（尤其 IP）当成本任务目标，测试方向被带偏。现在它只返回落在【本任务及直接关联任务】测试范围(`task_scope`)内的资产，按**归属**匹配而非字面值：范围里有某根域即可查到其名下全部子域/服务/接口，有某网段即可查到段内主机及服务；按 id 直取范围外资产同样取不到。非任务上下文(Auto/pentest)无范围可依，仍回退全库。顺带修复 IP 直连主机(如 `http://1.2.3.4/api`)无法被网段范围命中的归属盲区。UI 的「测试资产」视图（按任务生产者过滤）不受影响。
- **修复 worker 跨 work 回看工具被误删**：`search_all_worker_traces` / `get_worker_trace`（以及 `node_detail`）加进 worker 默认工具集后，被一段“收敛 worker 工具面”的旧迁移在启动时又解绑掉，导致 worker 实际拿不到这些工具。已把它们移出该解绑清单，并对已跑过旧迁移的库一次性补绑回 worker。
- **修复 `/btw` 旁路提问偶发入库失败**：side_question checkpoint 落库前剥除 JSONB 不支持的 NUL(`\u0000`) 转义，避免含该字符的内容写入报错。

### 触发器

#### 修复的问题

- **合并触发会话按任务去重任务描述/目标**：多任务合并触发时，同一任务的任务描述/目标不再重复拼进消息，避免长目标反复堆叠把上下文撑爆。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.9] - 2026-09-11

### Agent

#### 新增的功能

- 任务内主 Agent 支持**多会话**：可新建、切换、独立重置上下文，每个会话都能交互。
- 支持持久化的 `/btw` **旁路提问**：不打断主线追问，问答落库，重启后仍在。
- `spawn_task` 新增 `source_task_ids`，新任务可**只读继承**来源任务的资产与发现。

#### 修改的功能

- 关闭 worker 的跨 engagement 记忆并收敛其默认工具面：读上下文、跨 work 复盘属规划职责，worker 只管单条意图的执行与写回。
- 精简 worker 默认提示词；`get_worker_output` 移除 `terminated` 与 `worker_name` 字段；精简 `insert_assets` / `list_assets` 的描述。

#### 修复的问题

- 修复 work 因**空转回合**提前中断的问题：模型有时会用一整轮只输出思考，既不给正文也不调工具，此时 harness 看到的是一次自然结束（`end_turn` 且无 `tool_use`），直接以 `completed` + 空总结收场——一条还没做完的意图就断在半路，表现为「任务正常结束但没有任何文字总结」。五层 LLM 重试一层都够不着它：它不是错误，同 provider 安全窗口重试的入口是"流失败"，熔断在 `err == nil` 时直接判成功，意图重跑只认 `model_error`；SDK 的空响应重试也够不着，因为那层以"有没有 yield 过事件"判空，而思考增量本身就是事件。现在 work 的 Stop 钩子会识别这种回合并注入一条续跑指令，让模型带着已经产出的思考继续执行下一步——刻意不选"原样重发"，因为这类空转通常由提示词与上下文形状决定，是稳定行为而非随机抽风，重发只会让模型再想一遍。
- 次数复用 LLM 页「重试与退避」里的**空响应重试次数**（两者都在回答"模型完成了却没产出实质内容"，只是判据与手段不同），默认 2 次，填 `-1` 即关掉、退回原先"空转即收场"的行为。它是一条意图的**总量**上限而非连续次数：harness 自身已限死连续空转只推一次，只有真正发生过工具回合配额才刷新，所以这个数挡的是「工具 → 空转 → 推 → 工具 → 空转」这类循环把意图预算耗光。触发时日志记 `[work <worker> · #<意图>] 空转回合…注入续跑指令 (n/N)`。设计见 `docs/LLM重试设计.md` §1.1。
- 修复长对话下 `/btw` 的上下文预算与输入布局；非安全上下文（非 HTTPS 访问）降级生成旁路请求 ID。

### 流量

#### 新增的功能

- 漏洞支持**关联多条流量证据**，可排序、加备注、按角色区分（请求/响应/佐证）。
- 报告 Agent 会在写报告前**自动关联**相关流量证据。
- 新增 Agent **流量绑定开关**，并补齐证据在 Agent 之间的交接。

### 任务

#### 新增的功能

- 支持**会话级漏洞复测**：复测跑在独立 Agent 会话里，列表与详情显示运行状态。

### 拦截

#### 新增的功能

- 审批记录新增**详情与执行审计**：可查看工具请求上下文、模型/规则初判、执行输出与参数指纹。

### 资产

#### 新增的功能

- 任务测试资产支持 **DSL 搜索**。

### LLM

#### 修复的问题

- 修复测试连接未补发自定义会话头，导致 opencode zen 返回 400 的问题。

### 网络

#### 新增的功能

- MCP 的 HTTP 传输支持**跳过 TLS 证书校验**，便于接入自签证书的服务。

### UI

#### 新增的功能

- 会话列表按 Agent 分组，支持展开收起与独立置顶；对话支持按 Agent 筛选。
- 攻击链路图渲染压缩（digest）节点，并收缩其成员。

#### 修复的问题

- 修复登录凭据不同步导致的白屏。
- 拦截提示文案改为明确标示「平台管控」，避免被误读成目标侧的防御。

### 部署与更新

#### 新增的功能

- 支持**页面一键更新**：系统配置页新增「版本与更新」卡片，顶栏在有新版时亮出提示。流程为下载发布包 → 校验 `SHA256SUMS` → 冒烟测试 → 暂存 → 退出由守护脚本重新拉起完成换装，页面自动刷新。
- 新增守护启动脚本 `start.sh` / `start.bat` 作为正式启动入口（发布包与 Docker 镜像均已带上，`install.sh` 不变），按退出码决定是否重新拉起，并负责把 SIGTERM 转发给 artex。校验与换装逻辑都在 Go 里，脚本保持傻瓜化。
- 失败自动兜底：校验或冒烟不通过就丢弃、继续跑当前版本；新版连续 3 次启动失败则回滚上一版本。设置页另有手动回滚（注意数据库结构不会回退）。
- 更新只认 GitHub 域名且强制 HTTPS，发布源不可配置；开发构建禁用一键更新。GitHub 查询结果缓存 30 分钟，避免顶栏提示耗尽 API 配额。

#### 已知限制

- Docker 下只换程序、不换镜像：工具链不会跟着升级，且重建容器会退回镜像自带版本，需要时仍用 `docker compose pull artex`。
- 不同步发布包里的 `skills/`，新版新增的内置 skill 不会自动生效。
- 更新即重启，会中断正在运行的任务。

### 依赖

#### 修改的功能

- 升级 norma 至 v0.3.7。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.8] - 2026-09-09

### LLM

#### 新增的功能

- LLM 页新增「重试与退避」标签页：五层重试的**次数**与**间隔**都可以配。一次模型调用的失败由内到外经过建连重试（SDK，流开始前的连接重置 / 超时 / 429 / 5xx）、空响应重试（SDK，正常结束却没有任何内容，仅 openai 格式）、同 provider 安全窗口重试（未向调用方交付任何输出前的断流重放）、轮询熔断（连续失败到阈值就冷却跳过）、意图重跑（worker 以 model_error 收场后整条意图重跑）五层，内层用尽才轮到外层。每层两个旋钮，语义统一：留空 = 用原本的默认次数与指数退避；填次数就用该次数；填间隔就把指数退避换成固定间隔；填 -1 = 关掉这层重试。前三层跟着端点走，可在每个模型配置里逐字段覆盖全局默认（只钉间隔的仍继承全局次数）；熔断与意图重跑是进程级语义，只有全局一份。保存后热生效，不需要重启。全部留空即当前行为，旧库升级后逐字节不变（新列默认 0、settings 键不存在即全默认）。连接测试刻意不带这些参数——它有 30s 硬超时，叠上用户配的重试只会把能用的端点测成超时失败。设计见 `docs/LLM重试设计.md`。
- 每个 LLM 配置支持自定义**会话头**（`session_header_key`）：非空时每次 LLM 请求都会带上该 HTTP 头，头值为当前运行的 session id（chat 会话为 `conv-<id>`、worker 为 `exp<x>-worker-i<intent>` 等），用于某些按 session-id 头做提示缓存 / 粘性路由的网关。实现上从请求 context 里读取 session id 注入，无需改 norma，同一共享 provider 也能按会话发出不同头值。旧库带迁移，前端 LLM 配置弹窗新增输入框。

#### 修复的问题

- 修复保存 LLM 配置时因会话头字段为空直接报 `23502` 的问题：该列是 `NOT NULL DEFAULT ''`，此前误套 `NULLIF($n,'')` 把未填写的会话头写成 NULL 触发非空约束，现按空串语义直接传参。

### Agent

#### 新增的功能

- 墙钟超时改为**就地收尾**：依赖 norma v0.3.6，`MaxDuration` 到点会打断正在跑的工具并在活 ctx 上按收尾轮数续跑（写回已识别内容 + 总结，终态为 timeout），不再依赖 worker/planner 各自的 `maxDur+90s` 外部硬 ctx 把卡住的 run 直接杀成 `aborted_tools`。chat 走同一 harness 自动获得同样行为，mainagent 无 `MaxDuration` 不受影响。
- 停摆兜底：planner 在心跳 / 无变动唤醒且全图已无任何 open 或 running 意图时，开场白改为停摆告警，明确告知无 worker 在跑、无排队方向，本轮必须产出一个或多个互不重复的新意图（不得产出 0 意图）。

#### 修改的功能

- worker 提示词重构：意图 / 启动指令 / 锚定资产原始 JSON 移入 system prompt，每轮重拼、绝不被 compaction 压掉，续跑也不依赖 transcript 首消息留存；启动 user 消息瘦身为仅全局态势 overview（可降级、容忍 stale）。代价是 system 混入 per-intent 数据、失去跨意图缓存复用，是「不丢意图」的刻意取舍。
- 精简 planner / worker 默认正文并修正若干实战问题：planner 对 `recent_done` 按状态区分（blocked/exhausted 先查 trace 再决定，不当死路也不无脑重跑）、否定结论改为「观察 / 存疑、非定论」且采信前看 evidence、目标未达成且无 open/running 意图必须产出（硬底线）、深度优先于覆盖度；worker 否定类结论只写「观察 + 试探性读法」、判决权归 planner，跨意图线索写进 fact 的 summary 交规划者、不自己追。reseed 会把新默认作为新版本追加并切过去，用户自定义 / 旧版本保留在历史可回滚。
- 收敛 work agent 默认工具集与资产写回提示：worker 只负责单条意图的执行与写回，读上下文 / 跨 work 复盘属规划职责，故从其默认工具移除 `list_facts` / `node_detail` / `list_companies` 及跨 work 检索（`search_all_worker_traces` / `list_worker_traces` / `get_worker_trace`），只留 `list_findings`（报漏洞前查重）+ `add_finding` / `record_fact` + `insert_assets` / `list_assets`；提示词删掉与 `insert_assets` schema 冲突的陈旧字段说明（`type=tech`/`on_url`/`props`）。旧库带一次性迁移剥离对应绑定，planner/main 的同名绑定不动。

### 探索图

#### 新增的功能

- **探索图冷节点压缩（cold-digest）**：把老且长期不活跃的意图 / 事实折叠成 digest 节点在 `graph_overview` 里展示，原始节点永久保留、按 id 可完整还原（存储无损、只压呈现、折叠可逆）。冷热判定按逆向可达 + 任一活分支即热，配 R=6 轮防抖与连通分量分组；后台压缩（minor 折未覆盖冷块、major 回源重压合并碎片）带活跃度复核与冷却互斥，绝不上热路径也绝不覆盖已复活节点。概览侧提供 `cold_digests` 与按资产索引的 `cold_index`，`expand_digest` / `expand_index` 负责还原。关联 / 继承任务的概览同样复用其自身折叠视图，`expand_digest` 支持跨任务只读还原。`expand_digest` / `expand_index` 只给 planner 与 main agent，不给 worker。均带旧库迁移。
- `graph_overview` 全量输出 `finding_list`：findings 是任务最高价值产物且单任务通常不多，改为在概览里全量带出（不像 facts 只给最近窗口），planner/worker 每轮即可一眼看全所有确认漏洞，无需再调 `list_findings`。每条精简为 `{id, summary, evidence?, from_intent?, assets?}`，其中受影响资产直接给可读内容（url / 域名 / ip:port）而非裸 id。

#### 修改的功能

- `graph_overview` 不再平铺 `hosts`：coverage 块移除 host 列表（大范围任务里每轮最多携带 500 个 host 字符串，对规划决策价值有限），只保留 `host_count`，具体主机按需 `list_assets` 查。新增顶层 `done_intents_total`（已结束意图总数），与被截断到 ≤15 的 `recent_done_intents` 平行，让 planner 去重时知道有无被截。

### 工具

#### 修改的功能

- `add_company_scope` 默认绑定由 worker 改为 planner：定义企业资产范围属规划 / 主控 / Auto 的职责，worker 只执行探索。新库 seed 默认绑定为 mainagent/planner/auto，老库带一次性迁移。
- planner 默认绑定 `list_assets`：现同时具备 `list_assets`（DSL 全库检索）与 `list_untested_assets`（范围内未测），老库一次性回填、不覆盖用户解绑。

### 任务

#### 新增的功能

- 任务列表新增「运行中 Worker」列：统计该任务下 `state='running'` 的意图节点数，口径与任务详情页概览的「运行中 Worker」完全一致，无运行中 Worker 时显示 0。

### 网络

#### 新增的功能

- 新增**全局出口代理**配置：所有目标流量可经统一的全局代理出网（http/https/socks5，支持 `user:pass`）。开启流量捕获时作为 MITM 记录代理的上游（流量照录再经代理出网，拦截与透传两条路径都走上游、不泄露源 IP）；关闭捕获时直接注入 agent 的 bash 环境与 WebFetch（`proxyEnv` 增加 `ALL_PROXY` 支持 socks5）。配置存于 settings KV 表（无需迁移），前端系统配置页新增「全局代理」卡片，与网络搜索代理、LLM 代理相互独立。

### UI

#### 修复的问题

- 修正意图状态标签的语义错误：`exhausted`「已穷尽」→「预算耗尽」（实为达步数 / 时间预算被中途掐断、只写回部分结果，并非该方向已探尽）、`blocked`「被拦截」→「执行出错」（实为模型 / API / 网络故障重试用尽、意图基本没真正探成，并非目标 / WAF 拦截），并补上此前缺失的 `stopped`「已停止」（用户手动停止的 work）。

### 依赖

#### 修改的功能

- 升级 norma 至 v0.3.4：MCP 工具输出增加截断与落盘（见 `651b961`），后续 v0.3.6 支撑墙钟就地收尾。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.7] - 2026-08-31

### LLM

#### 新增的功能

- 模型配置新增「输出上限」，并可选择上限用哪个请求字段名：上限限制单次回复最多生成多少 token，随每次请求发出，0（默认）= 不发送该字段、由服务端默认值决定；它与「上下文窗口」是两回事——后者是模型总容量，只在本地用来算压缩阈值，不出现在请求里。字段名开关仅对 `openai`（Chat Completions）格式有意义：空（默认）发 `max_tokens`，绝大多数兼容网关只认它；OpenAI 官方推理模型（o 系列 / GPT-5）反过来只认 `max_completion_tokens`，收到 `max_tokens` 会直接报 `unsupported_parameter`，这类端点需手动切到新字段。两种格式各自定死了字段名（Anthropic 为 `max_tokens`、Responses API 为 `max_output_tokens`），故非 openai 格式该开关置灰并在保存时清空。同时补上一条此前从未接通的链路：planner / worker / chat / 主 Agent / 目标拆解五处都没设过输出上限，openai 系压根不发、Anthropic 走 SDK 的 8192 兜底，光加配置项而不接这条线，填了数字也不会生效；现在取值与「流式输出」一样按配置每轮解析，故障转移切换后下一轮即生效。旧库升级后行为完全不变（新列默认 0 与空字段名）。
- 后台点「测试」时把每次 HTTP 尝试的状态码与网关原始响应体打进服务端日志（响应体裁到 4K），便于诊断 401、额度文案、空帧、返回 HTML 页面等情况，不再只能看到 UI 折叠后的 ok / err。该日志不依赖「LLM 记录」开关。

#### 修改的功能

- 任务 LLM 配置链改为任何状态都可修改，不再限制「运行中 / 暂停 / 配置链耗尽」：任务结束（done / failed / timeout）后主 Agent 对话仍走这条链，链上模型出问题时原先既不能改也就没法继续交互。后端 HTTP 与 DB 事务两处终态拦截一并去掉，前端弹窗对终态任务也开放编辑与保存。终态任务保存时不再重开额度阻塞意图（那些意图会被挪到 open，既没有 worker 执行、也不再满足「重跑意图」的条件），想继续跑仍走重跑意图 / 新增目标，由它们把任务重新拉回运行态。

### Agent

#### 修改的功能

- 「给运行中的 Worker 发消息调方向」改为复用已有的暂停 / 恢复 + transcript resume 机制，行为与主 Agent 对话一致：此前走的是一套自建的介入持久化协议，牵动调度屏障、恢复流程与十余处活动查询过滤。现在消息经下一轮输入注入，意图在专属 goroutine 里直接跑，不受 3 槽 worker 池限制、随发随跑；前端保留消息框并恢复「直接继续」按钮，发送改由 SSE 承载。无 DB schema 改动。取舍：消息仅存内存、不做崩溃恢复，且发消息时该任务可能瞬时超并发一个 worker（低频场景，可接受）。

### 任务

#### 修复的问题

- 修复归档大型任务时内存耗尽（OOM）崩溃的问题：归档改为流式写入快照，不再把整个任务一次性读进内存；同时补齐冷归档路径上的三处恢复缺口——现代安装的流量只存在 SQLite 里，此前在 PostgreSQL 提交与 SQLite 提交之间崩溃会让已归档任务的流量滞留在热存储且无从恢复，现在无论有无历史目录都会写暂存日志，缺失的 `journal.json` 也按可丢弃处理。
- 修复任务较多时系统卡顿的问题：加载对话与加载界面存在明显延迟。任务列表、任务上下文与探索记录的查询一并优化，前端的仪表盘、对话页与任务详情页同步减少了重复请求。

### 资产

#### 修改的功能

- 去掉企业资产范围「最多 256 条规则」的限制：逐个 IP / 域名录入范围的企业很容易撞上这个上限，撞上之后只能拆成多个企业，而范围本身并不因为条数多就更慢。前后端与 demo mock 三处上限一并移除，单条规则仍限 1024 字符，请求正文 2 MiB 的上限保留作兜底（约合四五万条规则）。

### 技能

#### 修复的问题

- 修复上传技能压缩包报「上传失败：zip: unsupported compression」的问题：Go 标准库只内置 Store / Deflate 两种解压器，压缩软件在非默认档位下写出的 bzip2、Zstandard 包一律解不开。现在补上这两种解压器（纯 Go 实现，不引新的外部依赖）；Deflate64 / LZMA / XZ / PPMd 等确实解不了的方式，以及加密压缩包，改为在解压前就报出中文提示，直接点名是哪个文件用了哪种压缩方式、该怎么重新打包，不再把底层英文错误甩给用户。
- 修复技能内文件名校验把中文文件名判为非法的问题：路径校验原先是 `[A-Za-z0-9-_./]` 的 ASCII 白名单，压缩包里只要有一个中文命名的文件（`参考/说明.md` 之类），整包上传就会以「压缩包含非法路径」失败。改为 Unicode 黑名单：允许各种语言的文件名与空格，仍然拒绝控制字符、非法 UTF-8、零宽与双向控制字符（RLO 文件名伪装）、`\ % # ? * : " < > |` 以及 `..` / 绝对路径 / 空路径段，防目录穿越的行为不变。技能名同样放开——ASCII 仍限小写字母、数字与连字符（agentskills.io 规范），中文等非 ASCII 字母可直接作技能名，但不接受空格、点和路径分隔符。
- 修复 Windows 压缩软件打出的中文包解压后文件名乱码或整包被拒的问题：这类 zip 不置 UTF-8 标志位、按 GBK 写文件名，现在按 GBK 兜底解码后再做路径校验。同时 `name: "中文技能"` 这种带引号的 frontmatter 也能正确取到技能名。

### UI

#### 新增的功能

- 发现页新增「全部发现」平铺视图并设为默认，与原「按任务分组」视图通过页头 Tab 切换：分组视图要逐个任务展开才看得到漏洞，只想跨任务扫一眼列表时反而绕路。平铺视图是一张跨任务大表（每页 10/20/50/100 条），行为与分组视图完全一致——勾选导出、行内展开看证据与详细报告、行内改名称/类别/严重度、改处置状态、深入、删除。两个视图共用统计卡片与筛选条，切换不丢筛选，当前视图与筛选项一并记在本地；轮询只打当前视图，行内改动会同步写两边缓存，切过去不会看到过期数据。
- 发现页新增「按资产」视图：左侧资产树（企业 → 根域名 / IP → 子域名 → 服务 → 接口，企业层只在资产确实有归属时才出现），右侧是选中节点整棵子树下的发现，与另外两个视图共用同一张表和同一批筛选条件。树只收有发现的资产，祖先链按需补齐（发现只挂在最深的接口上时，上面几层照样能拼出来），节点上的计数是子树聚合并按发现去重的；资产已删除或本就没关联资产的发现进「未关联资产」桶。与另外两个视图不同，资产视图不轮询——进入视图、改筛选、页内增删改发现、或点树上的刷新按钮时才查询，左树是导航结构，没必要每 5 秒重算。树上每层只显示相对上一层的增量（子域名去掉根域名后缀、服务显示 `https :443`、接口只显示路径），完整值在悬停提示与面包屑里；节点过多时整层丢弃接口/服务层级并给出提示，计数仍计入上层。

#### 修复的问题

- 修复手机端会话详情里会话记录被挤压看不全的问题：窄屏下折叠会话列表，把宽度让给记录本身。

### 依赖

#### 修改的功能

- 升级 norma v0.3.2 → v0.3.3：新增 `Config.MaxTokensField`，让 OpenAI Chat Completions 的输出上限可以改发 `max_completion_tokens`（推理模型只认这个键）。两个键互斥、只发其中一个，默认仍是 `max_tokens`。
- 升级 `golang.org/x/mod` v0.37.0 → v0.40.0，修复两处依赖安全告警。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)
- [@begininvoke](https://github.com/begininvoke)

## [0.3.6] - 2026-08-27

### LLM

#### 修复的问题

- 修复「非流式」开关保存后重新打开又变回「流式」的问题（#69）：配置列表接口的 DTO 漏了 `streaming` 字段，响应从不返回它，前端读到 `undefined` 后一律回落成默认流式；实际写入与 DB 存储本无问题，只是读不回来。DTO 补回该字段（不加 `omitempty`，`false` 也必须出现在响应里）。
- 测试连接改为校验模型确有回复、并按该配置真实的收发模式来测（#65）：此前只判 HTTP 是否成功，请求通但模型零回复（思考烧光预算 / 正文被安全策略吞掉 / 兼容层丢 `content`）也报「连接成功」，与会话里「不回话」的表现割裂；且测试恒走流式，非流式配置测的其实是另一条通道。现在空回复直接判失败、成功时在提示里展示模型回复，并把当前流式开关一并带入测试，让「测试通过」与「会话跑得通」保持一致。

### Agent

#### 修改的功能

- `list_facts` 改为分页 + 关键词过滤，避免事实多时单次调用撑爆上下文（#74）：默认返回最新 20 条，支持 `limit`（上限 100）/ `before` 游标 / `q` 摘要关键词，返回 `{facts, total, has_more, next_before}`；单条 summary 过长按字数截断（全文仍走 `node_detail`）。worker / planner 提示词同步为分页语义。旧库通过一次性迁移把新参数 schema 刷进工具目录表（`SeedTool` 首插入only，否则工具管理页显示「无参数」）。

### 工具

#### 新增的功能

- 「工具执行」页新增工具调用次数统计（#72）：工具栏「统计」按钮打开弹窗，按工具展示调用次数、占比与失败次数（次数降序）；沿用列表的任务 / 关键词筛选，统计整个结果集而非当前页，弹窗打开时才拉取。

### 依赖

#### 修改的功能

- 升级 norma v0.3.1 → v0.3.2：修复 OpenAI 系响应里被静默丢弃的 reasoning/refusal（Responses 补 `reasoning_text`）、reasoning 字段三名去重、空响应（零内容块）有界重试、压缩边界切断工具配对导致的网关 400（同时修复已烤进 transcript 的存量孤儿）。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.5] - 2026-08-25

### LLM

#### 新增的功能

- 每个 LLM 配置支持流式/非流式切换（默认流式）：开走流式 SSE；关走真·非流式（`stream:false`、一次性返回完整 JSON），可绕开部分网关糟糕的 SSE 实现（空帧、思考字段丢帧），代价是失去运行中的实时进度与实时 Token 计数。worker / planner / mainagent / chat / goals 均按当前激活配置动态取值；`llmpool` / `llmrec` / 任务运行时三层 Provider 包装均兼容非流式；`llm_profiles` 新增 `streaming` 列并 `ALTER` 补旧库（默认 `true`，旧配置无感）。
- 支持 OpenAI Responses API 格式的 LLM 配置：每个配置新增第三种格式 `openai-responses`（打 `POST /v1/responses`），与 Chat Completions / Anthropic 并列；`BaseURL` 归一化、默认模型 `gpt-5`；`llm_profiles` 的 `format` 约束加入 `openai-responses` 并幂等迁移补旧库；前端格式下拉新增「OpenAI (Responses API)」。依赖升级 norma v0.3.1（含 `reasoning_content` 回传修复）。
- 录制 LLM 请求/响应 HTTP 原文：在 HTTP transport 层捕获真实 wire body，保留归一化视图看不到的工具 schema、`tool_use` 块与原始 SSE 帧；norma 内部重试的多次尝试逐次保留；`llm_records` 新增 `raw_request` / `raw_response` 两列并 `ALTER` 补旧库；录制页详情面板增加「原文」视图切换与请求/响应复制按钮（兼容非安全上下文的 `execCommand` 回退）。

### 对话

#### 修改的功能

- 会话列表多选改为「多选」模式开关：默认列表不再常驻每行勾选框（观感更干净），表头改为「共 N 个 + 多选」按钮；点「多选」进入选择模式（勾选框、全选、批量删除），「完成」退出并清空选择，批量删除全部成功后自动退出（有失败则留在选择模式便于重试）；单条重命名 / 置顶 / 删除仍走每行 ⋯ 菜单。

### UI

#### 修改的功能

- 任务管理、会话操作与流量查看体验增强（#57）：任务列表列排序偏好可持久化记忆、行内重命名改用图标直接触发（不再经菜单）、抽屉（sheet）交互与流量查看细节优化。

#### 修复的问题

- Worker 资产标签只显示域名与 IP，并正确处理空标签的场景。

### Agent

#### 新增的功能

- planner 判目标时新增「量化验收核对」：目标含可量化验收条件（资产测试覆盖度达到 X%、拿到 N 个 flag、获得某权限）时，`prove_goal` 前必须核对 `graph_overview` 的实测值（`coverage.pct`、findings 计数等），实测未达标则禁止 `prove_goal`、改为派意图补足差距，不得以「主要部分已完成/大体达成」为由提前标 met。修复了目标要求覆盖度 100%、实测仅 40% 却被判完成的问题。

#### 修改的功能

- 重写 planner 提示词中「本轮 0 意图」的判定依据：原文将 0 意图描述为「最常见、最重要的原则」，会让规划者在目标未达成、范围内仍有未测面时过早收手。现改为只在两种具体情况下才应产出 0 意图——① 想到的方向都已被 open/running/recent_done 意图覆盖；② 下一步依赖当前正在运行的 work 的产出、而产出尚未出现（应等其跑完、图更新后的下一次唤醒再规划）。并补充反向约束：确有未被覆盖且不依赖在跑 work 的新方向、或目标未达成且仍有未测面时，不要因「0 意图常见」而收手。
- 强化 worker 提示词中「否定结论的证据门槛」：对「不可注入/端口关闭/无登录入口」等可能让规划者放弃一整条方向的否定结论，要求下结论前先穷尽该意图内的合理手段（换编码/参数/路径/方法）；手段未走完或证据偏弱一律标 `confidence=inferred`，避免用轻率的 `observed` 否定把整条路线焊死（任务早期的错误否定尤其会把方向带偏且难以自愈）。
- 上述 planner / worker 默认提示词变更通过一次性迁移（`reseedPlannerPrompt` / `reseedWorkerPrompt`，各带 settings flag 守卫）追加为新版本并切为当前版本；旧版本保留在版本历史中，自定义过提示词的用户可在版本记录里恢复。

### 运维

#### 新增的功能

- 新增 `reset-password.sh` 重置管理员（用户名固定 `ARTEX`）密码：支持 local / docker 两种部署，连接信息可显式指定或自动从 `--dsn`/`$ARTEX_PG_DSN`/`config.json` 读取；在库内用 `pgcrypto` 生成与后端登录兼容的 bcrypt 哈希并写回 `settings.auth.password_hash`，重置后无需重启服务。密码经环境变量传入、不进入进程 argv，并做转义防注入。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

## [0.3.4] - 2026-08-24

### UI

#### 新增的功能

- 任务列表勾选多个任务后可批量修改分类，目标分类支持「未分类」以将任务移出当前分类；整批写入在一个事务内完成，失败项只会是勾选后已被删除的任务。

#### 修改的功能

- 新建任务的「任务分类」由下拉选择改为可搜索输入框：输入即过滤已有分类，库里没有的名称回车（或点下拉里的「创建」）即时新建并选中，选中项以可移除的 tag 展示；仍限单个分类。

### 对话

#### 修复的问题

- 修复会话已选定 LLM 配置、但全局无激活配置时，发送消息被「LLM 未配置，无法对话」拦截的问题。发送前的检查原本只看全局激活配置，而实际执行会优先用会话所选配置，两处解析逻辑不一致；现统一为同一套（会话/Agent 绑定优先，全局兜底）。
- 无法对话时的提示按状态细分：完全没有配置提示「添加配置」，有配置但未激活提示「激活或为本会话指定一个配置」，不再一律显示「未配置」，便于定位。

### Agent

#### 新增的功能

- 目标已全部达成的任务，主 Agent 经 `add_intent` 下发的意图可被 Worker 直接领取执行、跑完即止：此时 Planner 不再运行（任务无 open 目标即不进规划），避免其重判目标达成而取消刚下发的意图；frontier 抽干后任务回到已完成。主 Agent 下发意图前会依据意图内容反问用户是否将其登记为正式目标，登记则任务恢复常规自主规划。

#### 修改的功能

- `get_worker_trace` / `get_task_worker_trace` 的 `step_ids` 超过一次上限（5 个）时不再直接报错，改为返回前 5 步的完整内容，并在结果中通过 `returned_step_ids` / `omitted_step_ids` / `notice` 告知本次取了哪些、还有哪些未取，并提示「若已足够则无需再取」。传入的重复与非法 id 会先去重、剔除后再计数。

#### 修复的问题

- 任务列表改为按任务 id 降序（最新创建在最前），替换原先的按创建时间排序。同一时刻创建的多个任务时间戳相同、排序不稳定，配合每 10 秒轮询和内存 map 的随机遍历，会导致它们在列表里频繁互换位置。

### 资产

#### 修复的问题

- 修复企业归属重算被单行脏数据打挂：`assets.ip` 存了主机名（Agent 或资产 API 写入）时，`a.ip::inet` 会抛 `22P02`，导致新增/修改企业资产范围和删除企业全部失败并回滚。改用安全转换 `try_inet()`，非法值跳过而不是中断整条语句。
- 无法解析的 `ip` 不再静默跳过：企业范围保存后会明确提示有多少条资产的 `ip` 不是合法 IP（含具体 id 和取值），提醒这些资产不会被 IP/CIDR 规则归属；同一信息也写入服务端日志，覆盖没有前端响应的路径（删除企业、scopesentry 同步、Agent 写入）。
- 任务测试范围的 IP/CIDR 匹配同步改用 `try_inet()`，替换原先只检查字符集的正则守卫（`abc.def` 这类全 hex 字母的主机名此前仍会漏过并触发同样的报错）。

#### 修改的功能

- `ip`、`service`、`endpoint` 资产的 `ip` 字段不再接受主机名：`insert_assets` 和资产 API 会逐条返回带 `index` 的错误，并直接给出改正方法（改用 `type=subdomain` 填 `domain`，或先解析 A/AAAA 记录），Agent 可据此自行修正后重插。同批次中的其他资产不受影响，照常入库。

### 贡献者

- [@neouks](https://github.com/neouks)

## [0.3.3] - 2026-08-23

### Worker

#### 新增的功能

- 运行中的 Worker 支持单项暂停、恢复和取消；暂停保留意图、事实与漏洞，取消会在执行退出后事务性清理当前意图及其直接产物。
- 增加 `paused` 意图状态、执行栅栏和具名终止原因，防止暂停、取消或任务删除后出现迟到黑板写入。
- 增加可选任务并发上限；新建、恢复、漏洞深入和队列补位统一通过持久化 FIFO 准入路径。

#### 修改的功能

- Worker 单次运行墙钟默认时长由 600 秒调整为 1200 秒；超时任务复活后在下一次真实执行时重新计时。
- Worker、Planner 和主 Agent 的真实执行状态统一驱动任务状态徽标，修复 Worker 运行时仍显示“空闲”的问题。
- Worker 会话保留单项控制和当前会话 Token 汇总，模型名称移动到当前会话标题右侧展示。

#### 删除的功能

- 删除 Worker 多选、全选及批量暂停/继续界面，同时移除 Worker 批量控制 API 和 Mock 契约。
- 删除 Worker 列表行中的 Token 徽标与 Tooltip，底层完整 Token 账本和任务聚合接口继续保留。

### LLM

#### 新增的功能

- 任务支持有序 LLM 配置链；明确识别供应商额度不足时自动切换下一配置，并持久化当前配置、耗尽状态和错误摘要。
- 运行中和暂停任务支持编辑完整配置链、调整顺序和手动切换当前配置，从下一次 LLM 调用生效。
- 自动切换、手动切换和全链耗尽写入结构化系统活动，并通过任务活动流弹出可去重提醒。
- 增加任务角色模型解析接口，统一解析 Main Agent、Planner 和 Worker 下一次调用使用的配置与模型。
- 增加可选的全局 LLM Pool，支持配置调用顺序、指定模型失败兜底、健康状态、冷却恢复和手动重置。
- 增加始终开启的 LLM 用量账本，按任务、会话、模型和配置聚合输入、输出及缓存 Token。

#### 修改的功能

- 目标拆解、Planner、Worker 和主 Agent 共享任务级 LLM runtime（解析优先级见下）。
- 故障转移只响应明确的额度、余额或账单错误；普通限流、鉴权、网络、服务端和上下文错误不会错误切换。
- LLM 配置页改为配置卡片列表和右侧抽屉编辑，并提供 Pool 轮询顺序、优先级、排除项、健康状态和恢复操作。
- 配置链耗尽信息支持窄屏换行；当前模型由会话列表图标改为当前会话标题旁的文字标签和完整 Tooltip。
- 任务内各角色解析 LLM 的顺序调整为「Agent 绑定 → 任务配置链 → 全局」：显式绑定模型的角色始终跑在该模型上，未绑定角色才落到任务链，任务链为空时再落到全局。
- 出站代理留空即直连，不再回退 `HTTP_PROXY`/`HTTPS_PROXY` 环境变量（显式 `ARTEX_LLM_PROXY` 不受影响）；代理输入支持带账号密码的 `socks5://user:pass@host:port`。

#### 修复的问题

- 提交前（尚未产出任何输出）的瞬时流式失败在同一 provider 上安全退避重试，显著减少「只跑了一两个工具就中断、无总结、终态 `model_error`」的情况；额度耗尽、上下文过长和 4xx 确定性错误不重试，仍分别交由故障转移与压缩恢复处理。

#### 删除的功能

- 删除会话列表中的 LLM 图标式标识，避免与 Worker 状态图标混淆。

### UI

#### 新增的功能

- 任务支持全局分类的创建、重命名、删除和筛选；新建任务可直接选择分类。
- 增加全局任务模板 CRUD 和右侧管理抽屉；新建任务可加载预设描述与目标，也可将当前内容另存为模板。
- 新建任务支持关联多个来源任务和多个企业资产范围；企业范围通过单个多行文本框自动识别域名、URL、IP、CIDR、ICP 和企业关键词。
- 任务测试资产支持实时新增和删除，记录人工、企业、继承或 Agent 发现等来源；Worker 会话标题旁显示当前测试资产及来源摘要。
- 发现页按任务分组并提供组内独立分页，支持为漏洞填写描述并创建高优先级深入意图。
- 对话支持重命名、置顶、取消置顶和删除；任务列表支持当前页批量暂停与继续。
- 流量详情和工具执行详情改为右侧抽屉；HTTP 报文补齐 `Host` 并高亮请求行、状态码、Header、JSON 和标记语言正文。
- 任务列表操作列新增「详情」与「暂停/继续」按钮；会话发送键位可在系统设置中配置（`Enter` / `Cmd+Enter` 等），Web 搜索区新增代理输入框。
- 会话标题右侧徽标改为显示 LLM 配置名称，模型 ID 移至 hover Tooltip；任务可设置可选名称，任务列表新增名称列与搜索（空则回退到描述）。
- 技能页增加使用次数、最近使用时间和缺失依赖统计，便于定位未生效或未安装的技能。

#### 修改的功能

- 任务标题改为可聚焦详情链接；任务资产、企业资产、发现任务组和组内漏洞使用服务端真实分页、稳定排序与精确总数。
- 新增企业改用右侧抽屉，范围录入统一为多行文本并提供实时识别、校验和类型预览。
- 主 Agent 输入框支持自动增长、`Enter` 发送、`Shift+Enter` 换行，并避免中文输入法组合态误发送。
- Agent 预览、任务报告和相关详情统一使用共享 Markdown 渲染；删除确认、长错误和移动端抽屉宽度统一修复。
- 任务模板选择框以模板名称显示和搜索、以模板 ID 提交；恢复系统原始字体尺寸，应用版本统一显示为 `0.3.3`。
- 任务总计和当前会话 Token 只高亮输入、缓存读取和输出数值；发送按钮使用更简洁的上箭头图标。
- 任务总览的测试范围显示企业名称而非 ID。

#### 修复的问题

- 含点号的普通文本不再被误判为 ICP 备案号。
- 修复变量目录中与全局运行时变量（如 `{{.Now}}`）撞名，导致 Agent 编辑器变量列表渲染出重复 key 的问题。

#### 删除的功能

- 删除任务卡片独立“进入”按钮，统一点击任务标题进入详情。
- 删除仪表盘“新建任务”按钮、新增企业的 Logo URL 输入项，以及发现页顶部和任务分组中的漏洞数量 Badge。
- 撤销全局字体增大 10% 的样式，并删除会话列表中的 Worker 选择框、模型图标和行级 Token 统计。

### Agent

#### 新增的功能

- 新任务可直接关联多个已有任务，实时只读继承直接来源任务的目标、事实、漏洞、已完成意图、资产范围和黑板上下文。
- 黑板读取工具支持按需查询来源任务节点、事实、漏洞和执行轨迹；继承节点带来源标记且所有写工具拒绝修改。
- 企业范围工具支持域名、URL、IP、CIDR、ICP 和企业关键词；关键词仅作为 Agent 范围提示，不参与资产自动归属。
- 漏洞深入操作会在原任务创建带资产锚点和 `derived_from` 边的高优先级人工 Worker 意图。
- 总览新增「目标管理」卡片，支持人工查看、新增、修改和删除目标；新增或修改会通知 Planner 并复活任务，删除硬删目标节点（级联删边与锚点）但不复活。
- 主 Agent 默认获得 `steer_work` 工具，可对运行中的 Worker 实时注入纠偏指令而不打断、不丢失进展（仍校验意图归属本任务）。

#### 修改的功能

- 来源任务意图不进入新任务 frontier，新任务继续使用独立 exploration、执行队列、工作目录和对话历史。
- 删除运行中的意图不再销毁数据：改为停到 `stopped`、要求填写删除原因、把原因作为事实挂到该意图并写入 payload，规划者按 `cancelled` 触发感知（保留意图内容与原因）。
- 主 Agent 对话改为服务端活动流驱动，发送失败可恢复输入；打开会话时自动贴底并在详情懒加载后保持最后回复可见。
- 任务暂停会终止当前 Main Agent、Planner 和 Worker 调用，但不阻止暂停期间用户主动发起新的主 Agent 编排会话。
- 取消、关闭和流式中断统一保留真实终止原因、已生成内容、运行轮数、耗时、Token 与未返回工具调用。

#### 删除的功能

- 删除主 Agent 客户端乐观消息回显，避免暂停、失败或并发活动下出现重复消息和跨会话串流。

### 约束

#### 新增的功能

- 目标拆解阶段先抽取操作约束（allow/deny）再拆目标，主 Agent 运行时可补充；约束按最高优先级注入 Planner 与 Worker 系统提示，去偏后多样性与拓面探索显式服从约束。
- 总览新增「约束管理」卡片与增删改接口；约束注入范围可按 Planner / Worker 分别开关（默认都开，每轮读取、即时生效）。新表 `task_constraints` 使用 `CREATE TABLE IF NOT EXISTS`，旧库自动补建。

### 拦截

#### 新增的功能

- 命令拦截在正则/字符串规则之外新增模型兜底审批：一条规则都未命中时由模型做 `ALLOW`/`ASK`/`DENY` 语义判定，失败回退动作与审批超时动作可配置；拦截页拆分「拦截规则 / 模型配置」两个 Tab，模型判定结果标注 `[模型]` 前缀与理由。

#### 修复的问题

- 加固裁判输出解析，避免正确的 `DENY` 判定被误当作放行。

### 流量

#### 修改的功能

- 流量录制改为整条 exchange 落 SQLite（大正文溢出到按 hash 去重的 blob 桶），文本正文建 trigram 全文索引，支持任意子串与中文搜索；删除退化为单条 SQL 事务，从数小时降到毫秒级且期间不再停摆录制。新增大 body 流式下载与 `traffic_search` 全文参数；旧文件树数据免迁移，仍可读、可搜、可删。

### 任务与资产

#### 新增的功能

- 创建任务新增「资产覆盖度功能」开关（默认开）：关闭后不计算与展示覆盖度、态势图只显示资产、不自动累积 `task_scope`，相关工具从 Planner / 主 Agent 剔除；企业关联不受此开关影响。
- `insert_assets` 每条资产新增 `related` 标记（默认 `true`）：仅在开启覆盖度时生效，`false` 只入共享资产库、不计入本任务覆盖度（如顺带发现的旁站或无关资产）。
- 企业范围和任务测试资产统一支持域名、URL、IP、CIDR、ICP 与关键词文本识别；域名/IP 可创建或复用全局资产，CIDR/ICP/关键词保留为任务范围上下文。

### 构建

- `build.sh --release` 支持一次构建 Linux amd64/arm64、macOS amd64/arm64 和 Windows amd64，并生成带 `skills/`、配置示例和 README 的 zip 发布包。
- 使用 Go linker 去除调试信息并生成 zip 发布包；UPX 改为显式可选，避免其自解压 ELF 在部分 Linux 环境启动时发生段错误。
- Release Workflow 对 Linux amd64 二进制执行启动冒烟测试，并随发布包提供 `SHA256SUMS`。

### 贡献者

- [@neouks](https://github.com/neouks)

## [0.3.2] - 2026-08-20

### Added

- 新建任务支持关联多个已有任务，实时、只读继承直接来源任务的事实、漏洞、已完成意图、资产范围和黑板上下文；新任务仍使用独立的执行队列、工作目录和会话历史。
- 任务支持有序 LLM 配置链。明确识别到供应商额度不足时自动切换到下一配置，并持久化当前配置、耗尽状态和结构化审计活动。
- 运行中和暂停任务支持编辑 LLM 配置链、调整顺序及手动切换当前配置；自动切换、手动切换和全链耗尽会在任务详情页提示。
- 运行中的 Worker 支持暂停、恢复和取消。暂停保留黑板数据，取消会在 Worker 停止写入后事务性清理该意图及其直接产出的事实、漏洞和执行记录。
- 删除任务可选择同时清理关联资产、流量、漏洞和任务落地文件，并增加删除屏障、并发保护和可审计的删除统计。
- 增加可选的任务并发上限；达到上限的新任务按 FIFO 排队，并在运行槽位释放后自动启动。
- 增加任务资产分页、公司资产分页、任务分类统计及分页意图 Mock 契约。
- 增加 `build.sh` 单二进制构建脚本，支持静态前端导出、资源嵌入、跨平台目标和构建版本注入。

### Changed

- 任务级显式 LLM 配置链与现有全局 LLM Pool 并存；显式链继续采用严格的额度故障转移语义，无显式链时沿用 Agent 绑定和全局配置规则。
- 主 Agent 输入框支持自动增长的多行输入，`Enter` 发送、`Shift+Enter` 换行，并避免中文输入法组合态误发送。
- Planner、Worker 和主 Agent 共享任务级 LLM runtime；任务链使用候选模型中最小上下文窗口作为安全压缩阈值。
- 任务详情页按真实 LLM 调用状态展示运行、空闲和暂停状态；来源任务的事实、漏洞、意图、资产引用和图谱节点统一标记来源并保持只读。
- Agent 预览、任务报告和相关详情视图统一使用共享 Markdown 渲染组件。
- LLM 模型配置采用卡片和抽屉交互，模型列表在抽屉内支持独立滚动。
- 任务暂停不再拦截主 Agent 对话：主 Agent 编排会话独立于任务暂停，暂停中仍可继续发送新消息（暂停只终止当前进行中的那一轮）。
- Worker 单次 run 的墙钟默认时长由 600 秒调整为 1200 秒。

### Fixed

- 移除主 Agent 控制台的乐观回显，改为纯服务端数据渲染，修复暂停或发送失败等场景下消息错乱、串入其他会话内容的问题。
- 打开主 Agent 会话默认滚动到底并完整显示最后一条回复：最后一条回复的完整内容懒加载展开后自动贴底，不再被顶出屏幕。
- 修复暂停任务后主 Agent 会话仍继续运行，以及编排 Agent 暂停任务时未同步停止主 Agent 的问题。
- 修复任务完成、Planner、Worker 或主 Agent 实际运行时，任务状态徽标与操作按钮状态不同步的问题。
- 修复 Worker 取消、任务删除和并发写入之间可能产生迟到黑板写入或残留文件的问题。
- 修复 Markdown 预览失效、删除确认长文本溢出、移动端宽度和部分任务详情按钮未对齐的问题。
- 为所有 Agent 取消路径增加具名终止原因，活动详情可显示取消方、终态、运行轮数、耗时、Token 使用量和未返回的工具调用。
- 修复后端关闭时父 context 可能抢先覆盖具名 `shutdown` 原因的竞态，以及中文活动摘要按字节截断导致乱码的问题。
- 修复带部分流式输出的取消事件丢失真实终止原因的问题，同时保留取消前已生成的内容。

### 贡献者

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

[Unreleased]: https://github.com/Autumn-27/ARTEX/compare/v0.3.10...HEAD
[0.3.10]: https://github.com/Autumn-27/ARTEX/compare/v0.3.9...v0.3.10
[0.3.9]: https://github.com/Autumn-27/ARTEX/compare/v0.3.8...v0.3.9
[0.3.8]: https://github.com/Autumn-27/ARTEX/compare/v0.3.7...v0.3.8
[0.3.7]: https://github.com/Autumn-27/ARTEX/compare/v0.3.6...v0.3.7
[0.3.6]: https://github.com/Autumn-27/ARTEX/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/Autumn-27/ARTEX/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/Autumn-27/ARTEX/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/Autumn-27/ARTEX/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/Autumn-27/ARTEX/compare/v0.3.1...v0.3.2
