import { useNavigate, useParams } from "react-router-dom";
import { DetailPageSkeleton } from "../components/ui/DetailPageSkeleton";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { ErrorCard } from "../components/ErrorCard";
import { ScheduleForm } from "../feature/schedules/components/ScheduleForm";
import { useSaveSchedule, useSchedule } from "../feature/schedules/hooks";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function ScheduleFormPage() {
  const { id } = useParams<{ id: string }>();
  const editing = !!id;
  useDocumentTitle(editing ? `Edit ${id}` : "New schedule");
  const navigate = useNavigate();
  // No auto-refresh while editing, so the form isn't reset under the user.
  const existing = useSchedule(id ?? "", false);
  const save = useSaveSchedule(id);

  if (editing && existing.isLoading) return <DetailPageSkeleton cards={2} />;

  return (
    <PageContainer width="md">
      <PageHeader
        eyebrow="Schedules"
        title={editing ? <>Edit <span className="font-mono">{id}</span></> : "New schedule"}
        description={editing ? "Changes apply from the next fire. Runs already started are not touched." : "Start a workflow on a cron expression or a fixed interval."}
      />
      {editing && existing.isError ? (
        <ErrorCard title="This schedule couldn't be loaded" error={existing.error} onRetry={() => existing.refetch()} />
      ) : (
        <ScheduleForm
          initial={existing.data}
          editing={editing}
          saving={save.isPending}
          onCancel={() => navigate(editing ? `/console/schedules/${encodeURIComponent(id!)}` : "/console/schedules")}
          onSubmit={(input) =>
            save.mutate(input, { onSuccess: (s) => navigate(`/console/schedules/${encodeURIComponent(s.id || input.id)}`) })
          }
        />
      )}
    </PageContainer>
  );
}

export default ScheduleFormPage;
