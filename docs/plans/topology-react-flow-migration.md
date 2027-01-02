# 拓扑画布 React Flow 统一改造专项设计

> **设计方向状态：已确认**（拓扑画布 React Flow 统一迁移路线与原型交互已获确认，作为后续改造设计基线）。
> **实施状态：未实施 · 暂缓排期**。按维护者决定，当前有其他迭代正在进行，**暂不登记进 [`../NEXT_ITERATION_PLAN.md`](../NEXT_ITERATION_PLAN.md)**（2027-01-02 确认），待用户明确启动后再排期。当前仓库仍含 G6 力导向图。
> 治理约束：遵循 [`../README.md`](../README.md) 与 [`../decisions/0002-docs-governance.md`](../decisions/0002-docs-governance.md)。本文是专项详细设计，不替代唯一计划入口；本文中的四个 PR 批次是恢复实施时的推荐拆分，**当前不执行、不自动登记到统一迭代计划**。
> 上游方案与原型：
> - 整体方案：[`ui-ux-and-docs-optimization.md`](ui-ux-and-docs-optimization.md)
> - 拓扑画布交互原型：[`../../prototypes/topology-canvas-prototype.html`](../../prototypes/topology-canvas-prototype.html)（支持 `?embed=1` 嵌入模式及 `&mode=intranet` 指定默认内网视图，供宿主页面验证布局融合）
> - UI 优化原型（含嵌入拓扑演示）：[`../../prototypes/ui-optimization-prototype.html`](../../prototypes/ui-optimization-prototype.html)

---

## 0. 改造基线核查（代码事实）

现有可视化资产分布在三套实现中：

1. **任务资产覆盖图**：`_tabs/coverage-graph-tab.tsx`，`@antv/g6` 动态 `import` + `d3-force`，接口 `GET /api/tasks/{id}/coverage-graph`（`db/task_scope.go` `BuildCoverageGraph`）。边是子指父包含关系；7 类节点；`FOLD_LIMIT=20` / `FOLD_STEP=20` 折叠弹窗；`coverageEnabled=false` 时前端把 `tested` 映射为 `false`；画布背景与标签底色硬编码浅色。
2. **全局内网作战拓扑**：`intranet/_components/topology-graph.tsx`，G6 `d3-force`，接口 `GET /api/intranet/topology`（`server/intranet.go` `buildTopology`）。点击节点直接切下方「会话」Tab 并设 `hostFilter`；顶部图例浮层遮挡画布左上。
3. **任务内网拓扑编辑器**：`_tabs/topology/*`，已基于 `@xyflow/react`（`package.json` 为 `^12.3.0`）实现，含 `TopologyEditor`（状态/写操作）、`TopologyCanvas`（`type: "topology"` 卡片、`type: "frame"` 外框、`NodeResizer`、`NodeToolbar`、手写框选橡皮筋）、`TopologyToolbar`（导入导出、自动整理、按 C 段归组、从资产 seed）、`TopologyNodeDrawer`、`export-formats.ts`。

### 核查发现的存量缺陷（本次改造顺带修复）

| 缺陷 | 代码位置与原因 | 本方案对策 |
| --- | --- | --- |
| `fact:` 证据引用不可点 | `db/topology_fact_edge.go:57` 给事实派生边写 `evidence_ref = fact:<id>`，而 `graph-model.ts:65` `findingID()` 只匹配 `finding:` | 新增 `parseEvidenceRef` 同时支持 `finding:`、`fact:`，并区分事实派生只读边与人工边 |
| 自动整理后画布可能不更新坐标 | `topology-canvas.tsx:324` `buildRFNodes` 优先保留 `prevNode.position`，服务端布局返回的新 `x/y` 被旧坐标覆盖 | 用 `layoutKey` 版本键控制坐标应用，废除无条件的 `prevNode.position` 优先 |
| 刷新/回包跳视角 | `topology-canvas.tsx:589` 常驻 `fitView` 属性 + 覆盖图每次集合变化 `render()` 重跑 force 与 `autoFit` | 去掉常驻 `fitView`，只在显式动作调用 `useReactFlow().fitView` |
| 连线穿卡 | `topology-canvas.tsx:253` 注释称 smoothstep 实际用 `getStraightPath` | 自定义三次贝塞尔/平滑曲线边组件，平行边偏移，跨线绕行 |
| 自动归组/整理串行打几十次写请求 | `topology-editor.tsx:77-91`、`topology-toolbar.tsx` `layoutGraph` 循环逐个 `await patch`；首次加载自动写库 | 新增事务型 `layout-batch` 接口；只读态势只算内存布局、绝不自动写库 |
| 类型与字段丢失 | Go 返回 `system_label`、`topoNode` 返回 `Services`、`segment.color_key`、`edge.kind`，但 TS `types.ts` 未声明或 `toG6` 丢弃 | 补齐 TS 类型并在新 scene 构建器完整消费 |
| N+1 模糊搜索资产 | `asset-refs-section.tsx` `useIPAssetRefs` 每次打开节点先 `searchTaskAssets("ip==…", 1, 0)` 再拉 refs | 后端聚合接口一次返回 `asset_links`（IP→asset_id），抽屉只查 refs 并做 30s 缓存 |
| 内网星型与标签耦合 | `buildTopology` 把所有隧道 `from` 写死为 `"platform"`（`:651`）；任务页仅 `category_name === "内网渗透"` 才显示编辑器 | 隧道层与推进层分开建模（§1.5）；去掉中文字符串门控 |

