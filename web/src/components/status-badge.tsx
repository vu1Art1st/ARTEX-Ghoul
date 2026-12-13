import { cn } from "@/lib/utils";
import {
  statusMeta,
  toneClasses,
  toneDot,
  type StatusDomain,
  type Tone,
} from "@/lib/status";

export function StatusBadge({
  domain,
  value,
  dot = false,
  className,
  // P10（RuoJi6/ARTEX@c556195）：timeout 终态下区分「无成果止损」与普通超时。
  stopReason,
}: {
  domain: StatusDomain;
  value: string;
  dot?: boolean;
  className?: string;
  stopReason?: string;
}) {
  const meta = statusMeta(domain, value);
  const label = domain === "task" && value === "timeout" && stopReason === "no_result" ? "无成果止损" : meta.label;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium whitespace-nowrap",
        toneClasses[meta.tone],
        className,
      )}
    >
      {dot && (
        <span className={cn("size-1.5 rounded-full", toneDot[meta.tone])} />
      )}
      {label}
    </span>
  );
}

export function ToneDot({ tone }: { tone: Tone }) {
  return <span className={cn("size-2 rounded-full", toneDot[tone])} />;
}
