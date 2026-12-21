"use client";

// ArtifactGallery（Ported from chu0119/Pojun@53d480c server/artifacts.go +
// web/src/app/(main)/function/tasks/detail/_tabs/overview-tab.tsx TaskArtifactsCard）：
// 任务证据附件：图片缩略图/文档分页预览/数据文件在线表格、批量归属漏洞、
// 智能关联、扫描补登记、删除与证据包导出。

import * as React from "react";

import {
  BugIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  DownloadIcon,
  ImageIcon,
  ImageOffIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ArtifactDataViewerDialog } from "@/components/artifact-data-viewer";
import { ZoomableImageDialog } from "@/components/zoomable-image-dialog";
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
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api } from "@/lib/api";
import type { Finding, TaskArtifact } from "@/lib/types";

type ArtifactFilter = "all" | "image" | "document" | "data" | "file";

function fmtSize(n: number) {
  return n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)}MB` : `${Math.max(1, Math.round(n / 1024))}KB`;
}

const isDoc = (a: TaskArtifact) =>
  ["document", "spreadsheet", "presentation", "pdf"].includes(a.kind) ||
  /\.(docx?|xlsx?|pptx?|pdf|odt|ods|odp|rtf)$/i.test(a.name);
const isDataFile = (a: TaskArtifact) =>
  ["data", "log"].includes(a.kind) || /\.(json|jsonl|ndjson|csv|tsv|txt|log|out|diff)$/i.test(a.name);

function docLabel(a: TaskArtifact) {
  const ext = (a.name.split(".").pop() || "").toLowerCase();
  if (["doc", "docx", "odt", "rtf"].includes(ext) || a.kind === "document") return "Word";
  if (["xls", "xlsx", "ods", "csv"].includes(ext) || a.kind === "spreadsheet") return "Excel/CSV";
  if (["ppt", "pptx", "odp"].includes(ext) || a.kind === "presentation") return "PPT";
  if (ext === "pdf" || a.kind === "pdf") return "PDF";
  return a.kind;
}

export function ArtifactGallery({
  taskId,
  active = true,
  findingId,
}: {
  taskId: string;
  /** 仅当所在 Tab 激活时拉取，避免隐藏 Tab 空转轮询。 */
  active?: boolean;
  /** 可选：只展示归属于该漏洞（以及任务级）的证据；0/缺省 = 全部。 */
  findingId?: number;
}) {
  const [allList, setAllList] = React.useState<TaskArtifact[]>([]);
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState("");
  const [scanning, setScanning] = React.useState(false);
  const [preview, setPreview] = React.useState<TaskArtifact | null>(null);
  const [dataPreview, setDataPreview] = React.useState<TaskArtifact | null>(null);
  const [docPreview, setDocPreview] = React.useState<{ artifact: TaskArtifact; page: number } | null>(null);
  const [broken, setBroken] = React.useState<Record<number, boolean>>({});
  const [selected, setSelected] = React.useState<number[]>([]);
  const [findings, setFindings] = React.useState<Finding[]>([]);
  const [assignTo, setAssignTo] = React.useState("0");
  const [assigning, setAssigning] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = React.useState(false);
  const [autoBinding, setAutoBinding] = React.useState(false);
  const [filter, setFilter] = React.useState<ArtifactFilter>("all");

  const reload = React.useCallback(async () => {
    try {
      const items = await api.taskArtifacts(taskId);
      setAllList(items);
      setError("");
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoaded(true);
    }
  }, [taskId]);

  React.useEffect(() => {
    if (!active) return;
    let alive = true;
    api
      .taskArtifacts(taskId)
      .then((items) => {
        if (!alive) return;
        setAllList(items);
        setError("");
      })
      .catch((e) => {
        if (alive) setError((e as Error).message);
      })
      .finally(() => {
        if (alive) setLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [active, taskId]);

  React.useEffect(() => {
    if (!active) return;
    let alive = true;
    api
      .findings(taskId)
      .then((fs) => {
        if (alive) setFindings(fs);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [active, taskId]);

  // 有文档在生成时自动轮询，完成后无需手动刷新。
  React.useEffect(() => {
    if (!active || !allList.some((a) => a.preview_state === "pending")) return;
    const t = window.setInterval(() => {
      void reload();
    }, 4000);
    return () => window.clearInterval(t);
  }, [active, allList, reload]);

  const list = findingId ? allList.filter((a) => !a.finding_id || a.finding_id === findingId) : allList;

  const findingOptions = findings
    .filter((f) => f.finding_id && /^\d+$/.test(String(f.finding_id)))
    .map((f) => ({ id: String(f.finding_id), label: `#${f.finding_id} ${f.name || f.vulnclass}` }));

  const images = list.filter((a) => a.kind === "image");
  const documents = list.filter((a) => a.kind !== "image" && isDoc(a) && !isDataFile(a));
  const dataFiles = list.filter((a) => a.kind !== "image" && isDataFile(a));
  const files = list.filter((a) => a.kind !== "image" && !isDoc(a) && !isDataFile(a));

  const toggleSelected = (id: number) =>
    setSelected((cur) => (cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]));

  const scan = async () => {
    setScanning(true);
    try {
      const r = await api.scanTaskArtifacts(taskId);
      toast.success(`已补登记 ${r.added} 张（跳过 ${r.skipped}，超出 ${r.truncated}）`);
      await reload();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setScanning(false);
    }
  };

  const autoBind = async () => {
    setAutoBinding(true);
    try {
      const r = await api.artifactsAutoBind(taskId);
      if (r.bound > 0) {
        toast.success(
          `智能关联：${r.bound} 条数据证据已归属到漏洞${r.skipped ? `（${r.skipped} 条歧义/无主机特征跳过）` : ""}`,
        );
        await reload();
      } else {
        toast.info("没有可自动归属的数据证据（无主机特征或多漏洞歧义，已跳过）");
      }
    } catch (e) {
      toast.error(`智能关联失败：${(e as Error).message}`);
    } finally {
      setAutoBinding(false);
    }
  };

  const applyAssignment = async () => {
    if (selected.length === 0) return;
    setAssigning(true);
    try {
      for (const id of selected) {
        await api.updateTaskArtifact(taskId, id, Number(assignTo));
      }
      toast.success(`已更新 ${selected.length} 项归属`);
      setSelected([]);
      await reload();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setAssigning(false);
    }
  };

  const deleteSelected = async () => {
    if (selected.length === 0) return;
    setDeleting(true);
    try {
      let freed = 0;
      for (const id of selected) {
        const r = await api.deleteTaskArtifact(taskId, id);
        freed += r.freed_bytes ?? 0;
      }
      toast.success(`已删除 ${selected.length} 项附件，释放 ${(freed / (1024 * 1024)).toFixed(1)} MB`);
      setSelected([]);
      await reload();
    } catch (e) {
      toast.error(`删除失败：${(e as Error).message}`);
      await reload();
    } finally {
      setDeleting(false);
      setConfirmDeleteOpen(false);
    }
  };

  const regeneratePreview = async (a: TaskArtifact) => {
    try {
      await api.regenerateArtifactPreview(taskId, a.id);
      toast.success("已提交预览生成，稍后自动刷新");
      await reload();
    } catch (e) {
      toast.error((e as Error).message);
    }
  };

  const thumbUrl = (id: number) => `${api.artifactUrl(taskId, id)}?thumb=1`;
  const fullUrl = (id: number) => api.artifactUrl(taskId, id);
  const downloadUrl = (id: number) => `${api.artifactUrl(taskId, id)}?download=1`;
  const previewUrl = (id: number, page: number) => api.artifactPreviewUrl(taskId, id, page);

  const filterChips: { key: ArtifactFilter; label: string }[] = [
    { key: "all", label: `全部 ${list.length}` },
    { key: "image", label: `图片 ${images.length}` },
    { key: "document", label: `文档 ${documents.length}` },
    { key: "data", label: `数据 ${dataFiles.length}` },
    { key: "file", label: `其他 ${files.length}` },
  ];
  const visibleIDs =
    filter === "image"
      ? images.map((a) => a.id)
      : filter === "document"
        ? documents.map((a) => a.id)
        : filter === "data"
          ? dataFiles.map((a) => a.id)
          : filter === "file"
            ? files.map((a) => a.id)
            : list.map((a) => a.id);
  const selectVisible = () => setSelected((cur) => Array.from(new Set([...cur, ...visibleIDs])));

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle className="flex flex-wrap items-center gap-2 text-base">
            <ImageIcon className="size-4 text-primary" /> 证据附件（{list.length}）
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <Button size="sm" variant="ghost" disabled={scanning || autoBinding} onClick={() => void autoBind()}>
                {autoBinding ? "关联中…" : "智能关联"}
              </Button>
              <Button size="sm" variant="ghost" disabled={scanning} onClick={() => void scan()}>
                {scanning ? "扫描中…" : "扫描补登记"}
              </Button>
              {list.length > 0 && (
                <Button size="sm" variant="outline" asChild>
                  <a href={api.artifactsExportUrl(taskId)}>下载证据包</a>
                </Button>
              )}
            </div>
          </CardTitle>
          <CardDescription>
            截图与数据样本来自任务执行过程，全部明文保真展示。数据类证据（JSON/CSV/日志等）点「查看数据」可在线阅读；
            文档可生成分页预览；勾选可批量归属到漏洞，归属后只在该漏洞详情与单漏洞报告中出现。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {error && (
            <p className="text-destructive text-sm">
              读取失败：{error}
              {error.includes("404") ? "（请先在系统设置开启 task_artifacts_enabled）" : ""}
            </p>
          )}
          {!loaded && !error && <p className="text-muted-foreground text-sm">加载中…</p>}
          {loaded && !error && list.length === 0 && (
            <p className="text-muted-foreground text-sm">
              暂无证据附件。可点右上「扫描补登记」把历史任务已抓到的文件纳入证据库；新任务会由 worker 在取证时自动登记。
            </p>
          )}
          {selected.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/30 px-3 py-2 text-sm">
              <span className="font-medium">已选 {selected.length} 项</span>
              {findingId ? null : (
                <Select value={assignTo} onValueChange={setAssignTo}>
                  <SelectTrigger size="sm" className="max-w-[22rem]">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    <SelectGroup>
                      <SelectItem value="0">任务级（不归属漏洞）</SelectItem>
                      {findingOptions.map((f) => (
                        <SelectItem key={f.id} value={f.id}>
                          {f.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              )}
              {findingId ? null : (
                <Button size="sm" disabled={assigning} onClick={() => void applyAssignment()}>
                  {assigning ? "保存中…" : "应用归属"}
                </Button>
              )}
              <Button size="sm" variant="destructive" disabled={deleting} onClick={() => setConfirmDeleteOpen(true)}>
                <Trash2Icon className="size-3.5" /> 删除所选
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setSelected([])}>
                清空
              </Button>
            </div>
          )}
          {list.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {filterChips.map((c) => (
                <Button
                  key={c.key}
                  size="sm"
                  variant={filter === c.key ? "default" : "outline"}
                  onClick={() => setFilter(c.key)}
                >
                  {c.label}
                </Button>
              ))}
              <Button size="sm" variant="ghost" onClick={selectVisible}>
                全选当前
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setSelected([])}>
                清空
              </Button>
            </div>
          )}
          {(filter === "all" || filter === "image") && images.length > 0 && (
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 lg:grid-cols-6">
              {images.map((a) => (
                <div key={a.id} className="relative">
                  <button
                    type="button"
                    onClick={() => setPreview(a)}
                    className="group relative aspect-square w-full overflow-hidden rounded-md border bg-muted/40 text-left"
                    title={a.note || a.name}
                  >
                    {broken[a.id] ? (
                      <span className="flex h-full w-full flex-col items-center justify-center gap-1 p-2 text-center text-[11px] text-muted-foreground">
                        <ImageOffIcon className="size-5" />
                        无法预览
                        <span className="line-clamp-2 break-all">{a.name}</span>
                      </span>
                    ) : (
                      // eslint-disable-next-line @next/next/no-img-element
                      <img
                        src={thumbUrl(a.id)}
                        alt={a.note || a.name}
                        loading="lazy"
                        onError={() => setBroken((b) => ({ ...b, [a.id]: true }))}
                        className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-105"
                      />
                    )}
                    <span className="pointer-events-none absolute inset-x-0 bottom-0 line-clamp-1 bg-black/55 px-1.5 py-0.5 text-[10px] text-white">
                      {a.finding_id ? `#${a.finding_id} · ` : ""}
                      {a.note || a.name}
                    </span>
                  </button>
                  <label className="absolute top-1.5 left-1.5 z-10 flex size-5 cursor-pointer items-center justify-center rounded bg-black/55">
                    <input
                      type="checkbox"
                      aria-label={`选择 ${a.name}`}
                      className="size-3.5 accent-primary"
                      checked={selected.includes(a.id)}
                      onChange={() => toggleSelected(a.id)}
                    />
                  </label>
                </div>
              ))}
            </div>
          )}
          {(filter === "all" || filter === "document") && documents.length > 0 && (
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
              {documents.map((a) => {
                const ready = a.preview_state === "ready" && (a.preview_pages ?? 0) > 0;
                const stateText =
                  a.preview_state === "pending"
                    ? "预览生成中…"
                    : a.preview_state === "failed"
                      ? "预览失败"
                      : a.preview_state === "skipped"
                        ? "未生成预览"
                        : "点击生成预览";
                return (
                  <div key={a.id} className="relative">
                    <button
                      type="button"
                      onClick={() => {
                        if (ready) setDocPreview({ artifact: a, page: 1 });
                        else void regeneratePreview(a);
                      }}
                      className="group relative flex aspect-[3/4] w-full flex-col overflow-hidden rounded-md border bg-muted/40 text-left"
                      title={a.preview_error || a.note || a.name}
                    >
                      {ready ? (
                        // eslint-disable-next-line @next/next/no-img-element
                        <img
                          src={previewUrl(a.id, 1)}
                          alt={a.note || a.name}
                          loading="lazy"
                          className="h-full w-full object-cover object-top transition-transform duration-200 group-hover:scale-105"
                        />
                      ) : (
                        <span className="flex h-full w-full flex-col items-center justify-center gap-1 p-3 text-center text-[11px] text-muted-foreground">
                          <BugIcon className="size-5" />
                          {stateText}
                          {a.preview_error ? <span className="line-clamp-2 break-all">{a.preview_error}</span> : null}
                        </span>
                      )}
                      <span className="pointer-events-none absolute inset-x-0 bottom-0 bg-black/60 px-1.5 py-0.5 text-[10px] text-white">
                        {docLabel(a)}
                        {ready ? ` · ${a.preview_pages} 页` : ""}
                        {a.finding_id ? ` · #${a.finding_id}` : ""}
                        {" · "}
                        {a.name}
                      </span>
                    </button>
                    <label className="absolute top-1.5 left-1.5 z-10 flex size-5 cursor-pointer items-center justify-center rounded bg-black/55">
                      <input
                        type="checkbox"
                        aria-label={`选择 ${a.name}`}
                        className="size-3.5 accent-primary"
                        checked={selected.includes(a.id)}
                        onChange={() => toggleSelected(a.id)}
                      />
                    </label>
                    {!ready && a.preview_state !== "pending" && (
                      <Button
                        size="sm"
                        variant="secondary"
                        className="absolute right-1.5 bottom-7 z-10 h-6 px-2 text-[11px]"
                        onClick={() => void regeneratePreview(a)}
                      >
                        {a.preview_state === "failed" ? "重试" : "生成预览"}
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
          {(filter === "all" || filter === "data") && dataFiles.length > 0 && (
            <div className="flex flex-col divide-y rounded border">
              {dataFiles.map((a) => (
                <div key={a.id} className="flex min-w-0 items-center gap-2 px-3 py-2 text-sm">
                  <input
                    type="checkbox"
                    aria-label={`选择 ${a.name}`}
                    className="size-3.5 shrink-0 accent-primary"
                    checked={selected.includes(a.id)}
                    onChange={() => toggleSelected(a.id)}
                  />
                  <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-muted-foreground text-xs">数据</span>
                  <span className="min-w-0 flex-1 truncate" title={a.note || a.name}>
                    {a.name}
                  </span>
                  {a.finding_id ? <span className="shrink-0 text-muted-foreground text-xs">#{a.finding_id}</span> : null}
                  <span className="shrink-0 text-muted-foreground text-xs">{fmtSize(a.size_bytes)}</span>
                  <Button size="sm" variant="outline" onClick={() => setDataPreview(a)}>
                    查看数据
                  </Button>
                  <Button size="sm" variant="ghost" asChild>
                    <a href={downloadUrl(a.id)}>下载</a>
                  </Button>
                </div>
              ))}
            </div>
          )}
          {(filter === "all" || filter === "file") && files.length > 0 && (
            <div className="flex flex-col divide-y rounded border">
              {files.map((a) => (
                <div key={a.id} className="flex min-w-0 items-center gap-2 px-3 py-2 text-sm">
                  <input
                    type="checkbox"
                    aria-label={`选择 ${a.name}`}
                    className="size-3.5 shrink-0 accent-primary"
                    checked={selected.includes(a.id)}
                    onChange={() => toggleSelected(a.id)}
                  />
                  <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-muted-foreground text-xs">{a.kind}</span>
                  <span className="min-w-0 flex-1 truncate" title={a.note || a.name}>
                    {a.name}
                  </span>
                  {a.finding_id ? <span className="shrink-0 text-muted-foreground text-xs">#{a.finding_id}</span> : null}
                  <span className="shrink-0 text-muted-foreground text-xs">{fmtSize(a.size_bytes)}</span>
                  <Button size="sm" variant="ghost" asChild>
                    <a href={downloadUrl(a.id)}>下载</a>
                  </Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <ZoomableImageDialog
        open={!!preview}
        onClose={() => setPreview(null)}
        src={preview ? fullUrl(preview.id) : ""}
        title={preview?.note || preview?.name || ""}
        description={
          preview
            ? `${preview.name} · ${fmtSize(preview.size_bytes)}${preview.finding_id ? ` · 漏洞 #${preview.finding_id}` : ""}`
            : ""
        }
        downloadUrl={preview ? downloadUrl(preview.id) : ""}
      />
      <ArtifactDataViewerDialog
        taskId={taskId}
        artifact={dataPreview}
        open={!!dataPreview}
        onClose={() => setDataPreview(null)}
      />
      <ZoomableImageDialog
        open={!!docPreview}
        onClose={() => setDocPreview(null)}
        src={docPreview ? previewUrl(docPreview.artifact.id, docPreview.page) : ""}
        title={docPreview?.artifact.note || docPreview?.artifact.name || ""}
        description={
          docPreview
            ? `${docPreview.artifact.name} · 第 ${docPreview.page} / ${docPreview.artifact.preview_pages ?? 0} 页${docPreview.artifact.finding_id ? ` · 漏洞 #${docPreview.artifact.finding_id}` : ""}`
            : ""
        }
        downloadUrl={docPreview ? downloadUrl(docPreview.artifact.id) : ""}
        footer={
          docPreview ? (
            <div className="flex items-center justify-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={docPreview.page <= 1}
                onClick={() => setDocPreview((cur) => (cur ? { ...cur, page: cur.page - 1 } : cur))}
              >
                <ChevronLeftIcon className="size-3.5" /> 上一页
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={docPreview.page >= (docPreview.artifact.preview_pages ?? 1)}
                onClick={() => setDocPreview((cur) => (cur ? { ...cur, page: cur.page + 1 } : cur))}
              >
                下一页 <ChevronRightIcon className="size-3.5" />
              </Button>
            </div>
          ) : null
        }
      />

      <AlertDialog open={confirmDeleteOpen} onOpenChange={setConfirmDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除 {selected.length} 项证据附件？</AlertDialogTitle>
            <AlertDialogDescription>
              记录与落盘文件都会删除，报告中的对应引用会失效，不可恢复。若只是为了释放配额，优先删除大体积且已过验证期的样本。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={deleting}
              variant="destructive"
              onClick={(e) => {
                e.preventDefault();
                void deleteSelected();
              }}
            >
              {deleting ? "删除中…" : "确认删除"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

// 兼容旧名（Pojun overview-tab 的任务证据卡片）。
export const TaskArtifactsCard = ArtifactGallery;