依赖清理空间：`@antv/g6` 全仓仅被上述两个力导图文件引用，`@antv/graphin` 零引用。全部迁移完成后可卸载二者。

---

# 一、总体架构决策

## 1.1 统一 React Flow 底座，三处共用组件
- 抽成公共目录 `web/src/components/topology/`，外层包 `<ReactFlowProvider>`。
- 服务三处场景：
  1. 任务详情「拓扑与覆盖」Tab 的「资产归属拓扑」（默认）。
  2. 任务详情「内网拓扑」的「自动态势」子模式（只读）。
  3. 任务详情「内网拓扑」的「人工编排」子模式（写库，复用现有编辑器逻辑）与全局 `/intranet` 页上半屏（紧凑只读模式）。

## 1.2 信息架构与入口兼容

```text
任务详情一级页签（按 UI-05 收敛为 5 组）：态势与资产
  └─ 二级子页签：总览 | 探索链路 | 资产拓扑（原 coverage Tab 落点）
       └─ TaskTopologyTab
            ├─ [资产归属拓扑]（默认，所有任务可见）
            └─ [内网拓扑] → 子切换：[自动态势] | [人工编排]
```

- 修改 `tasks/detail/page.tsx:557-565`：去掉 `task.category_name === "内网渗透"` 硬编码门控，所有任务可进入内网视图（无数据给引导空态）。
- 原有 `coverage` 页签参数值可保留兼容（若改为 `topology` 需映射旧 query）；本地偏好键由 `artex-topology-view` 迁移到 `ghoul-topology-view`（首次读取旧值后写新 key 并保留内网子模式字段）。
- `/intranet` 全局页传 `context="global" compact`，只提供自动态势（手动分组/便签是任务维度，全局不写库）；抽屉里点「过滤下方会话」才回调 `intranet/page.tsx` 原有的切 Tab + `hostFilter` 逻辑。

## 1.3 视图内统一绝对坐标，不绑成员 `parentId`
- 现有 `topology-canvas.tsx` 用 `parentId = groupNodeID(group_id)` + 组内相对坐标，只适合数据库持久化分组。套到按根域/CIDR 临时推导的自动外框上会混淆 `group_id` 与坐标。
- **规定**：RF 业务节点一律 `position = 画布绝对坐标`，不设 `parentId`。
- 外框分两类：
  - `type: "lane"`：视图派生外框（按根域/CIDR/分区自动算包围盒）。不可拖、不选中外框本体、不写库，成员变化时重算 `x/y/width/height`。
  - `type: "frame"`：数据库持久化手动分组（沿用自定义 `"frame"`，**不用 RF 内置 `"group"`**，避开 `.react-flow__node-group` 150px 写死样式）。仅编排模式可拖动/resize，名称放框内头部（不再放 `-top-6` 框外）。
- 拖成员入持久化分组：沿用 `handleNodeDragStop` 的**卡片中心点命中检测**（`topology-canvas.tsx:532-559`），仅命中持久化 `frame` 才写 `group_id`；命中 `lane` 不改库。

> **坐标换算唯一出口**：视图内部永远是绝对坐标。现有 `PATCH /api/tasks/{id}/topology/nodes/{ip}` 在 `group_id != null` 时把 `x/y` 视为组内相对坐标（见 `graph-model.ts:84-89` `absolutePosition`）。因此：
> - 读取入库图进视图：`abs = group ? { x: group.x + node.x, y: group.y + node.y } : { x: node.x, y: node.y }`。
> - 单节点 PATCH 写库：`toPatchBody` 负责 `x = absX - group.x, y = absY - group.y`。
> - 新 `layout-batch` 接口直接接收绝对坐标，由后端事务内换算，前端不再手算循环提交。

## 1.4 自动事实层与人工标注层分离
- 资产覆盖图：完全只读派生。
- 内网边按来源区分：
  - `provenance: "fact"`（`evidence_ref` 以 `fact:` 开头）：由 fact 的 `payload.topology` 派生，**只读**。编辑器中禁止直接改线型/删除，提示“由事实 #id 派生，请修改来源事实”；标签优先展示 `discovery` 手段（`label` 字段已存），并支持点击 `fact:` 证据引用。
  - `provenance: "manual"`（人工边）：编排模式可编辑（label/kind/evidence_ref/color）与删除。
  - `provenance: "tunnel"`（隧道通道）：只读，点选查看隧道台账信息。
- 只读「自动态势」永不调用 `addTopologyGroup` / `patchTopologyNode` / `seedTopology`。CIDR 自动分组只改视图；只有用户在编排模式显式点「保存为持久分组」才写 `task_topology_groups`。

## 1.5 内网链式拓扑的数据诚实规则（对原型示意的校准）
核对 `server/intranet.go:628-652`：当前 `buildTopology` 把所有隧道的 `from` 写死为 `"platform"`；`socks` 隧道的 `to` 是提供代理的会话宿主（`:644-645`），`portfwd` 的 `to` 是目标地址 `TargetHost`（`:629-643`）。

因此原型里示意的 `web-01 → jump-01 (SOCKS5)` 在真实库表中若无目标字段支撑，**不能当作“隧道终点是 jump-01”画出来**。正式建模分三层：

1. **隧道接入通道层（`kind: "tunnel"`）**：
   - 忠实表达通道：`平台回连端 → 提供 SOCKS 的宿主 H`（label `SOCKS5 代理通道`，`source = platform, target = H`），或 `平台回连端 → 端口转发目标`（label `转发 13389`）。
   - 同时在被代理宿主的节点卡片上显示 `SOCKS5` 通道徽标（`hasSocksChannel`），帮助用户理解“内网可达是通过哪台代理出去的”。
