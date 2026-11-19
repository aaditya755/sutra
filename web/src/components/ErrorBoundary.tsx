import { Component, type ErrorInfo, type ReactNode } from "react";
import { isRouteErrorResponse, useRouteError } from "react-router-dom";
import { buttonClasses } from "./ui/button";

function FullPageError({
  title,
  message,
  showReload = true,
}: {
  title: string;
  message: string;
  showReload?: boolean;
}) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-6">
      <div className="w-full max-w-md rounded-xl border border-border bg-card p-8 text-center shadow-sm">
        <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-destructive/10 text-destructive">
          <svg viewBox="0 0 24 24" fill="none" className="h-6 w-6" aria-hidden="true">
            <path
              d="M12 9v4M12 17h.01M10.3 3.9 1.8 18a2 2 0 001.7 3h17a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0Z"
              stroke="currentColor"
              strokeWidth="1.75"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </div>
        <h1 className="mt-4 text-lg font-semibold text-foreground">{title}</h1>
        <p className="mt-2 text-sm text-muted-foreground">{message}</p>
        <div className="mt-6 flex justify-center gap-2">
          <a href={import.meta.env.BASE_URL} className={buttonClasses("outline")}>
            Go home
          </a>
          {showReload && (
            <button onClick={() => window.location.reload()} className={buttonClasses("default")}>
              Reload
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

/**
 * Route-level error element. React Router renders this when a route's element
 * throws during render (or a loader/action errors). Uses `useRouteError`.
 */
export function RouteError() {
  const error = useRouteError();
  const message = isRouteErrorResponse(error)
    ? `${error.status} ${error.statusText}`
    : error instanceof Error
      ? error.message
      : "An unexpected error occurred while rendering this page.";
  return <FullPageError title="Something went wrong" message={message} />;
}

interface State {
  error: Error | null;
}

/**
 * Top-level class boundary wrapping the whole app — catches render errors that
 * escape the router (e.g. thrown in a provider) so users never see a blank page.
 */
export class ErrorBoundary extends Component<{ children: ReactNode }, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    // Surface for debugging; a real deployment would forward this to an error tracker.
    console.error("Uncaught error:", error, info.componentStack);
  }

  render() {
    if (this.state.error) {
      return (
        <FullPageError
          title="Something went wrong"
          message={this.state.error.message || "An unexpected error occurred."}
        />
      );
    }
    return this.props.children;
  }
}
