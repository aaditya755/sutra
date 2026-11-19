import { AlertTriangle, RefreshCw } from "lucide-react";
import { Button } from "./ui/button";
import { Card, CardContent } from "./ui/card";
import { EmptyState } from "./ui/EmptyState";
import { getErrorMessage } from "@/services/errorMessage";

/** A load failure shown in place, with a retry button. */
export function ErrorCard({ title, error, onRetry }: { title: string; error: unknown; onRetry?: () => void }) {
  return (
    <Card>
      <CardContent className="pt-6">
        <EmptyState
          icon={<AlertTriangle />}
          title={title}
          description={getErrorMessage(error)}
          action={
            onRetry ? (
              <Button variant="outline" size="sm" onClick={onRetry}>
                <RefreshCw /> Retry
              </Button>
            ) : undefined
          }
        />
      </CardContent>
    </Card>
  );
}