2. **推进与可达层（`kind: "solid" | "reachable"`）**：
   - 来自 `task_topology_edges`（包含 fact 派生边 `src_ip → dst_ip` 与人工边）。它们自带真实源立足点 `src_ip`，在图中自然形成 `web-01 → jump-01 → db-core-01` 的推进链。
3. **同对合并优先级**：
   - 同一 `(src, dst)` 若既有 `solid` 又有 `reachable`，只画最高语义的 `solid`（详情列出多条证据引用）。
   - 平行曲线偏移只用于语义确实不同的边（如同方向的隧道通道边与推进边），避免虚线叠在一起。

该规则保证报告里出现的每条内网连线都有事实或人工标注来源，不为视觉效果伪造网络关系。

## 1.6 布局算法：纯 TS、可单测、无新增重依赖
- 不引入 `elkjs`（包体与异步开销大）；一期不强绑 dagre，保留 `computeLayout` 接口，未来需要可在接口后替换 `@dagrejs/dagre`。
- 两套纯函数布局：
  - **资产后序整齐树**：以 `contains` 森林递归分配叶子槽位，父节点取首尾直接子节点平均 y。子树垂直区间严格不相交 → 跨列的 `lane` 外框包围盒也不会互相吞并（原型已验证）。折叠节点作为父节点的最后一个子项参与叶子分配，自动落在所属分组外框内。
  - **内网固定层列重心排序**：按固定 `layer`（0 平台、1 DMZ/入口、2 办公/中继、3 生产目标）分列；层内先按入口状态/存活会话排序，再做两轮基于入边邻居 y 均值的重心排序减少交叉线。内网分区与层级列基本一一对应，按列生成的外框横向隔离、绝不重叠。若未来某分组跨多层，外框由后序区间或正交泳道生成并加不相交断言。

---

## 二、代码目录与文件清单

统一放在 **`web/src/components/topology/`**，避免 `/intranet` 反向 import 任务详情 `_tabs` 深层目录。

### 2.1 新建

| 文件 | 职责 |
| --- | --- |
| `types.ts` | `TopoSceneNode / TopoSceneEdge / TopoFrame / TopoScene`、布局结果与视图选项类型 |
| `model/build-asset-scene.ts` | `CoverageGraphData` → `TopoScene`：子父方向反转、范围外过滤（保留根连接节点）、深度预设与单节点展开覆盖、`+N` fold 节点生成 |
| `model/build-intranet-scene.ts` | 合并 `TopologySceneResponse`（编辑器图 + 内网隧道/会话 + asset_links）为 `TopoScene`：隧道层与推进层映射、同对优先级合并、入口与 SOCKS 徽标 |
| `model/collapse.ts` | 子树折叠可见集合计算、分组折叠为 `aggregate` 节点、跨组边重路由与去重/自环剔除、平行边序号计算 |
| `model/evidence-ref.ts` | `parseEvidenceRef(ref)`：支持 `finding:<id>`、`fact:<id>` 与非法值兜底 |
| `layout/asset-tree-layout.ts` | 资产后序整齐树 + LR/TB 坐标输出 + `lane` 外框 bbox（预留框内 42px 头部） |
| `layout/intranet-layer-layout.ts` | 固定层列 + 两轮重心排序 + 分区外框 bbox |
| `layout/index.ts` | 统一 `computeLayout(scene, options): LayoutResult` 入口与 `LayoutResult`（`positions`、`frameBoxes`） |
| `nodes/asset-node.tsx` | 资产卡片（216×72，左类型色条+JSX Lucide 图标+双行文字+底部状态/风险徽标+右上 `+N/−` `nodrag` 按钮+四向 Handle） |
| `nodes/host-node.tsx` | 内网主机/平台/转发目标卡片（入口状态描边、存活会话、SOCKS 通道角标、端口摘要） |
| `nodes/aggregate-node.tsx` | `fold` 就地展开卡与 `aggregate` 聚合分组卡 |
| `nodes/lane-frame.tsx` | 派生外框（头部名称、统计、折叠按钮；容器 `pointer-events-none`、按钮 `pointer-events-auto nodrag`） |
| `nodes/persisted-frame.tsx` | 由现有 `GroupCard` 演进（`type: "frame"`），含编排态 `NodeToolbar` 与 `NodeResizer` |
| `edges/topology-edge.tsx` | 自定义曲线边（`BaseEdge` + `EdgeLabelRenderer`），平行偏移、悬停显隐、证据徽标按钮 |
| `panels/topology-rail.tsx` | 左侧 248px 导航栏：图例与统计、覆盖高亮开关、分组列表（点击定位、折叠/展开、全部展开）、小地图插槽 |
| `panels/minimap-in-rail.tsx` | 通过 `createPortal` 将 `<MiniMap>` 挂入 rail 插槽 |
| `panels/topology-toolbar.tsx` | 搜索、深度、每支上限、分组方式、方向、图层开关、范围/风险过滤、适应视图、导出 |
| `panels/path-bar.tsx` | 上游/下游/全链路切换、聚焦链路、清除选择 |
| `panels/freshness-banner.tsx` | 轮询断连快照提示（UI-03）、覆盖统计关闭说明、批量保存中状态 |
| `drawer/topology-inspector.tsx` | 右侧统一详情抽屉（只读属性/关联 refs/原始 JSON/便签 + 编排模式 `<NodeEditForm />`） |
| `drawer/node-edit-form.tsx` | 从 `topology-node-drawer.tsx` 抽出的编辑表单（hostname、label、入口状态、颜色、描述、证据引用、连线列表） |
| `topology-workspace.tsx` | 总装：Provider、数据加载/轮询、`layoutKey` 坐标合并、rail + 画布 + drawer、快捷键、列表视图兜底 |
| `app/(main)/function/tasks/detail/_tabs/task-topology-tab.tsx` | 任务详情入口：资产归属 / 内网（自动态势 / 人工编排）切换与偏好记忆 |
| `index.ts` | 导出 `<TopologyWorkspace />` 标准 Props |

