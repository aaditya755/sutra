import { useParams, useSearchParams } from "react-router-dom";
import { PageContainer } from "../components/ui/PageContainer";
import { WorkflowDetailView } from "../feature/workflows/components/WorkflowDetailView";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function WorkflowDetailPage() {
  const { wid = "" } = useParams<{ wid: string }>();
  const [params] = useSearchParams();
  const runId = params.get("run_id") || undefined;
  useDocumentTitle(`Workflow ${wid}`);

  return (
    <PageContainer width="wide">
      <WorkflowDetailView key={`${wid}:${runId ?? ""}`} workflowId={wid} runId={runId} />
    </PageContainer>
  );
}

export default WorkflowDetailPage;
