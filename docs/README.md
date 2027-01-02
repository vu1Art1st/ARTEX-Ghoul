# Ghoul 文档索引

> 更新时间为 2026-12-25
> 说明：`docs/` 已纳入 Git 跟踪。根目录 `README.md` 只描述已落地能力，计划与设计只在 `docs/` 维护。

## 权威顺序

1. `README.md`：安装、运行、配置与当前已落地能力。
2. `docs/NEXT_ITERATION_PLAN.md`：**唯一迭代计划入口**，定义批次、优先级、验收与排期。
3. `docs/PROJECT_HISTORY.md`：已完成能力、迁移记录与经验，不再指导新实现。
4. `docs/architecture/`：当前架构、历史基线与能力说明。
5. `docs/plans/`：尚未启动或正在推进的专项详细设计，必须服从统一计划。
6. `docs/decisions/`：架构决策记录（ADR），不可被计划文档覆盖。
7. `docs/research/`、`docs/migration/`、`docs/archive/`：调研、一次性迁移记录和归档，不指导新实现。

## 当前文档

| 文档 | 作用 | 状态 |
| --- | --- | --- |
| `README.md`（根目录） | 安装、运行、配置、已落地能力 | 现行 |
| [`NEXT_ITERATION_PLAN.md`](NEXT_ITERATION_PLAN.md) | I0～I8（G 系渗透增强）+ E1～E4（工程质量、沙箱、报告一致性与离线通用探索评估）统一迭代计划 | 现行，唯一计划入口 |
| [`plans/iteration-development-guide.md`](plans/iteration-development-guide.md) | 56 张任务卡（G 系 41 张 G0.1～G8.4 + E 系 15 张 E1.1～E4.5 含 E2.2 单卡批次），含工程底座、沙箱保护、报告迁移与渗透增强落点 | 现行，服从统一计划 |
| `PROJECT_HISTORY.md` | 已完成能力与演进记录 | 现行 |
| `architecture/host-env-shared-space.md` | 宿主环境与共享空间能力说明 | 现行 |
| `architecture/traffic-evidence.md` | 漏洞流量证据、绑定与报告版本行为 | 现行 |
| `architecture/repository-layout.md` | 仓库目录归属、文件落地与测试产物边界 | 现行 |
| [`architecture/shared-runtime.md`](architecture/shared-runtime.md) | 共享运行时设计、阶段与验收 | 阶段 0～4 已落地，历史编号保留 |
| [`architecture/feature-flags.md`](architecture/feature-flags.md) | 特性开关配置矩阵：存量清点、新增统一解析、权限与审计、关闭态语义 | G1.1 实施记录 |
| [`architecture/agent-comparison.md`](architecture/agent-comparison.md) | 同类 Agent 对比与建议 | 历史调研，现行范围见统一计划 |
| `architecture/artex-history-analysis.md` | ARTEX 历史问题定位与整改顺序 | 历史基线 |
| [`plans/artex-ld-workflow.md`](plans/artex-ld-workflow.md) | LD 流程控制设计（意图审核/触发器/自定义执行器等） | 历史详细设计；本版在 I4/I6 相关卡片中按需复用其底座 |
| [`plans/webshell-management.md`](plans/webshell-management.md) | WebShell 管理设计 | 历史详细设计；I6/I8 的立足点核验与恢复复用现有 payload 与通道能力 |
| [`plans/ymh-absorption.md`](plans/ymh-absorption.md) | artex-ymh 移植与验收记录 | B1～B8 已完成，来源仓库已归档 |
| `plans/artex-main-absorption.md` | ARTEX-main（0.3.16→0.4.5）能力函数级移植的落点、批次、冲突纪律与验收台账（含 B3/B5/B6 取证要点、收尾决策、归档记录与 2026-12-09 两轮基准测试） | **已完成**（B7/B2/B1/B9/B4/B3/B6/B5 落地并验收；B8 跳过（用户决策）；`.reference/ARTEX-main` 已归档） |
| `plans/artex-main-absorption-archive-files.txt` | 已归档参考目录的逐文件绝对路径清单（1018 项） | 归档凭据 |
| `plans/artex-main-absorption-archive-sha256.txt` | 已归档参考目录的逐文件 sha256（1018 行） | 归档凭据 |
| `plans/artex-main-absorption-archive-manifest.txt` | 归档统计、聚合哈希与样本路径 | 归档凭据 |
| [`plans/merged-references-archive.md`](plans/merged-references-archive.md) | BaaRai/ARTEX、Pojun、ARTEX-Pro、Sophon 参考树与临时文档的归档事实、删除记录与恢复方式 | **已完成**（2026-12-25；`.reference/<source>` 与 `.reference/tmp` 已删除，仅保留 `.reference/article/`） |
| [`plans/merged-references-provenance.md`](plans/merged-references-provenance.md) | 合并参考树按 `Ported/Adapted from` 头注释汇总的已合入文件来源清单 | 溯源凭据 |
| [`plans/baarai-artex-absorption.md`](plans/baarai-artex-absorption.md) | BaaRai/ARTEX B1–B6 吸收台账与偏差修正 | **已完成**；参考树已归档 |
| [`plans/chu0119-pojun-absorption.md`](plans/chu0119-pojun-absorption.md) | Pojun B1–B6 吸收台账（移动端下载按决策不做） | **已完成**；参考树已归档 |
| [`plans/wpsec-artex-pro-absorption.md`](plans/wpsec-artex-pro-absorption.md) | ARTEX-Pro B1–B5 吸收台账与 ReportStatus 修正 | **已完成**；参考树已归档 |
| [`plans/sophon-absorption.md`](plans/sophon-absorption.md) | Sophon B0–B7 原生吸收台账（B8–B17 不纳入） | **已完成**；参考树已归档 |
| [`plans/ui-ux-and-docs-optimization.md`](plans/ui-ux-and-docs-optimization.md) | README 信息架构与截图标准、控制台六维 UI 优化（UI-01～UI-12）、资产与网络拓扑信息架构专项方案（附交互原型） | **设计评审已确认 · 暂缓实施**（未实施；按要求暂不登记进统一迭代计划） |
| [`plans/topology-react-flow-migration.md`](plans/topology-react-flow-migration.md) | 拓扑画布 React Flow 统一迁移详细设计：视图模型、布局/坐标契约、组件拆分、后端接口与四个 PR 批次 | **设计方向已确认 · 暂缓实施**（未实施；按要求暂不登记进统一迭代计划） |
| `decisions/0001-c2-toshell-sidecar.md` | C2 使用 Toshell sidecar，不原生重写 | 已实施 |
| `decisions/0002-docs-governance.md` | 文档纳入版本管理与单一计划入口 | 已生效 |
| `decisions/0003-native-deployment-topology.md` | Ghoul 原生 + PostgreSQL 容器 + Toshell 原生 | 已实施 |
| `migration/artex-manual-migration.md` | 面向用户的 ARTEX → Ghoul 迁移指引 | 现行 |
| `migration/artex-data-migration.md` | 2026-12-03 迁移设计、执行记录与验收 | 已完成 |
| `research/webshell-survey.md` | WebShell 参考项目源码调研 | 调研依据 |
| [`../bench/README.md`](../bench/README.md) | GhoulBench v2 本地评测说明 | 独立维护；本版 I2/I8 在其上扩展无步骤提示黑盒多阶段场景、并发预算参数与环境扰动注入 |

