"use client";

import * as React from "react";
import { CheckIcon, DownloadIcon, LoaderCircleIcon, PackageIcon, RefreshCwIcon, SearchIcon } from "lucide-react";
import { toast } from "sonner";

import { api } from "@/lib/api";
import type { CatalogItem, HostTool, HostenvStatus } from "@/lib/types";
import { HostInstallJobs } from "@/components/host-install-jobs";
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
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const categories: Record<string, string> = {
  network: "网络与主机",
  dns: "子域名与 DNS",
  web: "Web 应用",
  runtime: "通用与运行时",
  middleware: "中间件协议",
  material: "资料与字典",
};

type BadgeVariant = "default" | "secondary" | "destructive" | "outline";

const catalogStates: Record<string, { label: string; variant: BadgeVariant }> = {
  installed: { label: "已安装", variant: "default" },
  missing: { label: "未安装", variant: "secondary" },
  not_executable: { label: "不可执行", variant: "destructive" },
  update_required: { label: "需更新", variant: "outline" },
  checksum_mismatch: { label: "校验和不匹配", variant: "destructive" },
  verify_failed: { label: "校验失败", variant: "destructive" },
  unsupported: { label: "不支持", variant: "secondary" },
  disabled: { label: "已禁用", variant: "secondary" },
  error: { label: "异常", variant: "destructive" },
};

const catalogSources: Record<string, string> = {
  artifact: "Release 产物",
  "source-build": "源码构建",
  system: "系统",
  python: "Python",
  bundled: "内置",
  builtin: "内置",
  disabled: "已禁用",
};

function catalogStateMeta(state: string): { label: string; variant: BadgeVariant } {
  return catalogStates[state] ?? { label: state || "未知", variant: "outline" };
}

function catalogSourceLabel(source: string): string {
  return catalogSources[source] ?? source ?? "未知";
}