### 2.2 修改、复用与删除

| 动作 | 文件 | 处理 |
| --- | --- | --- |
| 重构 | `_tabs/topology/topology-editor.tsx` | 保留写操作状态与弹窗编排作为「人工编排」数据层；去掉打开页面即自动串行 PATCH 的 `maybeAutoLayout` 写库（改为纯内存预览，用户点「应用布局」再批量写） |
| 复用/适配 | `_tabs/topology/topology-canvas.tsx` | 收敛为 `TopologyWorkspace` 的编排模式适配层或共享画布内核，不再单独维护旧 `TopoCard`/`getStraightPath`/常驻 `fitView` |
| 修改复用 | `_tabs/topology/asset-refs-section.tsx` | 保留 `AssetRefsSection` / `RawJSON`；`useIPAssetRefs` 优先读 `asset_links[ip]`，去掉模糊搜索 |
| 拆分复用 | `_tabs/topology/topology-node-drawer.tsx` | 表单抽入 `node-edit-form.tsx`，原独立抽屉壳退役 |
| 修改复用 | `export-formats.ts`、`topology-import-dialog.tsx`、`topology-edge-dialog.tsx` | 保留 v1 JSON 兼容与 GraphML/draw.io；导出适配 `lane` 框与 `fact:` 引用；导入仅在人工编排模式可用 |
| 删除 | `_tabs/coverage-graph-tab.tsx` | 资产归属拓扑替代 |
| 删除 | `intranet/_components/topology-graph.tsx` | 共享内网拓扑紧凑模式替代 |
| 删除 | `_tabs/topology-tab.tsx` | 由 `task-topology-tab.tsx` 替代 |
| 修改入口 | `tasks/detail/page.tsx` | 去掉 `category_name` 判断，接入 `TaskTopologyTab`（配合 UI-05 放入「态势与资产」组） |
| 修改入口 | `intranet/page.tsx` | 上半屏换成共享紧凑拓扑；接收 `onFilterSessions(hostId)` 切 Sessions Tab 并显示可清除的主机过滤 Chip（UI-12） |

---

## 三、统一视图模型契约

```ts
export type TopoMode = "asset" | "intranet";
export type TopoDirection = "LR" | "TB";

export type TopoNodeKind =
  | "root_domain" | "subdomain" | "ip" | "service" | "app" | "endpoint"
  | "platform" | "host" | "target"
  | "fold" | "aggregate";

export interface TopoSceneNode {
  id: string;                        // 资产 key（a:12 / r:domain）；主机用 ip:<ip>；转发合成目标 pf:<id>
  kind: TopoNodeKind;
  label: string;
  subtitle: string;
  rank: number;                      // 层级列（资产 0..3；内网 layer 0..3）
  groupKey: string | null;           // 当前 groupBy 下的视图分组键
  inScope?: boolean;
  tested?: boolean;
  assetId?: number | null;
  domain?: string;
  ip?: string;
  url?: string;
  port?: number;
  entryStatus?: "" | "suspected" | "confirmed";
  aliveSessions?: number;
  hasSocksChannel?: boolean;
  services?: Array<{ port: number | string; service?: string }>;
  risk?: "critical" | "high" | "medium" | "low";
  findingsCount?: number;
  provenance: "coverage" | "fact" | "manual" | "tunnel" | "fold" | "aggregate";
  manualGroupId?: number | null;     // 持久化 group_id（仅写库相关场景）
  childCount?: number;
  isExpanded?: boolean;
  foldParentId?: string;
  aggregateGroupKey?: string;
  notesCount?: number;
  raw: unknown;
}

export type TopoEdgeKind = "contains" | "resolves" | "reachable" | "solid" | "tunnel";

export interface TopoSceneEdge {
  id: string;
  source: string;                    // 阅读方向上游：资产父节点；内网立足点/平台
  target: string;                    // 阅读方向下游：资产子节点；内网目标
  kind: TopoEdgeKind;
  label?: string;                    // discovery 手段 / 隧道标签 / 端口
  state?: string;                    // 隧道 alive / stopped / error
  evidenceRef?: string;              // finding:12 或 fact:98
  provenance: "coverage" | "fact" | "manual" | "tunnel";
  readOnly: boolean;
  dbEdgeId?: number;
  color?: string;
  parallelIndex?: number;
  parallelTotal?: number;
}

export interface TopoFrame {
  id: string;                        // lane:<groupKey> 或 db-frame:<id>
  type: "lane" | "frame";            // RF node.type
  dbGroupId?: number;
  label: string;
  subtitle?: string;
  x: number; y: number; width: number; height: number;
  memberCount: number;
  testedCount?: number;
}

export interface TopoScene {
  nodes: TopoSceneNode[];
  edges: TopoSceneEdge[];
  frames: TopoFrame[];
}

export interface LayoutOptions {
  direction: TopoDirection;
  mode: TopoMode;
  manualPositions?: Record<string, { x: number; y: number }>;
}

export interface LayoutResult {
  positions: Record<string, { x: number; y: number }>;
  frameBoxes: Record<string, { x: number; y: number; width: number; height: number }>;
}
```

