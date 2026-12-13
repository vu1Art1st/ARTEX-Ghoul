"use client";

// 改编自 RuoJi6/ARTEX@c556195 server/system_backup.go 对应的设置面板（P21）：
// 导出常开；恢复必须先勾选确认，且服务端要求 GHOUL_RESTORE=on 才受理。

import { useCallback, useEffect, useRef, useState } from "react";

import { DownloadIcon, HardDriveDownloadIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react";
import { toast } from "sonner";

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
import { api } from "@/lib/api";
import type { BackupRestoreResult } from "@/lib/types";

function formatTime(iso?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString("zh-CN", { hour12: false });
}

export function BackupCard() {
  const [pending, setPending] = useState(false);
  const [lastRestore, setLastRestore] = useState<BackupRestoreResult | null>(null);
  const [exporting, setExporting] = useState(false);
  const [file, setFile] = useState<File | null>(null);
  const [confirmed, setConfirmed] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    try {
      const status = await api.backupStatus();
      setPending(status.pending);
      setLastRestore(status.last_restore);
    } catch {
      // 状态读取失败不阻塞导出/恢复按钮的可用性判断。
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const doExport = async () => {
    setExporting(true);
    try {
      await api.backupExport();
      toast.success("备份包已开始下载");
    } catch (e) {
      const msg = (e as Error).message;
      toast.error(
        msg.includes("backup_active_tasks") || msg.includes("运行中")
          ? "存在运行中或排队中的任务，请先暂停任务后再导出备份"
          : `导出失败：${msg}`,
      );
    } finally {
      setExporting(false);
    }
  };

  const doRestore = async () => {
    if (!file || !confirmed) return;
    setUploading(true);
    try {
      const res = await api.backupRestore(file);
      toast.success(`备份已接收（${res.version ?? "未知版本"}），服务重启后完成替换`);
      setFile(null);
      setConfirmed(false);
      setConfirmOpen(false);
      if (inputRef.current) inputRef.current.value = "";
      await load();
    } catch (e) {
      const msg = (e as Error).message;
      toast.error(
        msg.includes("恢复功能未启用")
          ? "服务端未启用恢复：设置 GHOUL_RESTORE=on 后重启再试"
          : `恢复失败：${msg}`,
      );
    } finally {
      setUploading(false);
    }
  };

  return (
    <Card className="mb-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <HardDriveDownloadIcon className="size-4" />
          备份与迁移
        </CardTitle>
        <CardDescription>
          导出为单个 <code>.tar.zst</code>（数据库各表 COPY 数据 + 数据目录 + skill 目录 + manifest），
          可在另一台机器上恢复。导出前必须没有运行中/排队任务；恢复会在下次启动、任何组件打开数据之前替换数据，
          因此需要服务端设置 <code>GHOUL_RESTORE=on</code>。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={() => void doExport()} disabled={exporting}>
            <DownloadIcon /> {exporting ? "导出中…" : "下载备份"}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => void load()}>
            <RefreshCwIcon /> 刷新状态
          </Button>
          {pending && (
            <span className="text-xs text-amber-600">已上传待恢复备份：重启后应用</span>
          )}
        </div>

        <div className="space-y-2 rounded-md border p-3">
          <span className="text-sm font-medium">从备份恢复</span>
          <input
            ref={inputRef}
            type="file"
            accept=".zst,.tar.zst,application/zstd"
            className="block w-full text-xs"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
          <label className="flex items-start gap-2 text-xs text-muted-foreground">
            <Checkbox
              className="mt-0.5"
              checked={confirmed}
              onCheckedChange={(v) => setConfirmed(v === true)}
            />
            <span>
              我已知晓：恢复会<strong>整体替换当前数据库与数据目录</strong>，未备份的改动不可找回；服务会在完成后自动重启。
            </span>
          </label>
          <Button
            size="sm"
            variant="destructive"
            disabled={!file || !confirmed || uploading}
            onClick={() => setConfirmOpen(true)}
          >
            {uploading ? "上传中…" : "上传并恢复"}
          </Button>
        </div>

        {lastRestore && (
          <div className="flex items-start gap-2 text-xs">
            {lastRestore.applied ? (
              <span className="text-muted-foreground">
                上次恢复成功：{formatTime(lastRestore.at)}（来源版本 {lastRestore.source_version ?? "未知"}，
                备份创建于 {formatTime(lastRestore.backup_created_at)}）
              </span>
            ) : (
              <span className="flex items-start gap-1 text-destructive">
                <TriangleAlertIcon className="mt-0.5 size-3.5" />
                上次恢复未完成：{lastRestore.error ?? "未知原因"}
              </span>
            )}
          </div>
        )}
      </CardContent>

      <Dialog open={confirmOpen} onOpenChange={(open) => !uploading && setConfirmOpen(open)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>确认恢复备份</DialogTitle>
            <DialogDescription>
              {file ? `将上传「${file.name}」。` : ""}恢复会替换当前全部数据并重启服务，确认继续？
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConfirmOpen(false)}>
              取消
            </Button>
            <Button variant="destructive" onClick={() => void doRestore()} disabled={!confirmed}>
              确认上传
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}
