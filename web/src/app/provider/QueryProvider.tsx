import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { toast } from "sonner";
import { getAuthState, subscribeAuth } from "../../feature/auth/authStore";
import { getErrorMessage, isUnauthorized } from "../../services/errorMessage";

function toastError(error: unknown) {
  // A 401 sends the user to the login page; a toast on top would only repeat it.
  if (isUnauthorized(error)) return;
  toast.error(getErrorMessage(error));
}

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => !isUnauthorized(error) && (error as { status?: number }).status !== 404 && count < 1,
      staleTime: 5_000,
    },
  },
  // A query with `meta.silentError` shows its own error in place, so a toast
  // on every refresh would only repeat it.
  queryCache: new QueryCache({
    onError: (error, query) => {
      if (!query.meta?.silentError) toastError(error);
    },
  }),
  mutationCache: new MutationCache({ onError: toastError }),
});

export function QueryProvider({ children }: { children: ReactNode }) {
  // Forget everything cached for the previous key when the identity changes.
  useEffect(() => {
    const key = () => {
      const who = getAuthState().who;
      return who ? JSON.stringify([who.name, who.namespace, who.role]) : "";
    };
    let previous = key();
    return subscribeAuth(() => {
      const current = key();
      if (current !== previous) {
        void queryClient.cancelQueries();
        queryClient.clear();
        previous = current;
      }
    });
  }, []);
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}