**关键方向约定**：`CoverageGraphEdge` 是 `src = 子、dst = 父`，在 `build-asset-scene.ts` 必须转换为 `source: e.dst, target: e.src`。内网持久化边本身 `src_ip → dst_ip` 即源到目标，直接 `source: e.src_ip, target: e.dst_ip`（注意持久化表 IP 字符串与视图节点 ID 的映射：内网持久化节点在 scene 中 `id` 统一规范为 `ip:<ip>`，做边映射时用 `ipToNodeId` 索引，**不要混用裸 IP 与带前缀 ID 导致连线丢失**）。

---

## 四、React Flow v12 实现规范

### 4.1 节点与 Handle
- 尺寸：`NODE_W = 216, NODE_H = 72`（同步更新 `graph-model.ts` 常量及框选/导出引用，或在新模块独立定义后统一替换引用）。
- `nodeTypes` / `edgeTypes` 必须在模块顶层定义为常量对象，节点/外框/边组件用 `React.memo` 包裹，事件回调走 ref 或稳定 `useCallback` 防重挂载。
- 四向 Handle（每个方向一对 target/source）：

```tsx
<Handle id="t-left" type="target" position={Position.Left} className="!size-1.5 !opacity-0" />
<Handle id="t-top" type="target" position={Position.Top} className="!size-1.5 !opacity-0" />
<Handle id="s-right" type="source" position={Position.Right} className="!size-1.5 !opacity-0" />
<Handle id="s-bottom" type="source" position={Position.Bottom} className="!size-1.5 !opacity-0" />
```
- 构建 RF 边时按方向指定 `sourceHandle`（LR `"s-right"` / TB `"s-bottom"`）与 `targetHandle`（LR `"t-left"` / TB `"t-top"`），横纵切换不改数据结构。
- 卡片展开按钮与标签按钮外层加 `nodrag nopan` 并 `event.stopPropagation()`，防止触发节点拖拽或抽屉开关。

### 4.2 外框交互
- `lane-frame` 节点属性：`type: "lane"`, `zIndex: -10`, `draggable: false`, `selectable: false`。外层 DOM `pointer-events: none` 穿透空白点击，头部栏与折叠按钮恢复 `pointer-events: auto` 并加 `nodrag`。
- `persisted-frame`（`type: "frame"`）：`zIndex: -5`，仅 `editMode && intranetView === "edit"` 时可拖与 resize（`NodeResizer isVisible={...}`），`NodeToolbar` 保留重命名与两步确认删除（删分组只解散外框、保留成员节点，沿用现有行为与文案）。
- 外框头部标签宽度自适应截断：窄框只显示名称+成员数，不挤占右侧「已测 x/y · 折叠」按钮（原型已验证该细节）。

### 4.3 曲线边与标签性能
- 纯函数 `buildCurvePath({ sourceX, sourceY, targetX, targetY, direction, parallelOffset, kind })` 返回 `{ path, labelX, labelY }`：
  - 前向跨列：水平（LR）或垂直（TB）三次 S 曲线；
  - 同列/同行跨线：控制点向列外侧偏移 +58px 绕行，不穿卡片；
  - 平行边：`parallelOffset = (parallelIndex - (parallelTotal - 1) / 2) * 30` 施加到控制点，标签取曲线中点公式 `(p0 + 3c1 + 3c2 + p3) / 8` 精确落在线上。
- 样式映射：

| `kind` | 颜色 | 线宽 / 虚线 | 箭头 | 默认标签策略 |
| --- | --- | --- | --- | --- |
| `contains` | `var(--topo-edge)` | 1.35px 实线 | 无（层级自明） | 无文字 |
| `resolves` | 石板灰 | 1.3px `2 4` | 无 | 悬停或路径高亮 |
| `reachable` | `#94a3b8` | 1.4px `5 4` | 灰箭头 | 悬停或路径高亮 |
| `solid` | `#e11d48` | 2.4px 实线 | 玫红箭头 | 默认显示 discovery 标签 |
| `tunnel` | 存活 `#10b981` / 停止 `#94a3b8` | 2.2px（可加缓慢流动 dash，尊重 `prefers-reduced-motion`）/ 断开 `4 5` | 绿/灰箭头 | 默认隐藏，悬停/选中显示 |

- **禁止每条边内部调用 `useViewport()`**：缩放时每帧重渲染所有边。改为在画布层 `onMove` 节流（约 100ms）取 `zoom` 并量化到 `0.05` 步进写入 Context，跨阈值才更新订阅组件；普通悬停标签显隐纯 CSS 完成：
  `.react-flow__edge:hover .topo-edge-label-hover { opacity: 1; pointer-events: auto; }`。
- 证据徽标点击：`parseEvidenceRef` 为 `finding` 打开现有 Finding 详情（抽屉/弹窗或详情路由）；为 `fact` 打开探索图事实详情（复用事实详情接口或跳探索链路定位该 fact）。

