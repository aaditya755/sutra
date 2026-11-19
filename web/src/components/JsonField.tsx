import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import { parseJsonInput } from "@/lib/json";

/** A JSON text box that shows whether its content parses. */
export function JsonField({
  id,
  value,
  onChange,
  rows = 6,
  placeholder = '{\n  "key": "value"\n}',
  disabled,
  error,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  rows?: number;
  placeholder?: string;
  disabled?: boolean;
  /** An outside error (e.g. from a form schema); otherwise the parse error shows. */
  error?: string;
}) {
  const parsed = parseJsonInput(value);
  const problem = error ?? (parsed.ok ? undefined : parsed.error);
  return (
    <div className="space-y-1">
      <Textarea
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        rows={rows}
        placeholder={placeholder}
        disabled={disabled}
        spellCheck={false}
        aria-invalid={!!problem}
        className={cn("font-mono text-xs leading-5", problem && "border-destructive focus-visible:ring-destructive")}
      />
      {problem ? (
        <p className="text-xs font-medium text-destructive" role="alert">
          {problem}
        </p>
      ) : value.trim() ? (
        <p className="text-xs text-success">Valid JSON</p>
      ) : null}
    </div>
  );
}
