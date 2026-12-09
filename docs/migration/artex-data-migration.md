# ARTEX → Ghoul 数据迁移与原生部署方案（v2 · 已执行）

> 文档性质：迁移设计 + 执行记录 + 验收结论
> 执行日期：2026-12-03
> 源环境：Kali `<源主机>`，`<源仓库路径>`（应用已停，数据与卷保留）
> 目标基线：`<Ghoul 仓库路径>`，分支 `codex/ghoul-toshell-integration`，HEAD `ee63486`
> 执行状态：**已执行并验收**（数据库 + 文件面 + 原生进程全部就位）

## 1. 结论摘要

1. **应用原生**：Ghoul 编译为单文件静态 ELF（内嵌前端，`-tags embedui`），以 kali 身份直接运行，端口 `127.0.0.1:9787`（UI/API）与 `127.0.0.1:9788`（录制代理）。
2. **数据库容器化**：只有 PostgreSQL 16 跑 Docker（`ghoul-db/postgres`，`127.0.0.1:5432`，数据目录 `./pgdata`），迁移/备份/换机都只需处理一个数据库容器和一个目录。
3. **Toshell 原生**：官方 release `v1.4.3` 二进制（SHA-256 校验），端口 `18081`（API/控制台）、`18082`（MCP）、`18090`（C2 listener）、`18091`（载荷托管），全部只绑回环。
4. **端口避让**：刻意不使用 ARTEX 的 `8787/8788` 与 CyberStrikeAI 的 `8080/8081`，两者将来重启互不冲突。
5. **停机窗口**：源应用此前已由用户停止，本次迁移对源只做只读 + 临时起 postgres 做 dump，实际迁移动作为 **15 分钟内完成**（dump 20 s、恢复 23 s、文件 7.0 GB 约 72 s）。
6. **结果**：数据库 53 表 → 83 表（新增 30、删除 0），核心表行数与源库**逐项相等**；文件面 64,638 个文件 / 7.0 GB 迁入，排除项 335 个（全部为 `__pycache__` 与 `core.*`）；`tasks/findings/conversations` 无增减；C2 实例 `healthy`；MCP 注册 38 个工具、放行 13 个只读工具。

与 v1 文档最重要的差别：v1 面向"跨机、全 Docker、流量为空、停机 30–60 分钟"的假设；实测是**同机、应用原生、流量索引有 16,514 条交换**。旧结论中"没有可迁移的结构化流量"已作废（见 §12）。

## 2. 本机实测事实（方案依据）

### 2.1 宿主与工具链

| 项目 | 实测值 |
|---|---|
| 系统 | Kali Rolling 2026.2，内核 6.19.14，8 核 / 15 GiB / 交换 953 MiB |
| 磁盘 | `/` 118 GiB；迁移前可用 31 GiB，迁移后可用 21 GiB（数据集 7.0 G + 备份 220 M + PG 数据） |
| Go / Node / npm | go 1.26.4（mise）、node 26.13.0、npm 11.20.0 |
| Docker | 29.5.2 + Compose v5.1.3（daemon 运行中；本会话通过免密 sudo 调用） |
| PG 客户端 | psql/pg_dump/pg_restore 18.3（**仅用于查询**；dump/restore 均用容器内 PG16 的 16.15） |
| 构建链 | `x86_64-w64-mingw32-gcc`、`i686-w64-mingw32-gcc`、upx、mise、uv、envsubst、sqlite3 |
| 浏览器 | `/opt/google/chrome/chrome`、chromium；`playwright-cli 0.1.25` 已装（finding 截图依赖） |
| 未装（可选） | garble（Toshell 构建载荷时的混淆器，缺失只告警不阻塞） |

### 2.2 源库（PostgreSQL）

