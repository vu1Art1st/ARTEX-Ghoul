"use client";

// Ported from RuoJi6/ARTEX@c556195 web/src/app/(main)/function/tasks/detail/_tabs/files-tab.tsx
// 只读任务文件浏览器：目录树 / 最近文件、文本与图片预览、单文件下载与整目录打包下载。
// 后端所有访问都在任务根的 os.Root 内，符号链接与路径穿越一律拒绝，这里没有任何写入面。
import * as React from "react";

import Link from "next/link";

import {
  ChevronRightIcon,
  DownloadIcon,
  FileIcon,
  FolderIcon,
  FolderOpenIcon,
  RefreshCwIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { Task, TaskFileEntry, TaskFileListing, WorkspaceFile } from "@/lib/types";

function fileSize(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 ** 2).toFixed(1)} MiB`;
}

const isImage = (path: string) => /\.(png|jpe?g|webp|gif)$/i.test(path);

function fileUrl(taskID: string, action: "read" | "preview" | "download" | "archive", path = "") {
  const query = action === "archive" ? "" : `?path=${encodeURIComponent(path)}`;
  return `/api/tasks/${encodeURIComponent(taskID)}/files/${action}${query}`;
}

export function FilesTab({ task, active }: { task: Task; active: boolean }) {
  const [mode, setMode] = React.useState<"tree" | "recent">("tree");
  const [dir, setDir] = React.useState("");
  const [listing, setListing] = React.useState<TaskFileListing | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [preview, setPreview] = React.useState<{ path: string; file?: WorkspaceFile; error?: string } | null>(null);
  const generation = React.useRef(0);

  const load = React.useCallback(async () => {
    const seq = ++generation.current;
    setLoading(true);
    setError("");
    try {
      const result = mode === "tree" ? await api.taskFiles(task.id, dir) : await api.taskFilesAll(task.id);
      if (seq === generation.current) setListing(result);
    } catch (err) {
      if (seq === generation.current) setError((err as Error).message);
    } finally {
      if (seq === generation.current) setLoading(false);
    }
  }, [task.id, mode, dir]);

  React.useEffect(() => {
    if (!active) return;
    void load();
  }, [active, load]);

  const openFile = async (path: string) => {
    setPreview({ path });
    try {
      const file = await api.taskFileRead(task.id, path);
      setPreview({ path, file });
    } catch (err) {
      setPreview({ path, error: (err as Error).message });
    }
  };

  const parentDir = (() => {
    if (!dir) return "";
    const idx = dir.lastIndexOf("/");
    return idx > 0 ? dir.slice(0, idx) : "";
  })();

  const entries = listing?.entries ?? [];
  const rows = mode === "tree" ? entries : entries;

  return (
    <div className="flex flex-1 flex-col gap-3 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="inline-flex overflow-hidden rounded-md border">
          <Button
            size="sm"
            variant={mode === "tree" ? "secondary" : "ghost"}
            className="rounded-none"
            onClick={() => setMode("tree")}
          >
            目录树
          </Button>
          <Button
            size="sm"
            variant={mode === "recent" ? "secondary" : "ghost"}
            className="rounded-none"
            onClick={() => setMode("recent")}
          >
            最近文件
          </Button>
        </div>
        {mode === "tree" && (
          <div className="text-muted-foreground flex min-w-0 items-center gap-1 text-xs">
            <button type="button" className="hover:text-foreground" onClick={() => setDir("")}>
              任务根
            </button>
            {dir
              .split("/")
              .filter(Boolean)
              .map((part, idx, all) => {
                const target = all.slice(0, idx + 1).join("/");
                return (
                  <React.Fragment key={target}>
                    <ChevronRightIcon className="size-3" />
                    <button type="button" className="hover:text-foreground truncate" onClick={() => setDir(target)}>
                      {part}
                    </button>
                  </React.Fragment>
                );
              })}
          </div>
        )}
        <div className="ml-auto flex items-center gap-2">
          {listing && (
            <span className="text-muted-foreground text-xs">
              {listing.missing ? "目录尚未生成" : `${listing.total} 项 · ${fileSize(listing.size)}`}
              {listing.truncated ? "（已截断）" : ""}
            </span>
          )}
          <Button size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon data-icon="inline-start" />
            {loading ? "刷新中" : "刷新"}
          </Button>
          <Button size="sm" variant="outline" asChild>
            <a href={fileUrl(task.id, "archive")}>打包下载</a>
          </Button>
        </div>
      </div>

      {error && <p className="text-destructive text-sm">读取失败：{error}</p>}

      {!error && (
        <div className="overflow-hidden rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead className="w-28">大小</TableHead>
                <TableHead className="w-44">修改时间</TableHead>
                <TableHead className="w-20 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {mode === "tree" && dir && (
                <TableRow>
                  <TableCell colSpan={4}>
                    <button type="button" className="text-muted-foreground text-sm" onClick={() => setDir(parentDir)}>
                      ← 返回上级
                    </button>
                  </TableCell>
                </TableRow>
              )}
              {rows.map((entry: TaskFileEntry) => (
                <TableRow key={entry.path}>
                  <TableCell className="max-w-[420px] truncate">
                    {entry.dir ? (
                      <button
                        type="button"
                        className="flex items-center gap-2 text-sm"
                        onClick={() => {
                          setMode("tree");
                          setDir(entry.path);
                        }}
                      >
                        {mode === "recent" ? (
                          <FolderOpenIcon className="text-muted-foreground size-4" />
                        ) : (
                          <FolderIcon className="text-muted-foreground size-4" />
                        )}
                        {mode === "recent" ? entry.path : entry.name}
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="flex items-center gap-2 text-sm hover:underline"
                        onClick={() => void openFile(entry.path)}
                        title={entry.path}
                      >
                        <FileIcon className="text-muted-foreground size-4" />
                        {mode === "recent" ? entry.path : entry.name}
                        {entry.symlink && <span className="text-muted-foreground text-xs">(软链接)</span>}
                      </button>
                    )}
                  </TableCell>
                  <TableCell className="text-muted-foreground text-xs">
                    {entry.dir ? "—" : fileSize(entry.size)}
                  </TableCell>
                  <TableCell className="text-muted-foreground text-xs">
                    {entry.mtime ? new Date(entry.mtime).toLocaleString() : "—"}
                  </TableCell>
                  <TableCell className="text-right">
                    {!entry.dir && (
                      <Button size="icon-sm" variant="ghost" asChild aria-label="下载文件">
                        <a href={fileUrl(task.id, "download", entry.path)}>
                          <DownloadIcon />
                        </a>
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
              {!loading && rows.length === 0 && (
                <TableRow>
                  <TableCell colSpan={4} className="text-muted-foreground py-8 text-center text-sm">
                    {listing?.missing ? "该任务还没有产出文件" : "空目录"}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </div>
      )}

      <p className="text-muted-foreground text-xs">
        只读视图：内容直接来自任务工作目录，路径限制在任务根内（软链接与 <code>..</code> 越界会被拒绝）。
        预览在
        <Link href={`/function/tasks/detail?id=${task.id}`} className="mx-1 underline">
          任务详情
        </Link>
        内打开。
      </p>

      <Dialog open={preview !== null} onOpenChange={(open) => !open && setPreview(null)}>
        <DialogContent className="max-w-4xl">
          <DialogHeader>
            <DialogTitle className="truncate font-mono text-sm">{preview?.path}</DialogTitle>
            <DialogDescription>
              {preview?.file?.binary ? "二进制文件，仅支持图片预览；请下载后查看。" : "只读预览"}
            </DialogDescription>
          </DialogHeader>
          {preview?.error && <p className="text-destructive text-sm">读取失败：{preview.error}</p>}
          {preview?.file && !preview.file.binary && (
            <pre className="bg-muted/40 max-h-[60vh] overflow-auto rounded-md p-3 text-xs whitespace-pre-wrap">
              {preview.file.content}
            </pre>
          )}
          {preview?.file?.binary && isImage(preview.path) && (
            // eslint-disable-next-line @next/next/no-img-element
            <img src={fileUrl(task.id, "preview", preview.path)} alt={preview.path} className="max-h-[60vh] w-auto" />
          )}
          {preview?.file?.too_large && (
            <p className="text-muted-foreground text-sm">文件过大，已跳过内容预览，请直接下载。</p>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
