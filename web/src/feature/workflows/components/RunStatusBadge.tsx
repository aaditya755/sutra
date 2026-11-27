import { Ban, TimerOff } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import type { RunStatus, StepStatus } from "@/types/sutra.types";
import { STATUS_LABEL, STATUS_VARIANT, STEP_LABEL, STEP_VARIANT } from "../status";

function Dot({ pulse }: { pulse?: boolean }) {
  return (
    <span className="relative flex h-1.5 w-1.5" aria-hidden>
      {pulse && <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-current opacity-60 motion-reduce:animate-none" />}
      <span className="relative inline-flex h-1.5 w-1.5 rounded-full bg-current" />
    </span>
  );
}

/** A status pill: dot + label, coloured by status. RUNNING pulses. */
export function RunStatusBadge({ status, className }: { status: RunStatus | string; className?: string }) {
  const s = status as RunStatus;
  return (
    <Badge variant={STATUS_VARIANT[s] ?? "neutral"} className={cn("gap-1.5", className)}>
      {s === "TIMED_OUT" ? <TimerOff aria-hidden /> : <Dot pulse={s === "RUNNING"} />}
      {STATUS_LABEL[s] ?? status}
    </Badge>
  );
}

/** Red outline: the code no longer matches this run. */
export function BlockedBadge({ className }: { className?: string }) {
  return (
    <Badge variant="outline" className={cn("gap-1 border-destructive/70 text-destructive", className)} title="The workflow code no longer matches this run">
      <Ban />
      Blocked
    </Badge>
  );
}

/** Status plus the Blocked marker when it applies. */
export function RunStatusCell({ status, blocked }: { status: RunStatus | string; blocked?: boolean }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <RunStatusBadge status={status} />
      {blocked && <BlockedBadge />}
    </span>
  );
}

export function StepStatusBadge({ status }: { status: StepStatus | string }) {
  const s = status as StepStatus;
  return (
    <Badge variant={STEP_VARIANT[s] ?? "neutral"} className="gap-1.5">
      <Dot pulse={s === "STARTED"} />
      {STEP_LABEL[s] ?? status}
    </Badge>
  );
}