| 项目 | 实测值 |
|---|---|
| 版本 / 库大小 | 16.15 / 539 MB（v1 记录为 407 MB） |
| public 表数 | 53 |
| 卷 | named volume `artex_pgdata`（应用容器已不存在，卷保留） |
| 核心行数 | tasks 30、conversations 393、activity 199,709、conversation_activities 20,194、exploration_nodes 3,196、exploration_edges 4,562、assets 2,059、findings 362、finding_retests 29、llm_usage 48,457、tool_usage 14,145、server_logs 7,376 |
| 配置对象 | settings 31、agent_prompts 8、tools 51、agents 8、llm_profiles 6、llm_profile_health 1 |
| **流量证据** | `traffic_evidence_snapshots` 181 行；`finding_traffic_bindings` 196 行，**0 条悬空**；54 个 finding 带流量证据 |
| 任务状态 | 24 done、6 created（均 `paused=true`） |

### 2.3 源数据目录

| 路径 | 实测 |
|---|---|
| `data/` | 7.1 GB / 64,973 个常规文件（另 12,663 目录、62 符号链接） |
| `data/tasks/` | 62,024 个文件（32 个任务目录） |
| `data/sessions/` | 696 |
| `data/transcripts/` | 1,422 |
| `data/traffic/` | 95 个文件；`_index/index.sqlite` 554,360,832 B（mtime 11-30）；`_blobs` 91 个 / 114 MB；`_ca` 3 个（mitmproxy CA） |
| `data/noa/` | 449 个 / 33 MB（NOA 上下文压缩归档，v1 文档漏项） |
| `data/drafts/` | 30 个 |
| `data/evidence/` | 空（`blobs/` 子目录在目标侧创建） |
| `skills/` | 5 个目录 / 27 个文件；其中 `aws-iam-policy-analysis`、`azure-ad-attack` 为 `0700 nobody`（kali 不可读） |

### 2.4 权限事实（决定必须 root 迁移）

- 57,385 个文件属主 `nobody:nogroup`，4,260 个 `kali:kali`；**512 个文件对 kali 不可读**（0600 nobody，多为 `.class/.jar/.promisor/.ovpn/.xml/.db`，含 6 个 `data/tasks/25` 下的 evidence `.md`）。
- 两个 skill 目录 `drwx------ nobody`，kali 侧 0 个可读文件。
- 原生 Ghoul 以 kali 运行 → 迁移后必须 `chown -R kali:kali`，否则这些文件对应用永久不可读（不是"丢文件"，是"读不到"）。

### 2.5 端口占用（迁移时实测）

已占用：`22 3080(DSH) 6379 8080(CyberStrikeAI) 8081(CyberStrikeAI MCP) 8082 8099 9400 9401 16379 18288 27017 28789 33306 8787(ARTEX) 8788(ARTEX 代理)`。

## 3. 架构决策

### 3.1 应用：原生单二进制（选定）

- 产物：`./ghoul`，40 MB，`ELF 64-bit LSB executable, statically linked, stripped`，内嵌 Next 前端（`server/webui/dist` 经 `//go:embed` 打包）。
- 运行：`./start.sh -addr 127.0.0.1:9787 -proxy 127.0.0.1:9788`，工作目录为仓库根（`data/`、`skills/`、`config.json`、`jwt.key` 都相对它解析）。
- 版本：`git describe` = `ee63486`；`selfupdate.CompareVersions` 对 hash 版本判定不可比较 → **页面"一键更新"自动禁用**，官方 Release 不会覆盖本地构建。
- 代价：无容器隔离；由 `systemd --user` 或 `start.sh` 的重启循环看护（见 §11）。

### 3.2 数据库：Docker 容器（选定）

- 单元：`docker-compose.db.yml`（顶层 `name: ghoul-db`），只含 `postgres:16-alpine`。
- 端口：`127.0.0.1:5432:5432`（不暴露局域网）。
- 数据：`./pgdata` bind mount；alpine 镜像内 postgres 为 `uid/gid 70`，首次必须先 `install -d -o 70 -g 70 -m 700 pgdata`，否则 initdb 失败。
- 理由：迁移=一个 dump + 一个目录；升级/回退简单；与 `pgdata` 同目录便于整目录冷备。主 `docker-compose.yml`（全栈）保持不动，作为回退路径。

