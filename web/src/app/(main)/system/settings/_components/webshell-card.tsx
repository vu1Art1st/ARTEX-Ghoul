"use client";

import { useCallback, useEffect, useState } from "react";

import { CableIcon, RefreshCwIcon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

type BoolKey =
  | "webshell_enabled"
  | "godzilla_enabled"
  | "godzilla_tls_verify"
  | "payload_factory_enabled"
  | "payload_plaintext_secrets"
  | "tunnel_allow_proxy";

// WebShell 与隧道：Godzilla 会话驱动、JDK17/JAR 解析、Payload Factory 与 suo5 路径。
// 危险能力默认关闭；环境变量显式设置时对应控件锁定并提示「由环境变量覆盖」。
export function WebShellCard() {
  const [loaded, setLoaded] = useState(false);
  const [savingPaths, setSavingPaths] = useState(false);
  const [webshell, setWebshell] = useState(false);
  const [godzilla, setGodzilla] = useState(false);
  const [jarPath, setJarPath] = useState("");
  const [tlsVerify, setTlsVerify] = useState(true);
  const [timeoutSec, setTimeoutSec] = useState("10");
  const [jdk17Dir, setJdk17Dir] = useState("");
  const [payloadFactory, setPayloadFactory] = useState(false);
  const [plaintextSecrets, setPlaintextSecrets] = useState(false);
  const [tunnelProxy, setTunnelProxy] = useState(false);
  const [suo5Path, setSuo5Path] = useState("");
  const [suo5PayloadsDir, setSuo5PayloadsDir] = useState("");
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});

  const apply = useCallback((s: Settings) => {
    setWebshell(!!s.webshell_enabled);
    setGodzilla(!!s.godzilla_enabled);
    setJarPath(s.godzilla_jar ?? "");
    setTlsVerify(s.godzilla_tls_verify !== false);
    setTimeoutSec(String(s.godzilla_timeout ?? 10));
    setJdk17Dir(s.jdk17_dir ?? "");
    setPayloadFactory(!!s.payload_factory_enabled);
    setPlaintextSecrets(!!s.payload_plaintext_secrets);
    setTunnelProxy(!!s.tunnel_allow_proxy);
    setSuo5Path(s.suo5_path ?? "");
    setSuo5PayloadsDir(s.suo5_payloads_dir ?? "");
    setOverrides(s.sophon_env_overrides ?? {});
  }, []);

  const load = useCallback(() => {
    api
      .settings()
      .then(apply)
      .catch((e) => toast.error(`读取 WebShell 设置失败：${(e as Error).message}`))
      .finally(() => setLoaded(true));
  }, [apply]);

  useEffect(load, [load]);

  const locked = (key: string) => !!overrides[key];

  const toggle = (key: BoolKey, value: boolean, setter: (v: boolean) => void) => {
    setter(value);
    api
      .setSettings({ [key]: value } as Partial<Settings>)
      .then(apply)
      .catch((e) => {
        setter(!value);
        toast.error(`保存失败：${(e as Error).message}`);
      });
  };

  const savePaths = () => {
    // 被环境变量锁定的字段不回写数据库，避免把环境值固化到设置里。
    const patch: Partial<Settings> = {};
    if (!locked("godzilla_jar")) patch.godzilla_jar = jarPath.trim();
    if (!locked("godzilla_timeout")) {
      const secs = Number(timeoutSec);
      if (!Number.isInteger(secs) || secs < 1 || secs > 120) {
        toast.error("Godzilla 超时需为 1–120 的整数秒");
        return;
      }
      patch.godzilla_timeout = secs;
    }
    if (!locked("jdk17_dir")) patch.jdk17_dir = jdk17Dir.trim();
    if (!locked("suo5_path")) patch.suo5_path = suo5Path.trim();
    if (!locked("suo5_payloads_dir")) patch.suo5_payloads_dir = suo5PayloadsDir.trim();
    if (Object.keys(patch).length === 0) {
      toast.info("路径与超时设置均由环境变量覆盖，无需保存");
      return;
    }
    setSavingPaths(true);
    api
      .setSettings(patch)
      .then((s) => {
        apply(s);
        toast.success("已保存路径与超时设置");
      })
      .catch((e) => toast.error(`保存失败：${(e as Error).message}`))
      .finally(() => setSavingPaths(false));
  };

  const envHint = (key: string) => (locked(key) ? <span className="text-muted-foreground ml-1 text-xs">由环境变量覆盖</span> : null);

  return (
    <Card className="mb-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <CableIcon className="size-4" />
          WebShell 与隧道
          <Button variant="ghost" size="icon" className="ml-auto size-6" title="刷新设置" onClick={load} disabled={!loaded}>
            <RefreshCwIcon className="size-3.5" />
          </Button>
        </CardTitle>
        <CardDescription>
          Godzilla 会话桥、JDK17/JAR 解析、Payload Factory 与隧道扩展开关。危险能力默认关闭；
          显式设置对应 <code>GHOUL_*</code> 环境变量时，以环境变量为准并锁定此处控件。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-center justify-between gap-4">
          <div className="space-y-0.5">
            <Label htmlFor="webshell-enabled" className="text-sm font-normal">
              WebShell 扩展总开关
            </Label>
            <p className="text-muted-foreground text-xs">
              Godzilla 桥、会话驱动与 Payload Factory 的总门；关闭时保持现有 WebShell 行为不变。
              {envHint("webshell_enabled")}
            </p>
          </div>
          <Switch
            id="webshell-enabled"
            checked={webshell}
            disabled={!loaded || locked("webshell_enabled")}
            onCheckedChange={(v) => toggle("webshell_enabled", v, setWebshell)}
          />
        </div>

        <div className="grid gap-4 border-t pt-4">
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="godzilla-enabled" className="text-sm font-normal">
                Godzilla 会话驱动
              </Label>
              <p className="text-muted-foreground text-xs">
                经 Java 桥（gsl5.jar + JDK17）连接 Godzilla 会话；需先开启总开关。
                {envHint("godzilla_enabled")}
              </p>
            </div>
            <Switch
              id="godzilla-enabled"
              checked={godzilla}
              disabled={!loaded || locked("godzilla_enabled")}
              onCheckedChange={(v) => toggle("godzilla_enabled", v, setGodzilla)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="godzilla-jar" className="text-sm font-normal">
              Godzilla JAR 路径
              {envHint("godzilla_jar")}
            </Label>
            <Input
              id="godzilla-jar"
              className="font-mono text-xs"
              placeholder="留空 = 自动查找 data/tools 或打包目录中的 gsl5.jar"
              value={jarPath}
              disabled={!loaded || locked("godzilla_jar")}
              onChange={(e) => setJarPath(e.target.value)}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="godzilla-tls-verify" className="text-sm font-normal">
                Godzilla 校验 TLS 证书
              </Label>
              <p className="text-muted-foreground text-xs">
                默认开启；仅对自签证书的目标临时关闭。
                {envHint("godzilla_tls_verify")}
              </p>
            </div>
            <Switch
              id="godzilla-tls-verify"
              checked={tlsVerify}
              disabled={!loaded || locked("godzilla_tls_verify")}
              onCheckedChange={(v) => toggle("godzilla_tls_verify", v, setTlsVerify)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="godzilla-timeout" className="text-sm font-normal">
              Godzilla 超时（秒）
              {envHint("godzilla_timeout")}
            </Label>
            <Input
              id="godzilla-timeout"
              type="number"
              min={1}
              max={120}
              className="w-32 font-mono text-xs"
              value={timeoutSec}
              disabled={!loaded || locked("godzilla_timeout")}
              onChange={(e) => setTimeoutSec(e.target.value)}
            />
            <p className="text-muted-foreground text-xs">范围 1–120 秒，默认 10 秒。</p>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="jdk17-dir" className="text-sm font-normal">
              JDK17 目录
              {envHint("jdk17_dir")}
            </Label>
            <Input
              id="jdk17-dir"
              className="font-mono text-xs"
              placeholder="留空 = 自动查找 data/tools/jdk17 或宿主 java/javac"
              value={jdk17Dir}
              disabled={!loaded || locked("jdk17_dir")}
              onChange={(e) => setJdk17Dir(e.target.value)}
            />
          </div>
        </div>

        <div className="grid gap-4 border-t pt-4">
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="payload-factory-enabled" className="text-sm font-normal">
                Payload Factory
              </Label>
              <p className="text-muted-foreground text-xs">
                生成载荷/客户端配置等产物；受 WebShell 扩展总开关约束。
                {envHint("payload_factory_enabled")}
              </p>
            </div>
            <Switch
              id="payload-factory-enabled"
              checked={payloadFactory}
              disabled={!loaded || locked("payload_factory_enabled")}
              onCheckedChange={(v) => toggle("payload_factory_enabled", v, setPayloadFactory)}
            />
          </div>
          <div className="flex items-start justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="payload-plaintext-secrets" className="flex items-center gap-1.5 text-sm font-normal">
                <ShieldAlertIcon className="size-3.5" />
                载荷配置明文回显密钥
              </Label>
              <p className="text-muted-foreground text-xs">
                默认关闭：生成的客户端配置不回显明文密钥；开启会降低配置保密性。
                {envHint("payload_plaintext_secrets")}
              </p>
            </div>
            <Switch
              id="payload-plaintext-secrets"
              checked={plaintextSecrets}
              disabled={!loaded || locked("payload_plaintext_secrets")}
              onCheckedChange={(v) => toggle("payload_plaintext_secrets", v, setPlaintextSecrets)}
            />
          </div>
        </div>

        <div className="grid gap-4 border-t pt-4">
          <div className="flex items-center justify-between gap-4">
            <div className="space-y-0.5">
              <Label htmlFor="tunnel-allow-proxy" className="text-sm font-normal">
                允许隧道经代理
              </Label>
              <p className="text-muted-foreground text-xs">
                默认关闭；开启后隧道部署与转发允许指定代理（suo5 等）。
                {envHint("tunnel_allow_proxy")}
              </p>
            </div>
            <Switch
              id="tunnel-allow-proxy"
              checked={tunnelProxy}
              disabled={!loaded || locked("tunnel_allow_proxy")}
              onCheckedChange={(v) => toggle("tunnel_allow_proxy", v, setTunnelProxy)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="suo5-path" className="text-sm font-normal">
              suo5 可执行文件路径
              {envHint("suo5_path")}
            </Label>
            <Input
              id="suo5-path"
              className="font-mono text-xs"
              placeholder="留空 = 按默认目录/工具清单解析"
              value={suo5Path}
              disabled={!loaded || locked("suo5_path")}
              onChange={(e) => setSuo5Path(e.target.value)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="suo5-payloads-dir" className="text-sm font-normal">
              suo5 模板目录
              {envHint("suo5_payloads_dir")}
            </Label>
            <Input
              id="suo5-payloads-dir"
              className="font-mono text-xs"
              placeholder="留空 = 默认模板目录"
              value={suo5PayloadsDir}
              disabled={!loaded || locked("suo5_payloads_dir")}
              onChange={(e) => setSuo5PayloadsDir(e.target.value)}
            />
          </div>
          <div>
            <Button size="sm" variant="outline" onClick={savePaths} disabled={!loaded || savingPaths}>
              {savingPaths ? "保存中…" : "保存路径与超时"}
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
