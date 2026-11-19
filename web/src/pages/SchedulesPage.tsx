import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { CalendarClock, Plus } from "lucide-react";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { EmptyState } from "../components/ui/EmptyState";
import { FilterToolbar } from "../components/ui/FilterToolbar";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { TableSkeleton } from "../components/ui/TableSkeleton";
import { ErrorCard } from "../components/ErrorCard";
import { SchedulesTable } from "../feature/schedules/components/SchedulesTable";
import { useSchedules } from "../feature/schedules/hooks";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function SchedulesPage() {
  useDocumentTitle("Schedules");
  const query = useSchedules();
  const [search, setSearch] = useState("");
  const items = useMemo(() => {
    const q = search.trim().toLowerCase();
    const all = query.data ?? [];
    return q ? all.filter((s) => [s.id, s.action.workflow_type, s.action.queue, s.note ?? ""].some((v) => v.toLowerCase().includes(q))) : all;
  }, [query.data, search]);

  return (
    <PageContainer width="xl">
      <PageHeader
        eyebrow="Runs"
        title="Schedules"
        description="Start workflows on a cron expression or a fixed interval."
        actions={
          <Button permission="schedules.manage" asChild>
            <Link to="/console/schedules/new">
              <Plus /> New schedule
            </Link>
          </Button>
        }
      />
      {query.isLoading ? (
        <TableSkeleton rows={5} />
      ) : query.isError ? (
        <ErrorCard title="Schedules couldn't be loaded" error={query.error} onRetry={() => query.refetch()} />
      ) : (query.data ?? []).length === 0 ? (
        <EmptyState
          icon={<CalendarClock />}
          title="No schedules yet"
          description="A schedule starts a workflow for you, for example every night at 2am."
          action={
            <Button permission="schedules.manage" size="sm" asChild>
              <Link to="/console/schedules/new">
                <Plus /> New schedule
              </Link>
            </Button>
          }
        />
      ) : (
        <>
          <FilterToolbar search={search} onSearchChange={setSearch} searchPlaceholder="Search by ID, workflow type, queue or note…" searchLabel="Search schedules" />
          {items.length === 0 ? (
            <EmptyState title="No schedules match" description="Try another search." />
          ) : (
            <Card className="overflow-hidden">
              <SchedulesTable schedules={items} />
            </Card>
          )}
        </>
      )}
    </PageContainer>
  );
}

export default SchedulesPage;