### 3.3 Toshell：原生二进制（选定）

| 维度 | 原生 release 二进制（采用） | Docker sidecar（保留为回退） |
|---|---|---|
| 获取 | 13.5 MB + SHA-256 校验，秒级 | 构建需拉 golang/bookworm 并 apt 装 mingw，约 1.2–1.5 GB |
| 载荷构建 | 宿主 Go 1.26.4 + **x86_64 与 i686 两套 mingw** + upx | 镜像只装 x86_64 mingw，386 DLL 建不出 |
| 与 Ghoul 连接 | `127.0.0.1:18081/18082` 直连 | 走 compose 服务名 + secret 卷 + 端口映射 |
| 隔离 | 无 | namespace/cgroup 隔离 |
| 守护 | `systemd --user`（未启用）/ 脚本重启循环 | `restart: unless-stopped` |
| 升级 | 换 `toshell/runtime`，配置/数据/密钥不动 | 重建镜像 |

补偿措施：全部只绑回环；`server.yaml` 与 `secrets/*` 为 0600；secret 只在首次生成（换 key 会让已下发植入端失联）；保留 `Dockerfile.toshell` + compose 的 sidecar 定义。

### 3.4 端口规划

| 用途 | 地址 |
|---|---|
| Ghoul UI/API | `127.0.0.1:9787` |
| Ghoul 录制代理 | `127.0.0.1:9788` |
| PostgreSQL 16 | `127.0.0.1:5432` |
| Toshell API/控制台 | `127.0.0.1:18081` |
| Toshell MCP | `127.0.0.1:18082` |
| Toshell C2 listener | `127.0.0.1:18090` |
| Toshell 载荷托管 | `127.0.0.1:18091` |

改端口：Ghoul 改 `deploy/native/start-ghoul.sh` 的 `GHOUL_ADDR/GHOUL_PROXY`；Toshell 改 `install-toshell.sh` 的 `TOSHELL_*` 后 `--force-config` 重渲染（注意会换 listener 密钥）。

## 4. 目录布局与配置来源

```
~/Desktop/Ghoul/
├─ ghoul                      原生二进制（内嵌前端）
├─ start.sh                   进程看护（0 正常退出 / 75 重启 / 其他退避）
├─ config.json                0600，skill_dir + c2 段（gitignore）
├─ .env                       0600，POSTGRES_* 与 LLM 配置（gitignore）
├─ jwt.key                    0600，沿用源密钥（登录态不失效）
├─ data/                      7.0 GB，迁移自 ARTEX/data
├─ skills/                    10 目录 / 32 文件（源 5 + Ghoul 内置 5）
├─ pgdata/                    PG16 数据目录（uid/gid 70，gitignore）
├─ migration-backups/         dump / 基线 / 排除清单 / 预检快照（gitignore）
├─ docker-compose.db.yml      仅 PG16
├─ toshell/
│  ├─ runtime/                release v1.4.3 解包（toserver、implant/、upx/ …）
│  ├─ configs/server.yaml     0600，首启时 toserver 写入 jwt/encryption key
│  ├─ secrets/                0600（api_key / mcp_token / admin_password）
│  ├─ data/implants/plugins/logs/
│  └─ server.yaml.template    旧 Docker 路径模板（保留）
└─ deploy/native/             脚本、模板、systemd 单元、README
```

配置优先级：`GHOUL_PG_DSN`（或旧 `ARTEX_PG_DSN`）> `config.json` 的 `database.dsn` 或分字段；`config.json` 查找顺序为 CWD → 可执行文件同级。`BaseDir()` = 可执行文件所在目录（`data/`、`jwt.key` 都相对它）。`deploy/native/start-ghoul.sh` 从 `.env` 派生 DSN 与全部 `GHOUL_C2_*`，无需手工 export。

## 5. 数据分层（基于实测修正）

