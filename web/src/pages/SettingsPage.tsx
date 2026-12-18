import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Roles, SecurityEvents } from "../feature/settings/Access";
import { ApiKeysCard } from "../feature/settings/components/ApiKeysCard";
import { RetentionCard } from "../feature/settings/components/RetentionCard";
import { LimitsCard } from "../feature/settings/components/LimitsCard";
import { DeleteNamespaceCard } from "../feature/settings/components/DeleteNamespaceCard";
import { useAuth } from "../feature/auth/authStore";
import { useNamespace, useNamespaces } from "../feature/namespace/namespaceStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function SettingsPage() {
  useDocumentTitle("Settings");
  const ns = useNamespace();
  const { who } = useAuth();
  const { data } = useNamespaces();
  const current = data?.find((item) => item.name === ns);
  return (
    <PageContainer width="lg">
      <PageHeader
        eyebrow="Administration"
        title="Settings"
        description={
          <>
            Retention, limits and API keys for the <span className="font-mono">{ns}</span> namespace.
          </>
        }
      />
      {!current?.deleting && <>
        <RetentionCard />
        {ns !== "*" && <LimitsCard key={ns} />}
        {ns !== "*" && <Roles key={"roles-"+ns} ns={ns} />}
        <ApiKeysCard key={ns} />
        <SecurityEvents key={"events-"+ns} ns={ns} />
      </>}
      {who?.namespace === "*" && who.role === "admin" && current && ns !== "default" && ns !== "*" && (
        <DeleteNamespaceCard key={ns} namespace={current} />
      )}
    </PageContainer>
  );
}

export default SettingsPage;
