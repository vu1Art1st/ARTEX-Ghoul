"use client";

import * as React from "react";
import { toast } from "sonner";
import {
  ListChecksIcon,
  LoaderCircleIcon,
  PlusIcon,
  RefreshCwIcon,
  ServerIcon,
  Trash2Icon,
} from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Checkbox } from "@/components/ui/checkbox";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { Agent, MCPServer, MCPTool, McpInventoryTool, Settings } from "@/lib/types";

type Transport = "stdio" | "http" | "sse";
type FormState = {
  name: string;
  transport: Transport;
  command: string;
  args: string;
  url: string;
  env: string;
  insecure: boolean;
  toolAllowlist: string;
};
const emptyForm: FormState = {
  name: "",
  transport: "stdio",
  command: "",
  args: "",
  url: "",
  env: "",
  insecure: false,
  toolAllowlist: "",
};

// per-tool 设置以 server_name + tool_name 为键；用不可见分隔符避免名称中带分隔符时冲突。
const toolSettingKey = (serverName: string, toolName: string) => `${serverName}\u0000${toolName}`;

function mcpStatusMeta(status?: string): {
  label: string;
  variant: "default" | "secondary" | "destructive" | "outline";
} {
  switch ((status ?? "").toLowerCase()) {
    case "connected":
    case "ok":
    case "ready":
    case "healthy":
      return { label: "已连接", variant: "default" };
    case "error":
    case "failed":
    case "unreachable":
      return { label: "连接失败", variant: "destructive" };
    case "untested":
    case "unknown":
    case "":
      return { label: "未测试", variant: "secondary" };
    default:
      return { label: status ?? "未知", variant: "outline" };
  }
}

const inventorySourceLabels: Record<string, string> = {
  builtin: "内置",
  host: "宿主/平台",
  mcp: "MCP",
};

function inventorySource(t: McpInventoryTool): string {
  const raw = t.source || (t.server ? "mcp" : "未知");
  const label = inventorySourceLabels[raw] ?? raw;
  if (t.server && !label.includes(t.server)) return `${label} · ${t.server}`;
  return label;
}

