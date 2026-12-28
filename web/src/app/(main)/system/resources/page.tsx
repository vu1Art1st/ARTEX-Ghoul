"use client";

import * as React from "react";

import { RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { ResourceReviewItem, ResourceReviewReport } from "@/lib/types";

const stateLabels: Record<string, string> = {
  active: "运行中",
  releasing: "释放中",
  released: "已释放",
  release_failed: "释放失败",
  release_uncertain: "释放结果未知",
  needs_review: "待归属复核",
  in_flight: "执行中",
  completed: "已完成",
  failed: "已失败",
  unconfirmed: "重启未确认",
};

function stateLabel(value?: string) {
  return value ? (stateLabels[value] ?? value) : "未知";
}

function stateVariant(value?: string): "default" | "secondary" | "destructive" | "outline" {
  if (value === "release_failed" || value === "unconfirmed" || value === "failed") return "destructive";
  if (value === "release_uncertain" || value === "needs_review") return "outline";
  if (value === "released" || value === "completed") return "default";
  return "secondary";
}

export default function ResourcesPage() {
  const [report, setReport] = React.useState<ResourceReviewReport | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState("");
  const [reviewer, setReviewer] = React.useState("operator");
  const [error, setError] = React.useState("");

  const load = React.useCallback(() => {
    setLoading(true);
    api
      .resourceReview()
      .then((r) => {
        setReport(r);
        setError("");
      })
      .catch((e) => setError((e as Error).message))
      .finally(() => setLoading(false));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  const run = async (key: string, action: () => Promise<unknown>, ok: string) => {
    setBusy(key);
    try {
      await action();
      toast.success(ok);
      load();
    } catch (e) {
      toast.error((e as Error).message);
      load();
    } finally {
      setBusy("");
    }
  };

  const actor = reviewer.trim() || "operator";

  const retry = (item: ResourceReviewItem) =>
    run(`retry:${item.id}`, () => api.resourceReviewRetry(item.id, { actor }), "已重试资源释放");

  const resolveAction = (item: ResourceReviewItem, status: "completed" | "failed") => {
    const note = window.prompt("复核说明（可选）", "已核对动作结束") ?? "";
    return run(
      `resolve:${item.id}`,
      () => api.resourceReviewResolve(item.id, { status, reviewer: actor, note }),
      "已确认在途动作状态",
    );
  };

  const resolveResource = (item: ResourceReviewItem, released: boolean) => {
    const note = window.prompt("复核说明（可选）", released ? "确认资源已释放" : "确认需要重试释放") ?? "";
    return run(
      `resolve:${item.id}`,
      () => api.resourceReviewResolve(item.id, { released, reviewer: actor, note }),
      released ? "已确认资源已释放" : "已标记为需要重试",
    );
  };

  const assignOwner = (item: ResourceReviewItem) => {
    const kind = window.prompt("归属类型（如 task / session / system）", "task");
    if (!kind) return;
    const id = window.prompt("归属 ID");
    if (!id) return;
    return run(
      `assign:${item.id}`,
      () => api.resourceReviewAssignOwner(item.id, { owner_kind: kind, owner_id: id, actor }),
      "已登记资源归属",
    );
  };

  const items = report?.unreleased ?? [];
  const stats = report?.stats;

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="font-semibold text-lg">资源复核</h1>
          <p className="text-muted-foreground text-sm">
            锁、执行槽、沙箱容器、代理与后台任务的未回收项；关闭统计展示不影响撤销与预算门。
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            className="h-8 w-40"
            placeholder="复核人"
            value={reviewer}
            onChange={(e) => setReviewer(e.target.value)}
          />
          <Button variant="outline" size="sm" disabled={loading} onClick={load}>
            <RefreshCwIcon className={loading ? "animate-spin" : undefined} /> 刷新
          </Button>
        </div>
      </div>

      {error ? <div className="text-destructive text-sm">加载失败：{error}</div> : null}

      <Card>
        <CardHeader>
          <CardTitle className="text-sm">复核队列（{items.length}）</CardTitle>
          <CardDescription>
            {stats?.display_enabled
              ? `资源 ${stats.total ?? 0} · 成功释放 ${stats.release_successes ?? 0} · 阻塞动作 ${stats.blocked_actions ?? 0} · 已撤销范围 ${stats.revoked_scopes ?? 0} / 权限 ${stats.revoked_permissions ?? 0}`
              : "统计展示已关闭（安全门与复核队列仍生效）"}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className="overflow-auto rounded-md border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>条目</TableHead>
                  <TableHead>类型 / 种类</TableHead>
                  <TableHead>归属 / 负责人</TableHead>
                  <TableHead>最后状态</TableHead>
                  <TableHead>复核入口</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-8 text-center text-muted-foreground text-sm">
                      {loading ? "加载中…" : "当前没有未回收项"}
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((item) => {
                    const key = `${item.type}:${item.id}`;
                    const rowBusy = busy.endsWith(item.id);
                    return (
                      <TableRow key={key}>
                        <TableCell className="max-w-56 truncate font-mono text-xs" title={item.id}>
                          {item.id}
                        </TableCell>
                        <TableCell className="text-xs">
                          {item.type} / {item.kind || "-"}
                        </TableCell>
                        <TableCell className="text-xs">
                          <div className="font-mono">{item.owner}</div>
                          <div className="text-muted-foreground">负责人：{item.responsible}</div>
                        </TableCell>
                        <TableCell className="text-xs">
                          <Badge variant={stateVariant(item.state || item.last_status)}>
                            {stateLabel(item.state || item.last_status)}
                          </Badge>
                          {item.reason ? <div className="mt-1 text-muted-foreground">{item.reason}</div> : null}
                          {item.last_error ? (
                            <div className="mt-1 max-w-60 break-all text-destructive">{item.last_error}</div>
                          ) : null}
                        </TableCell>
                        <TableCell className="max-w-56 truncate font-mono text-xs" title={item.ref}>
                          {item.ref}
                        </TableCell>
                        <TableCell className="text-right">
                          <div className="flex flex-wrap justify-end gap-1">
                            {item.type === "resource" && item.state === "release_failed" ? (
                              <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => retry(item)}>
                                {rowBusy ? "处理中…" : "重试释放"}
                              </Button>
                            ) : null}
                            {item.type === "resource" && item.state === "needs_review" ? (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={busy !== ""}
                                onClick={() => assignOwner(item)}
                              >
                                登记归属
                              </Button>
                            ) : null}
                            {item.type === "resource" && item.state === "release_uncertain" ? (
                              <>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={busy !== ""}
                                  onClick={() => resolveResource(item, true)}
                                >
                                  确认已释放
                                </Button>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={busy !== ""}
                                  onClick={() => resolveResource(item, false)}
                                >
                                  标记需重试
                                </Button>
                              </>
                            ) : null}
                            {item.type === "action" && item.state === "unconfirmed" ? (
                              <>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={busy !== ""}
                                  onClick={() => resolveAction(item, "completed")}
                                >
                                  确认完成
                                </Button>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={busy !== ""}
                                  onClick={() => resolveAction(item, "failed")}
                                >
                                  确认失败
                                </Button>
                              </>
                            ) : null}
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