| 级别 | 内容 | 本次处理 |
|---|---|---|
| **A 业务连续性** | PostgreSQL 全库；`data/{tasks,sessions,transcripts}`；`data/traffic/{_ca,_index,_blobs}`；`data/noa`；`skills` | 全部迁移 |
| **B 建议保留** | `data/drafts`；任务工作区内的 repo/工具产物 | 随 `data/` 整体迁移 |
| **C 独立冷备** | `.delete-staging/`、`traffic/_delete_staging/`、`__pycache__`、`core.*` | 排除，清单见 `migration-backups/excluded-files.txt`（337 行） |

与 v1 的差异：**traffic 从"建议/B 级"升为 A 级**——实测 16,514 条交换、181 个快照、196 条 finding 绑定，且快照正文通过 `source_traffic_id` 引用索引库与 blob，缺一不可；新增 `data/noa`。

## 6. 迁移实施

### 6.1 数据库（实测：dump 20 s / 恢复 23 s）

```bash
# 1) 只启动源库，不启动 ARTEX 应用
sudo docker compose -f ~/Desktop/ARTEX/docker-compose.yml up -d postgres

# 2) 门禁 A：源库非空
psql ... -c "select count(*) from tasks"      # 30
psql ... -c "select count(*) from activity"   # 199709

# 3) 容器内 PG16 导出
sudo docker compose -f ~/Desktop/ARTEX/docker-compose.yml exec -T postgres \
  pg_dump -U artex -d artex -Fc -Z6 --no-owner --no-privileges \
  > migration-backups/artex-20261203-122254.dump
# 219 MB，sha256 ffbc00d1fe28b7f06a29ef6e7edf2d69e033fbe0aea35bf3b1d842ae14fd25c3

# 4) 目标库（空）就绪
sudo install -d -o 70 -g 70 -m 700 pgdata
sudo docker compose -f docker-compose.db.yml up -d

# 5) 门禁 B：目标为空 → 单事务恢复
sudo docker compose -f docker-compose.db.yml exec -T postgres \
  pg_restore -U ghoul -d ghoul --no-owner --no-privileges \
  --exit-on-error --single-transaction < migration-backups/artex-*.dump

# 6) 停源库（卷 artex_pgdata 原样保留）
sudo docker compose -f ~/Desktop/ARTEX/docker-compose.yml stop postgres
```

行数对账结果（源 = 目标，逐项相等）：tasks 30、conversations 393、activity 199,709、conversation_activities 20,194、exploration_nodes 3,196、exploration_edges 4,562、assets 2,059、findings 362、finding_retests 29、finding_traffic_bindings 196、traffic_evidence_snapshots 181、llm_usage 48,457、tool_usage 14,145、server_logs 7,376、settings 31、agent_prompts 8、tools 51、agents 8、llm_profiles 6。

### 6.2 文件面（实测：64,638 文件 / 7.0 GB，约 72 s，102 MB/s）

```bash
sudo rsync -aHAX --numeric-ids --stats \
  --exclude '.delete-staging/' --exclude 'traffic/_delete_staging/' \
  --exclude '__pycache__/' --exclude 'core.*' \
  ~/Desktop/ARTEX/data/   ~/Desktop/Ghoul/data/
sudo rsync -aHAX --numeric-ids --stats \
  ~/Desktop/ARTEX/skills/ ~/Desktop/Ghoul/skills/          # 不带 --delete
sudo chown -R kali:kali ~/Desktop/Ghoul/data ~/Desktop/Ghoul/skills
```

核对：

| 项目 | 源 | 目标 | 说明 |
|---|---:|---:|---|
| `data/` 常规文件 | 64,973 | 64,638 | 差 335 = `__pycache__` 293 + `core.*` 42 |
| `data/tasks` | 62,024 | 61,690 | 差的 334 全在排除项内 |
| `data/sessions` | 696 | 695 | 差的 1 是 `conv-313/__pycache__` |
| `data/transcripts` | 1,422 | 1,422 | 一致 |
| `data/traffic` | 95 | 95 | 一致；`index.sqlite` 字节数一致 |
| `data/noa` | 449 | 449 | 一致 |
| `skills` | 27 | 32 | 目标多 5 个 Ghoul 内置 skill（`diff -rq` 只剩 "Only in dst"） |

