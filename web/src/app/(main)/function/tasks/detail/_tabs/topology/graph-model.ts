// Ported from IcebergN2026/artex-ld@f89a374 web/src/app/(main)/function/tasks/detail/_tabs/topology/graph-model.ts
/**
 * graph-model.ts：拓扑图数据模型、坐标换算、自动布局与导入导出的核心工具模块。
 * 主要函数/类型：
 *   - 常量（NODE_W/NODE_H、GROUP_DEFAULT_*、EDGE_KIND_META、ENTRY_STATUS_LABEL 等）：画布尺寸、线型语义与状态文案
 *   - findingID / nodeTitle / nodeSubtitle：证据引用解析与节点标题/副标题
 *   - absolutePosition / groupSize / nextGroupPlacement：相对坐标换算、分组尺寸与新分组落位
 *   - autoLayout / LayoutPlan：基于 dagre 的全量两层自动布局
 *   - buildExportPayload / downloadJSON / normalizeImport：JSON 导出载荷、浏览器下载与导入文件解析
 */
import type {
  TopologyEdgeKind,
  TopologyGraph,
  TopologyGraphEdge,
  TopologyGraphGroup,
  TopologyGraphNode,
  TopologyNote,
} from "@/lib/types";

/** 画布节点默认尺寸，与 topology-canvas 里的卡片样式保持一致。 */
export const NODE_W = 200;
export const NODE_H = 78;
export const GROUP_DEFAULT_W = 380;
export const GROUP_DEFAULT_H = 260;

export const ASSET_GRAPH_FORMAT = "artex-asset-graph";
export const ASSET_GRAPH_VERSION = 1;

export type EdgeKindMeta = {
  label: string;
  hint: string;
  stroke: string;
  dash?: string;
  chip: string;
};

/** 四种线型的语义、颜色与虚线样式。 */
export const EDGE_KIND_META: Record<TopologyEdgeKind, EdgeKindMeta> = {
  solid: {
    label: "已突破",
    hint: "发现漏洞或横向移动成功",
    stroke: "#1d4ed8",
    chip: "border-blue-500/40 bg-blue-50 text-blue-700 dark:bg-blue-950/60 dark:text-blue-200",
  },
  reachable: {
    label: "可达",
    hint: "扫描确认可互通",
    stroke: "#94a3b8",
    dash: "6 4",
    chip: "border-slate-400/40 bg-slate-100 text-slate-700 dark:bg-slate-900 dark:text-slate-200",
  },
};

export const EDGE_KIND_OPTIONS: Array<{ value: TopologyEdgeKind; label: string }> = (
  Object.keys(EDGE_KIND_META) as TopologyEdgeKind[]
).map((kind) => ({ value: kind, label: EDGE_KIND_META[kind].label }));

export const ENTRY_STATUS_LABEL: Record<string, string> = {
  "": "非入口",
  suspected: "疑似入口",
  confirmed: "已确认入口",
};

/** 后端用 `finding:12` 记录证据引用；无法解析时返回 null。 */
export function findingID(evidenceRef: string | undefined): number | null {
  if (!evidenceRef) return null;
  const m = /^finding:(\d+)$/.exec(evidenceRef.trim());
  if (!m) return null;
  const id = Number.parseInt(m[1], 10);
  return Number.isFinite(id) && id > 0 ? id : null;
}

export function nodeTitle(node: TopologyGraphNode): string {
  return node.hostname.trim() || node.ip;
}

export function nodeSubtitle(node: TopologyGraphNode): string {
  const parts = [node.ip];
  if (node.display_label.trim()) parts.push(node.display_label.trim());
  return parts.join(" · ");
}

/** 节点坐标是相对坐标：分组内相对框左上角，框外为画布绝对坐标。 */
export function absolutePosition(node: TopologyGraphNode, groups: TopologyGraphGroup[]): { x: number; y: number } {
  if (node.group_id == null) return { x: node.x, y: node.y };
  const group = groups.find((g) => g.id === node.group_id);
  if (!group) return { x: node.x, y: node.y };
  return { x: group.x + node.x, y: group.y + node.y };
}

export function groupSize(group: TopologyGraphGroup): { width: number; height: number } {
  return {
    width: group.width > 0 ? group.width : GROUP_DEFAULT_W,
    height: group.height > 0 ? group.height : GROUP_DEFAULT_H,
  };
}

