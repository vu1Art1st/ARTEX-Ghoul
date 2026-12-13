# `.reference/ARTEX` 归档记录（第四阶段）

> 目的：参考树只用于只读比对，移植完成后按决策删除，释放工作区并避免误引用上游代码。

> 删除依据：用户在会话中确认「第四阶段归档后进行删除」。删除前先把可溯源信息落到文本（本文件 + `ruoji6-artex-provenance.md`），参考树本身可从上游按固定 commit 重建，不需要保留副本。

## 归档事实

| 项 | 值 |
| --- | --- |
| 上游仓库 | `https://github.com/RuoJi6/ARTEX` |
| 固定 commit | `c556195791832f207986059bbac46abf7737696e` |
| 本地路径（删除前） | `/home/kali/Desktop/Ghoul/.reference/ARTEX` |
| 规模 | 961 个文件 / 36M |
| 工作树状态 | 干净（无本地改动） |
| Git 跟踪 | 未跟踪（`.git/info/exclude` 第 7 行 `.reference/`），删除不产生版本库变更 |
| 归档日期 | 2026-12-13 |
| 移植出处清单 | `docs/plans/ruoji6-artex-provenance.md`（126 个新增文件 + 71 个共享文件） |
| 批次台账 | `docs/plans/ruoji6-artex-absorption.md`（B1–B7 + 第三阶段总验收） |
| 总验收记录 | `docs/plans/ruoji6-artex-acceptance.md` |

## 恢复方式（不必保留副本的理由）

```bash
git clone https://github.com/RuoJi6/ARTEX /tmp/ARTEX
cd /tmp/ARTEX && git checkout c556195791832f207986059bbac46abf7737696e
```

## 删除前顶层内容（留档）

```
agent
build.sh
CHANGELOG.md
cmd
config
config.example.json
db
dev.sh
docker-compose.bench.yml
docker-compose.yml
Dockerfile
Dockerfile.gateway
Dockerfile.sandbox
.dockerignore
docs
enrich
.env.example
evidence
.git
.gitattributes
.github
.gitignore
go.mod
go.sum
guard
HTTP_USER_AGENT.md
install.sh
intercept
internal
LICENSE
llmhttp
llmpool
llmrec
mcphttp
notify
README_EN.md
README.md
report
reset-password.sh
screenshots
```

## 删除后核验

- `test ! -d /home/kali/Desktop/Ghoul/.reference/ARTEX` 通过；
- `git status --porcelain` 无新增/减少（该目录本就未跟踪）；
- 全量 `go build` / `go vet` 与各包测试复跑通过（不依赖参考树）。

## 删除执行结果（2026-12-13）

- 删除前校验：`readlink -f` = `/home/kali/Desktop/Ghoul/.reference/ARTEX`；`-d` 为真、`-L` 为假（不是软链）、44 个顶层条目 / 36M。
- 删除命令：`rm -rf -- /home/kali/Desktop/Ghoul/.reference/ARTEX`。
- 删除后校验：`test ! -d .reference/ARTEX` 通过；`.reference/` 下仅剩 `archive/`、`tmp/`（历史遗留，不属于本次移植的参考树）；`git status --porcelain` 无因删除产生的条目（该目录本就在 `.git/info/exclude` 中）。
- 独立性复验：删除后 `go build`/`go vet`（agent、server、db、traffic、internal/...、cmd/...、intercept、sidequestion）退出 0；`go test ./internal/... ./intercept ./cmd/ghoul-gateway ./sidequestion ./traffic` 全 `ok`（traffic 63.035s）。