迁移后 `find data skills ! -user kali` 计数为 **0**；两个原 `0700 nobody` 的 skill 目录各有 3 个文件成功恢复。

### 6.3 首启前 SQL

```sql
UPDATE tasks SET paused=true, queued=false
 WHERE status NOT IN ('done','failed') AND deleted_at IS NULL;   -- 6 行（created）
UPDATE llm_profile_health SET open_until=NULL, fails=0;          -- 1 行
```

执行前已把 `settings / agent_prompts / tools / agents / llm_profiles / llm_profile_health` 导出到 `migration-backups/preflight/`。

### 6.4 迁移标志门禁（本次实际采用"不删除已有标志"）

目标代码用 `settings` 键做一次性迁移守卫。源库 31 个键里，与目标守卫**同名**的有 22 个；**目标有、源库没有**的是 4 个：

```
tool_schema_refresh_v8_report_contract
reporter_prompt_delivery_contract_v1
finding_merger_agent_seed_v1
finding_merger_multi_group_prompt_v2
```

v1 方案建议"删除 24 个键让目标重放"。本次改判为**只让缺失的 4 个键自然重放，不删除已有键**，理由：

1. 守卫键按版本命名（`_v2`/`_v3`/`_v4`），源库已存在的键代表"源版本已经执行过同一版迁移"，目标无需重跑；真正的新增迁移天然是**新键**，不会被旧键挡住。
2. 强删会让 prompt 重放逻辑（当前提示词 ≠ 默认值就追加新版本并切换）**覆盖用户自定义 prompt**；`intercept_default_rules_*` 类守卫删除后还会把用户删掉的默认拦截规则**重新插回**。
3. 实测验证：首启日志出现 `已刷新 orchestration/platform 工具 schema 到代码默认(一次性)`、`reporter 提示词已升级为 8 章节 + Yakit 原始请求包契约`、`已预置「漏洞归并」agent`，4 个新键全部写入 `true`——说明目标版本的默认值确实生效，无需动旧键。

若后续确认某个旧键对应的默认值也需刷新，正确做法是导出该键 → 在页面用"重置为默认"→ 再删键让目标重放，而不是批量删。

### 6.5 首启 schema 升级（53 → 83 表，新增 30、删除 0）

新增表：

```
c2_event_cursor c2_events c2_evidence c2_instances c2_listeners
c2_operation_approvals c2_operations c2_session_bindings c2_sessions c2_tasks
finding_cases finding_case_blocks finding_case_events finding_case_members
finding_case_suggestions finding_dispatches finding_evidence finding_merge_jobs
host_install_jobs planner_handoffs poc_records runtime_bindings runtime_environments
shared_assets shared_asset_events shared_asset_versions
vuln_cpe_products vuln_cves vuln_pocs vuln_sync_state
```

启动日志无 `apply schema` / deadlock / constraint / FK / extension 错误，无 `error|failed|panic` 行；启动后执行 `ANALYZE` 成功。

### 6.6 种子对象变化

| 对象 | 源 | 目标 | 说明 |
|---|---:|---:|---|
| `tools` | 51 | 73 | 目标版本新增内置工具 schema |
| `agents` | 8 | 9 | 新增「漏洞归并」agent |
| `agent_prompts` | 8 | 10 | reporter 新契约 + 归并多组提示词（旧版本保留） |
| `settings` | 31 | 35 | +4 个新守卫键；`auth.password_hash` 原值保留 |

## 7. 执行记录（时间线）

