import { Link } from "react-router-dom";
import { PageContainer } from "../components/ui/PageContainer";
import { buttonClasses } from "../components/ui/button";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

function NotFoundPage() {
  useDocumentTitle("Page not found");
  return (
    <PageContainer>
      <div className="flex flex-col items-center justify-center rounded-xl border border-border bg-card px-6 py-16 text-center shadow-sm">
        <p className="text-5xl font-bold tracking-tight text-primary">404</p>
        <h1 className="mt-4 text-lg font-semibold text-foreground">Page not found</h1>
        <p className="mt-2 max-w-sm text-sm text-muted-foreground">
          The page you're looking for doesn't exist or may have been moved.
        </p>
        <Link to="/console" className={`${buttonClasses("default")} mt-6`}>
          Back to the console
        </Link>
      </div>
    </PageContainer>
  );
}

export default NotFoundPage;
