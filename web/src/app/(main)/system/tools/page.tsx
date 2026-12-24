"use client";

import * as React from "react";
import Link from "next/link";
import { toast } from "sonner";
import {
  CheckIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SaveIcon,
  SearchIcon,
  Trash2Icon,
  XCircleIcon,
} from "lucide-react";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Checkbox } from "@/components/ui/checkbox";
import { Textarea } from "@/components/ui/textarea";
import { Separator } from "@/components/ui/separator";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { api } from "@/lib/api";
import type { Agent, AgentTool, AgentToolPath, Tool, YamlTool } from "@/lib/types";

function registryStatusLabel(status?: string): string {
  switch ((status ?? "").toLowerCase()) {
    case "verified":
      return "已验证";
    case "unverified":
      return "未验证";
    case "registered":
      return "已登记";
    case "error":
    case "failed":
      return "异常";
    default:
      return status || "未知";
  }
}

function registryStatusVariant(status?: string): "default" | "secondary" | "destructive" | "outline" {
  switch ((status ?? "").toLowerCase()) {
    case "verified":
      return "default";
    case "unverified":
      return "secondary";
    case "error":
    case "failed":
      return "destructive";
    default:
      return "outline";
  }
}

function scopeLabel(scope: string): string {
  switch (scope) {
    case "session":
      return "session · 会话";
    case "project":
      return "project · 项目";
    case "global":
      return "global · 全局";
    default:
      return scope || "未知";
  }
}

const ENV_OVERRIDE_LABELS: Record<string, string> = {
  yaml_tools_enabled: "YAML 工具模式",
  yaml_tools_dir: "YAML 定义目录",
  tools_path_extra: "额外 PATH 目录",
  agent_tool_registry_enabled: "Agent 工具注册表总开关",
};

function SettingsLink() {
  return (
    <Link href="/system/settings" className="text-primary underline underline-offset-4">
      系统配置 → 工具与扩展
    </Link>
  );
}

// Traffic tools are host tools gated by the global 流量捕获 switch: bindable, but
// only usable when capture is on. Keep in sync with traffic.SeedToolMetas.
const TRAFFIC_TOOL_KEYS = new Set(["traffic_search", "traffic_get"]);

// paramRows flattens schema.properties into an ordered row list for editing.
// name/type/required are read-only (welded to the Go handler); description/default
// are editable. Non-scalar params (array/object) can't carry an editable default.
// parentKey is set for rows that live inside an array param's items.properties.
type ParamRow = {
  name: string;
  type: string;
  required: boolean;
  description: string;
  defaultStr: string; // "" = no default declared
  scalar: boolean;
  parentKey?: string; // set when this is a sub-field of an array param's items
};

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function toRows(schema: Record<string, any>): ParamRow[] {
  const props = (schema?.properties ?? {}) as Record<string, Record<string, unknown>>;
  const required = new Set<string>((schema?.required as string[]) ?? []);
  const rows: ParamRow[] = [];
  for (const [name, p] of Object.entries(props)) {
    const type = String(p?.type ?? "");
    const hasDefault = p != null && "default" in p && (p as Record<string, unknown>).default != null;
    rows.push({
      name, type,
      required: required.has(name),
      description: String(p?.description ?? ""),
      defaultStr: hasDefault ? String((p as Record<string, unknown>).default) : "",
      scalar: ["string", "integer", "number", "boolean"].includes(type),
    });
    // Expand items.properties for array params so sub-fields are editable.
    if (type === "array") {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      const itemProps = (p as any)?.items?.properties as Record<string, Record<string, unknown>> | undefined;
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      const itemRequired = new Set<string>(((p as any)?.items?.required as string[]) ?? []);
      if (itemProps) {
        for (const [subName, subP] of Object.entries(itemProps)) {
          const subType = String((subP as Record<string, unknown>)?.type ?? "");
          const subHasDefault = subP != null && "default" in subP && subP.default != null;
          rows.push({
            name: subName, type: subType,
            required: itemRequired.has(subName),
            description: String(subP?.description ?? ""),
            defaultStr: subHasDefault ? String(subP.default) : "",
            scalar: ["string", "integer", "number", "boolean"].includes(subType),
            parentKey: name,
          });
        }
      }
    }
  }
  return rows;
}

// coerceDefault turns the edited default string back into a typed JSON value, or
// undefined to drop the "default" key entirely.
function coerceDefault(type: string, raw: string): unknown {
  const s = raw.trim();
  if (s === "") return undefined;
  if (type === "integer" || type === "number") {
    const n = Number(s);
    return Number.isNaN(n) ? undefined : n;
  }
  if (type === "boolean") return s === "true";
  return raw;
}

// applyRows writes edited rows back into a deep-copied schema (structure untouched).
// eslint-disable-next-line @typescript-eslint/no-explicit-any
function applyRows(schema: Record<string, any>, rows: ParamRow[]): Record<string, any> {
  const next = structuredClone(schema ?? {});
  const props = (next.properties ?? {}) as Record<string, Record<string, unknown>>;
  for (const r of rows) {
    if (r.parentKey) {
      // Sub-field of an array param's items.properties
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      const parent = props[r.parentKey] as any;
      const subP = parent?.items?.properties?.[r.name] as Record<string, unknown> | undefined;
      if (!subP) continue;
      subP.description = r.description;
      if (r.scalar) {
        const dv = coerceDefault(r.type, r.defaultStr);
        if (dv === undefined) delete subP.default;
        else subP.default = dv;
      }
    } else {
      const p = props[r.name];
      if (!p) continue;
      p.description = r.description;
      if (r.scalar) {
        const dv = coerceDefault(r.type, r.defaultStr);
        if (dv === undefined) delete p.default;
        else p.default = dv;
      }
    }
  }
  return next;
}