| 时间 | 动作 | 结果 |
|---|---|---|
| 12:22:54 | 生成源基线（表行数 + settings 键长度） | `migration-backups/source-baseline-20261203-122254.txt` |
| 12:22:55–12:23:15 | `pg_dump -Fc -Z6` | 219 MB，sha256 `ffbc00d1…` |
| 12:23:23 | `install -d -o 70 -g 70 pgdata` + `compose -f docker-compose.db.yml up -d` | PG 16.15 就绪，0 张表 |
| 12:23:36–12:23:59 | `pg_restore --single-transaction` | 成功，行数与源库全等 |
| 12:24 | 预检导出 + pause 任务 + 复位 LLM health | 快照落 `migration-backups/preflight/` |
| 12:25 | 下载/校验 Toshell v1.4.3，探测默认绑定 | 8080/8081/18081；改指 18090/18091 |
| 12:26–12:27 | `build.sh`（npm ci + Next 16 静态导出 + `go build -tags embedui`） | `./ghoul` 40 MB 静态 ELF，版本 `ee63486` |
| 12:27:30 | `install-toshell.sh` + `start-toshell.sh` | 18081/18082/18090/18091 起，health 200，MCP 13 工具 |
| 12:28–12:31 | `rsync` 文件面 + `chown kali:kali` | 64,638 文件 / 7.0 GB |
| 12:29:30 | `start-ghoul.sh` | 监听 9787/9788；C2 注册；`reloaded 30 task(s)` |
| 12:30:02 | C2 健康检查 | `status=healthy`，`version=v1.4.3`，`commit=8bf4643…`，tcp listener running |
| 12:33–12:37 | UI/截图链路验证 | 登录页 DOM 含用户名/密码；`playwright-cli` 截图 40 KB |

## 8. 验收结果

| 项 | 结果 | 证据 |
|---|---|---|
| 二进制 | ✅ 静态 ELF 40 MB，`版本 ee63486 · go1.26.4` | 启动 banner、`file ghoul` |
| `/api/health` | ✅ 200 | `curl 127.0.0.1:9787/api/health` |
| 前端 | ✅ 登录页标题「Ghoul — 自主渗透测试控制台」，DOM 含用户名/密码/登录 | headless 渲染 + `playwright-cli` 截图 |
| 根路径 | ✅ `__next_error__` 外壳 + `NEXT_REDIRECT` 载荷，浏览器侧客户端跳转 `/function/tasks` → 未登录再跳 `/login`（netlog 实测请求 `/login`） | 见 §11 备注 |
| PostgreSQL | ✅ 16.15，仅 `127.0.0.1:5432`，`pgdata` 70:70/700 | `ss -lnt`、`ls -ldn` |
| 表结构 | ✅ 53 → 83，新增 30，删除 0 | `pg_tables` 差集 |
| 核心行数 | ✅ 19 张表逐项相等 | §6.1 |
| 流量证据 | ✅ 索引 16,514 exchanges / 16,514 bodies / 136 blob_refs，181 快照、196 绑定、0 悬空 | sqlite + psql |
| 文件面 | ✅ 64,638 / 7.0 GB，排除项 335 个有清单 | `rsync --stats`、`excluded-files.txt` |
| 属主 | ✅ 非 kali 文件 0 个 | `find ! -user kali` |
| 任务状态 | ✅ 30 个任务，6 个非终态全部 `paused` | SQL |
| LLM | ✅ 6 条 profile 全部可构建，池轮询启用，health 已复位 | 启动日志 + `llm_profile_health` |
| C2 | ✅ `c2_instances` 1 行，`status=healthy`，channels tcp running/listeners=1 | psql |
| MCP | ✅ `mcp_servers` 1 行 `Toshell`，URL `…/mcp`，token 走 `file:` 引用，白名单 13 工具 | psql + 启动日志 |
| 截图能力 | ✅ `playwright-cli 0.1.25` 安装，chromium-1217 就绪，实测截图成功 | `/tmp/pw-login.png` |
| 磁盘 | ✅ 迁移后可用 21 GiB | `df -h` |

**未验证（需人工）**：登录后的页面级检查（任务列表/详情、历史会话加载、探索图、漏洞详情与流量回放、报告下载、附件预览）。这些需要你的管理员口令，接口层已确认 401 正常、静态资源 200。

## 9. 回退

