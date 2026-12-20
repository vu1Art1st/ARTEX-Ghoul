"use client";

// Ported from IcebergN2026/artex-ld@f89a374 web/src/app/(main)/function/tasks/detail/_tabs/review-panel.tsx
// 适配说明：本仓库页面结构不同（单文件 api.ts + 独立 tab 组件），按能力片段落地：
// 待审列表（预审建议/驳回理由/预选执行器/替代血缘）+ 人工批准/驳回（驳回必填理由）
// + 与 review agent 的对话消息（只读展示，写动作仍需服务端确认卡）。
import * as React from "react";

import { CheckIcon, Loader2Icon, MessageSquareIcon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { ReviewIntent, ReviewMessage } from "@/lib/types";

export function ReviewTab({ taskId, reviewEnabled }: { taskId: string; reviewEnabled: boolean }) {
  const [intents, setIntents] = React.useState<ReviewIntent[]>([]);
  const [messages, setMessages] = React.useState<ReviewMessage[]>([]);
  const [reasons, setReasons] = React.useState<Record<number, string>>({});
  const [busy, setBusy] = React.useState<number | null>(null);
  const [chat, setChat] = React.useState("");
  const [sending, setSending] = React.useState(false);
  const [loading, setLoading] = React.useState(false);

  const load = React.useCallback(async () => {
    if (!reviewEnabled) return;
    setLoading(true);
    try {
      const [proposed, msgs] = await Promise.all([api.reviewProposed(taskId), api.reviewMessages(taskId)]);
      setIntents(proposed.intents ?? []);
      setMessages(msgs.messages ?? []);
    } catch (error) {
      toast.error("加载审核数据失败：" + (error as Error).message);
    } finally {
      setLoading(false);
    }
  }, [taskId, reviewEnabled]);

  React.useEffect(() => {
    void load();
    if (!reviewEnabled) return;
    const timer = window.setInterval(() => {
      void load();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [load, reviewEnabled]);

  if (!reviewEnabled) {
    return (
      <div className="rounded-md border border-dashed p-6 text-sm text-muted-foreground">
        该任务未开启意图审核（review_enabled=false）。在任务创建时或任务设置里开启后，待审意图会出现在这里。
      </div>
    );
  }

  const approve = async (intent: ReviewIntent) => {
    setBusy(intent.id);
    try {
      await api.approveReviewIntent(taskId, intent.id, intent.content_version);
      toast.success(`意图 #${intent.id} 已批准放行`);
      await load();
    } catch (error) {
      toast.error("批准失败：" + (error as Error).message);
      await load();
    } finally {
      setBusy(null);
    }
  };

  const reject = async (intent: ReviewIntent) => {
    const reason = (reasons[intent.id] ?? "").trim();
    if (!reason) {
      toast.error("驳回理由必填");
      return;
    }
    setBusy(intent.id);
    try {
      await api.rejectReviewIntent(taskId, intent.id, reason, intent.content_version);
      toast.success(`意图 #${intent.id} 已驳回，退回 planner 修订`);
      setReasons((prev) => ({ ...prev, [intent.id]: "" }));
      await load();
    } catch (error) {
      toast.error("驳回失败：" + (error as Error).message);
      await load();
    } finally {
      setBusy(null);
    }
  };

  const sendChat = async () => {
    const message = chat.trim();
    if (!message) return;
    setSending(true);
    try {
      await api.reviewChat(taskId, message);
      setChat("");
      toast.success("已提交给 review agent");
      await load();
    } catch (error) {
      toast.error("发送失败：" + (error as Error).message);
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader className="flex-row items-center justify-between space-y-0">
          <CardTitle className="text-sm">待审意图（{intents.length}）</CardTitle>
          <Button size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
            {loading ? <Loader2Icon className="size-3 animate-spin" /> : "刷新"}
          </Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {intents.length === 0 && <p className="text-sm text-muted-foreground">暂无待审意图。</p>}
          {intents.map((intent) => (
            <div key={intent.id} className="space-y-2 rounded-md border p-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-xs text-muted-foreground">#{intent.id}</span>
                <Badge variant="secondary">优先级 {intent.priority}</Badge>
                {intent.pending_executor && <Badge variant="outline">执行器 {intent.pending_executor}</Badge>}
                {intent.replaces != null && <Badge variant="outline">替代 #{String(intent.replaces)}</Badge>}
                <span className="text-xs text-muted-foreground">版本 {intent.content_version}</span>
              </div>
              <p className="whitespace-pre-wrap text-sm">{intent.summary ?? "（无摘要）"}</p>
              {intent.review_note && (
                <div className="rounded bg-muted px-2 py-1 text-xs">
                  <span className="font-medium">预审/驳回意见：</span>
                  {intent.review_note}
                </div>
              )}
              <Textarea
                rows={2}
                placeholder="驳回理由（驳回必填）"
                value={reasons[intent.id] ?? ""}
                onChange={(e) => setReasons((prev) => ({ ...prev, [intent.id]: e.target.value }))}
              />
              <div className="flex gap-2">
                <Button size="sm" onClick={() => void approve(intent)} disabled={busy === intent.id}>
                  <CheckIcon className="size-3" />
                  批准
                </Button>
                <Button size="sm" variant="destructive" onClick={() => void reject(intent)} disabled={busy === intent.id}>
                  <XIcon className="size-3" />
                  驳回
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-sm">
            <MessageSquareIcon className="size-4" />
            审核对话
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="max-h-[420px] space-y-2 overflow-y-auto rounded-md border p-3">
            {messages.length === 0 && <p className="text-sm text-muted-foreground">暂无消息。</p>}
            {messages.map((m) => (
              <div
                key={m.id}
                className={
                  m.kind === "user"
                    ? "ml-8 rounded-md bg-primary/10 px-3 py-2 text-sm"
                    : m.is_error
                      ? "rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive"
                      : "mr-8 rounded-md bg-muted px-3 py-2 text-sm"
                }
              >
                <div className="mb-1 text-[10px] uppercase tracking-wide text-muted-foreground">
                  {m.kind}
                  {m.worker ? ` · ${m.worker}` : ""}
                </div>
                <div className="whitespace-pre-wrap">{m.detail || m.summary || ""}</div>
              </div>
            ))}
          </div>
          <div className="flex gap-2">
            <Textarea
              rows={2}
              placeholder="向 review agent 提问题或下达审核指令（写动作需人工确认）"
              value={chat}
              onChange={(e) => setChat(e.target.value)}
            />
            <Button onClick={() => void sendChat()} disabled={sending || !chat.trim()}>
              {sending ? <Loader2Icon className="size-3 animate-spin" /> : "发送"}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
