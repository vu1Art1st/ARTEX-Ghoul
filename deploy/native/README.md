# 原生部署 Runbook（Ghoul + Docker PostgreSQL + 原生 Toshell）

本目录是"应用原生、数据库容器化"这套部署的可执行实现。完整决策与迁移记录见
[`docs/migration/artex-data-migration.md`](../../docs/migration/artex-data-migration.md)。

## 1. 拓扑与端口

```
宿主机 `<部署主机>`（kali）
├─ ghoul 原生进程   127.0.0.1:9787  UI/API
│                  127.0.0.1:9788  流量录制代理
│   binary  ./ghoul                内嵌前端（-tags embedui），静态链接
│   data    ./data                 迁移自 ARTEX/data
│   skills  ./skills               内置 8 个 + 源 5 个合并
│   config  ./config.json          skill_dir / c2 段（gitignore）
│   secret  ./jwt.key              登录态签名密钥（0600）
├─ docker: ghoul-db/postgres       127.0.0.1:5432 → ./pgdata（uid/gid 70）
└─ toshell 原生进程  127.0.0.1:18081 API/控制台   127.0.0.1:18082 MCP
                    127.0.0.1:18090 C2 listener  127.0.0.1:18091 载荷托管
    runtime ./toshell/runtime      官方 release v1.4.3（SHA-256 校验）
    config  ./toshell/configs/server.yaml（0600，含生成的 jwt/encryption key）
    secret  ./toshell/secrets/*（0600）
    data    ./toshell/{data,implants,plugins,logs}
```

端口选择原则：**不占用 ARTEX（8787/8788）与 CyberStrikeAI（8080/8081）**。
当前宿主已占用：`22 3080 6379 8080 8081 8082 8099 9400 9401 16379 18288 27017 28789 33306`。
改端口只需改 `start-ghoul.sh` 顶部的 `GHOUL_ADDR/GHOUL_PROXY`，以及
`install-toshell.sh` 的 `TOSHELL_*` 环境变量（改了要 `--force-config` 重渲染，
注意会更换 listener 密钥，已下发植入端会失联）。

## 2. 首次部署顺序

```bash
cd ~/Desktop/Ghoul

# ① 数据库（只需一次目录属主修正；alpine 镜像里 postgres 是 uid/gid 70）
sudo install -d -o 70 -g 70 -m 700 pgdata
sudo docker compose -f docker-compose.db.yml up -d

# ② 应用二进制（内嵌前端；版本号取 git describe）
GHOUL_OUTPUT="$PWD/ghoul" GHOUL_BUILD_VERSION="$(git describe --tags --always --dirty)" ./build.sh

# ③ Toshell 运行时（下载 + 校验 + 解包 + 生成 secret + 渲染配置）
./deploy/native/install-toshell.sh

# ④ 数据迁移（首次；已迁移过可跳过，脚本带门禁不会覆盖非空目标库）
sudo ./deploy/native/migrate-artex.sh db
sudo ./deploy/native/migrate-artex.sh files
./deploy/native/migrate-artex.sh verify

# ⑤ 注册服务并启动（首次加 --enable 设为开机自启）
./deploy/native/install-services.sh --enable
./deploy/native/svc.sh start
```

首次启动 Ghoul 会做 schema 升级（53 → 83 张表、幂等 DDL、advisory lock）并重放
目标版本新增的一次性迁移；`migrate-artex.sh db` 之后不需要手工改库。

## 3. 日常操作

```bash
# 一键启停（systemd 用户级服务，不需要 root、不弹密码）
deploy/native/svc.sh start      # PostgreSQL（如未运行）→ Toshell → Ghoul
deploy/native/svc.sh stop       # Ghoul → Toshell（数据库容器保留，下次启动更快）
deploy/native/svc.sh stop-all   # 连数据库容器一起停
deploy/native/svc.sh restart
deploy/native/svc.sh status     # 单元状态 + 端口 + 健康检查
deploy/native/svc.sh logs ghoul # 或 logs toshell

# 备份（数据库 + 文件面 + toshell 状态）
sudo docker compose -f docker-compose.db.yml exec -T postgres \
  pg_dump -U ghoul -d ghoul -Fc -Z6 > backup-$(date +%F).dump
tar --exclude='./pgdata' -czf ghoul-state-$(date +%F).tgz data skills toshell/configs toshell/secrets toshell/data jwt.key config.json
```

`pgdata/` 是 PG16 的数据目录（uid 70），整目录冷备需先 `stop`；热备用上面的 `pg_dump`。

## 4. 服务注册与开机自启

```bash
deploy/native/install-services.sh --enable   # 一次性：装到 ~/.config/systemd/user 并设为自启
systemctl --user status ghoul toshell        # 查看
```

