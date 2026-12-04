import { useState } from "react";
import { Filter, Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ChipsInput } from "@/components/ui/ChipsInput";
import { Input } from "@/components/ui/input";
import { MultiSelect } from "@/components/ui/MultiSelect";
import { SelectField } from "@/components/ui/select";
import { cn } from "@/lib/utils";
import { RUN_STATUSES } from "@/types/sutra.types";
import { STATUS_LABEL } from "../status";
import { EMPTY_SEARCH, RANGE_PRESETS, parseTag, type SearchState, type TimeRange } from "../search";

const STATUS_OPTIONS = [...RUN_STATUSES.map((s) => ({ value: s as string, label: STATUS_LABEL[s] })), { value: "BLOCKED", label: "Blocked" }];

/** ISO -> "YYYY-MM-DDTHH:mm" in the viewer's timezone, for datetime-local inputs. */
const toLocalInput = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
};
const fromLocalInput = (v: string) => (v ? new Date(v).toISOString() : undefined);

/** Any time / last hour / 24h / 7d, or a custom from-to in the viewer's timezone. */
function RangeControl({ label, value, onChange }: { label: string; value: TimeRange; onChange: (r: TimeRange) => void }) {
  const custom = !value.preset && (!!value.after || !!value.before);
  const [showCustom, setShowCustom] = useState(custom);
  const mode = value.preset ?? (custom || showCustom ? "custom" : "any");
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <SelectField
        label={label}
        value={mode}
        onChange={(m) => {
          setShowCustom(m === "custom");
          if (m === "any") onChange({});
          else if (m !== "custom") onChange({ preset: m as TimeRange["preset"] });
          else onChange({ after: value.after, before: value.before });
        }}
        options={[
          { value: "any", label: `${label}: any time` },
          ...RANGE_PRESETS.map((p) => ({ value: p.value, label: `${label}: ${p.label.toLowerCase()}` })),
          { value: "custom", label: `${label}: custom…` },
        ]}
        className={cn("h-9 w-[12.5rem]", mode !== "any" && "border-primary/40 bg-primary/5")}
      />
      {mode === "custom" && (
        <>
          <Input type="datetime-local" aria-label={`${label} from`} className="h-9 w-[12.5rem]" value={toLocalInput(value.after)} onChange={(e) => onChange({ ...value, after: fromLocalInput(e.target.value) })} />
          <span className="text-xs text-muted-foreground">to</span>
          <Input type="datetime-local" aria-label={`${label} to`} className="h-9 w-[12.5rem]" value={toLocalInput(value.before)} onChange={(e) => onChange({ ...value, before: fromLocalInput(e.target.value) })} />
        </>
      )}
    </div>
  );
}

/**
 * The Workflows filter bar. Everything is in the URL, so a search can be
 * shared or bookmarked. Less common filters sit behind "More filters".
 */
export function SearchFilters({ value, onChange }: { value: SearchState; onChange: (next: SearchState) => void }) {
  const set = <K extends keyof SearchState>(k: K, v: SearchState[K]) => onChange({ ...value, [k]: v });
  const moreCount = [value.runId, value.scheduleId, value.parentRunId, value.concurrencyKey, value.hasTaskError].filter(Boolean).length +
    (value.closed.preset || value.closed.after || value.closed.before ? 1 : 0);
  const [more, setMore] = useState(moreCount > 0);
  const any =
    value.statuses.length + value.types.length + value.tags.length > 0 ||
    !!(value.queue || value.idPrefix || value.created.preset || value.created.after || value.created.before) ||
    moreCount > 0;

  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-[18rem] min-w-0">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input value={value.idPrefix} onChange={(e) => set("idPrefix", e.target.value)} placeholder="Workflow ID starts with…" aria-label="Workflow ID prefix" className="h-9 pl-8 font-mono" />
        </div>
        <MultiSelect label="Status" options={STATUS_OPTIONS} value={value.statuses} onChange={(v) => set("statuses", v)} className="w-[15rem]" />
        <ChipsInput label="Type" value={value.types} onChange={(v) => set("types", v)} placeholder="ReportWF, Enter" className="w-[18rem]" />
        <Input value={value.queue} onChange={(e) => set("queue", e.target.value)} placeholder="Queue" aria-label="Queue" className={cn("h-9 w-[10rem] font-mono", value.queue && "border-primary/40")} />
        <RangeControl label="Started" value={value.created} onChange={(r) => set("created", r)} />
        <ChipsInput
          label="Tags"
          mono
          value={value.tags.map(([k, v]) => `${k}=${v}`)}
          onChange={(list) => set("tags", list.map(parseTag).filter((t): t is [string, string] => !!t))}
          placeholder="key=value, Enter"
          validate={(t) => (parseTag(t) ? null : "Write a tag as key=value, e.g. sutra.backfill=…")}
          className="w-[22rem]"
        />
        <Button variant={more ? "secondary" : "ghost"} size="sm" onClick={() => setMore((m) => !m)} aria-expanded={more}>
          <Filter /> More filters{moreCount ? ` (${moreCount})` : ""}
        </Button>
        {any && (
          <Button variant="ghost" size="sm" onClick={() => onChange({ ...EMPTY_SEARCH, order: value.order, size: value.size, count: value.count })}>
            <X /> Clear all
          </Button>
        )}
      </div>
      {more && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed bg-muted/30 p-2.5">
          <Input value={value.runId} onChange={(e) => set("runId", e.target.value)} placeholder="Run ID" aria-label="Run ID" className="h-9 w-[20rem] font-mono" />
          <RangeControl label="Closed" value={value.closed} onChange={(r) => set("closed", r)} />
          <Input value={value.scheduleId} onChange={(e) => set("scheduleId", e.target.value)} placeholder="Schedule ID" aria-label="Schedule ID" className="h-9 w-[12rem] font-mono" />
          <Input value={value.parentRunId} onChange={(e) => set("parentRunId", e.target.value)} placeholder="Parent run ID" aria-label="Parent run ID" className="h-9 w-[20rem] font-mono" />
          <Input value={value.concurrencyKey} onChange={(e) => set("concurrencyKey", e.target.value)} placeholder="Concurrency key" aria-label="Concurrency key" className="h-9 w-[12rem] font-mono" />
          <SelectField
            label="Task error"
            value={value.hasTaskError || "any"}
            onChange={(v) => set("hasTaskError", v === "any" ? "" : (v as "true" | "false"))}
            options={[
              { value: "any", label: "Task error: any" },
              { value: "true", label: "Has a task error" },
              { value: "false", label: "No task error" },
            ]}
            className="h-9 w-[11rem]"
          />
        </div>
      )}
    </div>
  );
}
