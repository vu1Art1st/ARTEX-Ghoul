# 仓库目录与文件落地规范

> 更新：2026-12-23
> 目的：明确源码、文档、运行数据、构建缓存、测试产物的落点，避免测试/靶场产物污染仓库根目录。

## 目录归属

| 路径 | 归属 | 是否入库 | 说明 |
| --- | --- | --- | --- |
| `cmd/`、`agent/`、`server/`、`internal/`、`norma/`、`web/` 等 | 源码 | 是 | Go 后端、Agent、前端与集成源码 |
| `bench/runner/`、`bench/scripts/`、`bench/fixtures/`、`bench/suites/`、`bench/targets/` | bench 代码与夹具 | 是 | 靶场源码、fixture、runner；`bench/targets/juice-shop/` 为下载产物，已忽略 |
| `docs/`、`README.md` | 文档 | 是 | 根 README 只写已落地能力，设计与计划放 `docs/` |
| `data/` | 生产/本机运行数据 | 否 | Ghoul 的会话、任务、证据、流量等；**不得用于 bench 测试**，不得随清理误删 |
| `pgdata/`、`toshell/{data,runtime,logs,secrets,.cache}/` | 本机运行数据 | 否 | 数据库与 Toshell 运行态 |
| `config.json`、`.env`、`jwt.key`、`gate.key`、`ghoul`、`ghoul.prev`、`ghoul.version` | 本机配置/构建产物 | 否 | 由安装、启动或构建生成 |
| `.cache/` | 本机开发/构建缓存与临时烟测数据 | 否 | 可再生成；`gomodcache/` 供离线构建，清理前确认 |
| `.reference/` | 外部参考仓库/归档 | 否 | 只作调研参考，不是构建依赖 |
| `.worktrees/` | 临时 git worktree | 否 | bench 基线/候选对比用，用完应通过 `git worktree remove` 回收 |
| `bench/data/` | bench 运行数据（任务、会话、证明、靶场 webroot） | 否 | 由 `bench/scripts/*` 生成，可重置；与生产 `data/` 严格隔离 |
| `bench/runs/`、`bench/reports/` | bench 运行记录与评分报告 | 否 | 供基线/候选对比；清理前确认是否需要保留历史 |
| `bench/logs/`、`bench/.cache/`、`bench/.gocache/`、`bench/bin/` | bench 日志/缓存/二进制 | 否 | 可再生成 |

## 落地规则

1. **仓库根目录只放源码、配置、文档与项目入口脚本**；测试、靶场、构建产物不得落在根目录。
2. 测试与靶场产物写入各自运行目录：生产用 `data/`，bench 用 `bench/data/`（日志 `bench/logs/`，记录 `bench/runs/`），临时文件放对应运行目录的临时子目录或 `/tmp`。
3. bench 靶场是故意脆弱的，路径穿越/任意文件写可能尝试逃出靶场目录。`bench/scripts/target.sh` 默认用 `bwrap` 将仓库根与 `bench/` 根设为只读，只暴露 `bench/data/`、`bench/logs/`、`bench/targets/juice-shop/`（以及运行必需的 `/tmp`、PHP session 目录）为可写；缺失 `bwrap` 时会告警。仅在明确需要时用 `BENCH_TARGET_SANDBOX=0` 关闭。
4. 仓库根或 `bench/` 下出现 `probe_*`、`desc_root*`、`shares/`、`public/`、`var/`、`tmp/`、`Ghoul/`、`m*.txt` 等探针产物，说明靶场/测试写越界：先修复或定位，不要用 `.gitignore` 掩盖。这些路径不属于源码，也不应入库。
5. 新增顶层目录、运行目录或忽略规则时，同步更新本文件、`docs/README.md` 与 `.gitignore`。
6. 清理测试文件/测试数据前先列清单（路径、大小、是否可再生成、是否影响运行/对比），经确认后再删除；禁止对 `data/`、`pgdata/`、`bench/runs/` 做无差别清理。
7. 密钥、Token、Cookie、私钥不写入源码、文档或提交记录；测试用的旧密钥随 `.cache/` 测试产物一并清理。

## 常用检查

```bash
git status --short --ignored        # 查看未跟踪与被忽略的产物
du -sh .cache bench/data bench/runs bench/logs bench/bin
./bench/scripts/target.sh status    # 查看靶场状态
```

## 当前已落地的约束

- `.cache/`、`.reference/` 的忽略规则已从本地 `.git/info/exclude` 移入根 `.gitignore`，随仓库共享。
- `.worktrees/` 已加入根 `.gitignore`。
- `bench/scripts/target.sh` 启动靶场时默认启用 `bwrap` 文件系统边界，靶场只能写 `bench/data/`、`bench/logs/`、`bench/targets/juice-shop/`（以及运行必需的 `/tmp`、PHP session 目录），不能写生产 `data/`、仓库根或 `bench/` 根目录。