export default function HostenvPage() {
  const [status, setStatus] = React.useState<HostenvStatus | null>(null);
  const [query, setQuery] = React.useState("");
  const [selected, setSelected] = React.useState<Set<string>>(new Set());
  const [proxy, setProxy] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [refreshKey, setRefreshKey] = React.useState(0);

  // Tool Catalog（只读状态/校验/安装）。
  const [catalog, setCatalog] = React.useState<CatalogItem[]>([]);
  const [catalogLoading, setCatalogLoading] = React.useState(false);
  const [catalogError, setCatalogError] = React.useState("");
  const [catalogBusy, setCatalogBusy] = React.useState("");
  const [catalogSourceBuild, setCatalogSourceBuild] = React.useState(false);
  const [catalogAgentInstall, setCatalogAgentInstall] = React.useState(false);
  const [catalogOverrides, setCatalogOverrides] = React.useState<Record<string, boolean>>({});
  const [savingCatalogFlags, setSavingCatalogFlags] = React.useState(false);
  const [pendingInstall, setPendingInstall] = React.useState<CatalogItem | null>(null);

  const load = React.useCallback(() => {
    api.hostenvStatus().then((s) => {
      setStatus(s);
      setProxy(s.installer.proxy);
    }).catch((e) => toast.error(`环境体检失败：${(e as Error).message}`));
  }, []);
  React.useEffect(load, [load]);

  const loadCatalog = React.useCallback(() => {
    setCatalogLoading(true);
    api
      .toolCatalog()
      .then((r) => {
        setCatalog(r.items);
        setCatalogSourceBuild(!!r.sourceBuildEnabled);
        setCatalogAgentInstall(!!r.agentInstallEnabled);
        setCatalogError("");
      })
      .catch((e) => setCatalogError((e as Error).message))
      .finally(() => setCatalogLoading(false));
  }, []);

  const loadCatalogFlags = React.useCallback(() => {
    api
      .settings()
      .then((s) => setCatalogOverrides(s.sophon_env_overrides ?? {}))
      .catch(() => undefined);
  }, []);

  React.useEffect(() => {
    loadCatalog();
    loadCatalogFlags();
  }, [loadCatalog, loadCatalogFlags]);

  const saveCatalogFlags = () => {
    setSavingCatalogFlags(true);
    api
      .setSettings({
        tool_catalog_source_build_enabled: catalogSourceBuild,
        tool_catalog_agent_install_enabled: catalogAgentInstall,
      })
      .then(() => {
        toast.success("已保存 Catalog 开关");
        loadCatalog();
        loadCatalogFlags();
      })
      .catch((e) => toast.error(`保存失败：${(e as Error).message}`))
      .finally(() => setSavingCatalogFlags(false));
  };

  const verifyCatalogItem = async (item: CatalogItem) => {
    setCatalogBusy(`verify:${item.name}`);
    try {
      const st = await api.toolCatalogVerify(item.name);
      const meta = catalogStateMeta(st?.state ?? "");
      toast.success(
        `校验完成：${item.name} · ${st?.state ? meta.label : "已返回"}${st?.detail ? ` · ${st.detail}` : ""}`,
      );
      loadCatalog();
    } catch (e) {
      toast.error(`校验失败：${(e as Error).message}`);
      loadCatalog();
    } finally {
      setCatalogBusy("");
    }
  };

  const confirmCatalogInstall = async () => {
    const item = pendingInstall;
    if (!item) return;
    setCatalogBusy(`install:${item.name}`);
    try {
      const st = await api.toolCatalogInstall(item.name, {
        confirm: true,
        ...(item.installed ? { force: true } : {}),
      });
      const meta = catalogStateMeta(st?.state ?? "");
      toast.success(
        `${item.installed ? "重装" : "安装"}已提交：${item.name}${st?.state ? ` · ${meta.label}` : ""}`,
      );
      setPendingInstall(null);
      setRefreshKey((v) => v + 1);
      loadCatalog();
    } catch (e) {
      toast.error(`${item.installed ? "重装" : "安装"}失败：${(e as Error).message}`);
      setPendingInstall(null);
    } finally {
      setCatalogBusy("");
    }
  };

  const tools = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return (status?.tools ?? []).filter((t) => !q || `${t.name} ${t.purpose} ${t.category}`.toLowerCase().includes(q));
  }, [status, query]);

  const install = async (ids: string[]) => {
    if (!ids.length) return;
    setBusy(true);
    try {
      if (ids.length === 1) await api.hostenvInstall(ids[0]);
      else {
        const result = await api.hostenvInstallBatch(ids);
        if (result.skipped.length) toast.warning(`${result.skipped.length} 项未发起安装`);
      }
      toast.success("安装任务已进入队列");
      setSelected(new Set());
      setRefreshKey((v) => v + 1);
    } catch (e) {
      toast.error(`安装失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const toggle = (tool: HostTool, checked: boolean) => {
    const next = new Set(selected);
    if (checked) next.add(tool.id);
    else next.delete(tool.id);
    setSelected(next);
  };

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold">宿主环境</h1>
          <p className="text-muted-foreground text-sm">
            {status ? `${status.deploy_mode === "docker" ? "Agent 执行容器" : "当前运行主机"} · ${status.os}/${status.arch}` : "正在检测执行环境"}
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={load}>
          <RefreshCwIcon /> 重新体检
        </Button>
      </div>

      <section className="grid gap-3 border p-4 md:grid-cols-[1fr_auto]">
        <div className="grid gap-2">
          <Label htmlFor="install-proxy">安装代理</Label>
          <Input
            id="install-proxy"
            value={proxy}
            onChange={(e) => setProxy(e.target.value)}
            placeholder="http://127.0.0.1:7890，留空直连"
            className="font-mono text-xs"
          />
          <p className="text-muted-foreground text-xs">仅用于系统包、GitHub 和 Python 依赖安装，与目标流量代理独立。</p>
        </div>
        <div className="flex items-end gap-2">
          <Button variant="outline" onClick={() => api.hostenvProxyCheck(proxy).then((r) => r.ok ? toast.success(`代理可用${r.latency_ms ? ` · ${r.latency_ms}ms` : ""}`) : toast.error(r.error ?? `连接失败 ${r.status ?? ""}`)).catch((e) => toast.error((e as Error).message))}>
            测试
          </Button>
          <Button onClick={() => api.hostenvSaveProxy(proxy).then(() => toast.success("安装代理已保存")).catch((e) => toast.error((e as Error).message))}>
            保存代理
          </Button>
        </div>
      </section>

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="relative min-w-56 flex-1 sm:max-w-sm">
            <SearchIcon className="text-muted-foreground absolute left-2.5 top-2.5 size-4" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索工具或用途" className="pl-8" />
          </div>
          <Button disabled={!selected.size || busy} onClick={() => install([...selected])}>
            {busy ? <LoaderCircleIcon className="animate-spin" /> : <DownloadIcon />}
            安装所选 {selected.size ? `(${selected.size})` : ""}
          </Button>
        </div>
        <div className="overflow-x-auto border">
          <Table className="table-fixed">
            <TableHeader>
              <TableRow>
                <TableHead className="hidden w-10 sm:table-cell" />
                <TableHead>工具</TableHead>
                <TableHead className="hidden md:table-cell">分类</TableHead>
                <TableHead>用途</TableHead>
                <TableHead className="w-24">状态</TableHead>
                <TableHead className="hidden w-20 text-right sm:table-cell">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tools.map((tool) => (
                <TableRow key={tool.id}>
                  <TableCell className="hidden sm:table-cell">
                    {!tool.available && tool.installable && (
                      <Checkbox checked={selected.has(tool.id)} onCheckedChange={(v) => toggle(tool, v === true)} aria-label={`选择 ${tool.name}`} />
                    )}
                  </TableCell>
                  <TableCell className="overflow-hidden">
                    <span className="font-mono text-sm font-medium">{tool.name}</span>
                    <span className="text-muted-foreground ml-2 text-xs">{tool.kind}</span>
                  </TableCell>
                  <TableCell className="hidden text-xs md:table-cell">{categories[tool.category] ?? tool.category}</TableCell>
                  <TableCell className="max-w-md text-sm">{tool.purpose}</TableCell>
                  <TableCell>
                    {tool.available ? <Badge><CheckIcon /> 可用</Badge> : <Badge variant="secondary">缺失</Badge>}
                    {tool.path && <p className="text-muted-foreground mt-1 hidden max-w-56 truncate font-mono text-[10px] md:block" title={tool.path}>{tool.path}</p>}
                    {!tool.available && tool.installable && <Button className="mt-1 sm:hidden" size="sm" variant="outline" onClick={() => install([tool.id])}>安装</Button>}
                  </TableCell>
                  <TableCell className="hidden text-right sm:table-cell">
                    {!tool.available && tool.installable && <Button size="sm" variant="outline" onClick={() => install([tool.id])}>安装</Button>}
                    {!tool.available && !tool.installable && <span className="text-muted-foreground text-xs" title={tool.install}>手工安装</span>}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      </section>

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-base font-semibold">
              <PackageIcon className="size-4" />
              Tool Catalog
            </h2>
            <p className="text-muted-foreground text-sm">
              已审核工具的版本、来源与安装状态；优先使用 Release 产物，源码构建仅作兜底（默认关闭）。安装后不会自动升级。
            </p>
          </div>
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              loadCatalog();
              loadCatalogFlags();
            }}
            disabled={catalogLoading}
          >
            <RefreshCwIcon className={catalogLoading ? "animate-spin" : ""} /> 刷新 Catalog
          </Button>
        </div>

        <div className="border-amber-500/40 bg-amber-500/10 text-muted-foreground rounded-md border px-3 py-2 text-xs">
          <b>Catalog 不是白名单，Agent 仍可自行下载构建</b>
          ：Catalog 只提供已审核工具的快速安装、校验与版本管理，不限制 Agent 通过 Bash 自行下载或构建工具。
        </div>

        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 border p-3">
          <div className="flex items-center gap-2">
            <Switch
              id="catalog-source-build"
              checked={catalogSourceBuild}
              disabled={savingCatalogFlags || !!catalogOverrides["tool_catalog_source_build_enabled"]}
              onCheckedChange={setCatalogSourceBuild}
            />
            <Label htmlFor="catalog-source-build" className="text-sm font-normal">
              允许源码构建兜底
              {catalogOverrides["tool_catalog_source_build_enabled"] && (
                <span className="text-muted-foreground ml-1 text-xs">由环境变量覆盖</span>
              )}
            </Label>
          </div>
          <div className="flex items-center gap-2">
            <Switch
              id="catalog-agent-install"
              checked={catalogAgentInstall}
              disabled={savingCatalogFlags || !!catalogOverrides["tool_catalog_agent_install_enabled"]}
              onCheckedChange={setCatalogAgentInstall}
            />
            <Label htmlFor="catalog-agent-install" className="text-sm font-normal">
              允许 Agent 触发安装
              {catalogOverrides["tool_catalog_agent_install_enabled"] && (
                <span className="text-muted-foreground ml-1 text-xs">由环境变量覆盖</span>
              )}
            </Label>
          </div>
          <Button size="sm" onClick={saveCatalogFlags} disabled={savingCatalogFlags}>
            {savingCatalogFlags ? "保存中…" : "保存开关"}
          </Button>
          <span className="text-muted-foreground text-xs">源码构建与 Agent 安装默认关闭；修改后对之后的操作生效。</span>
        </div>

        {catalogError ? (
          <div className="border-destructive/40 bg-destructive/5 rounded-md border p-4">
            <p className="text-destructive text-sm font-medium">Tool Catalog 暂不可用</p>
            <p className="text-muted-foreground mt-1 text-xs">
              {catalogError}。请确认「系统配置 → 工具与扩展」中的 Tool Catalog 已开启，且服务端已配置 Catalog 目录。
            </p>
            <Button size="sm" variant="outline" className="mt-2" onClick={loadCatalog}>
              重试
            </Button>
          </div>
        ) : catalogLoading && catalog.length === 0 ? (
          <p className="text-muted-foreground text-sm">加载中…</p>
        ) : catalog.length === 0 ? (
          <p className="text-muted-foreground border p-4 text-sm">Catalog 中暂无条目；请检查打包目录或服务端启动配置。</p>
        ) : (
          <div className="grid gap-2">
            {catalog.map((item) => {
              const st = catalogStateMeta(item.state);
              const verifying = catalogBusy === `verify:${item.name}`;
              const installing = catalogBusy === `install:${item.name}`;
              return (
                <div key={item.name} className="grid gap-2 rounded-md border p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm font-medium">{item.name}</span>
                    <Badge variant="outline" className="font-mono">
                      v{item.version || "?"}
                    </Badge>
                    <Badge variant={st.variant}>{st.label}</Badge>
                    {item.license && <Badge variant="secondary">许可：{item.license}</Badge>}
                    <span className="text-muted-foreground text-xs">
                      {catalogSourceLabel(item.source)}
                      {item.architecture ? ` · ${item.architecture}` : ""}
                    </span>
                    <div className="ml-auto flex items-center gap-1.5">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => verifyCatalogItem(item)}
                        disabled={!!catalogBusy}
                      >
                        {verifying && <LoaderCircleIcon className="animate-spin" />} 校验
                      </Button>
                      <Button
                        size="sm"
                        variant={item.installed ? "outline" : "default"}
                        onClick={() => setPendingInstall(item)}
                        disabled={!!catalogBusy || !item.installable}
                        title={item.installable ? undefined : "当前条目不可通过 Catalog 安装"}
                      >
                        {installing ? <LoaderCircleIcon className="animate-spin" /> : <DownloadIcon />}
                        {item.installed ? "重装" : "安装"}
                      </Button>
                    </div>
                  </div>
                  <p className="text-muted-foreground text-xs leading-relaxed">{item.description || "（无描述）"}</p>
                  <div className="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 font-mono text-[10px]">
                    {item.installedVersion && <span>已安装版本：{item.installedVersion}</span>}
                    {item.executable && <span>入口：{item.executable}</span>}
                    {item.sha256 && <span title={item.sha256}>sha256：{item.sha256.slice(0, 12)}…</span>}
                    {!item.installable && <span>不可安装</span>}
                  </div>
                  {item.detail && <p className="text-muted-foreground text-xs">说明：{item.detail}</p>}
                </div>
              );
            })}
          </div>
        )}
      </section>

      <HostInstallJobs refreshKey={refreshKey} onSettled={loadCatalog} />

      <AlertDialog
        open={pendingInstall !== null}
        onOpenChange={(o) => {
          if (!o && !catalogBusy) setPendingInstall(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {pendingInstall?.installed ? "重装" : "安装"} Catalog 工具「{pendingInstall?.name}」？
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingInstall?.installed
                ? `将按 Catalog 清单重新下载或构建 ${pendingInstall?.name} v${pendingInstall?.version} 并覆盖现有安装（${pendingInstall?.installedVersion || "未知版本"}），安装过程与结果会记入下方安装任务。`
                : `将按 Catalog 清单下载或构建 ${pendingInstall?.name} v${pendingInstall?.version}（来源：${catalogSourceLabel(pendingInstall?.source ?? "")}），安装过程与结果会记入下方安装任务。`}
              该操作不会限制 Agent 自行下载构建其他工具。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!catalogBusy}>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={!!catalogBusy}
              onClick={(e) => {
                e.preventDefault();
                void confirmCatalogInstall();
              }}
            >
              {catalogBusy.startsWith("install:") ? "处理中…" : pendingInstall?.installed ? "确认重装" : "确认安装"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