## 归档

| 文档 | 说明 |
| --- | --- |
| `archive/c2-native-embed-plan.md` | Toshell 全量内嵌备选方案，已被 `decisions/0001` 取代 |
| `archive/c2-phase-0-6-notes.md` | C2 集成 Phase 0～6 开发备忘，已完成 |
| `archive/toshell-merge-plan.md` | Ghoul × Toshell 合并执行计划，已完成 |

归档文档只保留历史决策与实施细节，不再更新；新需求写进统一计划或新的 ADR。

## 维护规则

1. **单一计划入口**：新增方向先改 `NEXT_ITERATION_PLAN.md`；专项细节放 `docs/plans/`，不得另起“XX 计划”。
2. **完成即归档**：批次完成后，把结论并入 `PROJECT_HISTORY.md`，删除或归档独立计划副本，不保留两份“当前计划”。
3. **状态分开标注**：实现状态与目标状态必须分别写清；不得把过渡实现写成产品终态。
4. **架构决策走 ADR**：影响边界、事实源、部署形态的决定写入 `docs/decisions/`，编号递增，旧 ADR 只标记“被取代”，不改写历史。
5. **README 只写已落地能力**：规划、评估和未实现设计只出现在 `docs/`。
6. **新增目录或忽略规则**：同步更新本索引与 `.gitignore`；运行期产物、密钥、凭据不得入库。
7. **迁移记录复核**：`docs/migration/` 含环境特定信息，外发或公开仓库前逐份复核；凭据、Token、密码永不写入文档。
8. **每批收口**：更新统一计划的勾选状态、实际差异和验收结果，不另写完成报告。
