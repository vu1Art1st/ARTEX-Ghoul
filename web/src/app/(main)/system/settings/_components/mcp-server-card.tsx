"use client";

// 改编自 RuoJi6/ARTEX@c556195 web/src/app/(main)/system/settings/_components/mcp-server-card.tsx（P19）：
// 源侧组件走 i18n 文案层，本仓前端为中文直写、无 i18n 基础设施，故去掉翻译函数，
// 保留结构与全部行为（开关、来源白名单、令牌签发/吊销/删除、审计）。

import { useCallback, useEffect, useState } from "react";

import { CopyIcon, PlugZapIcon, PlusIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { McpServerAuditEntry, McpServerScope, McpServerSettings, McpServerToken } from "@/lib/types";

const SCOPES: { value: McpServerScope; label: string; hint: string }[] = [
  { value: "read", label: "read", hint: "只读：列任务/看进度/读漏洞" },
  { value: "task:create", label: "task:create", hint: "建任务（会对目标发起真实测试）" },
  { value: "task:control", label: "task:control", hint: "暂停/恢复/停止任务" },
];

function tokenStatus(token: McpServerToken): "active" | "revoked" | "expired" {
  if (token.revoked_at) return "revoked";
  if (token.expires_at && new Date(token.expires_at).getTime() <= Date.now()) return "expired";
  return "active";
}

const STATUS_LABEL = { active: "有效", revoked: "已吊销", expired: "已过期" } as const;

function formatTime(iso: string | null): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString("zh-CN", { hour12: false });
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // 局域网纯 HTTP 来源没有 navigator.clipboard。
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand("copy");
    } finally {
      document.body.removeChild(ta);
    }
  }
}

const emptyForm = {
  name: "",
  scopes: ["read"] as McpServerScope[],
  days: "0",
  maxActive: "0",
  maxHourly: "0",
};