| 回退点 | 内容 |
|---|---|
| R0 | 源 `ARTEX/` 目录 + 卷 `artex_pgdata`（本次全程只读，未改一行） |
| R1 | `migration-backups/artex-20261203-122254.dump` + `.sha256`（219 MB） |
| R2 | `migration-backups/source-baseline-*.txt` + `excluded-files.txt` |
| R3 | 首启前 `pgdata`（当前为升级后的结构；如需原始快照，重建即可：`down -v` + 重跑 dump 恢复） |
| R4 | `migration-backups/preflight/*.csv` + 首启日志 `/tmp/ghoul-run.log`、`/tmp/toshell.log` |

触发回退：停 ghoul → 保留现场 → `docker compose -f docker-compose.db.yml down -v` → 重跑 `deploy/native/migrate-artex.sh db` → 重新执行 §6.3。源环境可随时继续用原容器起服务（`ARTEX/docker-compose.yml` 未改动）。

## 10. 安全与凭据

- `.env`、`config.json`、`jwt.key`、`toshell/configs/server.yaml`、`toshell/secrets/*` 均为 `0600`；`toshell/secrets` 目录 `0700`。
- `jwt.key` 沿用源密钥（mtime 保留 11-09），旧浏览器登录态不失效。
- `settings.auth.password_hash` 原值保留，管理员口令不变。
- 数据库 dump 含 LLM API Key 与任务凭据，按最高敏感级管理；`data/traffic/_ca/` 含 CA 私钥。
- 迁移用的免密 sudo 已在收尾时撤销（`/etc/sudoers.d/010-kali-nopasswd` 已删除），日常启停走 `svc.sh`，不需要 sudo。
- 需要 root 的操作只剩：Docker 容器管理（`sudo docker compose …`）与系统级安装。
- 建议：源环境保留至验证完成后 7 天；期间不要对源卷做任何写操作。

## 11. 遗留项与后续建议

1. **已注册 systemd 用户级服务并设为自启**（2026-12-03 收尾）：
   - `deploy/native/install-services.sh --enable` 安装到 `~/.config/systemd/user` 并 enable；本机 `Linger=yes`，重启 Kali 后无需登录桌面即自动运行（数据库容器由 Docker `restart: unless-stopped` 拉起）。
   - 一键启停：`deploy/native/svc.sh start|stop|restart|status|logs|stop-all`，全程不需要 sudo。
   - `start-ghoul.sh` 等待 `127.0.0.1:5432` 最多 45 s；`start-toshell.sh` 已修正 SIGTERM 下的退出码，`systemctl --user stop` 后单元为 `inactive`（不再是 `failed`）。
2. **根路径 `/`** 是 Next 静态导出的重定向外壳（`NEXT_REDIRECT`）：浏览器打开 9787 会自动跳到任务页/登录页；直接访问 `/login` 也可以。若希望服务端直接 302，可在反向代理层加一条 rewrite。
3. **`index.sqlite` 未启用 auto_vacuum**（启动日志提示）：删除流量后文件不会缩小，需要时在流量页执行一次"存储压缩"。
4. **Toshell C 载荷**：Go 载荷开箱可用；C 载荷默认走 `x86_64-w64-mingw32-gcc`，如需 386 DLL 需在构建时指定 i686 工具链，建议先在测试目标上验证再投产。
5. **garble 未装**：Toshell 载荷混淆不可用（只告警）；需要时 `go install mvdan.cc/garble@latest`。
6. **备份建议**：
   ```bash
   sudo docker compose -f docker-compose.db.yml exec -T postgres \
     pg_dump -U ghoul -d ghoul -Fc -Z6 > backup-$(date +%F).dump
   tar --exclude='./pgdata' -czf ghoul-state-$(date +%F).tgz \
     data skills toshell/configs toshell/secrets toshell/data jwt.key config.json
   ```
7. **源数据保留**：`ARTEX/data` 与 `artex_pgdata` 建议保留 7–30 天后清理；清理前确认目标侧验收完成。

## 12. v1 文档结论修正清单