### 4.4 小地图不遮节点（Portal 方案）
- `TopologyRail` 在 `<ReactFlow>` 外、`<ReactFlowProvider>` 内；里面放一个 `<div ref={setMinimapSlot} className="h-28 w-full" />`。
- 在 `<ReactFlow>` 的 children 中渲染：
  ```tsx
  {minimapSlot ? createPortal(
    <MiniMap
      pannable zoomable
      className="!static !m-0 !h-full !w-full !rounded-lg !border-0 !shadow-none"
      nodeColor={(n) => (n.data?.minimapColor as string) || "#94a3b8"}
      maskColor="rgb(148 163 184 / 0.16)"
      nodeBorderRadius={3}
    />,
    minimapSlot,
  ) : null}
  ```
  插槽 ref 用 state 回调确保挂载完成后再 portal。若实测 `<MiniMap>` 在非 pane 父容器高度上有兼容问题，降级用 `useStore((s) => s.transform)` 自绘 SVG 缩略图（原型同款实现）。

### 4.5 受控坐标与“视角不动”铁律

1. **派生 state**：`scene = useMemo(buildScene)`、`layout = useMemo(computeLayout)`。`layoutKey` 由 `mode/direction/groupBy/depthPreset/foldLimit/折叠集合/单节点展开覆盖` 计算签名。
2. **位置合并**（替代 `prevNode.position` 硬覆盖）：
   - `layoutKey` 变化（用户主动切方向/分组/深度/展开/折叠）→ 应用全部 `layout.positions` 并更新 `appliedLayoutKeyRef`。
   - `layoutKey` 未变（轮询、写操作回包、新证据写入）→ 对已有节点**只合并 `data` 不改 `position`**；新增节点放在其父节点附近的空槽或所属列末尾（不打乱其他节点）；移除消失节点。
3. **显式 fitView**：
   - 去掉 `<ReactFlow fitView>` 常驻属性。
   - 初次数据就绪、切换资产/内网视图、切换横纵方向：调用 `useReactFlow().fitView({ duration: 300, padding: 0.12 })`。
   - 单击开抽屉、双击折叠、点 `+N` 展开：只调用 `revealNodeNeighborhood(id)`（读取当前 `getViewport()`，若选中节点及一跳邻居包围盒超出可视区，做最小 `setViewport` 平移补齐，**不改变 zoom**）。
4. **抽屉宽度变化**：右侧抽屉作为 flex 兄弟节点使画布宽度收窄，`ResizeObserver` 只更新内部尺寸，不改视口；仅当当前选中节点被新抽屉遮住时向左最小平移。

### 4.6 只读与编排权限矩阵

| `<ReactFlow>` 属性 / 行为 | 只读态势（默认） | 人工编排 |
| --- | --- | --- |
| `nodesDraggable` | `false` | `!connectMode && !busy` |
| `nodesConnectable` | `false` | `connectMode`（显式开启连线模式） |
| `panOnDrag` | `!boxSelectMode` | `!boxSelectMode` |
| `deleteKeyCode` | `null` | `null`（禁止键盘直接删除，必须走确认弹窗） |
| `onNodeDragStop` | 不触发 | 中心点命中持久化 `frame` → `patchTopologyNode`；失败回滚位置并 toast |
| 点击节点 | 打开详情 Inspector | 非连线态打开 Inspector（含编辑表单）；连线态按现有源→目标选点流程打开 `CreateEdgeDialog` |
| 自动写库 | **永不** | 仅用户点击「自动整理」「按 C 段建持久分组」「应用布局」时走 `layout-batch` |

### 4.7 键盘、可访问性与大列表兜底
- 快捷键挂在 `TopologyWorkspace`（输入框/textarea 聚焦时不响应单字母键）：`F` 适应视图、`L` 横纵切换、`Esc` 分层退出（弹窗 → 连线/框选 → 聚焦链路 → 抽屉/选中）。
- 所有图标按钮补 `<Tooltip>` 与 `aria-label`；状态表达颜色+形状双编码（色弱友好）。
- 提供「画布 / 列表」视图切换：节点过多或键盘/屏幕阅读器用户可切到可排序、可筛选表格列表操作节点与查看证据。
- 节点数 > 300 时顶部给出“建议按网段筛选或展开列表视图”轻提示；RF 属性 `onlyRenderVisibleElements` 可在 >300 节点时开启（需回归测试 `EdgeLabelRenderer` 与聚合边显示）。

---

## 五、主题 Token 与视觉规范

在 `globals.css` 新增变量（浅色/`.dark` 双套），禁止 `#f0f2f7`、`#475569` 硬编码：

```css
:root {
  --topo-canvas: #f3f5f9;
  --topo-grid: #d7dfeb;
  --topo-frame-bg: #ffffff;
  --topo-frame-border: #d5dde9;
  --topo-edge: #b5c1d1;
  --topo-edge-label-bg: #ffffff;
}
.dark {
  --topo-canvas: #0c1320;
  --topo-grid: #1d2a40;
  --topo-frame-bg: #121a28;
  --topo-frame-border: #2b3a54;
  --topo-edge: #465772;
  --topo-edge-label-bg: #152032;
}
```

- `<Background variant={BackgroundVariant.Dots} gap={22} size={1} color="var(--topo-grid)" />`。
- 卡片 `bg-card text-card-foreground border-border`，`shadow-sm hover:shadow-md`，不用 CSS/SVG `drop-shadow` 滤镜。
- 字号：标题 12.5–13px、副标与底部状态 11px，**不使用 10px**；中文标题不套 `font-mono`（只用于域名/IP/端口/路径）。
- 风险徽标统一引用 `lib/status.ts` 的 `toneClasses`（自带 dark 变体），不另写浅色 hex 背景。

---

## 六、后端与 API 改造

### P0-1：新增内网场景聚合只读接口
`GET /api/intranet/scene?task_id=<id>`（`server/server.go` 注册，handler 放 `server/intranet.go`）。

