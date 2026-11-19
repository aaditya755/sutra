import type { ReactNode } from "react";
import { SectionCard } from "./SectionCard";

export interface InfoField {
  label: string;
  value: ReactNode;
}

export function InfoGrid({ title, fields }: { title: string; fields: InfoField[] }) {
  return (
    <SectionCard title={title} contentClassName="p-0">
      <dl className="divide-y text-sm">
        {fields.map((field) => (
          <div
            key={field.label}
            className="grid gap-1 px-5 py-3 sm:grid-cols-[minmax(7.5rem,0.75fr)_minmax(0,1.25fr)] sm:gap-4"
          >
            <dt className="text-xs font-medium text-muted-foreground sm:text-sm sm:font-normal">{field.label}</dt>
            <dd className="min-w-0 break-words text-foreground sm:text-right">{field.value}</dd>
          </div>
        ))}
      </dl>
    </SectionCard>
  );
}