- 单元是**用户级**的（`User=kali`），`svc.sh` 用 `systemctl --user` 操作，全程不需要 sudo。
- 本机 `loginctl` 已开启 `Linger=yes`，所以**重启 Kali 后无需登录桌面**，Toshell 与 Ghoul 会随系统自动起来；数据库容器由 Docker 的 `restart: unless-stopped` 策略拉起。
- `start-ghoul.sh` 会先等 `127.0.0.1:5432` 最多 45 s，避免开机时数据库还没初始化完导致反复重启。
- 不想自启：`deploy/native/svc.sh disable`；之后重启系统，需要手动 `svc.sh start`。
- 若曾执行 `svc.sh stop-all`，数据库容器被手动停止，Docker 不会在下次开机自动拉起；`svc.sh start` 会自动 `docker compose up -d` 把它带起来（kali 已在 `docker` 组，无需 sudo）。

## 5. 升级

**Ghoul 一键更新**（拉代码 → 重建前端+二进制 → 原子替换 → 重启 → 健康检查，失败自动回滚）：

```bash
deploy/native/update-ghoul.sh            # 默认：git pull --ff-only 后重建并重启
deploy/native/update-ghoul.sh --backup   # 更新前先 pg_dump 到 migration-backups/
deploy/native/update-ghoul.sh --no-pull  # 不拉代码，只用当前工作区重建（自改代码/离线）
deploy/native/update-ghoul.sh --dry-run  # 只显示会拉取哪些提交
deploy/native/update-ghoul.sh --force    # 版本相同也强制重建
```

- 构建产物先写 `.ghoul.new`，成功后 `mv` 覆盖，旧文件保留为 `ghoul.prev`；新版本 45 s 内未通过 `/api/health` 校验会自动回滚。
- 数据库 schema 由新二进制启动时幂等升级（本次升级 83 → 88 张表），新增表对旧二进制无影响，回滚二进制是安全的。
- 回滚：`cp ghoul.prev ghoul && deploy/native/svc.sh restart`。
- 页面里的"一键更新"按钮在版本号为 git hash 时会被判定为不可比较而自动禁用（有意设计，避免官方 Release 覆盖本地构建）；本机统一用上面的脚本。
- 工作区有已跟踪文件的未提交改动时脚本会拒绝拉取（`--no-pull` 可绕过，只重建）。

**Toshell**：改 `TOSHELL_VERSION`（并补对应 SHA-256）后重跑 `install-toshell.sh`；
`toshell/runtime` 原子替换，`runtime.prev` 保留上一份，配置/数据/密钥/载荷不动。
注意：**换 listener.encryption_key 会让已下发植入端全部失联**，升级只需替换
`runtime`，不要重渲染配置。

## 6. 回退

| 场景 | 动作 |
|---|---|
| 目标库要重建 | `docker compose -f docker-compose.db.yml down -v` 后重跑 `migrate-artex.sh db`（dump 在 `migration-backups/`） |
| 想退回全 Docker | `docker compose up -d`（主 compose 未改动，仍可整栈起） |
| Toshell 想退回容器 | 停原生进程，用 `docker compose up -d toshell`；Ghoul 侧把 `GHOUL_C2_BASE_URL` 指回 `http://toshell:18081` |
| 迁移效果不满意 | 源 `ARTEX/` 与原卷 `artex_pgdata` 全程只读未动，随时可回源 |

## 7. 故障排查

| 症状 | 检查 |
|---|---|
| `pg_isready` 不通 | `docker compose -f docker-compose.db.yml ps`；`pgdata` 属主必须是 70:70 |
| 启动报 DSN 错误 | `.env` 的 `POSTGRES_*` 与容器 env 是否一致；`start-ghoul.sh` 会从 `.env` 派生 DSN |
| C2 页显示"未就绪" | `curl 127.0.0.1:18081/api/v1/health`；`toshell/secrets/toshell_api_key` 与 server.yaml 的 `api_keys` 是否一致 |
| MCP 工具为空 | `GHOUL_C2_MCP_URL` 是否指向 `http://127.0.0.1:18082/mcp`；token ref 文件是否存在 |
| 截图功能不可用 | 需要 `playwright-cli`：`npm i -g @playwright/cli`（宿主已有 `/opt/google/chrome/chrome`） |
| 端口被占 | `ss -lntp \| grep -E '9787\|9788\|1808\|1809'` |

## 8. 安全边界

- Ghoul/Toshell 全部只绑 `127.0.0.1`；对局域网暴露需要显式改绑定并用防火墙限制来源。
- `toshell/configs/server.yaml`、`toshell/secrets/*`、`.env`、`jwt.key`、`config.json`
  均为 0600，且都在 `.gitignore` 里。
- 迁移用的免密 sudo 已撤销（当前 sudo 需要密码）；日常启停走 `svc.sh`，不需要 sudo。
- `install-services.sh` 支持 `--enable` 自启 / `svc.sh disable` 取消，均只影响 `~/.config/systemd/user`。