- 为什么放后端聚合：资产 IP、会话/隧道、编辑器 `TopologyGraph` 分属不同 store，前端并发拼 3 个接口容易产生版本错位与加载竞态。
- 响应契约：
  ```jsonc
  {
    "server_time": "2027-01-02T00:20:00+08:00",
    "topology": { "nodes": [], "edges": [], "groups": [], "notes": {} },
    "intranet": { "nodes": [], "edges": [], "segments": [] },
    "asset_links": { "10.10.1.11": 123 },
    "tested_ips": ["10.10.1.11"]
  }
  ```
- 复用实现：把 `buildTopology` 内部返回的结构体抽出共用，保证旧 `/intranet/topology` 和新 `/intranet/scene` 口径一致。`task_id` 为空/0（全局 `/intranet`）时 `topology` 返回空集合结构，`asset_links` 按全局 IP 资产给出。前端对数组一律 `?? []` 防御。

### P0-2：新增事务批量布局写回接口
`POST /api/tasks/{id}/topology/layout-batch`（handler 放 `server/task_topology_editor.go`）。

请求体：
```jsonc
{
  "nodes": [{ "ip": "10.10.20.5", "x": 356, "y": 128, "group_id": 3 }],
  "groups": [{ "id": 3, "x": 320, "y": 70, "width": 420, "height": 480 }]
}
```
- `x/y` 约定为**画布绝对坐标**。后端单事务内：对带 `group_id` 的节点查出所属分组坐标，换算为组内相对坐标后更新 `group_id, x, y`；无分组节点直接存绝对坐标；分组更新几何。
- 任一 IP 或分组非法（沿用现有 IP 解析、尺寸上下限校验）则**整体回滚**，响应 400；成功返回完整最新 `TopologyGraph`。彻底消除 `layoutGraph` 串行请求“部分修改已生效”的问题。
- 复用 `runWithBusy` 的 `busyRef` 同步锁防快速双击重入。

### P0-3：覆盖接口保持不变
`GET /api/tasks/{id}/coverage-graph` 与 `BuildCoverageGraph` 不改 SQL 与字段，只更新 `server/server.go` 注释中过时的 `force-directed` 描述。

### 前端 API / 类型同步
- `types.ts`：`TopologyGraphEdge` 增 `system_label?: string`；`IntranetNode` 增 `services?: Array<{ port: number; service?: string }>`；新增 `TopologySceneResponse`。
- `api.ts`：新增 `taskIntranetScene(taskId?: string)`、`batchLayoutTopology(taskId, body)`，非 2xx 抛含服务端 message 的 Error。

### 二期可选增强（不在一期强绑）
- `CoverageGraphEdge` 增加 `relation` 枚举（区分 `contains` 与真实多对多 DNS 解析 `resolves_to`），支持子域一对多 IP 的精确解析虚线。
- SSE 拓扑变更推送（一期先用手动刷新 + `document.hidden` 暂停的 10–15s 轮询）。
- 服务端子图/聚合裁剪（当单任务资产超过 2000+ 时）。

---

## 七、缓存、刷新与导入导出兼容

1. **关联 refs 缓存**：`taskAssetRefs(taskId, assetId)` 结果按 `assetId` 缓存在 `TopologyWorkspace` 的 Map（TTL 30s），切回已看节点立即显示；`asset_links[ip]` 命中时零搜索直达。无 `assetId` 时明确显示“未登记为任务资产，仅展示拓扑属性与开放服务”，不再静默隐藏。
2. **轮询策略**：内网沿用 10s 轮询（`document.hidden` 暂停）；资产拓扑初次 + 手动刷新（可选 15s 自动）。请求失败保留上次快照但顶部显示 `FreshnessBanner`（UI-03），明确“最后更新于 X 秒前”并提供重试。签名对比跳过未变化 `setState`。
3. **导入导出**：
   - `ASSET_GRAPH_FORMAT = "artex-asset-graph"`、`VERSION = 1` **保持不变**，旧 JSON 可正常导入（导入前弹窗预览合并/覆盖差异并确认）。
   - `buildExportPayload` 的 `datasets.topology`、`datasets.coverage` 原样保留；可附加可选 `view_snapshot`（方向、分组、坐标），旧导入器忽略不影响兼容。
   - 只读自动拓扑下“导出”提供当前视图快照 JSON 与矢量图片：优先用纯函数基于 `LayoutResult` 生成独立 SVG（无需新增 `html-to-image` 依赖，高清不模糊）；GraphML / draw.io 导出把 `lane` 外框写成容器节点并带上 `evidence_ref` 原字符串。

---

## 八、Mock、测试与验收

### 8.1 Mock 补齐（PR 1 前置）
`web/src/lib/mock/data.ts` 与 `handler.ts`：
- 显式处理 `/tasks/:id/topology`（及 `/nodes`、`/edges`、`/groups`、`/notes`、`/seed`、`/layout-batch` 写路径），在内存中维护结构完整的 `{nodes, edges, groups, notes}`，杜绝落入 `{}` 导致 `TopologyEditor` 读 `.groups.length` 崩溃。
- 增加 `/intranet/topology`、`/intranet/scene` Mock，覆盖：2 根域、3 个 C 段、12+ 子域/服务、6 端点、2 范围外连接节点；内网 3 分区、4 立足点/入口、5 会话、6 隧道、3 条带 `finding:` 或 `fact:` 引用的 `solid` 边。
- 前端 mapper 全部 `?? []` 兜底。

