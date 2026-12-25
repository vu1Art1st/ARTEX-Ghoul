# 合并参考树归档记录（2026-12-25）

> 目的：Pojun、ARTEX-Pro、BaaRai/ARTEX、Sophon 的合并/验收已完成；按此前 artex-ld、ruoji/ARTEX、ARTEX-main 的收尾方式，先落可溯源记录，再删除 `.reference/` 下已无用途的参考仓库与临时侦察文档。

## 删除事实

| 来源 | 本地路径（删除前） | 上游 commit | 跟踪文件数 | 目录大小 | 删除前 git 状态 | 删除日期 |
| --- | --- | --- | ---: | ---: | --- | --- |
| BaaRai/ARTEX | `/home/kali/Desktop/Ghoul/.reference/BaaRai-ARTEX` | `95c5cea79bcfecdaf46328d8a84e78f73ba9bf49` | 2187 | 78M | clean（0 行） | 2026-12-25 |
| chu0119/Pojun | `/home/kali/Desktop/Ghoul/.reference/chu0119-Pojun` | `53d480c98680e51fda45ec4bbe1b101fdeca43d9` | 1719 | 111M | clean（0 行） | 2026-12-25 |
| wpsec/ARTEX-Pro | `/home/kali/Desktop/Ghoul/.reference/wpsec-ARTEX-Pro` | `1bc088e1a0edab7db58d6eaafa63c58dda3dfef6` | 835 | 42M | clean（0 行） | 2026-12-25 |
| Sophon | `/home/kali/Desktop/Ghoul/.reference/Sophon` | `c745f88e2660ac64a3251728cbd6cbc719785a6d` | 1033 | 198M | clean（0 行） | 2026-12-25 |

## 一并清理的临时文档

- `/home/kali/Desktop/Ghoul/.reference/tmp`（1.2M，19 个文件）：`artexpro-README.md`、`artexpro-CHANGELOG.md`、`baarai-README.md`、`baarai-CHANGELOG.md`、`gsl5-README.md`、`lead-*.md`、`sophon-t1..t5*.md` 等一次性侦察/实现笔记；归档摘要见本文件与 `merged-references-provenance.md`。

## 保留项

- `/home/kali/Desktop/Ghoul/.reference/article/`（11 篇）保留：`docs/NEXT_ITERATION_PLAN.md` 仍将其作为 I0–I8 / E 系设计输入引用；本次仅删除已合并来源仓库与临时文档。
- `.cache/jdk17`、`.cache/smoke-sophon-*` 不在 `.reference/` 下，未纳入本次清理。

## 恢复方式

参考树均可从上游按固定 commit 重建（只读用途）：

```bash
git clone <upstream> /tmp/<name> && git -C /tmp/<name> checkout <commit>
```

- BaaRai/ARTEX: commit `95c5cea79bcfecdaf46328d8a84e78f73ba9bf49`；吸收台账 `docs/plans/baarai-artex-absorption.md`。
- chu0119/Pojun: commit `53d480c98680e51fda45ec4bbe1b101fdeca43d9`；吸收台账 `docs/plans/chu0119-pojun-absorption.md`。
- wpsec/ARTEX-Pro: commit `1bc088e1a0edab7db58d6eaafa63c58dda3dfef6`；吸收台账 `docs/plans/wpsec-artex-pro-absorption.md`。
- Sophon: commit `c745f88e2660ac64a3251728cbd6cbc719785a6d`；吸收台账 `docs/plans/sophon-absorption.md`。

## 删除前核验与删除结果

- 删除前逐个核对绝对路径位于 `/home/kali/Desktop/Ghoul/.reference/` 下、非软链；四个仓库 `.git` 工作区均为 clean（`git status --porcelain` 0 行）。
- 删除命令：`rm -rf -- /home/kali/Desktop/Ghoul/.reference/BaaRai-ARTEX /home/kali/Desktop/Ghoul/.reference/chu0119-Pojun /home/kali/Desktop/Ghoul/.reference/wpsec-ARTEX-Pro /home/kali/Desktop/Ghoul/.reference/Sophon /home/kali/Desktop/Ghoul/.reference/tmp`。
- 删除后核验：上述五个绝对路径均不存在；`.reference/` 仅保留 `article/`；源码不依赖被删除目录（`.reference/` 已在 `.gitignore` 中忽略，删除不产生版本库变更）。

## 相关记录

- `docs/plans/merged-references-provenance.md`：按文件头 `Ported/Adapted from` 汇总的已合入文件清单。
- 各吸收台账：BaaRai/ARTEX、Pojun、ARTEX-Pro、Sophon 的批次与验收记录。
