import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { SectionCard } from "@/components/SectionCard";
import { useNamespace, useNamespaces } from "../../namespace/namespaceStore";
import { useSetRetention } from "../hooks";

export function RetentionCard() {
  const ns = useNamespace();
  const list = useNamespaces();
  const current = list.data?.find((n) => n.name === ns);
  const save = useSetRetention();
  const [days, setDays] = useState("");

  useEffect(() => {
    if (current) setDays(String(current.retention_days));
  }, [current]);

  const valid = /^\d+$/.test(days.trim()) && Number(days) >= 1;
  const changed = !current || Number(days) !== current.retention_days;

  return (
    <SectionCard title={<>Namespace <span className="font-mono">{ns}</span></>}>
      {list.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : (
        <form
          className="flex flex-col gap-3 sm:flex-row sm:items-start"
          onSubmit={(e) => {
            e.preventDefault();
            if (valid && changed) save.mutate(Number(days));
          }}
        >
          <FormField
            id="retention-days"
            label="Keep closed runs for (days)"
            className="sm:max-w-xs sm:flex-1"
            hint="After this, a closed run's history moves to the archive and is removed from the database."
            error={days && !valid ? "Use a whole number, 1 or more." : undefined}
          >
            <Input id="retention-days" inputMode="numeric" value={days} onChange={(e) => setDays(e.target.value)} placeholder={current ? undefined : "e.g. 30"} />
          </FormField>
          <Button type="submit" loading={save.isPending} disabled={!valid || !changed} className="sm:mt-[1.375rem]">
            Save retention
          </Button>
        </form>
      )}
      {list.isError && <p className="mt-2 text-xs text-muted-foreground">The current value couldn't be loaded, but you can still set a new one.</p>}
    </SectionCard>
  );
}
