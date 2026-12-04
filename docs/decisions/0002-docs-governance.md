# ADR-0002：文档纳入版本管理，统一计划为唯一入口

> 状态：已生效
> 日期：2026-12-03

## 背景

Ghoul 在演进过程中积累了多份并行计划：根目录的 `GHOUL_LD_ABSORPTION_PLAN.md`、`WEBSHELL_MANAGEMENT_PLAN.md`、`HOST_ENV_SHARED_SPACE.md`、`ARTEX_MANUAL_MIGRATION.md`，以及 `docs/` 下的 C2、Toshell、共享空间、Agent 对比和迁移方案。这些文档：

- 时间跨度大，部分已被后续决策取代，但仍在被引用；
- 计划、设计、历史、调研混在一起，无法判断哪份是当前口径；
- `docs/` 被 `.gitignore` 整体排除，计划与代码脱节；
- README 同时承担“已落地能力”和“未来计划”，容易把目标状态写成产品终态。

## 决策

1. `docs/` 纳入 Git 跟踪，作为计划、设计、决策和历史的事实来源。
2. `docs/NEXT_ITERATION_PLAN.md` 是唯一迭代计划入口；新增方向必须先改统一计划，专项只写详细设计。
3. 文档分三层：
   - 当前能力：根 `README.md`、`docs/architecture/`；
   - 未实现设计：`docs/plans/`；
   - 已完成/已废弃：`docs/PROJECT_HISTORY.md`、`docs/archive/`。
4. 架构级决策使用 ADR，编号递增；ADR 不被计划文档覆盖。
5. 迁移记录和调研材料单独存放；含内部环境信息的文档外发前必须复核，凭据永不入库。

## 备选方案

| 方案 | 不采用原因 |
| --- | --- |
| 继续让 `docs/` 本地不入库 | 计划随开发者机器丢失，多人/多机协作无法复现，文档与代码版本脱节。 |
| 全部并入根 README | README 会膨胀到不可维护，且无法区分已实现与规划。 |
| 保留多份独立计划 | 重复建设和状态失真，无法回答“当前该做什么”。 |

## 后果

- 根目录只保留 `README.md` 与 `CHANGELOG.md` 两份说明性文档；
- 旧计划文件迁入 `docs/` 对应子目录，引用同步修正；
- 每次批次收口更新统一计划，完成后并入 `PROJECT_HISTORY.md`；
- 公开仓库外发前需检查 `docs/migration/` 是否含内部地址或环境细节。
