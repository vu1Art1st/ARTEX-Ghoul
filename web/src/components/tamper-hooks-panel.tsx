"use client";

import * as React from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { api } from "@/lib/api";
import type { TamperHook } from "@/lib/types";

const defaultActions = '[{"type":"set_header","name":"X-Ghoul-DryRun","value":"1"}]';

export function TamperHooksPanel() {
  const [hooks, setHooks] = React.useState<TamperHook[]>([]);
  const [name, setName] = React.useState("");
  const [phase, setPhase] = React.useState<"request" | "response">("request");
  const [actions, setActions] = React.useState(defaultActions);
  const [source, setSource] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const load = React.useCallback(() => {
    api.trafficHooks().then((r) => setHooks(r.hooks ?? [])).catch(() => undefined);
  }, []);
  React.useEffect(() => { load(); }, [load]);

  async function create() {
    let parsed: unknown[] = [];
    if (!source.trim()) {
      try { parsed = JSON.parse(actions) as unknown[]; } catch { toast.error("actions 必须是合法 JSON 数组"); return; }
      if (!Array.isArray(parsed)) { toast.error("actions 必须是 JSON 数组"); return; }
    }
    setBusy(true);
    try {
      await api.createTrafficHook({ name, phase, enabled: false, actions: parsed, source: source.trim() });
      setName(""); setSource(""); toast.success("已创建改写 hook（默认停用）"); load();
    } catch (e) { toast.error((e as Error).message); } finally { setBusy(false); }
  }
  async function toggle(h: TamperHook) {
    try { await api.toggleTrafficHook(h.id, !h.enabled); load(); } catch (e) { toast.error((e as Error).message); }
  }
  async function remove(h: TamperHook) {
    try { await api.deleteTrafficHook(h.id); toast.success("已删除"); load(); } catch (e) { toast.error((e as Error).message); }
  }
  async function dryRun() {
    try {
      let parsed: unknown[] = [];
      if (!source.trim()) parsed = JSON.parse(actions);
      const res = await api.dryRunTrafficHook({ phase, actions: parsed, source: source.trim(), name: name || "dry-run" });
      if (res.ok) toast.success(res.changed ? "Dry-run：会改写请求" : "Dry-run：未匹配");
      else toast.error("校验失败：" + JSON.stringify(res.errors));
    } catch (e) { toast.error((e as Error).message); }
  }

  return (
    <Card className="mb-4">
      <CardHeader>
        <CardTitle className="text-sm">流量改写 / Tamper Hooks</CardTitle>
        <CardDescription>默认关闭；显式开启「流量改写引擎」后生效。创建后默认停用，需手动启用。</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-2">
          <Input className="h-8 w-40" placeholder="名称" value={name} onChange={(e) => setName(e.target.value)} />
          <select className="h-8 rounded border bg-background px-2 text-xs" value={phase} onChange={(e) => setPhase(e.target.value as "request" | "response")}>
            <option value="request">request</option><option value="response">response</option>
          </select>
          <Input className="h-8 min-w-80 flex-1 font-mono text-xs" value={actions} onChange={(e) => setActions(e.target.value)} disabled={!!source.trim()} placeholder="rewrite actions JSON" />
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void dryRun()}>Dry-run</Button>
          <Button size="sm" disabled={busy || !name.trim()} onClick={() => void create()}>添加</Button>
        </div>
        <textarea className="min-h-20 w-full rounded border bg-background p-2 font-mono text-xs" placeholder="可选 Go hook VM 源码（非空时优先生效，需 GHOUL_TAMPER_HOOKS_ENABLED=on；留空则使用上方 rewrite actions）" value={source} onChange={(e) => setSource(e.target.value)} />
        {hooks.length === 0 ? <p className="text-muted-foreground text-xs">暂无改写 hook。</p> : hooks.map((h) => (
          <div key={h.id} className="flex items-center gap-2 rounded border p-2 text-xs">
            <span className="font-medium">{h.name}</span><span className="text-muted-foreground">{h.phase}</span>{h.source ? <span className="text-muted-foreground">源码 v{h.version ?? 1}</span> : null}
            <span className="text-muted-foreground">{h.enabled ? "已启用" : "未启用"}</span>
            <div className="ml-auto flex gap-1">
              <Button size="sm" variant="outline" onClick={() => void toggle(h)}>{h.enabled ? "停用" : "启用"}</Button>
              <Button size="sm" variant="outline" onClick={() => void remove(h)}>删除</Button>
            </div>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}