export function McpServerCard() {
  const [settings, setSettings] = useState<McpServerSettings | null>(null);
  const [tokens, setTokens] = useState<McpServerToken[]>([]);
  const [audit, setAudit] = useState<McpServerAuditEntry[]>([]);
  const [allowedIps, setAllowedIps] = useState("");
  const [trustedProxies, setTrustedProxies] = useState("");
  const [savingAccess, setSavingAccess] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState(emptyForm);
  const [creating, setCreating] = useState(false);
  const [createdToken, setCreatedToken] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<{ action: "revoke" | "delete"; token: McpServerToken } | null>(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      const [nextSettings, nextTokens, nextAudit] = await Promise.all([
        api.mcpServerSettings(),
        api.mcpServerTokens(),
        api.mcpServerAudit(),
      ]);
      setSettings(nextSettings);
      setAllowedIps(nextSettings.allowed_ips.join("\n"));
      setTrustedProxies(nextSettings.trusted_proxies.join("\n"));
      setTokens(nextTokens);
      setAudit(nextAudit);
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const endpoint = typeof window === "undefined" || !settings ? "" : `${window.location.origin}${settings.path}`;

  const copy = async (text: string) => {
    await copyText(text);
    toast.success("已复制");
  };

  const toggle = async (enabled: boolean) => {
    try {
      const next = await api.setMcpServerSettings({ enabled });
      setSettings(next);
      setAllowedIps(next.allowed_ips.join("\n"));
      setTrustedProxies(next.trusted_proxies.join("\n"));
      toast.success(enabled ? "MCP 服务端已开启" : "MCP 服务端已关闭（/mcp 返回 404）");
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    }
  };

  const saveAccess = async () => {
    setSavingAccess(true);
    try {
      const lines = (text: string) =>
        text
          .split("\n")
          .map((v) => v.trim())
          .filter(Boolean);
      const next = await api.setMcpServerSettings({
        allowed_ips: lines(allowedIps),
        trusted_proxies: lines(trustedProxies),
      });
      setSettings(next);
      setAllowedIps(next.allowed_ips.join("\n"));
      setTrustedProxies(next.trusted_proxies.join("\n"));
      toast.success("来源白名单已保存");
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSavingAccess(false);
    }
  };

  const create = async () => {
    setCreating(true);
    try {
      const res = await api.createMcpServerToken({
        name: form.name.trim(),
        scopes: form.scopes,
        max_active_tasks: Number(form.maxActive) || 0,
        max_tasks_per_hour: Number(form.maxHourly) || 0,
        expires_in_days: Number(form.days) || 0,
      });
      setCreatedToken(res.token);
      setCreateOpen(false);
      setForm(emptyForm);
      await load();
    } catch (e) {
      toast.error(`签发失败：${(e as Error).message}`);
    } finally {
      setCreating(false);
    }
  };

  const applyConfirm = async () => {
    if (!confirm) return;
    try {
      if (confirm.action === "revoke") await api.revokeMcpServerToken(confirm.token.id);
      else await api.deleteMcpServerToken(confirm.token.id);
      toast.success(confirm.action === "revoke" ? "令牌已吊销" : "令牌已删除（审计记录保留）");
      setConfirm(null);
      await load();
    } catch (e) {
      toast.error(`操作失败：${(e as Error).message}`);
    }
  };

  return (
    <Card className="mb-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <PlugZapIcon className="size-4" />
          MCP 服务端
        </CardTitle>
        <CardDescription>
          把白名单工具通过 <code>/mcp</code>（Streamable HTTP）暴露给外部智能体。默认关闭，关闭时该路径返回 404；
          只认访问令牌（<code>Authorization: Bearer</code>），不走 Basic Auth。创建任务会对目标发起真实测试，请只针对已授权目标。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        {error && <p className="text-sm text-destructive">读取配置失败：{error}</p>}

        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <Switch checked={!!settings?.enabled} onCheckedChange={(v) => void toggle(v)} />
            <span className="text-sm">
              {settings?.enabled ? "已开启" : "已关闭（默认）"}
            </span>
          </div>
          <div className="flex items-center gap-2">
            <code className="max-w-[46vw] truncate rounded bg-muted px-2 py-1 text-xs">{endpoint || "/mcp"}</code>
            <Button size="sm" variant="outline" onClick={() => void copy(endpoint)} disabled={!endpoint}>
              <CopyIcon /> 复制
            </Button>
            <Button size="sm" variant="ghost" onClick={() => void load()}>
              <RefreshCwIcon /> 刷新
            </Button>
          </div>
        </div>

        <div className="grid gap-4 md:grid-cols-2">
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="mcp-allowed-ips">允许的来源（IP/CIDR，每行一条）</FieldLabel>
              <Textarea
                id="mcp-allowed-ips"
                rows={4}
                value={allowedIps}
                placeholder={"留空 = 允许任意来源\n10.0.0.0/8\n192.168.1.20"}
                onChange={(e) => setAllowedIps(e.target.value)}
              />
              <FieldDescription>
                在令牌校验之前生效；不在名单内的来源即使令牌有效也会被拒绝。
                {settings?.client_ip ? `当前你的来源地址：${settings.client_ip}` : ""}
              </FieldDescription>
            </Field>
          </FieldGroup>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="mcp-trusted-proxies">可信反向代理（每行一条）</FieldLabel>
              <Textarea
                id="mcp-trusted-proxies"
                rows={4}
                value={trustedProxies}
                placeholder={"留空 = 只认 TCP 对端地址\n10.0.0.5"}
                onChange={(e) => setTrustedProxies(e.target.value)}
              />
              <FieldDescription>
                只有来自这些代理的请求才读取 <code>X-Forwarded-For</code>；不登记就读该头等于让任何人自报来源。
              </FieldDescription>
            </Field>
          </FieldGroup>
        </div>
        <div>
          <Button size="sm" onClick={() => void saveAccess()} disabled={savingAccess}>
            {savingAccess ? "保存中…" : "保存来源白名单"}
          </Button>
        </div>

        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-sm font-medium">访问令牌</span>
            <Button size="sm" variant="outline" onClick={() => setCreateOpen(true)}>
              <PlusIcon /> 签发令牌
            </Button>
          </div>
          {tokens.length === 0 ? (
            <p className="text-xs text-muted-foreground">还没有令牌。外部客户端需要一个至少带 read 权限的令牌才能调用。</p>
          ) : (
            <div className="divide-y rounded-md border">
              {tokens.map((token) => {
                const status = tokenStatus(token);
                return (
                  <div key={token.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
                    <span className="font-medium">{token.name}</span>
                    <code className="text-muted-foreground">{token.token_prefix}…</code>
                    <Badge variant={status === "active" ? "secondary" : "outline"}>{STATUS_LABEL[status]}</Badge>
                    <span className="text-muted-foreground">{token.scopes.join(" / ")}</span>
                    {token.company_ids.length > 0 && (
                      <span className="text-muted-foreground">企业限定 {token.company_ids.length} 个</span>
                    )}
                    <span className="text-muted-foreground">
                      限额 {token.max_active_tasks || "∞"}/{token.max_tasks_per_hour || "∞"}
                    </span>
                    <span className="text-muted-foreground">最近使用 {formatTime(token.last_used_at)}</span>
                    <div className="ml-auto flex items-center gap-1">
                      {status === "active" && (
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setConfirm({ action: "revoke", token })}
                        >
                          吊销
                        </Button>
                      )}
                      <Button
                        size="sm"
                        variant="ghost"
                        className="text-destructive"
                        onClick={() => setConfirm({ action: "delete", token })}
                      >
                        删除
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        <div className="space-y-2">
          <span className="text-sm font-medium">最近调用审计</span>
          {audit.length === 0 ? (
            <p className="text-xs text-muted-foreground">暂无调用记录。</p>
          ) : (
            <div className="max-h-64 divide-y overflow-auto rounded-md border">
              {audit.map((entry) => (
                <div key={entry.id} className="px-3 py-2 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={entry.ok ? "secondary" : "destructive"}>{entry.ok ? "成功" : "失败"}</Badge>
                    <span className="font-medium">{entry.tool}</span>
                    <span className="text-muted-foreground">{entry.token_name}</span>
                    <span className="text-muted-foreground">{entry.remote_addr}</span>
                    <span className="text-muted-foreground">{entry.duration_ms}ms</span>
                    <span className="ml-auto text-muted-foreground">{formatTime(entry.created_at)}</span>
                  </div>
                  <div className="mt-1 truncate text-muted-foreground">
                    参数 {entry.args || "{}"} · 结果 {entry.result || "—"}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </CardContent>

      {/* 签发令牌：明文只在创建成功时展示一次 */}
      <Dialog open={createOpen} onOpenChange={(open) => !creating && setCreateOpen(open)}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>签发访问令牌</DialogTitle>
            <DialogDescription>令牌明文只在签发成功后显示一次，服务端只保存 SHA-256。</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="mcp-token-name">名称</FieldLabel>
              <Input
                id="mcp-token-name"
                value={form.name}
                placeholder="例如 ci-runner"
                onChange={(e) => setForm({ ...form, name: e.target.value })}
              />
            </Field>
            <Field>
              <FieldLabel>权限范围</FieldLabel>
              <div className="space-y-2">
                {SCOPES.map((scope) => (
                  <label key={scope.value} className="flex items-start gap-2 text-sm">
                    <Checkbox
                      className="mt-0.5"
                      checked={form.scopes.includes(scope.value)}
                      onCheckedChange={(v) =>
                        setForm({
                          ...form,
                          scopes: v === true
                            ? [...form.scopes, scope.value]
                            : form.scopes.filter((s) => s !== scope.value),
                        })
                      }
                    />
                    <span>
                      <code>{scope.label}</code> <span className="text-muted-foreground">{scope.hint}</span>
                    </span>
                  </label>
                ))}
              </div>
              <FieldDescription>至少选一项；工具只有在令牌带对应 scope 时才可见、可调用。</FieldDescription>
            </Field>
            <div className="grid grid-cols-3 gap-3">
              <Field>
                <FieldLabel htmlFor="mcp-token-days">有效期（天）</FieldLabel>
                <Input
                  id="mcp-token-days"
                  type="number"
                  min={0}
                  value={form.days}
                  onChange={(e) => setForm({ ...form, days: e.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="mcp-token-active">并发任务上限</FieldLabel>
                <Input
                  id="mcp-token-active"
                  type="number"
                  min={0}
                  value={form.maxActive}
                  onChange={(e) => setForm({ ...form, maxActive: e.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="mcp-token-hourly">每小时建任务上限</FieldLabel>
                <Input
                  id="mcp-token-hourly"
                  type="number"
                  min={0}
                  value={form.maxHourly}
                  onChange={(e) => setForm({ ...form, maxHourly: e.target.value })}
                />
              </Field>
            </div>
            <FieldDescription>0 表示不限。有效期 0 = 永不过期。</FieldDescription>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)} disabled={creating}>
              取消
            </Button>
            <Button onClick={() => void create()} disabled={creating || !form.name.trim() || form.scopes.length === 0}>
              {creating ? "签发中…" : "签发"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 一次性明文展示 */}
      <Dialog open={!!createdToken} onOpenChange={(open) => !open && setCreatedToken(null)}>
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>令牌已签发</DialogTitle>
            <DialogDescription>复制保存，关闭后无法再次查看明文。</DialogDescription>
          </DialogHeader>
          <div className="flex items-center gap-2">
            <code className="flex-1 break-all rounded bg-muted px-2 py-2 text-xs">{createdToken}</code>
            <Button size="sm" variant="outline" onClick={() => void copy(createdToken ?? "")}>
              <CopyIcon /> 复制
            </Button>
          </div>
          <DialogFooter>
            <Button onClick={() => setCreatedToken(null)}>我已保存</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!confirm} onOpenChange={(open) => !open && setConfirm(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{confirm?.action === "revoke" ? "吊销令牌" : "删除令牌"}</DialogTitle>
            <DialogDescription>
              {confirm?.action === "revoke"
                ? `吊销后「${confirm?.token.name}」立即无法调用 /mcp，操作不可撤销。`
                : `删除后「${confirm?.token.name}」立即失效；调用审计记录会保留。`}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConfirm(null)}>
              取消
            </Button>
            <Button variant="destructive" onClick={() => void applyConfirm()}>
              确认{confirm?.action === "revoke" ? "吊销" : "删除"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}
