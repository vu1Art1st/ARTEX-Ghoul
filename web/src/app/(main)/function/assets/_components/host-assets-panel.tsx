"use client";

// B7 适配层（非源文件）：把移植的 HostAssets/TaskTabs/TaskManager 组合成主机分区面板，
// 接入本仓库既有 assets 页与 api。行为对齐源资产页：任务过滤条 + 内网/外网三态 +
// 行内展开（凭据/服务明细/发现）+ 勾选批量删除 + 任务管理抽屉。
import * as React from "react";

import { ListChecksIcon, Loader2Icon, RefreshCwIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";
import type { AssetHostRow, Task } from "@/lib/types";

import { HostAssets } from "./host-assets";
import { TaskManager } from "./task-manager";
import { TaskTabs } from "./task-tabs";

export function HostAssetsPanel({ refreshKey = 0, onChanged }: { refreshKey?: number; onChanged?: () => void }) {
  const [tasks, setTasks] = React.useState<Task[]>([]);
  const [taskID, setTaskID] = React.useState("");
  const [intranet, setIntranet] = React.useState<boolean | undefined>(undefined);
  const [rows, setRows] = React.useState<AssetHostRow[]>([]);
  const [total, setTotal] = React.useState(0);
  const [loading, setLoading] = React.useState(false);
  const [page, setPage] = React.useState(0);
  const [selectedKey, setSelectedKey] = React.useState<string | null>(null);
  const [selection, setSelection] = React.useState<Set<string>>(new Set());
  const [manageOpen, setManageOpen] = React.useState(false);
  const size = 50;

  const loadTasks = React.useCallback(() => {
    api
      .tasks()
      .then((r) => setTasks(r.tasks))
      .catch(() => {
        /* 忽略瞬时失败，保留旧列表 */
      });
  }, []);

  const load = React.useCallback(() => {
    setLoading(true);
    api
      .hostAssets("", "", size, page * size, taskID, intranet)
      .then((r) => {
        setRows(r.hosts);
        setTotal(r.total);
      })
      .catch((e) => toast.error("加载主机资产失败：" + (e as Error).message))
      .finally(() => setLoading(false));
  }, [page, taskID, intranet]);

  React.useEffect(() => {
    loadTasks();
  }, [loadTasks]);
  React.useEffect(() => {
    load();
  }, [load, refreshKey]);

  const toggleRow = (row: AssetHostRow) => {
    setSelection((prev) => {
      const next = new Set(prev);
      if (next.has(row.key)) next.delete(row.key);
      else next.add(row.key);
      return next;
    });
  };
  const toggleAll = (all: AssetHostRow[]) => {
    setSelection((prev) => {
      const allSelected = all.every((r) => prev.has(r.key));
      if (allSelected) return new Set();
      return new Set(all.map((r) => r.key));
    });
  };
  const selectedAssetIDs = () => {
    const ids = new Set<number>();
    for (const r of rows) {
      if (selection.has(r.key)) r.asset_ids.forEach((id) => ids.add(id));
    }
    return Array.from(ids);
  };
  const removeSelected = async () => {
    const ids = selectedAssetIDs();
    if (ids.length === 0) return;
    try {
      const res = await api.deleteAssets(ids);
      toast.success(`已删除 ${res.deleted} 条资产`);
      setSelection(new Set());
      setSelectedKey(null);
      load();
      onChanged?.();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <TaskTabs
          tasks={tasks}
          value={taskID}
          onChange={(id) => {
            setTaskID(id);
            setPage(0);
            setSelection(new Set());
          }}
        />
        <div className="ml-auto flex items-center gap-1">
          {(
            [
              { label: "全部", value: undefined },
              { label: "内网", value: true },
              { label: "外网", value: false },
            ] as const
          ).map((opt) => (
            <Button
              key={opt.label}
              size="sm"
              variant={intranet === opt.value ? "default" : "outline"}
              onClick={() => {
                setIntranet(opt.value);
                setPage(0);
                setSelection(new Set());
              }}
            >
              {opt.label}
            </Button>
          ))}
        </div>
        <Button size="sm" variant="outline" onClick={load} disabled={loading}>
          {loading ? <Loader2Icon className="size-3 animate-spin" /> : <RefreshCwIcon className="size-3" />}
          刷新
        </Button>
        <Button size="sm" variant="outline" onClick={() => setManageOpen(true)}>
          <ListChecksIcon className="size-3" />
          任务管理
        </Button>
        {selection.size > 0 && (
          <Button size="sm" variant="destructive" onClick={() => void removeSelected()}>
            <Trash2Icon className="size-3" />
            删除已选（{selection.size}）
          </Button>
        )}
      </div>
      <HostAssets
        rows={rows}
        selectedKey={selectedKey}
        onSelect={setSelectedKey}
        selection={{ selected: selection, onToggle: toggleRow, onToggleAll: toggleAll }}
      />
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>
          共 {total} 台主机 · 第 {page + 1} 页
        </span>
        <div className="flex gap-2">
          <Button size="sm" variant="outline" disabled={page <= 0} onClick={() => setPage((p) => Math.max(0, p - 1))}>
            上一页
          </Button>
          <Button size="sm" variant="outline" disabled={(page + 1) * size >= total} onClick={() => setPage((p) => p + 1)}>
            下一页
          </Button>
        </div>
      </div>
      <TaskManager
        open={manageOpen}
        onOpenChange={setManageOpen}
        tasks={tasks}
        onChanged={() => {
          loadTasks();
          load();
        }}
      />
    </div>
  );
}