/** 画布已有内容的右下边界，用于摆放新元素。 */
function contentBounds(graph: TopologyGraph): { maxX: number; minY: number; empty: boolean } {
  let maxX = 0;
  let minY = 0;
  let empty = true;
  for (const node of graph.nodes) {
    const abs = absolutePosition(node, graph.groups);
    if (empty || abs.y < minY) minY = abs.y;
    maxX = Math.max(maxX, abs.x + NODE_W);
    empty = false;
  }
  for (const group of graph.groups) {
    if (empty || group.y < minY) minY = group.y;
    maxX = Math.max(maxX, group.x + groupSize(group).width);
    empty = false;
  }
  return { maxX, minY, empty };
}

/** 新分组落在所有内容右侧，避免压住已有节点。 */
export function nextGroupPlacement(graph: TopologyGraph): { x: number; y: number } {
  const box = contentBounds(graph);
  if (box.empty) return { x: 0, y: 0 };
  return { x: Math.round(box.maxX + 120), y: Math.round(box.minY) };
}

const GROUP_PAD = 36;

export type LayoutPlan = {
  /** IP → 新坐标：框内节点为组内相对坐标，框外节点为画布绝对坐标（与 DB 语义一致）。 */
  positions: Map<string, { x: number; y: number }>;
  /** 组 id → 新框位与按内容收拢后的尺寸。 */
  groupBoxes: Map<number, { x: number; y: number; width: number; height: number }>;
};

/**
 * 全量两层 dagre 布局（自动整理）。
 * 第一层：每个分组内部成员按 dagre LR 排布（相对坐标），并据成员包围盒收拢框尺寸；
 * 第二层：分组框视为一个大节点，与框外节点一起做 dagre LR，得到框的绝对位置。
 * 返回坐标与 DB 存储语义一致（组内相对/组外绝对），调用方直接逐个 PATCH 回写。
 */
// 与源的差异：本仓库未引入 @dagrejs/dagre；autoLayout 改为无依赖的分层布局
// （按边方向做 Kahn 分层，层内纵向堆叠，层间横向排列），保持返回结构与坐标语义一致。
function simpleLayers(nodes: string[], edges: Array<[string, string]>): string[][] {
  const set = new Set(nodes);
  const indeg = new Map<string, number>();
  const adj = new Map<string, string[]>();
  for (const n of nodes) {
    indeg.set(n, 0);
    adj.set(n, []);
  }
  for (const [a, b] of edges) {
    if (!set.has(a) || !set.has(b) || a === b) continue;
    adj.get(a)!.push(b);
    indeg.set(b, (indeg.get(b) ?? 0) + 1);
  }
  const queue = nodes.filter((n) => (indeg.get(n) ?? 0) === 0);
  const layers: string[][] = [];
  const seen = new Set<string>();
  while (queue.length > 0) {
    const layer = queue.splice(0, queue.length);
    layers.push(layer);
    for (const n of layer) {
      seen.add(n);
      for (const m of adj.get(n) ?? []) {
        indeg.set(m, (indeg.get(m) ?? 1) - 1);
        if ((indeg.get(m) ?? 0) === 0) queue.push(m);
      }
    }
  }
  const rest = nodes.filter((n) => !seen.has(n));
  if (rest.length > 0) layers.push(rest);
  return layers;
}

