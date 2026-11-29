import { useSearchParams } from "react-router-dom";
import { FilterToolbar } from "../components/ui/FilterToolbar";
import { useState } from "react";
import { Clock, Plus } from "lucide-react";
import { Button } from "../components/ui/button";
import { EmptyState } from "../components/ui/EmptyState";
import { PageContainer } from "../components/ui/PageContainer";
import { PagedList } from "../components/ui/PagedList";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { ErrorCard } from "../components/ErrorCard";
import { SectionCard } from "../components/SectionCard";
import { useAccess } from "../feature/auth/permissions";
import { EditGroupDialog } from "../feature/queues/components/EditGroupDialog";
import { EditQueueDialog } from "../feature/queues/components/EditQueueDialog";
import { GroupsTable } from "../feature/queues/components/GroupsTable";
import { QueuesTable } from "../feature/queues/components/QueuesTable";
import { useGroups, usePatchQueue, useQueues } from "../feature/queues/hooks";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import type { ConcurrencyGroup, QueueInfo } from "../types/sutra.types";

function QueuesPage() {
  useDocumentTitle("Queues & limits");
  const canEdit = useAccess("queues.manage");
  const queues = useQueues();
  const [params, setParams] = useSearchParams();
  const search = params.get("queue") ?? "";
  const visible = (queues.data ?? []).filter(q => q.name.toLowerCase().includes(search.trim().toLowerCase()));
  const groups = useGroups();
  const patch = usePatchQueue();
  const [editing, setEditing] = useState<QueueInfo | null>(null);
  const [editingGroup, setEditingGroup] = useState<ConcurrencyGroup | null>(null);
  const pendingQueue = patch.isPending && patch.variables?.patch.paused !== undefined ? patch.variables.queue : undefined;

  return (
    <PageContainer width="xl">
      <PageHeader
        eyebrow="Capacity"
        title="Queues & limits"
        description={
          canEdit
            ? "See the backlog on each queue and set how fast its tasks may run. Pausing a queue stops new tasks from being handed to workers."
            : "See the backlog on each queue and its limits. Only admins can change limits."
        }
      />

      <FilterToolbar search={search} searchLabel="Search queues" searchPlaceholder="Search queue name…" onSearchChange={value => setParams(value ? {queue: value} : {}, {replace: true})} />
      <SectionCard title="Queues" padded={false}>
        {queues.isLoading ? (
          <div className="p-4">
            <Skeleton className="h-24 w-full" />
          </div>
        ) : queues.isError ? (
          <div className="p-4">
            <ErrorCard title="Queues couldn't be loaded" error={queues.error} onRetry={() => queues.refetch()} />
          </div>
        ) : (queues.data ?? []).length === 0 ? (
          <div className="p-4">
            <EmptyState icon={<Clock />} title="No queues yet" description="Queues appear when they have tasks or configured limits." />
          </div>
        ) : visible.length === 0 ? (
          <EmptyState title="No matching queues" description="Try another queue name." />
        ) : (
          <PagedList
            key={search}
            items={visible}
            label="Queues"
            renderPage={items => (
              <QueuesTable
                queues={items}
                onEdit={canEdit ? setEditing : undefined}
                onTogglePause={canEdit ? (q) => patch.mutate({ queue: q.name, patch: { paused: !q.paused } }) : undefined}
                pendingQueue={pendingQueue}
              />
            )}
          />
        )}
      </SectionCard>

      <SectionCard
        title="Concurrency groups"
        padded={false}
        actions={
          <Button permission="queues.manage" size="sm" variant="outline" onClick={() => setEditingGroup({ key: "", max_running: 1, running: 0, queued: 0 })}>
            <Plus /> Set a limit
          </Button>
        }
      >
        <p className="border-b px-5 py-3 text-xs text-muted-foreground">
          Runs started with the same concurrency key share a limit. Extra runs wait as Queued until a slot frees up.
        </p>
        {groups.isLoading ? (
          <div className="p-4">
            <Skeleton className="h-16 w-full" />
          </div>
        ) : groups.isError ? (
          <div className="p-4">
            <ErrorCard title="Concurrency groups couldn't be loaded" error={groups.error} onRetry={() => groups.refetch()} />
          </div>
        ) : (groups.data ?? []).length === 0 ? (
          <div className="p-4">
            <EmptyState title="No concurrency groups" description="Start a workflow with a concurrency key, or set a limit for a key ahead of time." />
          </div>
        ) : (
          <PagedList
            items={groups.data ?? []}
            label="Concurrency groups"
            renderPage={items => <GroupsTable groups={items} onEdit={canEdit ? setEditingGroup : undefined} />}
          />
        )}
      </SectionCard>

      <EditQueueDialog queue={editing} onClose={() => setEditing(null)} />
      <EditGroupDialog group={editingGroup} onClose={() => setEditingGroup(null)} />
    </PageContainer>
  );
}

export default QueuesPage;
