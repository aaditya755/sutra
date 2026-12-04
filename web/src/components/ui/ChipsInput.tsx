import { useState } from "react";
import { X } from "lucide-react";
import { cn } from "@/lib/utils";

/**
 * A text box that turns each entry into a removable chip (Enter or comma adds
 * one). `validate` returns an error for a bad entry, shown under the box.
 */
export function ChipsInput({
  label,
  value,
  onChange,
  placeholder,
  validate,
  className,
  mono,
}: {
  label: string;
  value: string[];
  onChange: (value: string[]) => void;
  placeholder?: string;
  validate?: (text: string) => string | null;
  className?: string;
  mono?: boolean;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const add = () => {
    const t = text.trim();
    if (!t) return;
    const err = validate?.(t) ?? null;
    if (err) {
      setError(err);
      return;
    }
    if (!value.includes(t)) onChange([...value, t]);
    setText("");
    setError(null);
  };
  return (
    <div className={cn("min-w-0", className)}>
      <div
        className={cn(
          "flex min-h-9 flex-wrap items-center gap-1 rounded-md border border-input bg-background px-2 py-1 focus-within:ring-2 focus-within:ring-ring",
          value.length > 0 && "border-primary/40",
          error && "border-destructive",
        )}
      >
        <span className="shrink-0 pl-1 text-sm text-muted-foreground">{label}:</span>
        {value.map((v) => (
          <span key={v} className={cn("inline-flex max-w-full items-center gap-1 rounded bg-primary/10 px-1.5 py-0.5 text-xs text-foreground", mono && "font-mono")}>
            <span className="truncate">{v}</span>
            <button type="button" aria-label={`Remove ${v}`} onClick={() => onChange(value.filter((x) => x !== v))} className="rounded text-muted-foreground hover:text-foreground">
              <X className="h-3 w-3" />
            </button>
          </span>
        ))}
        <input
          aria-label={label}
          value={text}
          placeholder={value.length ? "" : placeholder}
          onChange={(e) => {
            setText(e.target.value);
            setError(null);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === ",") {
              e.preventDefault();
              add();
            } else if (e.key === "Backspace" && !text && value.length) {
              onChange(value.slice(0, -1));
            }
          }}
          onBlur={add}
          className={cn("h-7 min-w-24 flex-1 bg-transparent px-1 text-sm outline-none placeholder:text-muted-foreground", mono && "font-mono text-xs")}
        />
      </div>
      {error && <p className="mt-1 text-xs text-destructive">{error}</p>}
    </div>
  );
}
