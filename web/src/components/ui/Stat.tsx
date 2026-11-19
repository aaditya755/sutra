import { useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";

import { cn } from "@/lib/utils";

/**
 * One labeled value in a stat grid: small muted label above the value.
 * Values truncate by default, with `title` as a native tooltip; `full` lets
 * a value that must be read whole (a topic or publication name) wrap
 * instead, and `copy` adds a copy button for it.
 */
export function Stat({
  label,
  value,
  mono,
  title,
  valueClassName,
  full,
  copy,
}: {
  label: string;
  value: ReactNode;
  mono?: boolean;
  title?: string;
  valueClassName?: string;
  full?: boolean;
  /** Text to copy; shows a copy button beside the value. */
  copy?: string;
}) {
  return (
    <div className="min-w-0">
      <p className="text-[10px] font-medium uppercase tracking-wide text-muted-foreground">{label}</p>
      <div className="mt-0.5 flex min-w-0 items-start gap-1">
        <p
          className={cn(
            "min-w-0 text-xs font-medium text-foreground",
            full ? "break-all" : "truncate",
            mono && "font-mono",
            valueClassName,
          )}
          title={title}
        >
          {value}
        </p>
        {copy ? <CopyButton text={copy} label={label} /> : null}
      </div>
    </div>
  );
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      aria-label={`Copy ${label}`}
      className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        } catch {
          /* clipboard blocked: nothing to do */
        }
      }}
    >
      {done ? <Check className="h-3 w-3 text-success" /> : <Copy className="h-3 w-3" />}
    </button>
  );
}