export function autoLayout(graph: TopologyGraph): LayoutPlan {
  const positions = new Map<string, { x: number; y: number }>();
  const groupBoxes = new Map<number, { x: number; y: number; width: number; height: number }>();
  const plan: LayoutPlan = { positions, groupBoxes };
  if (graph.nodes.length === 0) return plan;

  // ---- 第一层：组内布局 + 框尺寸收拢 ----
  const groupDims = new Map<number, { width: number; height: number }>();
  for (const group of graph.groups) {
    const members = graph.nodes.filter((n) => n.group_id === group.id);
    const size = groupSize(group);
    if (members.length === 0) {
      groupDims.set(group.id, size);
      continue;
    }
    const memberSet = new Set(members.map((m) => m.ip));
    const memberEdges: Array<[string, string]> = [];
    for (const edge of graph.edges) {
      if (memberSet.has(edge.src_ip) && memberSet.has(edge.dst_ip)) memberEdges.push([edge.src_ip, edge.dst_ip]);
    }
    const layers = simpleLayers(members.map((m) => m.ip), memberEdges);
    let maxRows = 1;
    for (const layer of layers) maxRows = Math.max(maxRows, layer.length);
    const layerGapX = NODE_W + 48;
    const rowGapY = NODE_H + 24;
    let maxX = 0;
    let maxY = 0;
    layers.forEach((layer, ci) => {
      layer.forEach((ip, ri) => {
        const x = GROUP_PAD + ci * layerGapX;
        const y = GROUP_PAD + ri * rowGapY + Math.floor((maxRows - layer.length) * rowGapY / 2);
        positions.set(ip, { x, y });
        maxX = Math.max(maxX, x + NODE_W);
        maxY = Math.max(maxY, y + NODE_H);
      });
    });
    groupDims.set(group.id, {
      width: Math.max(Math.round(maxX + GROUP_PAD), GROUP_DEFAULT_W),
      height: Math.max(Math.round(maxY + GROUP_PAD), GROUP_DEFAULT_H),
    });
  }

  // ---- 第二层：框外节点 + 分组框 整体布局 ----
  const containerOf = (ip: string): string => {
    const node = graph.nodes.find((n) => n.ip === ip);
    return node?.group_id != null ? `group:${node.group_id}` : `node:${ip}`;
  };
  const topIDs: string[] = [];
  const topDims = new Map<string, { width: number; height: number }>();
  for (const group of graph.groups) {
    const dim = groupDims.get(group.id) ?? groupSize(group);
    const id = `group:${group.id}`;
    topDims.set(id, dim);
    topIDs.push(id);
  }
  for (const node of graph.nodes) {
    if (node.group_id != null) continue;
    const id = `node:${node.ip}`;
    topDims.set(id, { width: NODE_W, height: NODE_H });
    topIDs.push(id);
  }
  const topEdges: Array<[string, string]> = [];
  const edgeSeen = new Set<string>();
  for (const edge of graph.edges) {
    const s = containerOf(edge.src_ip);
    const d = containerOf(edge.dst_ip);
    if (s === d) continue;
    const key = `${s}->${d}`;
    if (edgeSeen.has(key)) continue;
    edgeSeen.add(key);
    topEdges.push([s, d]);
  }
  const topLayers = simpleLayers(topIDs, topEdges);
  let topMaxRows = 1;
  for (const layer of topLayers) topMaxRows = Math.max(topMaxRows, layer.length);
  let cursorX = 0;
  topLayers.forEach((layer) => {
    const layerWidth = Math.max(...layer.map((id) => topDims.get(id)?.width ?? NODE_W));
    let cursorY = 0;
    for (const id of layer) {
      const dim = topDims.get(id) ?? { width: NODE_W, height: NODE_H };
      const extra = Math.floor((topMaxRows - layer.length) * 72 / 2);
      if (id.startsWith("group:")) {
        const gid = Number(id.slice("group:".length));
        groupBoxes.set(gid, { x: Math.round(cursorX), y: Math.round(cursorY + extra), width: dim.width, height: dim.height });
      } else {
        positions.set(id.slice("node:".length), { x: Math.round(cursorX), y: Math.round(cursorY + extra) });
      }
      cursorY += dim.height + 64;
    }
    cursorX += layerWidth + 160;
  });
  return plan;
}

export type AssetGraphExport = {
  format: typeof ASSET_GRAPH_FORMAT;
  version: typeof ASSET_GRAPH_VERSION;
  exported_at: string;
  task_id: string;
  datasets: {
    topology: TopologyGraph;
    coverage: unknown;
  };
};

export function buildExportPayload(taskId: string, topology: TopologyGraph, coverage: unknown): AssetGraphExport {
  return {
    format: ASSET_GRAPH_FORMAT,
    version: ASSET_GRAPH_VERSION,
    exported_at: new Date().toISOString(),
    task_id: taskId,
    datasets: { topology, coverage: coverage ?? null },
  };
}