### 8.2 纯函数单测（沿用 ts-node 脚本惯例，不强引 Vitest）
参考 `src/lib/delivery-report.test.ts` 与 `package.json` 的 `test:delivery`，新增 `model/topology.test.ts` 和脚本：
`"test:topology": "ts-node --transpile-only --compiler-options '{\"module\":\"commonjs\",\"moduleResolution\":\"node\"}' src/components/topology/model/topology.test.ts"`。

必测断言：
1. 资产边 `src/dst` 正确反转为 `source=dst, target=src`；内网 `ipToNodeId` 映射不丢边。
2. 分组外框两两矩形交集面积为 0，成员全部落在本组外框内（domain 与 cidr 两种 groupBy 均测）。
3. 任意可见节点矩形不重叠；LR/TB 均无 `NaN`、无负溢出异常。
4. 分组折叠聚合后边重路由正确、自环剔除、`(from,to,type)` 去重；`+N` fold 就地展开计数准确。
5. 深冻结输入验证 `buildScene` 与 `computeLayout` 不修改原始 props；`coverageEnabled=false` 不篡改源 `tested`。
6. `parseEvidenceRef` 覆盖 `finding:12`、`fact:88`、空串与非法串。
7. 150 节点布局耗时基准（目标纯计算 < 50ms）。

Go 测试（随现有 `db/*_test.go` 与 `scripts/test-windows.ps1` 执行）：
- `layout-batch` 批量成功与非法节点整体回滚（校验无部分提交）、组内相对坐标换算正确。
- `/intranet/scene` 的 `asset_links`、`task_id` 会话隔离（不串其他任务会话）。

### 8.3 浏览器自动化验收
仿照 `scripts/ui-shared-acceptance.cjs`（通过 `PLAYWRIGHT_PATH` 加载 Playwright）新增 `scripts/ui-topology-acceptance.cjs`：

| 场景 | 通过标准 |
| --- | --- |
| 默认只读 | 任务拓扑默认显示资产归属分层图，无 G6 canvas；拖节点不动、不发 PATCH；只读打开自动态势不发任何写接口 |
| 展开/折叠不跳视角 | 记录 `getViewport` transform，点 `+N` 或双击折叠后 transform 不变（除 `pathFocus` 显式动作） |
| 抽屉与关联数据 | 点节点开 Inspector，非关联节点弱化；refs 命中缓存不重复请求；未登记资产显示明确说明 |
| 证据引用可点 | 点击 `finding:` 标签打开对应漏洞详情；点击 `fact:` 标签打开/定位对应事实而非报“未找到漏洞” |
| 人工编排批量写 | 自动整理/归组只发 **1 次** `layout-batch`（非几十个 PATCH）；模拟 400 失败时弹错误提示且重载回滚一致 |
| 全局内网联动 | 图谱点击先开抽屉，点「过滤下方会话」才切 Tab 且顶部出现可关闭主机 Chip；刷新图谱视角保持 |
| 暗色与无遮挡 | 暗色下画布计算背景为深色 token；小地图 DOM 位于左 rail，与所有节点包围盒零交集 |
| 兼容导入 | 改造前导出的 `artex-asset-graph` v1 JSON 在人工编排导入后节点/边/组/便签无损 |

---

## 九、分批 PR 计划与文件落点

### PR 1：模型/布局纯函数、Mock 与后端两个新接口（不改线上渲染）
- 前端：新增 `components/topology/types.ts`、`model/*`、`layout/*`、单测与 `test:topology` 脚本；修改 `types.ts`、`mock/*`。
- 后端：`server/server.go`（路由）、`server/intranet.go`（scene 聚合与结构体复用）、`server/task_topology_editor.go`（layout-batch handler）、`db/task_topology_editor.go`（事务批量更新）及测试。
- 验收：`test:topology`、Go 测试通过；Mock 下打开现有内网拓扑编辑器不再因 `{}` 崩溃。

### PR 2：共享画布底座 + 任务资产归属拓扑切换
- 新增 `components/topology` 画布组件族、`task-topology-tab.tsx`；`globals.css` 加变量。
- 修改 `tasks/detail/page.tsx` 去 `category_name` 门控，接入新 Tab（内网先保留人工编辑器或接基础内网自动视图）。
- 验收：任务内 G6 覆盖图不再挂载；资产覆盖全字段、refs、继承徽标、覆盖开关说明、原 20 折叠替换为就地 `+N` 且视角稳定。

### PR 3：内网自动态势 + 全局 `/intranet` 替换 + 编排统一
- 对接 `taskIntranetScene` 与 `layout-batch`；人工编排迁移共享节点/边与 Inspector，移除首屏自动写库；`TopologyNodeDrawer` 表单拆入 `node-edit-form.tsx`。
- `intranet/page.tsx` 换成共享紧凑拓扑并实现抽屉内显式「过滤下方会话」+ 主机过滤 Chip。
- 验收：内网自动链路严格遵循 §1.5 数据诚实规则；`fact:` 证据可点；内网刷新/过滤不跳视角。

### PR 4：清理 G6 依赖、导出增强与 README 同步
- 删除 `coverage-graph-tab.tsx`、`intranet/_components/topology-graph.tsx`、旧 `topology-tab.tsx`；清理死代码与无用常量。
- 全局确认零引用后执行 `npm uninstall @antv/g6 @antv/graphin`（在 `web/` 下，同步 lockfile）。
- 完成图片/SVG 导出与 GraphML/draw.io 外框适配；按 [`ui-ux-and-docs-optimization.md`](ui-ux-and-docs-optimization.md) 第一部分更新 README 与重拍 `asset-topology.png`、`intranet-topology.png`。
