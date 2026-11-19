import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { ApiKeysCard } from "../feature/settings/components/ApiKeysCard";
import { RetentionCard } from "../feature/settings/components/RetentionCard";
import { useNamespace } from "../feature/namespace/namespaceStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function SettingsPage() {
  useDocumentTitle("Settings");
  const ns = useNamespace();
  return (
    <PageContainer width="lg">
      <PageHeader
        eyebrow="Administration"
        title="Settings"
        description={
          <>
            Retention and API keys for the <span className="font-mono">{ns}</span> namespace.
          </>
        }
      />
      <RetentionCard />
      <ApiKeysCard />
    </PageContainer>
  );
}

export default SettingsPage;
