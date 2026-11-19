import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { hasValue, prettyJson } from "@/lib/format";
import { cn } from "@/lib/utils";

/** Read-only, pretty-printed JSON with a copy button. */
export function JsonView({
  value,
  label,
  empty = "No value",
  className,
  maxHeight = "max-h-96",
}: {
  value: unknown;
  label?: string;
  empty?: string;
  className?: string;
  maxHeight?: string;
}) {
  const [copied, setCopied] = useState(false);
  const text = prettyJson(value);
  return (
    <div className={cn("min-w-0", className)}>
      {label && <p className="mb-1.5 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">{label}</p>}
      {!hasValue(value) ? (
        <p className="rounded-lg border border-dashed px-3 py-2 text-xs text-muted-foreground">{empty}</p>
      ) : (
        <div className="relative">
          <pre className={cn("overflow-auto rounded-lg border bg-muted/40 p-3 pr-10 font-mono text-xs leading-5 whitespace-pre-wrap break-all", maxHeight)}>
            {text}
          </pre>
          <button
            type="button"
            aria-label={`Copy ${label ?? "JSON"}`}
            className="absolute right-2 top-2 rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground"
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(text);
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              } catch {
                /* clipboard blocked */
              }
            }}
          >
            {copied ? <Check className="h-3.5 w-3.5 text-success" /> : <Copy className="h-3.5 w-3.5" />}
          </button>
        </div>
      )}
    </div>
  );
}

/** An error {type, message} block. */
export function ErrorBlock({ error, title }: { error?: { type?: string; message?: string; non_retryable?: boolean } | null; title?: string }) {
  if (!error) return null;
  return (
    <div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs">
      {title && <p className="mb-1 text-[10px] font-medium uppercase tracking-wide text-destructive">{title}</p>}
      <p className="font-mono break-all text-destructive">
        {error.type ? <span className="font-semibold">{error.type}: </span> : null}
        {error.message}
      </p>
      {error.non_retryable && <p className="mt-1 text-muted-foreground">Marked as non-retryable.</p>}
    </div>
  );
}