// ToolEditor is the full edit form for one tool, rendered inside the drawer.
function ToolEditor({
  tool,
  agents,
  captureOn,
  onSaved,
  onClose,
}: {
  tool: Tool;
  agents: Agent[];
  captureOn: boolean;
  onSaved: () => void;
  onClose: () => void;
}) {
  // traffic tools can't be bound/enabled until the global 流量捕获 switch is on.
  const trafficGated = TRAFFIC_TOOL_KEYS.has(tool.key) && !captureOn;
  const [description, setDescription] = React.useState(tool.description);
  const [bound, setBound] = React.useState<string[]>(tool.agents);
  const [enabled, setEnabled] = React.useState(tool.enabled);
  const [rows, setRows] = React.useState<ParamRow[]>(() => toRows(tool.schema));
  const [saving, setSaving] = React.useState(false);

  const setRow = (i: number, patch: Partial<ParamRow>) =>
    setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const toggleAgent = (k: string) =>
    setBound((b) => (b.includes(k) ? b.filter((x) => x !== k) : [...b, k]));

  async function save() {
    setSaving(true);
    try {
      await api.saveTool(tool.key, {
        description,
        schema: applyRows(tool.schema, rows),
        agents: bound,
        enabled,
      });
      toast.success(`已保存工具「${tool.key}」`);
      onSaved();
      onClose();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }
  async function reset() {
    try {
      await api.resetTool(tool.key);
      toast.success(`已恢复「${tool.key}」为代码默认`);
      onSaved();
      onClose();
    } catch (e) {
      toast.error("恢复失败：" + (e as Error).message);
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4">
        {trafficGated && (
          <div className="border-amber-500/40 bg-amber-500/10 text-muted-foreground rounded-md border px-3 py-2 text-xs">
            该工具依赖<b>流量捕获</b>。请先在「系统配置」开启流量捕获，才能绑定给 Agent 并启用。
          </div>
        )}
        {/* binding + switch */}
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
          <div className="grid gap-1.5">
            <Label className="text-muted-foreground text-xs">绑定 Agent（决定该工具给哪些 Agent）</Label>
            <div className="flex flex-wrap gap-3">
              {agents.map((ag) => (
                <label key={ag.key} className="flex items-center gap-2 text-sm">
                  <Checkbox
                    checked={bound.includes(ag.key)}
                    disabled={trafficGated}
                    onCheckedChange={() => toggleAgent(ag.key)}
                  />
                  {ag.name}
                  <span className="text-muted-foreground font-mono text-xs">{ag.key}</span>
                </label>
              ))}
              {agents.length === 0 && <span className="text-muted-foreground text-xs">（无 Agent）</span>}
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Switch checked={enabled} onCheckedChange={setEnabled} id={`en-${tool.key}`} />
            <Label htmlFor={`en-${tool.key}`} className="text-sm">
              启用
            </Label>
          </div>
        </div>

        {/* description */}
        <div className="grid gap-1.5">
          <Label className="text-muted-foreground text-xs">工具描述（发送给模型）</Label>
          <Textarea
            className="font-mono text-xs"
            rows={6}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>

        {/* params */}
        <div className="grid gap-2">
          <Label className="text-muted-foreground text-xs">
            参数（名称 / 类型 / 必填只读；描述与默认值可改）
          </Label>
          {rows.length === 0 && <span className="text-muted-foreground text-xs">（无参数）</span>}
          {rows.map((r, i) => (
            <div
              key={(r.parentKey ?? "") + "." + r.name}
              className={r.parentKey
                ? "border-l-2 border-muted ml-3 pl-3 grid gap-2 py-2"
                : "grid gap-2 rounded-md border p-3"
              }
            >
              <div className="flex flex-wrap items-center gap-2">
                {r.parentKey && <span className="text-muted-foreground font-mono text-[10px]">↳</span>}
                <span className="font-mono text-sm">{r.name}</span>
                <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
                  {r.type || "?"}
                </Badge>
                {r.required && (
                  <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                    必填
                  </Badge>
                )}
                {r.parentKey && (
                  <span className="text-muted-foreground text-[10px]">items 子字段</span>
                )}
              </div>
              <div className="grid gap-2">
                <div className="grid gap-1">
                  <Label className="text-muted-foreground text-[11px]">描述</Label>
                  <Input
                    className="text-xs"
                    value={r.description}
                    onChange={(e) => setRow(i, { description: e.target.value })}
                  />
                </div>
                <div className="grid gap-1">
                  <Label className="text-muted-foreground text-[11px]">默认值</Label>
                  <Input
                    className="text-xs"
                    placeholder={r.scalar ? "（空=无默认）" : "仅标量支持"}
                    disabled={!r.scalar}
                    value={r.defaultStr}
                    onChange={(e) => setRow(i, { defaultStr: e.target.value })}
                  />
                </div>
              </div>
            </div>
          ))}
        </div>
      </div>

      <Separator className="mt-4" />
      <div className="flex flex-wrap gap-2 p-4">
        <Button size="sm" onClick={save} disabled={saving}>
          <SaveIcon /> 保存
        </Button>
        <Button size="sm" variant="outline" onClick={reset}>
          <RotateCcwIcon /> 恢复默认
        </Button>
      </div>
    </div>
  );
}

// ToolGridCard is one clickable tile in the catalog grid.
function ToolGridCard({ tool, onClick }: { tool: Tool; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="hover:border-primary/50 hover:bg-muted/40 focus-visible:ring-ring flex flex-col gap-2 rounded-lg border p-4 text-left transition-colors focus-visible:ring-2 focus-visible:outline-none"
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-mono text-sm font-medium">{tool.key}</span>
        {tool.system ? (
          <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
            系统
          </Badge>
        ) : (
          <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
            自定义·{tool.kind}
          </Badge>
        )}
        {tool.deferred && (
          <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
            deferred
          </Badge>
        )}
        {!tool.enabled && (
          <Badge variant="outline" className="text-destructive px-1.5 py-0 text-[10px]">
            已停用
          </Badge>
        )}
        <Badge
          variant="secondary"
          className="ml-auto px-1.5 py-0 text-[10px] tabular-nums"
          title={`累计调用 ${tool.calls ?? 0} 次`}
        >
          调用 {tool.calls ?? 0}
        </Badge>
      </div>
      <p className="text-muted-foreground line-clamp-1 h-4 text-xs">
        {tool.description || "（无描述）"}
      </p>
      <div className="mt-auto flex flex-wrap gap-1 pt-1">
        {tool.agents.length === 0 && (
          <span className="text-muted-foreground text-[10px]">（未绑定 Agent）</span>
        )}
        {tool.agents.map((a) => (
          <Badge key={a} variant="outline" className="px-1.5 py-0 text-[10px]">
            {a}
          </Badge>
        ))}
      </div>
    </button>
  );
}

export default function ToolsPage() {
  const [tools, setTools] = React.useState<Tool[]>([]);
  const [agents, setAgents] = React.useState<Agent[]>([]);
  const [captureOn, setCaptureOn] = React.useState(false);
  const [selectedKey, setSelectedKey] = React.useState<string | null>(null);
  const [customEdit, setCustomEdit] = React.useState<Tool | "new" | null>(null);

  // Agent 工具注册表 / 动态 PATH / YAML 工具。
  const [registryEnabled, setRegistryEnabled] = React.useState<boolean | null>(null);
  const [yamlEnabled, setYamlEnabled] = React.useState<boolean | null>(null);
  const [registry, setRegistry] = React.useState<AgentTool[]>([]);
  const [paths, setPaths] = React.useState<AgentToolPath[]>([]);
  const [registryOverrides, setRegistryOverrides] = React.useState<Record<string, boolean>>({});
  const [registryLoading, setRegistryLoading] = React.useState(false);
  const [registryError, setRegistryError] = React.useState("");
  const [yamlList, setYamlList] = React.useState<YamlTool[]>([]);
  const [yamlMode, setYamlMode] = React.useState("");
  const [yamlDir, setYamlDir] = React.useState("");
  const [yamlLoading, setYamlLoading] = React.useState(false);
  const [yamlError, setYamlError] = React.useState("");
  const [deletingKey, setDeletingKey] = React.useState("");
  const [pendingDelete, setPendingDelete] = React.useState<{
    kind: "tool" | "path";
    id: number;
    label: string;
  } | null>(null);

  const reload = React.useCallback(() => {
    api.tools().then(setTools).catch(() => setTools([]));
  }, []);

  const loadRegistry = React.useCallback(() => {
    setRegistryLoading(true);
    api
      .toolRegistry()
      .then((r) => {
        setRegistry(r.tools);
        setPaths(r.paths);
        setRegistryOverrides(r.env_overrides ?? {});
        setRegistryError("");
      })
      .catch((e) => setRegistryError((e as Error).message))
      .finally(() => setRegistryLoading(false));
  }, []);

  const loadYaml = React.useCallback(() => {
    setYamlLoading(true);
    api
      .yamlTools()
      .then((r) => {
        setYamlList(r.items);
        setYamlMode(r.mode ?? "");
        setYamlDir(r.dir ?? "");
        setYamlError("");
      })
      .catch((e) => setYamlError((e as Error).message))
      .finally(() => setYamlLoading(false));
  }, []);

  React.useEffect(() => {
    reload();
    api.agents().then(setAgents).catch(() => {});
    let cancelled = false;
    api
      .settings()
      .then((s) => {
        if (cancelled) return;
        setCaptureOn(!!s.traffic_capture);
        setRegistryEnabled(s.agent_tool_registry_enabled === true);
        setYamlEnabled(s.yaml_tools_enabled === "on" || s.yaml_tools_enabled === "reviewed");
      })
      .catch(() => {
        // 读取设置失败时仍尝试请求接口，由各区块自行提示错误。
        if (cancelled) return;
        setRegistryEnabled(true);
        setYamlEnabled(true);
      });
    return () => {
      cancelled = true;
    };
  }, [reload]);

  React.useEffect(() => {
    if (registryEnabled) loadRegistry();
    else if (registryEnabled === false) {
      setRegistry([]);
      setPaths([]);
      setRegistryError("");
    }
  }, [registryEnabled, loadRegistry]);

  React.useEffect(() => {
    if (yamlEnabled) loadYaml();
    else if (yamlEnabled === false) {
      setYamlList([]);
      setYamlError("");
    }
  }, [yamlEnabled, loadYaml]);

  const confirmDeleteRegistry = async () => {
    const target = pendingDelete;
    if (!target) return;
    setDeletingKey(`${target.kind}:${target.id}`);
    try {
      await api.deleteToolRegistry(target.id, target.kind);
      toast.success(`已删除${target.kind === "tool" ? "注册工具" : "PATH 条目"}：${target.label}`);
      setPendingDelete(null);
      loadRegistry();
    } catch (e) {
      toast.error(`删除失败：${(e as Error).message}`);
      setPendingDelete(null);
    } finally {
      setDeletingKey("");
    }
  };

  const [query, setQuery] = React.useState("");

  const selected = tools.find((t) => t.key === selectedKey) ?? null;
  const matchTool = React.useCallback((t: Tool) => {
    const q = query.trim().toLowerCase();
    if (!q) return true;
    return (
      t.key.toLowerCase().includes(q) ||
      t.description.toLowerCase().includes(q) ||
      t.agents.some((a) => a.toLowerCase().includes(q))
    );
  }, [query]);
  const systemTools = tools.filter((t) => t.system && matchTool(t));
  const customTools = tools.filter((t) => !t.system && matchTool(t));
  const allSystemCount = tools.filter((t) => t.system).length;
  const allCustomCount = tools.filter((t) => !t.system).length;
  // clicking a built-in tool opens the binding drawer; a custom tool opens its full editor.
  const openTool = (t: Tool) => (t.system ? setSelectedKey(t.key) : setCustomEdit(t));

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">工具</h1>
          <p className="text-muted-foreground text-sm">系统工具的描述/绑定，以及自定义工具(command/script/http)</p>
        </div>
        <div className="relative w-64">
          <SearchIcon className="text-muted-foreground absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2" />
          <Input
            className="h-8 pl-8 text-sm"
            placeholder="搜索工具名、描述、Agent…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
      </div>

      <Tabs
        defaultValue="system"
        onValueChange={(v) => {
          // 切到注册表 tab 时刷新列表，看到 Agent 运行期间新增的注册项。
          if (v !== "registry") return;
          if (registryEnabled) loadRegistry();
          if (yamlEnabled) loadYaml();
        }}
      >
        <TabsList>
          <TabsTrigger value="system">系统工具</TabsTrigger>
          <TabsTrigger value="custom">自定义工具</TabsTrigger>
          <TabsTrigger value="registry">Agent 工具注册表</TabsTrigger>
        </TabsList>

        <TabsContent value="system">
          <Card>
            <CardHeader>
              <CardTitle>系统工具</CardTitle>
              <CardDescription>
                {query.trim()
                  ? `${systemTools.length} / ${allSystemCount} 个匹配，点击卡片编辑描述、参数默认值与 Agent 绑定`
                  : `共 ${allSystemCount} 个，点击卡片编辑描述、参数默认值与 Agent 绑定`}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {systemTools.length === 0 ? (
                <p className="text-muted-foreground py-6 text-center text-sm">
                  {query.trim() ? "没有匹配的系统工具" : "（暂无系统工具，等待后端 seed）"}
                </p>
              ) : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {systemTools.map((t) => (
                    <ToolGridCard key={t.key} tool={t} onClick={() => openTool(t)} />
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="custom">
          <Card>
            <CardHeader>
              <div className="flex items-start justify-between gap-3">
                <div>
                  <CardTitle>自定义工具</CardTitle>
                  <CardDescription>
                    {query.trim()
                      ? `shell/command/script/http，${customTools.length} / ${allCustomCount} 个匹配，点击卡片编辑`
                      : `shell(bash 声明) / command(命令) / script(Python) / http(API)，共 ${allCustomCount} 个，点击卡片编辑`}
                  </CardDescription>
                </div>
                <Button size="sm" onClick={() => setCustomEdit("new")}>
                  <PlusIcon /> 新建自定义工具
                </Button>
              </div>
            </CardHeader>
            <CardContent>
              {customTools.length === 0 ? (
                <p className="text-muted-foreground py-6 text-center text-sm">
                  {query.trim() ? "没有匹配的自定义工具" : "（暂无自定义工具，点击右上角「新建自定义工具」）"}
                </p>
              ) : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {customTools.map((t) => (
                    <ToolGridCard key={t.key} tool={t} onClick={() => openTool(t)} />
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="registry">
          <div className="flex flex-col gap-4">
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="space-y-1">
                    <CardTitle>YAML 工具</CardTitle>
                    <CardDescription>
                      {yamlEnabled
                        ? `本地 YAML 定义的工具${yamlMode ? ` · 当前模式：${yamlMode}` : ""}${yamlDir ? ` · 定义目录：${yamlDir}` : ""}；自检结果来自加载时的校验。`
                        : yamlEnabled === null
                          ? "正在读取 YAML 本地工具开关…"
                          : "YAML 本地工具当前未开启（默认 off）。"}
                    </CardDescription>
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={loadYaml}
                    disabled={!yamlEnabled || yamlLoading}
                  >
                    <RefreshCwIcon className={yamlLoading ? "animate-spin" : ""} /> 刷新
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {yamlEnabled === false ? (
                  <div className="text-muted-foreground rounded-md border border-dashed p-4 text-sm">
                    YAML 本地工具当前未开启。请前往 <SettingsLink /> 将「YAML 本地工具模式」设为{" "}
                    <code>on</code> 或 <code>reviewed</code> 后刷新本页。
                  </div>
                ) : yamlEnabled === null || (yamlLoading && yamlList.length === 0) ? (
                  <p className="text-muted-foreground text-sm">加载中…</p>
                ) : yamlError ? (
                  <div className="border-destructive/40 bg-destructive/5 rounded-md border p-3 text-xs">
                    <p className="text-destructive">读取 YAML 工具失败：{yamlError}</p>
                    <Button size="sm" variant="outline" className="mt-2" onClick={loadYaml}>
                      重试
                    </Button>
                  </div>
                ) : yamlList.length === 0 ? (
                  <p className="text-muted-foreground text-sm">
                    当前没有可用的 YAML 工具。请检查定义目录{yamlDir ? `（${yamlDir}）` : ""}
                    下的定义文件，或在 <SettingsLink /> 确认「YAML 本地工具模式」已开启。
                  </p>
                ) : (
                  <div className="grid gap-2">
                    {yamlList.map((t) => (
                      <div key={t.name} className="grid gap-1.5 rounded-md border p-3">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono text-sm font-medium">{t.name}</span>
                          <Badge variant={t.enabled ? "default" : "secondary"}>
                            {t.enabled ? "已启用" : "已停用"}
                          </Badge>
                          {t.error && <Badge variant="destructive">加载异常</Badge>}
                        </div>
                        <p className="text-muted-foreground text-xs leading-relaxed">
                          {t.description || "（无描述）"}
                        </p>
                        {t.checks && t.checks.length > 0 && (
                          <div className="flex flex-wrap gap-x-3 gap-y-1">
                            {t.checks.map((c, i) => (
                              <span
                                key={`${c.name}:${i}`}
                                className={
                                  c.ok
                                    ? "text-muted-foreground inline-flex items-center gap-1 text-[11px]"
                                    : "text-destructive inline-flex items-center gap-1 text-[11px]"
                                }
                                title={c.detail}
                              >
                                {c.ok ? <CheckIcon className="size-3" /> : <XCircleIcon className="size-3" />}
                                {c.name}
                                {c.detail ? `：${c.detail}` : ""}
                              </span>
                            ))}
                          </div>
                        )}
                        {t.error && <p className="text-destructive text-xs">错误：{t.error}</p>}
                      </div>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="space-y-1">
                    <CardTitle>Agent 工具注册表</CardTitle>
                    <CardDescription>
                      会话 / 项目 / 全局作用域下登记的工具与动态 PATH；环境变量值仅以 <code>***</code>{" "}
                      脱敏回显。删除后 Agent 将不再看到对应工具或 PATH。
                    </CardDescription>
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={loadRegistry}
                    disabled={!registryEnabled || registryLoading}
                  >
                    <RefreshCwIcon className={registryLoading ? "animate-spin" : ""} /> 刷新
                  </Button>
                </div>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                {registryEnabled === false ? (
                  <div className="text-muted-foreground rounded-md border border-dashed p-4 text-sm">
                    Agent 工具注册表当前未开启（默认关闭）。请前往 <SettingsLink /> 开启「Agent 工具注册表与动态
                    PATH」后刷新本页。
                  </div>
                ) : registryEnabled === null ||
                  (registryLoading && registry.length === 0 && paths.length === 0) ? (
                  <p className="text-muted-foreground text-sm">加载中…</p>
                ) : registryError ? (
                  <div className="border-destructive/40 bg-destructive/5 rounded-md border p-3 text-xs">
                    <p className="text-destructive">读取 Agent 工具注册表失败：{registryError}</p>
                    <Button size="sm" variant="outline" className="mt-2" onClick={loadRegistry}>
                      重试
                    </Button>
                  </div>
                ) : (
                  <>
                    {(() => {
                      const pinned = Object.entries(registryOverrides)
                        .filter(([, on]) => on)
                        .map(([k]) => ENV_OVERRIDE_LABELS[k] ?? k);
                      return pinned.length > 0 ? (
                        <p className="text-muted-foreground text-xs">
                          以下相关设置由环境变量覆盖并锁定：{pinned.join("、")}
                        </p>
                      ) : null;
                    })()}

                    <div className="border-amber-500/40 bg-amber-500/10 text-muted-foreground rounded-md border px-3 py-2 text-xs">
                      安全提示：注册工具的命令、参数与动态 PATH 会注入 Agent 的运行环境，请定期核对并删除不再需要的条目；环境变量值由后端脱敏，页面不会显示明文。
                    </div>

                    <div className="grid gap-2">
                      <div className="flex items-center justify-between">
                        <h3 className="text-sm font-medium">已注册工具（{registry.length}）</h3>
                        <span className="text-muted-foreground text-xs">
                          命令与参数随注册信息由 Agent 或管理员写入；环境变量不回传明文
                        </span>
                      </div>
                      {registry.length === 0 ? (
                        <p className="text-muted-foreground text-sm">
                          注册表中暂无工具。若刚开启开关仍为空，请确认 Agent 运行期间是否调用过工具注册/执行类工具，或到{" "}
                          <SettingsLink /> 检查总开关。
                        </p>
                      ) : (
                        registry.map((t) => (
                          <div key={t.id} className="grid gap-2 rounded-md border p-3">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono text-sm font-medium">{t.name}</span>
                              <Badge variant="outline">{scopeLabel(t.scope)}</Badge>
                              <Badge variant={registryStatusVariant(t.status)}>
                                {registryStatusLabel(t.status)}
                              </Badge>
                              {t.enabled === false && <Badge variant="secondary">已停用</Badge>}
                              {t.source && (
                                <span className="text-muted-foreground text-xs">来源：{t.source}</span>
                              )}
                              {t.version && (
                                <span className="text-muted-foreground text-xs">版本：{t.version}</span>
                              )}
                              <Button
                                size="sm"
                                variant="outline"
                                className="text-destructive ml-auto"
                                disabled={deletingKey === `tool:${t.id}`}
                                onClick={() => setPendingDelete({ kind: "tool", id: t.id, label: t.name })}
                              >
                                <Trash2Icon /> 删除
                              </Button>
                            </div>
                            <div className="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px]">
                              <span className="break-all">
                                命令：{[t.command, ...(t.args ?? [])].filter(Boolean).join(" ") || "—"}
                              </span>
                              {t.project_id && <span>任务：{t.project_id}</span>}
                              {t.conversation_id && <span>会话：{t.conversation_id}</span>}
                              {Number(t.shared_asset_id) > 0 && (
                                <span>
                                  共享资产：#{t.shared_asset_id}
                                  {Number(t.shared_version) > 0 ? ` · 版本 ${t.shared_version}` : ""}
                                </span>
                              )}
                            </div>
                            {t.env && Object.keys(t.env).length > 0 ? (
                              <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-[11px]">
                                <span>环境变量（已脱敏）：</span>
                                {Object.entries(t.env).map(([k, v]) => (
                                  <span key={k} className="bg-muted rounded px-1.5 py-0.5">
                                    {k}={v}
                                  </span>
                                ))}
                              </div>
                            ) : t.env_keys && t.env_keys.length > 0 ? (
                              <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-[11px]">
                                <span>环境变量（已脱敏）：</span>
                                {t.env_keys.map((k) => (
                                  <span key={k} className="bg-muted rounded px-1.5 py-0.5">
                                    {k}=***
                                  </span>
                                ))}
                              </div>
                            ) : null}
                            {t.health_check && t.health_check.length > 0 && (
                              <div className="text-muted-foreground font-mono text-[11px]">
                                健康检查：{t.health_check.join(" / ")}
                              </div>
                            )}
                            {t.last_error && (
                              <p className="text-destructive text-xs">最近错误：{t.last_error}</p>
                            )}
                          </div>
                        ))
                      )}
                    </div>

                    <div className="grid gap-2 border-t pt-4">
                      <div className="flex items-center justify-between">
                        <h3 className="text-sm font-medium">动态 PATH（{paths.length}）</h3>
                        <span className="text-muted-foreground text-xs">
                          仅接受存在的绝对目录；删除后对之后启动的 Agent 生效
                        </span>
                      </div>
                      {paths.length === 0 ? (
                        <p className="text-muted-foreground text-sm">
                          暂无动态 PATH 条目。Agent 可通过注册表相关工具添加目录，也可在「系统配置 →
                          工具与扩展」中设置额外 PATH 目录。
                        </p>
                      ) : (
                        paths.map((p) => (
                          <div key={p.id} className="flex flex-wrap items-center gap-2 rounded-md border p-2">
                            <Badge variant="outline">{scopeLabel(p.scope)}</Badge>
                            <span className="min-w-0 flex-1 break-all font-mono text-xs">{p.path}</span>
                            {p.project_id && (
                              <span className="text-muted-foreground text-xs">任务：{p.project_id}</span>
                            )}
                            {p.conversation_id && (
                              <span className="text-muted-foreground text-xs">会话：{p.conversation_id}</span>
                            )}
                            <Button
                              size="sm"
                              variant="outline"
                              className="text-destructive"
                              disabled={deletingKey === `path:${p.id}`}
                              onClick={() => setPendingDelete({ kind: "path", id: p.id, label: p.path })}
                            >
                              <Trash2Icon /> 删除
                            </Button>
                          </div>
                        ))
                      )}
                    </div>
                  </>
                )}
              </CardContent>
            </Card>
          </div>
        </TabsContent>
      </Tabs>

      <Sheet open={!!selected} onOpenChange={(o) => !o && setSelectedKey(null)}>
        <SheetContent
          side="right"
          className="gap-0 p-0 data-[side=right]:w-[30vw] data-[side=right]:sm:max-w-[30vw]"
        >
          {selected && (
            <>
              <SheetHeader className="px-4">
                <SheetTitle className="font-mono">{selected.key}</SheetTitle>
                <SheetDescription>编辑描述、参数默认值与 Agent 绑定</SheetDescription>
              </SheetHeader>
              <ToolEditor
                key={selected.key}
                tool={selected}
                agents={agents}
                captureOn={captureOn}
                onSaved={reload}
                onClose={() => setSelectedKey(null)}
              />
            </>
          )}
        </SheetContent>
      </Sheet>

      <CustomToolDialog
        edit={customEdit}
        agents={agents}
        onClose={() => setCustomEdit(null)}
        onSaved={() => {
          setCustomEdit(null);
          reload();
        }}
      />

      <AlertDialog
        open={pendingDelete !== null}
        onOpenChange={(o) => {
          if (!o && !deletingKey) setPendingDelete(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              删除{pendingDelete?.kind === "path" ? "动态 PATH 条目" : "注册工具"}？
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingDelete?.kind === "path" ? (
                <>
                  将移除 PATH 条目 <span className="font-mono">{pendingDelete?.label}</span>
                  。已启动的 Agent 不受影响，之后启动的 Agent 将不再注入该目录。此操作不可撤销。
                </>
              ) : (
                <>
                  将删除注册工具 <span className="font-mono">{pendingDelete?.label}</span>
                  （ID #{pendingDelete?.id}）。删除后 Agent 将无法再通过注册表发现或运行它；共享资产不会被删除。此操作不可撤销。
                </>
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!deletingKey}>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!!deletingKey}
              onClick={(e) => {
                e.preventDefault();
                void confirmDeleteRegistry();
              }}
            >
              {deletingKey ? "删除中…" : "确认删除"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

// ---- 自定义工具编辑器 ----

type ExecState = {
  command: string;
  code: string;
  method: string;
  url: string;
  headers: string;
  body: string;
  timeout_ms: string;
  proxy: string;
  use_recording_proxy: boolean;
};

function CustomToolDialog({
  edit,
  agents,
  onClose,
  onSaved,
}: {
  edit: Tool | "new" | null;
  agents: Agent[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = edit === "new";
  const tool = edit && edit !== "new" ? edit : null;
  const [key, setKey] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [kind, setKind] = React.useState<"shell" | "command" | "script" | "http">("shell");
  const [ex, setEx] = React.useState<ExecState>({
    command: "", code: "", method: "GET", url: "", headers: "", body: "", timeout_ms: "", proxy: "", use_recording_proxy: false,
  });
  const [schemaText, setSchemaText] = React.useState("");
  const [bound, setBound] = React.useState<string[]>([]);
  const [deferred, setDeferred] = React.useState(false);
  const [enabled, setEnabled] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [paramsText, setParamsText] = React.useState("");
  const [testing, setTesting] = React.useState(false);
  const [testResult, setTestResult] = React.useState<{ output: string; is_error: boolean } | null>(null);

  // (re)load form state when opening.
  React.useEffect(() => {
    if (!edit) return;
    setParamsText(""); setTestResult(null);
    if (edit === "new") {
      setKey(""); setDescription(""); setKind("shell");
      setEx({ command: "", code: "", method: "GET", url: "", headers: "", body: "", timeout_ms: "", proxy: "", use_recording_proxy: false });
      setSchemaText(""); setBound([]); setDeferred(false); setEnabled(true);
      return;
    }
    const t = edit;
    const e = (t.exec ?? {}) as Record<string, unknown>;
    setKey(t.key);
    setDescription(t.description);
    setKind((t.kind as "shell" | "command" | "script" | "http") ?? "shell");
    setEx({
      command: String(e.command ?? ""),
      code: String(e.code ?? ""),
      method: String(e.method ?? "GET"),
      url: String(e.url ?? ""),
      headers: e.headers ? JSON.stringify(e.headers, null, 2) : "",
      body: String(e.body ?? ""),
      timeout_ms: e.timeout_ms ? String(e.timeout_ms) : "",
      proxy: String(e.proxy ?? ""),
      use_recording_proxy: !!e.use_recording_proxy,
    });
    setSchemaText(t.schema && Object.keys(t.schema).length ? JSON.stringify(t.schema, null, 2) : "");
    setBound(t.agents ?? []);
    setDeferred(!!t.deferred);
    setEnabled(t.enabled);
  }, [edit]);

  const toggleAgent = (k: string) => setBound((b) => (b.includes(k) ? b.filter((x) => x !== k) : [...b, k]));

  function buildExec(): Record<string, unknown> {
    if (kind === "shell") return {};
    const t = ex.timeout_ms ? Number(ex.timeout_ms) : undefined;
    if (kind === "command") return { command: ex.command, timeout_ms: t };
    if (kind === "script") return { code: ex.code, timeout_ms: t };
    let headers: Record<string, string> = {};
    if (ex.headers.trim()) {
      try { headers = JSON.parse(ex.headers); } catch { /* validated on save */ }
    }
    return { method: ex.method, url: ex.url, headers, body: ex.body, timeout_ms: t, proxy: ex.proxy, use_recording_proxy: ex.use_recording_proxy };
  }

  async function save() {
    if (isNew && !/^[a-z][a-z0-9_]*$/.test(key.trim())) {
      toast.error("key 需小写字母开头，仅含小写字母/数字/下划线");
      return;
    }
    let schema: Record<string, unknown> = {};
    if (schemaText.trim()) {
      try { schema = JSON.parse(schemaText); } catch { toast.error("参数 JSON Schema 格式错误"); return; }
    }
    if (kind === "http" && ex.headers.trim()) {
      try { JSON.parse(ex.headers); } catch { toast.error("headers JSON 格式错误"); return; }
    }
    if (kind === "http") {
      const props = (schema as { properties?: Record<string, unknown> }).properties;
      if (!props || Object.keys(props).length === 0) {
        toast.error("http 工具必须提供参数 JSON Schema（含 properties，不能留空）");
        return;
      }
    }
    setSaving(true);
    const payload = { description, schema: kind === "shell" ? {} : schema, agents: bound, enabled, kind, exec: buildExec(), deferred: kind === "shell" ? false : deferred };
    try {
      if (isNew) await api.createCustomTool({ key: key.trim(), ...payload });
      else await api.updateCustomTool(tool!.key, payload);
      toast.success(isNew ? "已创建自定义工具" : "已保存");
      onSaved();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }
  async function del() {
    if (!tool) return;
    try {
      await api.deleteCustomTool(tool.key);
      toast.success("已删除");
      onSaved();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  }
  // runTest dry-runs the CURRENT form (unsaved) with the sample params, so a
  // template/script/request can be debugged before saving.
  async function runTest() {
    let params: Record<string, unknown> = {};
    if (paramsText.trim()) {
      try { params = JSON.parse(paramsText); } catch { toast.error("测试参数 JSON 格式错误"); return; }
    }
    if (kind === "http" && ex.headers.trim()) {
      try { JSON.parse(ex.headers); } catch { toast.error("headers JSON 格式错误"); return; }
    }
    setTesting(true);
    setTestResult(null);
    try {
      const r = await api.testCustomTool({ kind, exec: buildExec(), params });
      setTestResult(r);
    } catch (e) {
      setTestResult({ output: (e as Error).message, is_error: true });
    } finally {
      setTesting(false);
    }
  }

  return (
    <Sheet open={!!edit} onOpenChange={(o) => !o && onClose()}>
      <SheetContent
        side="right"
        className="flex flex-col gap-0 p-0 data-[side=right]:w-[45vw] data-[side=right]:sm:max-w-[45vw] data-[side=right]:min-w-[480px]"
      >
        <SheetHeader className="px-4">
          <SheetTitle>{isNew ? "新建自定义工具" : `编辑 ${tool?.key}`}</SheetTitle>
          <SheetDescription>shell=bash 环境声明(只需名称+描述，告知模型可用 bash 调用)；command/script/http 需写执行规格。</SheetDescription>
        </SheetHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
          <div className="grid gap-1.5">
            <Label className="text-xs">Key</Label>
            <Input className="font-mono" placeholder="如 nmap_scan" value={key} disabled={!isNew}
              onChange={(e) => setKey(e.target.value)} />
          </div>
          <div className="grid gap-1.5">
            <Label className="text-xs">描述(发给模型)</Label>
            <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>

          <div className="grid gap-1.5">
            <Label className="text-xs">类型</Label>
            <Select value={kind} onValueChange={(v) => setKind(v as "shell" | "command" | "script" | "http")}>
              <SelectTrigger className="w-56"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="shell">shell（bash 环境声明）</SelectItem>
                <SelectItem value="command">command（shell 命令模板）</SelectItem>
                <SelectItem value="script">script（Python 脚本）</SelectItem>
                <SelectItem value="http">http（API 请求）</SelectItem>
              </SelectContent>
            </Select>
            {kind === "shell" && (
              <p className="text-muted-foreground text-xs">适合 nmap、sqlmap、ffuf 等出名工具——模型已知用法，只需声明"可在 bash 中调用"即可。名称+描述会追加到 Bash 工具描述里。</p>
            )}
          </div>

          {kind === "command" && (
            <div className="grid gap-1.5">
              <Label className="text-xs">命令模板（占位符 {"{param}"}，如 nmap -p {"{ports}"} {"{target}"}）</Label>
              <Textarea className="font-mono text-xs" rows={2} value={ex.command}
                onChange={(e) => setEx({ ...ex, command: e.target.value })} />
            </div>
          )}
          {kind === "script" && (
            <div className="grid gap-1.5">
              <Label className="text-xs">Python 正文（参数走 stdin JSON / os.environ["TOOL_X"]）</Label>
              <Textarea className="font-mono text-xs" rows={10} value={ex.code}
                placeholder={'import json,sys\nargs=json.load(sys.stdin)\nprint(...)'}
                onChange={(e) => setEx({ ...ex, code: e.target.value })} />
            </div>
          )}
          {kind === "http" && (
            <div className="grid gap-2">
              <div className="flex gap-2">
                <div className="grid gap-1.5">
                  <Label className="text-xs">Method</Label>
                  <Input className="w-24" value={ex.method} onChange={(e) => setEx({ ...ex, method: e.target.value })} />
                </div>
                <div className="grid flex-1 gap-1.5">
                  <Label className="text-xs">URL（可含 {"{param}"}）</Label>
                  <Input className="font-mono text-xs" value={ex.url} onChange={(e) => setEx({ ...ex, url: e.target.value })} />
                </div>
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">Headers（JSON，可含 {"{param}"}）</Label>
                <Textarea className="font-mono text-xs" rows={2} value={ex.headers}
                  placeholder={'{"Authorization": "Bearer {token}"}'} onChange={(e) => setEx({ ...ex, headers: e.target.value })} />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">Body（可含 {"{param}"}）</Label>
                <Textarea className="font-mono text-xs" rows={2} value={ex.body} onChange={(e) => setEx({ ...ex, body: e.target.value })} />
              </div>
              <div className="flex items-center gap-4">
                <div className="grid gap-1.5">
                  <Label className="text-xs">代理 URL（空=直连）</Label>
                  <Input className="font-mono text-xs w-56" value={ex.proxy} onChange={(e) => setEx({ ...ex, proxy: e.target.value })} />
                </div>
                <label className="mt-4 flex items-center gap-2 text-sm">
                  <Checkbox checked={ex.use_recording_proxy} onCheckedChange={(v) => setEx({ ...ex, use_recording_proxy: !!v })} />
                  走记录代理
                </label>
              </div>
            </div>
          )}

          {kind !== "shell" && (
            <div className="flex items-center gap-3">
              <div className="grid gap-1.5">
                <Label className="text-xs">超时(ms，空=默认)</Label>
                <Input type="number" className="w-32" value={ex.timeout_ms} onChange={(e) => setEx({ ...ex, timeout_ms: e.target.value })} />
              </div>
            </div>
          )}

          {kind !== "shell" && (
            <div className="grid gap-1.5">
              <Label className="text-xs">
                参数 JSON Schema{kind === "http" ? "（http 工具必填，需含 properties）" : "（留空 = 自动给 {args} 薄壳）"}
              </Label>
              <Textarea className="font-mono text-xs" rows={4} value={schemaText}
                placeholder={'{"type":"object","properties":{"target":{"type":"string"}},"required":["target"]}'}
                onChange={(e) => setSchemaText(e.target.value)} />
            </div>
          )}

          <div className="grid gap-1.5">
            <Label className="text-muted-foreground text-xs">绑定 Agent</Label>
            <div className="flex flex-wrap gap-3">
              {agents.map((a) => (
                <label key={a.key} className="flex items-center gap-2 text-sm">
                  <Checkbox checked={bound.includes(a.key)} onCheckedChange={() => toggleAgent(a.key)} />
                  {a.name}<span className="text-muted-foreground font-mono text-xs">{a.key}</span>
                </label>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-6">
            <label className="flex items-center gap-2 text-sm">
              <Switch checked={enabled} onCheckedChange={setEnabled} /> 启用
            </label>
            {kind !== "shell" && (
              <label className="flex items-center gap-2 text-sm">
                <Switch checked={deferred} onCheckedChange={setDeferred} /> deferred（大量不常用工具才开）
              </label>
            )}
          </div>

          {kind !== "shell" && (
            <div className="grid gap-1.5 rounded-md border p-3">
              <Label className="text-xs font-medium">测试运行（用当前表单，不会保存）</Label>
              <Textarea className="font-mono text-xs" rows={2} value={paramsText}
                placeholder={'示例参数 JSON，如 {"target":"example.com"}'}
                onChange={(e) => setParamsText(e.target.value)} />
              <div>
                <Button size="sm" variant="outline" onClick={runTest} disabled={testing}>
                  <PlayIcon /> {testing ? "运行中…" : "测试运行"}
                </Button>
              </div>
              {testResult && (
                <pre
                  className={
                    "max-h-64 overflow-auto whitespace-pre-wrap break-words rounded bg-muted p-2 font-mono text-xs " +
                    (testResult.is_error ? "text-destructive" : "")
                  }
                >
                  {testResult.output || "（无输出）"}
                </pre>
              )}
            </div>
          )}
        </div>

        <Separator />
        <div className="flex items-center gap-2 p-4">
          <Button size="sm" onClick={save} disabled={saving}>
            <SaveIcon /> {isNew ? "创建" : "保存"}
          </Button>
          {!isNew && (
            <Button size="sm" variant="outline" className="text-destructive" onClick={del}>
              <Trash2Icon /> 删除
            </Button>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}
