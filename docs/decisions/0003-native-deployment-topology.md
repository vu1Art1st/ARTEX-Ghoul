# ADR-0003：原生部署形态——Ghoul 原生 + PostgreSQL 容器 + Toshell 原生

> 状态：已实施
> 日期：2026-12-03

## 背景

ARTEX → Ghoul 迁移时存在两种候选形态：

1. 全 Docker：Ghoul、PostgreSQL、Toshell 都由 Compose 管理；
2. 全原生：三者都由 systemd/脚本直接管理。

实际环境是单机 Kali，需要同时满足：停机窗口短、备份简单、端口不与 ARTEX/CyberStrikeAI 冲突、Toshell 的载荷托管和监听器尽量少受容器网络影响。

## 决策

采用混合形态：

| 组件 | 形态 | 端口 |
| --- | --- | --- |
| Ghoul | 单文件静态 ELF，内嵌前端（`-tags embedui`） | `127.0.0.1:9787`（UI/API）、`9788`（录制代理） |
| PostgreSQL | Docker 容器（`ghoul-db/postgres`），数据目录 `./pgdata` | `127.0.0.1:5432` |
| Toshell | 官方 release `v1.4.3` 原生二进制 | `18081` API、`18082` MCP、`18090` C2、`18091` 载荷 |

配套脚本在 `deploy/native/`，统一从 `.env` 派生数据库 DSN 和 `GHOUL_C2_*`，首次启动由 Ghoul 自动补齐 schema。

## 备选方案

| 方案 | 不采用原因 |
| --- | --- |
| 全 Docker | 迁移需处理 volume、镜像、网络和 Compose 生命周期；Toshell 的监听器/载荷托管在容器网络下排障成本更高。 |
| 全原生（含 PostgreSQL） | PostgreSQL 的升级、备份和依赖管理交给系统包更易损坏；容器化数据库把迁移面收敛为一个目录。 |
| 继续使用 ARTEX 端口 | 与 CyberStrikeAI 的 `8080/8081`、ARTEX 的 `8787/8788` 冲突，未来并行启动困难。 |

## 后果

- 迁移/备份只需处理一个数据库容器和一个 `data/` 目录；
- Ghoul 升级是替换二进制并重启，Toshell 升级是替换 release 目录；
- 所有服务只绑回环，远程访问需自行加反向代理与认证；
- `.env`、`config.json`、`jwt.key`、`toshell/configs/server.yaml`、`toshell/secrets/*` 必须保持 `0600`，不得入库；
- 完整执行记录与验收见 `docs/migration/artex-data-migration.md`。