export function downloadJSON(filename: string, payload: unknown): void {
  const blob = new Blob([JSON.stringify(payload, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(url);
}

function asRecord(value: unknown, what: string): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    throw new Error(`${what} 不是对象`);
  }
  return value as Record<string, unknown>;
}

function asArray(value: unknown, what: string): unknown[] {
  if (value == null) return [];
  if (!Array.isArray(value)) throw new Error(`${what} 不是数组`);
  return value;
}

function asString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function asNumberOrNull(value: unknown): number | null {
  if (value == null) return null;
  const n = typeof value === "number" ? value : Number(value);
  return Number.isFinite(n) ? n : null;
}

function asNumber(value: unknown, fallback = 0): number {
  const n = typeof value === "number" ? value : Number(value);
  return Number.isFinite(n) ? n : fallback;
}

function asKind(value: unknown): TopologyEdgeKind {
  return value === "solid" || value === "reachable" ? value : "reachable";
}

/**
 * 解析导出文件里的 topology 数据集。宽松补默认值、严格校验骨架结构，
 * 避免脏数据直接打到后端。
 */
export function normalizeImport(text: string): TopologyGraph {
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch {
    throw new Error("不是合法的 JSON 文件");
  }
  const root = asRecord(raw, "文件");
  if (asString(root.format) !== ASSET_GRAPH_FORMAT) {
    throw new Error(`format 必须是 ${ASSET_GRAPH_FORMAT}`);
  }
  if (asNumber(root.version) !== ASSET_GRAPH_VERSION) {
    throw new Error(`仅支持 version ${ASSET_GRAPH_VERSION}`);
  }
  const datasets = asRecord(root.datasets, "datasets");
  const topology = asRecord(datasets.topology, "datasets.topology");

  const nodes: TopologyGraphNode[] = asArray(topology.nodes, "datasets.topology.nodes").map((item, idx) => {
    const n = asRecord(item, `nodes[${idx}]`);
    const ip = asString(n.ip);
    if (!ip) throw new Error(`nodes[${idx}] 缺少 ip`);
    const status = asString(n.entry_status);
    return {
      ip,
      hostname: asString(n.hostname),
      display_label: asString(n.display_label),
      group_id: asNumberOrNull(n.group_id),
      x: asNumber(n.x),
      y: asNumber(n.y),
      entry_status: status === "suspected" || status === "confirmed" || status === "" ? status : "",
      color: asString(n.color),
      description: asString(n.description),
    };
  });
  const seen = new Set<string>();
  for (const node of nodes) {
    if (seen.has(node.ip)) throw new Error(`节点 IP 重复：${node.ip}`);
    seen.add(node.ip);
  }

  const groups: TopologyGraphGroup[] = asArray(topology.groups, "datasets.topology.groups").map((item, idx) => {
    const g = asRecord(item, `groups[${idx}]`);
    const name = asString(g.name);
    if (!name) throw new Error(`groups[${idx}] 缺少 name`);
    return {
      id: asNumber(g.id, -(idx + 1)),
      name,
      x: asNumber(g.x),
      y: asNumber(g.y),
      width: asNumber(g.width, GROUP_DEFAULT_W),
      height: asNumber(g.height, GROUP_DEFAULT_H),
      color: asString(g.color),
    };
  });

  const edges: TopologyGraphEdge[] = asArray(topology.edges, "datasets.topology.edges").map((item, idx) => {
    const e = asRecord(item, `edges[${idx}]`);
    const src = asString(e.src_ip);
    const dst = asString(e.dst_ip);
    if (!src || !dst) throw new Error(`edges[${idx}] 缺少 src_ip 或 dst_ip`);
    return {
      id: asNumber(e.id, 0),
      src_ip: src,
      dst_ip: dst,
      label: asString(e.label),
      kind: asKind(e.kind),
      evidence_ref: asString(e.evidence_ref),
      color: asString(e.color),
    };
  });

  const notes: Record<string, TopologyNote[]> = {};
  const rawNotes = topology.notes;
  if (rawNotes && typeof rawNotes === "object" && !Array.isArray(rawNotes)) {
    for (const [ip, list] of Object.entries(rawNotes as Record<string, unknown>)) {
      const items = asArray(list, `notes[${ip}]`).map((item, idx) => {
        const note = asRecord(item, `notes[${ip}][${idx}]`);
        return {
          id: asNumber(note.id, idx + 1),
          body: asString(note.body),
          created_by: asString(note.created_by),
          created_at: asString(note.created_at),
        };
      });
      if (items.length > 0) notes[ip] = items;
    }
  }

  return { nodes, edges, groups, notes };
}
