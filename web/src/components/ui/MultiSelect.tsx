import { ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "./dropdown-menu";

/**
 * Pick any number of options from a short fixed list (statuses, actions).
 * The trigger shows "Status: Running, Failed" or "+2" when many are picked.
 * The menu stays open while you tick, so several can be picked in one go.
 */
export function MultiSelect({
  label,
  options,
  value,
  onChange,
  className,
}: {
  label: string;
  options: { value: string; label: string }[];
  value: string[];
  onChange: (value: string[]) => void;
  className?: string;
}) {
  const picked = options.filter((o) => value.includes(o.value));
  const text = picked.length === 0 ? "Any" : picked.length <= 2 ? picked.map((p) => p.label).join(", ") : `${picked[0].label} +${picked.length - 1}`;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`${label}: ${text}`}
        className={cn(
          "inline-flex h-9 min-w-0 items-center gap-1.5 rounded-md border border-input bg-background px-3 text-sm hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
          picked.length > 0 && "border-primary/40 bg-primary/5",
          className,
        )}
      >
        <span className="shrink-0 text-muted-foreground">{label}:</span>
        <span className={cn("min-w-0 truncate", picked.length === 0 && "text-muted-foreground")}>{text}</span>
        <ChevronDown className="ml-auto h-4 w-4 shrink-0 text-muted-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="min-w-52">
        {options.map((o) => (
          <DropdownMenuCheckboxItem
            key={o.value}
            checked={value.includes(o.value)}
            onSelect={(e) => e.preventDefault()}
            onCheckedChange={(c) => onChange(c ? [...value, o.value] : value.filter((v) => v !== o.value))}
          >
            {o.label}
          </DropdownMenuCheckboxItem>
        ))}
        {value.length > 0 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => onChange([])}>Clear</DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
