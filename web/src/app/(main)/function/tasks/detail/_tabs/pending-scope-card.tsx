"use client";

// Ported from vu1Art1st/artex-ymh@48adc7f web/src/app/(main)/function/tasks/detail/_tabs/overview-tab.tsx
// 待授权网段：引擎在授权边界外反复探测到的网段，批准 = 写入任务 scope（guard 现查
// 即时放行），忽略 = 不再提示。空态不渲染本卡片。

import * as React from "react";
import { NetworkIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { PendingScopeRow } from "@/lib/types";

export function PendingScopeCard({
  taskId,
  onApproved,
}: {
  taskId: string;
  onApproved?: () => void;
}) {
  const [rows, setRows] = React.useState<PendingScopeRow[]>([]);
  const [deciding, setDeciding] = React.useState<Set<number>>(new Set());

  const load = React.useCallback(async () => {
    try {
      setRows(await api.pendingScope(taskId));
    } catch {
      // 瞬时错误：下次轮询重试；无数据时区块不渲染
    }
  }, [taskId]);

  React.useEffect(() => {
    void load();
    const t = setInterval(load, 15_000);
    return () => clearInterval(t);
  }, [load]);

  const decide = async (row: PendingScopeRow, action: "approve" | "dismiss") => {
    setDeciding((prev) => new Set(prev).add(row.id));
    try {
      await api.decidePendingScope(row.id, action);
      if (action === "approve") {
        toast.success(`已批准 ${row.value} 加入测试范围`);
        onApproved?.();
      } else {
        toast.success(`已忽略 ${row.value}`);
      }
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "操作失败");
      await load().catch(() => {});
    } finally {
      setDeciding((prev) => {
        const next = new Set(prev);
        next.delete(row.id);
        return next;
      });
    }
  };

  if (rows.length === 0) return null;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <NetworkIcon className="size-4 text-amber-500" /> 待授权网段
          <span className="text-muted-foreground text-xs font-normal">
            （边界外探测到的网段，批准后放行，共 {rows.length} 条）
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-1.5">
        {rows.map((row) => (
          <div key={row.id} className="flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-sm">
            <span className="bg-muted text-muted-foreground shrink-0 rounded px-1.5 py-0.5 text-xs">
              {row.kind || "网段"}
            </span>
            <span className="min-w-0 flex-1 truncate font-mono text-xs" title={row.value}>
              {row.value}
            </span>
            <span className="text-muted-foreground shrink-0 text-xs tabular-nums">命中 {row.hits} 次</span>
            <span className="text-muted-foreground shrink-0 text-xs">
              最近 {row.last_seen ? new Date(row.last_seen).toLocaleString("zh-CN") : "—"}
            </span>
            <Button
              size="sm"
              variant="outline"
              className="h-7 shrink-0"
              disabled={deciding.has(row.id)}
              onClick={() => void decide(row, "approve")}
            >
              批准扩 scope
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="h-7 shrink-0"
              disabled={deciding.has(row.id)}
              onClick={() => void decide(row, "dismiss")}
            >
              忽略
            </Button>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}