| v1 结论 | 实测事实 |
|---|---|
| 源在远程 VM，需 SSH/加密传输，停机 30–60 分钟 | 源=目标同机；本机复制，全程 15 分钟 |
| 磁盘 79 G / 剩 8.9 G，不能在本地落副本 | 118 G / 剩 31 G，本地 dump + 副本均可行 |
| `data/` 5.1 GB / 40,647 文件 | 7.1 GB / 64,973 文件（迁移时点） |
| transcripts 1,082、sessions 601、tasks 25 | 1,422、696、30 |
| **流量索引 `exchanges=0`，无可迁移结构化流量** | **16,514 exchanges / 16,514 bodies / 136 blob_refs；181 快照、196 绑定；traffic 升 A 级** |
| 目标 `finding_traffic_bindings` 等对象旧库无数据 | 旧库已有 196 条绑定与 181 条快照，**不需要重建** |
| 未提及 `data/noa` | 449 文件 / 33 MB，纳入 A 级 |
| 建议删除 18 个重名迁移标志 | 同名的 22 个**不应删**（会覆盖自定义 prompt / 复活已删拦截规则）；只让 4 个新键重放 |
| 目标 `/opt/ghoul` + 全栈 `docker compose up -d` | 原生二进制 + 仅 PG 容器 + 原生 Toshell |
| 目标 schema 71 表 | 实测升级后 83 表（新增 30） |
| 源无 `jwt.key`，登录态会失效 | 源 `data/` 无 key，但目标仓库根已有 `jwt.key`（11-09），已沿用 |
| 验收需另起目标机人工点 | 同机双库 SQL 对账 + 文件计数 + 只读 API 抽查 |

## 13. 附录

### A. 脚本清单（`deploy/native/`）

| 文件 | 用途 |
|---|---|
| `install-toshell.sh` | 下载/校验 release、解包到 `toshell/runtime`、生成 secret、渲染 `server.yaml` |
| `start-toshell.sh` | 前台启动 + 退避重启；cwd 固定 `toshell/`（plugins 落 `toshell/plugins`） |
| `start-ghoul.sh` | 加载 `.env` → 派生 DSN 与 `GHOUL_C2_*` → `start.sh -addr 9787 -proxy 9788`；先探测 5432 |
| `migrate-artex.sh` | `db` / `files` / `verify` 三段，含空库/非空门禁与行数对账 |
| `toshell.server.yaml.template` | 原生路径、回环绑定、13 工具白名单 |
| `install-services.sh` | 安装 systemd 用户级单元，`--enable` 设为自启 |
| `svc.sh` | 一键 `start/stop/restart/status/logs/stop-all/enable/disable` |
| `update-ghoul.sh` | 一键更新：`git pull --ff-only` → 重建 → 原子替换 → 重启 → 健康校验 → 失败回滚（`--backup`/`--no-pull`/`--dry-run`/`--force`） |
| `systemd/{ghoul,toshell}.service` | 用户级常驻单元（自带 PATH/HOME，开机等 5432 就绪） |
| `README.md` | 一页式 Runbook（首次部署/日常/升级/回退/排障） |

### B. 常用命令

```bash
cd ~/Desktop/Ghoul
sudo docker compose -f docker-compose.db.yml ps          # 库状态
curl -s 127.0.0.1:9787/api/health                        # 应用健康
curl -s 127.0.0.1:18081/api/v1/health                    # C2 健康
curl -s -H "X-API-Key: $(cat toshell/secrets/toshell_api_key)" \
     127.0.0.1:18081/api/v1/sessions                     # C2 会话
./deploy/native/migrate-artex.sh verify                  # 迁移对账
```

### C. 本次产物

| 文件 | 说明 |
|---|---|
| `migration-backups/artex-20261203-122254.dump` | 219 MB 逻辑备份 |
| `migration-backups/artex-20261203-122254.dump.sha256` | `ffbc00d1…` |
| `migration-backups/source-baseline-20261203-122254.txt` | 源库表行数与 settings 键 |
| `migration-backups/target-counts-*.txt` | 目标行数 |
| `migration-backups/preflight/*.csv` | 首启前配置快照 |
| `migration-backups/excluded-files.txt` | 排除项清单（337 行） |
