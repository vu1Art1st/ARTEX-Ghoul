"use client";

// 改编自 RuoJi6/ARTEX@c556195 web/src/app/(main)/system/settings/_components/sandbox-card.tsx（P26）。
// 与源文件的差异（如实记录）：本仓库没有 i18n 层，界面只用中文；源卡片里依赖
// 版本升级提示、代理池与容器路由的部分不属于本批次范围，未移植。

import { useCallback, useEffect, useState } from "react";

import { BoxIcon, PlayIcon, RefreshCwIcon, RotateCcwIcon, SquareIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import type { SandboxContainerInfo, SandboxGlobalStatus } from "@/lib/types";

function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(2)} GiB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MiB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KiB`;
  return `${n} B`;
}

const STATE_LABEL: Record<string, string> = {
  running: "运行中",
  exited: "已停止",
  created: "已创建",
  missing: "不存在",
  local: "本机",
  error: "异常",
};

export function SandboxCard() {
  const [status, setStatus] = useState<SandboxGlobalStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [pruning, setPruning] = useState(false);
  const [busyKey, setBusyKey] = useState("");
  const [image, setImage] = useState("");
  const [memoryMB, setMemoryMB] = useState("2048");
  const [cpus, setCpus] = useState("2");
  const [pidsLimit, setPidsLimit] = useState("256");
  const [shmSizeMB, setShmSizeMB] = useState("512");
  const [autoStop, setAutoStop] = useState(true);
  const [idleMin, setIdleMin] = useState("20");

  const applyStatus = useCallback((s: SandboxGlobalStatus) => {
    setStatus(s);
    setImage(s.image || "");
    setMemoryMB(String(s.memory_mb || 2048));
    setCpus(String(s.cpus || 2));
    setPidsLimit(String(s.pids_limit || 256));
    setShmSizeMB(String(s.shm_size_mb || 512));
    setAutoStop(s.auto_stop_on_complete !== false);
    setIdleMin(String(s.session_idle_minutes || 20));
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      applyStatus(await api.sandboxStatus(true));
    } catch {
      // 未启用或 Docker 不可达时保持静默，界面显示上一次快照。
    } finally {
      setLoading(false);
    }
  }, [applyStatus]);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async (patch: Record<string, unknown>) => {
    setSaving(true);
    try {
      applyStatus(await api.sandboxUpdateSettings(patch));
      toast.success("沙箱设置已保存");
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = (on: boolean) => {
    void save({ mode: on ? "docker" : "local" });
  };

  const saveLimits = () => {
    void save({
      image: image.trim(),
      memory_mb: Number(memoryMB) || 2048,
      cpus: Number(cpus) || 2,
      pids_limit: Number(pidsLimit) || 256,
      shm_size_mb: Number(shmSizeMB) || 512,
      auto_stop_on_complete: autoStop,
      session_idle_minutes: Number(idleMin) || 20,
    });
  };

  const prune = async () => {
    setPruning(true);
    try {
      const r = await api.sandboxPrune();
      toast.success(`已清理 ${r.removed} 个已停止容器`);
      await load();
    } catch (e) {
      toast.error(`清理失败：${(e as Error).message}`);
    } finally {
      setPruning(false);
    }
  };

  const act = async (c: SandboxContainerInfo, action: "start" | "stop" | "recreate") => {
    const key = `${c.scope}:${c.owner_id}:${action}`;
    setBusyKey(key);
    try {
      await api.sandboxContainerAction(c.scope, c.owner_id, action);
      await load();
    } catch (e) {
      toast.error(`操作失败：${(e as Error).message}`);
    } finally {
      setBusyKey("");
    }
  };

  const remove = async (c: SandboxContainerInfo) => {
    const key = `${c.scope}:${c.owner_id}:remove`;
    setBusyKey(key);
    try {
      await api.sandboxContainerRemove(c.scope, c.owner_id);
      await load();
    } catch (e) {
      toast.error(`删除失败：${(e as Error).message}`);
    } finally {
      setBusyKey("");
    }
  };

  const enabled = status?.enabled ?? false;
  const containers = status?.containers ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <BoxIcon className="h-4 w-4" />
          容器沙箱
          {status && (
            <Badge variant={enabled ? "default" : "secondary"}>
              {enabled ? "已启用 · Docker" : "未启用 · 本机执行"}
            </Badge>
          )}
        </CardTitle>
        <CardDescription>
          开启后，任务与对话里的命令、文件工具都跑在一次性容器内（非 root、CapDrop: ALL），
          出站流量经抓包代理与透明网关留痕。默认关闭：Ghoul 原生部署直接在本机执行。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-center justify-between rounded-md border p-3">
          <div className="space-y-1">
            <Label htmlFor="sandbox-enabled">启用容器沙箱</Label>
            <p className="text-xs text-muted-foreground">
              需要宿主机可访问 Docker API；镜像不存在时会给出明确报错。
            </p>
          </div>
          <Switch
            id="sandbox-enabled"
            checked={enabled}
            disabled={saving || loading}
            onCheckedChange={toggleEnabled}
          />
        </div>

        {status?.error && <p className="text-sm text-destructive">沙箱状态：{status.error}</p>}
        {status?.docker_proxy_needs_upgrade && (
          <p className="text-sm text-amber-600">
            当前 Docker 连接缺少鉴权令牌，建议在宿主机执行 ./update.sh --upgrade 切换到受控的 docker-socket-proxy。
          </p>
        )}

        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1 sm:col-span-2">
            <Label htmlFor="sandbox-image">沙箱镜像</Label>
            <Input
              id="sandbox-image"
              value={image}
              onChange={(e) => setImage(e.target.value)}
              placeholder="ghoul-sandbox:latest"
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor="sandbox-memory">内存上限（MiB）</Label>
            <Input id="sandbox-memory" value={memoryMB} onChange={(e) => setMemoryMB(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="sandbox-cpus">CPU 上限</Label>
            <Input id="sandbox-cpus" value={cpus} onChange={(e) => setCpus(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="sandbox-pids">进程数上限</Label>
            <Input id="sandbox-pids" value={pidsLimit} onChange={(e) => setPidsLimit(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="sandbox-shm">共享内存（MiB）</Label>
            <Input id="sandbox-shm" value={shmSizeMB} onChange={(e) => setShmSizeMB(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="sandbox-idle">对话空闲停机（分钟）</Label>
            <Input id="sandbox-idle" value={idleMin} onChange={(e) => setIdleMin(e.target.value)} />
          </div>
          <div className="flex items-center justify-between rounded-md border p-3">
            <Label htmlFor="sandbox-autostop">任务完成后自动停机</Label>
            <Switch id="sandbox-autostop" checked={autoStop} onCheckedChange={setAutoStop} />
          </div>
        </div>

        <div className="flex flex-wrap gap-2">
          <Button size="sm" onClick={saveLimits} disabled={saving}>
            保存资源限制
          </Button>
          <Button size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className="mr-1 h-4 w-4" />
            刷新状态
          </Button>
          <Button size="sm" variant="outline" onClick={() => void prune()} disabled={pruning || !enabled}>
            <Trash2Icon className="mr-1 h-4 w-4" />
            清理已停止容器
          </Button>
        </div>

        <div className="space-y-2">
          <p className="text-sm font-medium">沙箱容器（{containers.length}）</p>
          {containers.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {enabled ? "当前没有运行中的沙箱容器。" : "未启用容器沙箱，命令直接在本机执行。"}
            </p>
          ) : (
            <div className="space-y-2">
              {containers.map((c) => {
                const key = `${c.scope}:${c.owner_id}`;
                const running = c.state === "running";
                return (
                  <div key={key} className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-2">
                    <div className="min-w-0 space-y-0.5">
                      <p className="truncate text-sm">
                        <span className="font-medium">
                          {c.scope === "task" ? `任务 #${c.owner_id}` : c.owner_id}
                        </span>
                        {c.owner_title ? ` · ${c.owner_title}` : ""}
                      </p>
                      <p className="truncate text-xs text-muted-foreground">
                        {STATE_LABEL[c.state] ?? c.state} · {c.short_id || c.container_id || "—"}
                        {c.ip_address ? ` · ${c.ip_address}` : ""}
                        {c.mem_usage_bytes ? ` · ${fmtBytes(c.mem_usage_bytes)}` : ""}
                        {c.active_runs > 0 ? ` · ${c.active_runs} 个运行中` : ""}
                      </p>
                    </div>
                    <div className="flex gap-1">
                      {running ? (
                        <Button
                          size="icon"
                          variant="ghost"
                          title="停止"
                          disabled={busyKey === `${key}:stop`}
                          onClick={() => void act(c, "stop")}
                        >
                          <SquareIcon className="h-4 w-4" />
                        </Button>
                      ) : (
                        <Button
                          size="icon"
                          variant="ghost"
                          title="启动"
                          disabled={busyKey === `${key}:start`}
                          onClick={() => void act(c, "start")}
                        >
                          <PlayIcon className="h-4 w-4" />
                        </Button>
                      )}
                      <Button
                        size="icon"
                        variant="ghost"
                        title="重建"
                        disabled={busyKey === `${key}:recreate`}
                        onClick={() => void act(c, "recreate")}
                      >
                        <RotateCcwIcon className="h-4 w-4" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        title="删除"
                        disabled={busyKey === `${key}:remove`}
                        onClick={() => void remove(c)}
                      >
                        <Trash2Icon className="h-4 w-4" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </CardContent>
    </Card>
  );
}
