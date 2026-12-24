"use client";

import { useCallback, useEffect, useState } from "react";

import { BlocksIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

type YamlMode = "off" | "on" | "reviewed";

const YAML_MODES: { value: YamlMode; label: string }[] = [
  { value: "off", label: "off（关闭）" },
  { value: "on", label: "on（启用）" },
  { value: "reviewed", label: "reviewed（仅审核后的定义）" },
];

// 工具与扩展：YAML 本地工具、动态 PATH、Tool Catalog 与 Agent 工具注册表的全局开关。
// 环境变量显式设置时，对应控件会被锁定并提示「由环境变量覆盖」。
export function ToolsExtCard() {
  const [loaded, setLoaded] = useState(false);
  const [savingPaths, setSavingPaths] = useState(false);
  const [mode, setMode] = useState<YamlMode>("off");
  const [toolsDir, setToolsDir] = useState("");
  const [pathExtra, setPathExtra] = useState("");
  const [registry, setRegistry] = useState(false);
  const [catalog, setCatalog] = useState(true);
  const [sourceBuild, setSourceBuild] = useState(false);
  const [agentInstall, setAgentInstall] = useState(false);
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});

  const apply = useCallback((s: Settings) => {
    const m = s.yaml_tools_enabled;
    setMode(m === "on" || m === "reviewed" ? m : "off");
    setToolsDir(s.yaml_tools_dir ?? "");
    setPathExtra(s.tools_path_extra ?? "");
    setRegistry(!!s.agent_tool_registry_enabled);
    setCatalog(s.tool_catalog_enabled !== false);
    setSourceBuild(!!s.tool_catalog_source_build_enabled);
    setAgentInstall(!!s.tool_catalog_agent_install_enabled);
    setOverrides(s.sophon_env_overrides ?? {});
  }, []);

  const load = useCallback(() => {
    api
      .settings()
      .then(apply)
      .catch((e) => toast.error(`读取扩展设置失败：${(e as Error).message}`))
      .finally(() => setLoaded(true));
  }, [apply]);

  useEffect(load, [load]);

  const locked = (key: string) => !!overrides[key];

  const changeMode = (value: string) => {
    const next: YamlMode = value === "on" || value === "reviewed" ? value : "off";
    const prev = mode;
    setMode(next);
    api
      .setSettings({ yaml_tools_enabled: next })
      .then((s) => {
        apply(s);
        toast.success(next === "off" ? "已关闭 YAML 本地工具" : `已保存 YAML 工具模式：${next}`);
      })
      .catch((e) => {
        setMode(prev);
        toast.error(`保存失败：${(e as Error).message}`);
      });
  };

  const savePaths = () => {
    // 被环境变量锁定的字段不回写数据库，避免把环境值固化到设置里。
    const patch: Partial<Settings> = {};
    if (!locked("yaml_tools_dir")) patch.yaml_tools_dir = toolsDir.trim();
    if (!locked("tools_path_extra")) patch.tools_path_extra = pathExtra.trim();
    if (Object.keys(patch).length === 0) {
      toast.info("目录设置均由环境变量覆盖，无需保存");
      return;
    }
    setSavingPaths(true);
    api
      .setSettings(patch)
      .then((s) => {
        apply(s);
        toast.success("已保存工具目录与 PATH 扩展");
      })
      .catch((e) => toast.error(`保存失败：${(e as Error).message}`))
      .finally(() => setSavingPaths(false));
  };

  const toggle = (
    key:
      | "agent_tool_registry_enabled"
      | "tool_catalog_enabled"
      | "tool_catalog_source_build_enabled"
      | "tool_catalog_agent_install_enabled",
    value: boolean,
    setter: (v: boolean) => void,
  ) => {
    setter(value);
    api
      .setSettings({ [key]: value } as Partial<Settings>)
      .then(apply)
      .catch((e) => {
        setter(!value);
        toast.error(`保存失败：${(e as Error).message}`);
      });
  };

  return (
    <Card className="mb-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <BlocksIcon className="size-4" />
          工具与扩展
          <Button variant="ghost" size="icon" className="ml-auto size-6" title="刷新设置" onClick={load} disabled={!loaded}>
            <RefreshCwIcon className="size-3.5" />
          </Button>
        </CardTitle>
        <CardDescription>
          YAML 本地工具、Agent 工具注册表与 Tool Catalog 的全局开关。默认均保持关闭或只读；
          显式设置对应 <code>GHOUL_*</code> 环境变量时，以环境变量为准并锁定此处控件。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Label htmlFor="yaml-tools-mode" className="text-sm font-normal">
              YAML 本地工具模式
            </Label>
            <div className="flex items-center gap-2">
              {locked("yaml_tools_enabled") && <span className="text-muted-foreground text-xs">由环境变量覆盖</span>}
              <Select value={mode} onValueChange={changeMode} disabled={!loaded || locked("yaml_tools_enabled")}>
                <SelectTrigger id="yaml-tools-mode" className="w-56">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {YAML_MODES.map((m) => (
                    <SelectItem key={m.value} value={m.value}>
                      {m.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <p className="text-muted-foreground text-xs">
            开启后 Agent 可调用 YAML 定义的工具（含执行类）；reviewed 仅注册审核通过的定义。
          </p>
        </div>

        <div className="grid gap-3 border-t pt-4">
          <div className="grid gap-1.5">
            <Label htmlFor="yaml-tools-dir" className="text-sm font-normal">
              YAML 定义目录
              {locked("yaml_tools_dir") && <span className="text-muted-foreground ml-2 text-xs">由环境变量覆盖</span>}
            </Label>
            <Input
              id="yaml-tools-dir"
              className="font-mono text-xs"
              placeholder="留空 = 默认工具目录"
              value={toolsDir}
              disabled={!loaded || locked("yaml_tools_dir")}
              onChange={(e) => setToolsDir(e.target.value)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="tools-path-extra" className="text-sm font-normal">
              额外 PATH 目录
              {locked("tools_path_extra") && <span className="text-muted-foreground ml-2 text-xs">由环境变量覆盖</span>}
            </Label>
            <Input
              id="tools-path-extra"
              className="font-mono text-xs"
              placeholder="多个目录用系统路径分隔符分隔（: 或 ;），留空 = 不追加"
              value={pathExtra}
              disabled={!loaded || locked("tools_path_extra")}
              onChange={(e) => setPathExtra(e.target.value)}
            />
            <p className="text-muted-foreground text-xs">
              追加到 Agent 命令执行的 PATH；仅接受存在的绝对目录。修改后对之后启动的 Agent 生效。
            </p>
          </div>
          <div>
            <Button size="sm" variant="outline" onClick={savePaths} disabled={!loaded || savingPaths}>
              {savingPaths ? "保存中…" : "保存目录设置"}
            </Button>
          </div>
        </div>

        <div className="grid gap-3 border-t pt-4">
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="agent-tool-registry-enabled" className="text-sm font-normal">
                Agent 工具注册表与动态 PATH
              </Label>
              <p className="text-muted-foreground text-xs">
                开启后 Agent 可注册/运行自定义工具并扩充 PATH（5 个平台工具）；默认关闭。
                {locked("agent_tool_registry_enabled") && <span className="ml-1">由环境变量覆盖</span>}
              </p>
            </div>
            <Switch
              id="agent-tool-registry-enabled"
              checked={registry}
              disabled={!loaded || locked("agent_tool_registry_enabled")}
              onCheckedChange={(v) => toggle("agent_tool_registry_enabled", v, setRegistry)}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="tool-catalog-enabled" className="text-sm font-normal">
                Tool Catalog
              </Label>
              <p className="text-muted-foreground text-xs">
                已审核工具的目录、状态查看、校验与安装；关闭后相关接口与页面区块不可用。
                {locked("tool_catalog_enabled") && <span className="ml-1">由环境变量覆盖</span>}
              </p>
            </div>
            <Switch
              id="tool-catalog-enabled"
              checked={catalog}
              disabled={!loaded || locked("tool_catalog_enabled")}
              onCheckedChange={(v) => toggle("tool_catalog_enabled", v, setCatalog)}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="tool-catalog-source-build" className="text-sm font-normal">
                Catalog 源码构建兜底
              </Label>
              <p className="text-muted-foreground text-xs">
                允许在无可用 Release 产物时用源码构建安装；默认关闭。
                {locked("tool_catalog_source_build_enabled") && <span className="ml-1">由环境变量覆盖</span>}
              </p>
            </div>
            <Switch
              id="tool-catalog-source-build"
              checked={sourceBuild}
              disabled={!loaded || locked("tool_catalog_source_build_enabled")}
              onCheckedChange={(v) => toggle("tool_catalog_source_build_enabled", v, setSourceBuild)}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="tool-catalog-agent-install" className="text-sm font-normal">
                允许 Agent 触发 Catalog 安装
              </Label>
              <p className="text-muted-foreground text-xs">
                开启后 Agent 可通过平台工具按 Catalog 安装并校验工具；默认关闭。
                {locked("tool_catalog_agent_install_enabled") && <span className="ml-1">由环境变量覆盖</span>}
              </p>
            </div>
            <Switch
              id="tool-catalog-agent-install"
              checked={agentInstall}
              disabled={!loaded || locked("tool_catalog_agent_install_enabled")}
              onCheckedChange={(v) => toggle("tool_catalog_agent_install_enabled", v, setAgentInstall)}
            />
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
