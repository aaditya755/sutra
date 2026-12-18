import { Monitor } from "../settings/Access";
import { useEffect, type ReactNode } from "react";
import { Link, Navigate, Outlet, useLocation } from "react-router-dom";
import { Loader2, ShieldAlert, WifiOff } from "lucide-react";
import { logout, refreshAuth, startAuth, useAuth } from "./authStore";
import { allows, pageAccess } from "./permissions";
import { Button } from "../../components/ui/button";
import { LogoMark } from "../../components/brand/Logo";

function Centered({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-6">
      <div className="w-full max-w-md rounded-2xl border bg-card p-8 text-center shadow-lift">{children}</div>
    </div>
  );
}

/** Route guard: sends the user to /login when no valid API key is set. */
export function RequireAuth() {
  const auth = useAuth();
  const location = useLocation();
  useEffect(startAuth, []);

  if (auth.status === "loading") {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 bg-background text-sm text-muted-foreground" role="status">
        <LogoMark className="h-10 w-10" />
        <span className="inline-flex items-center gap-2">
          <Loader2 className="h-4 w-4 animate-spin" /> Checking your API key…
        </span>
      </div>
    );
  }
  if (auth.status === "error") {
    return (
      <Centered>
        <div className="mx-auto mb-4 flex h-11 w-11 items-center justify-center rounded-full bg-destructive/10 text-destructive">
          <WifiOff className="h-5 w-5" />
        </div>
        <p className="font-display text-lg font-semibold">Can't check your key</p>
        <p className="mt-2 text-sm text-muted-foreground" role="alert">
          {auth.error}
        </p>
        <div className="mt-6 flex justify-center gap-2">
          <Button onClick={() => void refreshAuth()}>Try again</Button>
          <Button variant="outline" onClick={logout}>
            Use another key
          </Button>
        </div>
      </Centered>
    );
  }
  if (auth.status !== "authenticated") {
    return <Navigate to="/login" replace state={{ from: location }} />;
  }

  if (auth.who.role === "viewer" || auth.who.role.startsWith("custom:")) return <Monitor who={auth.who} />;
  const needed = pageAccess(location.pathname);
  if (needed && !allows(auth.who, needed)) {
    return (
      <Centered>
        <div className="mx-auto mb-4 flex h-11 w-11 items-center justify-center rounded-full bg-warning/15 text-warning">
          <ShieldAlert className="h-5 w-5" />
        </div>
        <p className="font-display text-lg font-semibold">Access denied</p>
        <p className="mt-2 text-sm text-muted-foreground">Your API key's role ({auth.who.role}) does not allow this page.</p>
        <Button asChild className="mt-6">
          <Link to="/console">Back to the console</Link>
        </Button>
      </Centered>
    );
  }
  return <Outlet />;
}