export default function MCPPage() {
  const [servers, setServers] = React.useState<MCPServer[]>([]);
  const [agents, setAgents] = React.useState<Agent[]>([]);
  const [visibility, setVisibility] = React.useState<Record<number, string[]>>({});

  const [open, setOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<MCPServer | null>(null); // null = add mode
  const [tab, setTab] = React.useState<"config" | "tools">("config");
  const [form, setForm] = React.useState<FormState>(emptyForm);
  const [saving, setSaving] = React.useState(false);
  const [tools, setTools] = React.useState<MCPTool[]>([]);
  const [toolsLoading, setToolsLoading] = React.useState(false);
  const [refreshing, setRefreshing] = React.useState(false);
  const [testingId, setTestingId] = React.useState<number | null>(null);

  // per-tool 启停设置（未设置=启用）。
  const [toolSettings, setToolSettings] = React.useState<Record<string, boolean>>({});
  const [savingToolKey, setSavingToolKey] = React.useState("");

  // 并发限制 / structuredContent 运行设置。
  const [maxPerServer, setMaxPerServer] = React.useState("0");
  const [maxTotal, setMaxTotal] = React.useState("0");
  const [structuredContent, setStructuredContent] = React.useState(false);
  const [overrides, setOverrides] = React.useState<Record<string, boolean>>({});
  const [savingRuntime, setSavingRuntime] = React.useState(false);

  // 只读工具清单。
  const [inventory, setInventory] = React.useState<McpInventoryTool[]>([]);
  const [inventoryLoading, setInventoryLoading] = React.useState(false);

  const load = React.useCallback(() => {
    api.agents().then(setAgents).catch(() => {});
    api
      .mcpServers()
      .then((ss) => {
        setServers(ss);
        ss.forEach((s) =>
          api
            .resourceVisibility("mcp", s.id)
            .then((ids) => setVisibility((v) => ({ ...v, [s.id]: ids })))
            .catch(() => {}),
        );
      })
      .catch(() => {});
  }, []);

  const applyRuntimeSettings = React.useCallback((s: Settings) => {
    setMaxPerServer(String(s.mcp_max_concurrent_per_server ?? 0));
    setMaxTotal(String(s.mcp_max_concurrent_total ?? 0));
    setStructuredContent(!!s.mcp_structured_content_enabled);
    setOverrides(s.sophon_env_overrides ?? {});
  }, []);

  const loadRuntimeSettings = React.useCallback(() => {
    api
      .settings()
      .then(applyRuntimeSettings)
      .catch((e) => toast.error(`读取 MCP 运行设置失败：${(e as Error).message}`));
  }, [applyRuntimeSettings]);

  const loadToolSettings = React.useCallback(() => {
    api
      .mcpToolSettings()
      .then((r) => {
        const next: Record<string, boolean> = {};
        for (const item of r.items) {
          next[toolSettingKey(item.server_name, item.tool_name)] = item.enabled;
        }
        setToolSettings(next);
      })
      .catch((e) => toast.error(`读取工具开关失败：${(e as Error).message}`));
  }, []);

  const loadInventory = React.useCallback(() => {
    setInventoryLoading(true);
    api
      .mcpInventory()
      .then((r) => setInventory(r.tools))
      .catch((e) => toast.error(`读取工具清单失败：${(e as Error).message}`))
      .finally(() => setInventoryLoading(false));
  }, []);

  React.useEffect(() => {
    load();
    loadRuntimeSettings();
    loadToolSettings();
    loadInventory();
  }, [load, loadRuntimeSettings, loadToolSettings, loadInventory]);

  const envLocked = (key: string) => !!overrides[key];

  async function saveRuntimeSettings() {
    const perServer = Number(maxPerServer);
    const total = Number(maxTotal);
    if (
      !Number.isInteger(perServer) ||
      perServer < 0 ||
      perServer > 10000 ||
      !Number.isInteger(total) ||
      total < 0 ||
      total > 10000
    ) {
      toast.error("并发上限必须为 0–10000 的整数（0 = 不限）");
      return;
    }
    // 被环境变量锁定的字段不回写数据库，避免把环境值固化到设置里。
    const patch: Partial<Settings> = {};
    if (!envLocked("mcp_max_concurrent_per_server")) patch.mcp_max_concurrent_per_server = perServer;
    if (!envLocked("mcp_max_concurrent_total")) patch.mcp_max_concurrent_total = total;
    if (!envLocked("mcp_structured_content_enabled")) {
      patch.mcp_structured_content_enabled = structuredContent;
    }
    if (Object.keys(patch).length === 0) {
      toast.info("MCP 运行设置均由环境变量覆盖，无需保存");
      return;
    }
    setSavingRuntime(true);
    try {
      applyRuntimeSettings(await api.setSettings(patch));
      toast.success("已保存 MCP 运行设置");
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSavingRuntime(false);
    }
  }

  async function testServer(s: MCPServer) {
    setTestingId(s.id);
    try {
      const r = await api.testMcpServer(s.id);
      if (r.ok) {
        toast.success(
          `「${s.name}」连接成功${typeof r.tool_count === "number" ? ` · ${r.tool_count} 个工具` : ""}`,
        );
      } else {
        toast.error(`「${s.name}」连接失败：${r.last_error || r.status || "未知错误"}`);
      }
      load();
      loadToolSettings();
    } catch (e) {
      toast.error(`测试失败：${(e as Error).message}`);
      load();
    } finally {
      setTestingId(null);
    }
  }

  async function toggleToolSetting(serverName: string, toolName: string, enabled: boolean) {
    const key = toolSettingKey(serverName, toolName);
    const prev = toolSettings[key];
    setToolSettings((m) => ({ ...m, [key]: enabled }));
    setSavingToolKey(key);
    try {
      await api.saveMcpToolSettings([{ server_name: serverName, tool_name: toolName, enabled }]);
    } catch (e) {
      setToolSettings((m) => ({ ...m, [key]: prev ?? true }));
      toast.error(`保存工具开关失败：${(e as Error).message}`);
    } finally {
      setSavingToolKey("");
    }
  }

  function setF(patch: Partial<FormState>) {
    setForm((f) => ({ ...f, ...patch }));
  }

  function parseEnv(text: string): Record<string, string> {
    const out: Record<string, string> = {};
    for (const line of text.split("\n")) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      const idx = trimmed.indexOf("=");
      if (idx > 0) {
        const key = trimmed.slice(0, idx).trim();
        if (key) out[key] = trimmed.slice(idx + 1).trim();
      }
    }
    return out;
  }
  function envToText(env: Record<string, string> | undefined): string {
    return Object.entries(env ?? {})
      .map(([k, v]) => `${k}=${v}`)
      .join("\n");
  }

  function openAdd() {
    setEditing(null);
    setForm(emptyForm);
    setTools([]);
    setTab("config");
    setOpen(true);
  }

  function openEdit(s: MCPServer) {
    setEditing(s);
    setForm({
      name: s.name,
      transport: s.transport,
      command: s.command ?? "",
      args: (s.args ?? []).join(" "),
      url: s.url ?? "",
      env: envToText(s.env),
      insecure: s.insecure ?? false,
      toolAllowlist: (s.tool_allowlist ?? []).join(", "),
    });
    setTab("config");
    setOpen(true);
    loadTools(s.id);
    loadToolSettings();
  }

  async function loadTools(id: number) {
    setToolsLoading(true);
    try {
      setTools(await api.mcpTools(id));
    } catch {
      setTools([]);
    } finally {
      setToolsLoading(false);
    }
  }

  async function saveForm() {
    if (!form.name.trim()) {
      toast.error("请填写名称");
      return;
    }
    if (form.transport === "stdio" && !form.command.trim()) {
      toast.error("请填写命令");
      return;
    }
    if (form.transport !== "stdio" && !form.url.trim()) {
      toast.error("请填写远程 URL");
      return;
    }
    setSaving(true);
    try {
      const base =
        form.transport !== "stdio"
          ? {
              transport: form.transport,
              url: form.url.trim(),
              command: "",
              args: [] as string[],
              env: parseEnv(form.env), // 远程模式下 env 即请求头
              insecure: form.insecure,
              tool_allowlist: form.toolAllowlist
                .split(/[,\s]+/)
                .map((v) => v.trim())
                .filter(Boolean),
            }
          : {
              transport: "stdio" as const,
              command: form.command.trim(),
              args: form.args.trim() ? form.args.trim().split(/\s+/) : [],
              env: parseEnv(form.env),
              insecure: false,
              tool_allowlist: form.toolAllowlist
                .split(/[,\s]+/)
                .map((v) => v.trim())
                .filter(Boolean),
            };
      await api.saveMcpServer({
        ...(editing ? { id: editing.id } : {}),
        name: form.name.trim(),
        enabled: editing ? editing.enabled : true,
        ...base,
      });
      toast.success(editing ? "已保存" : "已添加 MCP 服务器");
      if (!editing) setOpen(false);
      load();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function refreshTools() {
    if (!editing) return;
    setRefreshing(true);
    try {
      const t = await api.refreshMcpServer(editing.id);
      setTools(t);
      toast.success(`发现 ${t.length} 个工具`);
      load();
    } catch (e) {
      toast.error("刷新失败：" + (e as Error).message);
    } finally {
      setRefreshing(false);
    }
  }

  async function removeServer(s: MCPServer) {
    try {
      await api.deleteMcpServer(s.id);
      toast.success(`已删除：${s.name}`);
      setOpen(false);
      load();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  }

  async function toggleEnabled(s: MCPServer) {
    try {
      await api.saveMcpServer({ ...s, enabled: !s.enabled });
      load();
    } catch (e) {
      toast.error("操作失败：" + (e as Error).message);
    }
  }

  async function toggleVisibility(serverId: number, agentId: string, agentName: string) {
    const on = (visibility[serverId] ?? []).includes(agentId);
    try {
      await api.toggleVisibility(agentId, "mcp", serverId, !on);
      toast.success(`${on ? "取消" : "授予"}「${agentName}」可见`);
      load();
    } catch (e) {
      toast.error("操作失败：" + (e as Error).message);
    }
  }

  function renderForm() {
    return (
      <div className="grid gap-4 py-4">
        <div className="grid gap-2">
          <Label>传输方式</Label>
          <div className="flex gap-2">
            <Button
              type="button"
              variant={form.transport === "stdio" ? "default" : "outline"}
              onClick={() => setF({ transport: "stdio" })}
            >
              stdio（本地）
            </Button>
            <Button
              type="button"
              variant={form.transport === "http" ? "default" : "outline"}
              onClick={() => setF({ transport: "http" })}
            >
              http（远程）
            </Button>
            <Button
              type="button"
              variant={form.transport === "sse" ? "default" : "outline"}
              onClick={() => setF({ transport: "sse" })}
            >
              sse（旧版）
            </Button>
          </div>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="m-name">名称</Label>
          <Input
            id="m-name"
            placeholder="filesystem"
            value={form.name}
            onChange={(e) => setF({ name: e.target.value })}
          />
        </div>
        {form.transport === "stdio" ? (
          <>
            <div className="grid gap-2">
              <Label htmlFor="m-cmd">命令</Label>
              <Input
                id="m-cmd"
                className="font-mono"
                placeholder="npx"
                value={form.command}
                onChange={(e) => setF({ command: e.target.value })}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="m-args">参数（空格分隔）</Label>
              <Input
                id="m-args"
                className="font-mono"
                placeholder="-y @modelcontextprotocol/server-filesystem /data"
                value={form.args}
                onChange={(e) => setF({ args: e.target.value })}
              />
            </div>
          </>
        ) : (
          <div className="grid gap-2">
            <Label htmlFor="m-url">远程 URL</Label>
            <Input
              id="m-url"
              className="font-mono"
              placeholder="https://mcp.example.com/mcp"
              value={form.url}
              onChange={(e) => setF({ url: e.target.value })}
            />
            <label className="flex items-center gap-2 text-sm">
              <Checkbox
                checked={form.insecure}
                onCheckedChange={(v) => setF({ insecure: v === true })}
              />
              跳过 TLS 证书校验（自签证书）
            </label>
          </div>
        )}
        <div className="grid gap-2">
          <Label htmlFor="m-env">
            {form.transport !== "stdio"
              ? "请求头（每行 KEY=VALUE，如 Authorization=Bearer xxx）"
              : "环境变量（每行 KEY=VALUE）"}
          </Label>
          <Textarea
            id="m-env"
            className="font-mono"
            placeholder={
              form.transport !== "stdio" ? "Authorization=Bearer xxxx" : "API_KEY=xxxx\nFOO=bar"
            }
            value={form.env}
            onChange={(e) => setF({ env: e.target.value })}
          />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="m-allowlist">工具白名单（逗号分隔，留空表示不过滤）</Label>
          <Input
            id="m-allowlist"
            className="font-mono"
            placeholder="session_list, session_context, task_result"
            value={form.toolAllowlist}
            onChange={(e) => setF({ toolAllowlist: e.target.value })}
          />
        </div>
      </div>
    );
  }

  function renderTools() {
    const serverName = editing?.name ?? "";
    return (
      <div className="flex flex-col gap-3 py-4">
        <div className="flex items-center justify-between">
          <span className="text-muted-foreground text-sm">
            {tools.length} 个工具 · 开关即时保存，未设置时默认启用
          </span>
          <Button size="sm" variant="outline" disabled={refreshing} onClick={refreshTools}>
            <RefreshCwIcon className={refreshing ? "animate-spin" : ""} /> 刷新
          </Button>
        </div>
        {toolsLoading ? (
          <p className="text-muted-foreground text-sm">加载中…</p>
        ) : tools.length === 0 ? (
          <p className="text-muted-foreground text-sm">尚未发现工具，点击刷新重新获取。</p>
        ) : (
          <div className="flex flex-col divide-y">
            {tools.map((t) => {
              const key = toolSettingKey(serverName, t.name);
              const enabled = toolSettings[key] ?? true;
              return (
                <div key={t.name} className="flex items-start justify-between gap-3 py-2.5">
                  <div className="min-w-0">
                    <code className="font-mono text-sm">{t.name}</code>
                    {t.description && (
                      <p className="text-muted-foreground mt-0.5 text-xs leading-relaxed">
                        {t.description}
                      </p>
                    )}
                  </div>
                  <Switch
                    checked={enabled}
                    disabled={savingToolKey === key || !serverName}
                    onCheckedChange={(v) => editing && toggleToolSetting(editing.name, t.name, v)}
                    aria-label={`启用工具 ${t.name}`}
                  />
                </div>
              );
            })}
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">MCP</h1>
        <p className="text-muted-foreground text-sm">外部 MCP 工具服务器 · 按 Agent 授权可见</p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <ServerIcon className="size-4" />
            运行设置
            <Button
              variant="ghost"
              size="icon"
              className="ml-auto size-6"
              title="刷新设置"
              onClick={loadRuntimeSettings}
            >
              <RefreshCwIcon className="size-3.5" />
            </Button>
          </CardTitle>
          <CardDescription>
            并发上限设为 0 表示不限；structuredContent 默认关闭，以保持既有工具输出格式。显式设置对应{" "}
            <code>GHOUL_*</code> 环境变量时，控件锁定并以环境变量为准。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap items-end gap-x-4 gap-y-3">
          <div className="grid gap-1">
            <Label htmlFor="mcp-max-per-server" className="text-muted-foreground text-xs">
              每服务并发上限{envLocked("mcp_max_concurrent_per_server") ? " · 由环境变量覆盖" : ""}
            </Label>
            <Input
              id="mcp-max-per-server"
              type="number"
              min={0}
              max={10000}
              className="h-8 w-32 font-mono text-xs"
              value={maxPerServer}
              disabled={envLocked("mcp_max_concurrent_per_server") || savingRuntime}
              onChange={(e) => setMaxPerServer(e.target.value)}
            />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="mcp-max-total" className="text-muted-foreground text-xs">
              全局并发上限{envLocked("mcp_max_concurrent_total") ? " · 由环境变量覆盖" : ""}
            </Label>
            <Input
              id="mcp-max-total"
              type="number"
              min={0}
              max={10000}
              className="h-8 w-32 font-mono text-xs"
              value={maxTotal}
              disabled={envLocked("mcp_max_concurrent_total") || savingRuntime}
              onChange={(e) => setMaxTotal(e.target.value)}
            />
          </div>
          <div className="flex items-center gap-2 pb-1">
            <Switch
              id="mcp-structured-content"
              checked={structuredContent}
              disabled={envLocked("mcp_structured_content_enabled") || savingRuntime}
              onCheckedChange={setStructuredContent}
            />
            <Label htmlFor="mcp-structured-content" className="text-sm font-normal">
              透传 structuredContent
              {envLocked("mcp_structured_content_enabled") && (
                <span className="text-muted-foreground ml-1 text-xs">由环境变量覆盖</span>
              )}
            </Label>
          </div>
          <Button size="sm" onClick={saveRuntimeSettings} disabled={savingRuntime}>
            {savingRuntime ? "保存中…" : "保存运行设置"}
          </Button>
          <p className="text-muted-foreground w-full text-xs">
            0 = 不限；并发上限对之后发起的 MCP 工具调用生效。关闭 structuredContent 时输出与既有版本一致。
          </p>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <button
          type="button"
          onClick={openAdd}
          className="text-foreground/70 border-foreground/70 hover:bg-muted/60 hover:shadow-sm flex min-h-[116px] flex-col items-center justify-center gap-2 rounded-xl border border-dashed transition"
        >
          <PlusIcon className="size-6" />
          <span className="text-sm">添加 MCP</span>
        </button>

        {servers.map((s) => {
          const st = mcpStatusMeta(s.status);
          const toolCount = s.tool_count ?? s.tools?.length ?? 0;
          return (
            <Card
              key={s.id}
              onClick={() => openEdit(s)}
              className="hover:border-primary/60 cursor-pointer gap-3 transition hover:shadow-sm"
            >
              <CardHeader>
                <div className="flex flex-wrap items-center gap-2">
                  <ServerIcon className="text-muted-foreground size-4 shrink-0" />
                  <CardTitle className="truncate text-base">{s.name}</CardTitle>
                  <Badge variant="outline" className="uppercase">
                    {s.transport}
                  </Badge>
                  <Badge variant={st.variant}>{st.label}</Badge>
                  <div className="ml-auto flex items-center gap-2" onClick={(e) => e.stopPropagation()}>
                    <Switch
                      checked={s.enabled}
                      onCheckedChange={() => toggleEnabled(s)}
                      aria-label="启用"
                    />
                    <Button
                      size="icon"
                      variant="outline"
                      aria-label="删除"
                      onClick={() => removeServer(s)}
                    >
                      <Trash2Icon className="text-destructive" />
                    </Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent className="grid gap-3">
                <div className="flex items-center justify-between gap-2" onClick={(e) => e.stopPropagation()}>
                  <p className="text-muted-foreground text-sm">
                    {toolCount > 0 ? `${toolCount} 个工具` : "尚未发现工具"}
                  </p>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={testingId === s.id}
                    onClick={() => testServer(s)}
                  >
                    {testingId === s.id ? <LoaderCircleIcon className="animate-spin" /> : <RefreshCwIcon />}
                    测试连接
                  </Button>
                </div>
                {s.last_error && (
                  <p className="text-destructive line-clamp-2 text-xs leading-relaxed" title={s.last_error}>
                    最近错误：{s.last_error}
                  </p>
                )}
                {!s.enabled && (
                  <p className="text-muted-foreground text-xs">当前已停用，Agent 不会加载该服务。</p>
                )}
                <div className="grid gap-2" onClick={(e) => e.stopPropagation()}>
                  <span className="text-muted-foreground text-xs">可见性（按 Agent 授权）</span>
                  <div className="flex flex-wrap gap-x-4 gap-y-2">
                    {agents.map((a) => (
                      <label key={a.key} className="flex items-center gap-2 text-sm">
                        <Checkbox
                          checked={(visibility[s.id] ?? []).includes(a.id)}
                          onCheckedChange={() => toggleVisibility(s.id, a.id, a.name)}
                        />
                        {a.name}
                      </label>
                    ))}
                  </div>
                </div>
              </CardContent>
            </Card>
          );
        })}
      </div>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2 text-base">
                <ListChecksIcon className="size-4" />
                工具清单（只读）
              </CardTitle>
              <CardDescription>
                汇总当前装配给 Agent 的工具（内置 / 平台 / MCP / 本地扩展），仅展示名称、来源与说明，不在此处修改。
              </CardDescription>
            </div>
            <Button size="sm" variant="outline" onClick={loadInventory} disabled={inventoryLoading}>
              <RefreshCwIcon className={inventoryLoading ? "animate-spin" : ""} /> 刷新清单
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {inventoryLoading && inventory.length === 0 ? (
            <p className="text-muted-foreground text-sm">加载中…</p>
          ) : inventory.length === 0 ? (
            <p className="text-muted-foreground text-sm">暂无工具数据，点击「刷新清单」重新获取。</p>
          ) : (
            <div className="max-h-80 overflow-y-auto border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-60">名称</TableHead>
                    <TableHead className="w-44">来源</TableHead>
                    <TableHead>说明</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {inventory.map((t, i) => (
                    <TableRow key={`${t.source ?? ""}:${t.server ?? ""}:${t.name}:${i}`}>
                      <TableCell className="font-mono text-xs">
                        {t.name}
                        {t.deferred && (
                          <Badge variant="secondary" className="ml-1.5 px-1.5 py-0 text-[10px]">
                            延迟加载
                          </Badge>
                        )}
                        {t.enabled === false && (
                          <Badge variant="outline" className="ml-1.5 px-1.5 py-0 text-[10px]">
                            已停用
                          </Badge>
                        )}
                      </TableCell>
                      <TableCell className="font-mono text-xs">{inventorySource(t)}</TableCell>
                      <TableCell className="text-muted-foreground max-w-md text-xs">
                        {t.description || "—"}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>

      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="right"
          className="w-full data-[side=right]:sm:max-w-lg"
        >
          <SheetHeader>
            <SheetTitle>{editing ? editing.name : "添加 MCP 服务器"}</SheetTitle>
            <SheetDescription>
              stdio（本地起进程）或 http（远程 Streamable HTTP）
            </SheetDescription>
          </SheetHeader>

          {editing ? (
            <Tabs
              value={tab}
              onValueChange={(v) => setTab(v as "config" | "tools")}
              className="flex min-h-0 flex-1 flex-col px-4"
            >
              <TabsList>
                <TabsTrigger value="config">配置</TabsTrigger>
                <TabsTrigger value="tools">
                  工具列表{tools.length ? `（${tools.length}）` : ""}
                </TabsTrigger>
              </TabsList>
              <TabsContent value="config" className="min-h-0 flex-1 overflow-y-auto">
                {renderForm()}
                <div className="flex gap-2 pt-2 pb-6">
                  <Button onClick={saveForm} disabled={saving}>
                    保存
                  </Button>
                </div>
              </TabsContent>
              <TabsContent value="tools" className="min-h-0 flex-1 overflow-y-auto">
                {renderTools()}
              </TabsContent>
            </Tabs>
          ) : (
            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4">
              {renderForm()}
              <div className="pt-2 pb-6">
                <Button onClick={saveForm} disabled={saving}>
                  <PlusIcon /> 添加
                </Button>
              </div>
            </div>
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}
