import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useLocation } from "react-router-dom";
import { ArrowLeft, KeyRound } from "lucide-react";
import { Logo } from "../components/brand/Logo";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import { login, startAuth, useAuth } from "../feature/auth/authStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

/** A quiet thread through three beads, for the brand panel. */
function ThreadArt() {
  return (
    <svg viewBox="0 0 420 140" className="w-full max-w-md" aria-hidden>
      <path d="M0 90 C 50 20, 90 20, 120 70 S 200 130, 230 70 S 310 10, 340 70 S 400 110, 420 80" fill="none" stroke="oklch(1 0 0 / 10%)" strokeWidth="2" />
      <path
        d="M0 90 C 50 20, 90 20, 120 70 S 200 130, 230 70 S 310 10, 340 70"
        fill="none"
        stroke="var(--thread)"
        strokeWidth="2.5"
        strokeLinecap="round"
        style={{ filter: "drop-shadow(0 0 6px color-mix(in oklch, var(--thread) 60%, transparent))" }}
      />
      {[
        [120, 70, true],
        [230, 70, true],
        [340, 70, false],
      ].map(([x, y, done]) => (
        <circle key={String(x)} cx={Number(x)} cy={Number(y)} r="10" fill={done ? "var(--thread)" : "oklch(0.2 0.05 279)"} stroke="var(--thread)" strokeWidth="2.5" />
      ))}
    </svg>
  );
}

export default function LoginPage() {
  useDocumentTitle("Sign in");
  const auth = useAuth();
  const location = useLocation();
  const [key, setKey] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(startAuth, []);

  if (auth.status === "authenticated") {
    const from = (location.state as { from?: { pathname?: string; search?: string } } | null)?.from;
    const path = from?.pathname;
    const safe = path?.startsWith("/console") && !path.startsWith("//");
    return <Navigate to={safe ? `${path}${from?.search ?? ""}` : "/console"} replace />;
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await login(key);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Unable to sign in.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="grid min-h-screen bg-background lg:grid-cols-[1.05fr_1fr]">
      <div className="dark relative hidden overflow-hidden bg-[oklch(0.15_0.04_280)] p-10 text-white lg:flex lg:flex-col lg:justify-between">
        <div className="pointer-events-none absolute inset-0 bg-[radial-gradient(80%_60%_at_20%_0%,oklch(0.45_0.2_285/45%),transparent_70%)]" aria-hidden />
        <Link to="/" className="relative">
          <Logo tone="onDark" withTagline />
        </Link>
        <div className="relative space-y-8">
          <ThreadArt />
          <div>
            <p className="font-display text-3xl font-semibold leading-tight tracking-tight">
              Every long job, <span className="text-thread-gradient">held by one thread.</span>
            </p>
            <p className="mt-3 max-w-md text-sm leading-6 text-white/60">
              <span lang="sa" className="font-deva text-thread">सूत्र</span> (sutra) is Sanskrit for "thread", from the root <em>siv</em>, "to sew". Sutra keeps every step of
              your workflows on one thread, so work survives crashes, deploys and restarts.
            </p>
          </div>
        </div>
        <p className="relative text-xs text-white/40">Self-hosted · one Go binary + Postgres</p>
      </div>

      <div className="flex flex-col px-5 py-8 sm:px-10">
        <div className="flex items-center justify-between">
          <Link to="/" className="lg:invisible">
            <Logo />
          </Link>
          <Button variant="ghost" size="sm" asChild>
            <Link to="/">
              <ArrowLeft /> Home
            </Link>
          </Button>
        </div>
        <div className="mx-auto flex w-full max-w-sm flex-1 flex-col justify-center py-10">
          <span className="mb-5 flex h-11 w-11 items-center justify-center rounded-xl bg-thread/15 text-thread-strong ring-1 ring-thread/30 dark:text-thread">
            <KeyRound className="h-5 w-5" />
          </span>
          <h1 className="font-display text-[1.75rem] font-semibold tracking-tight">Sign in to the console</h1>
          <p className="mt-1.5 text-sm leading-6 text-muted-foreground">Paste a Sutra API key. It stays in this browser tab only and is forgotten when you close it.</p>
          <form onSubmit={submit} className="mt-7 space-y-4">
            <div className="space-y-2">
              <Label htmlFor="api-key">API key</Label>
              <Input
                id="api-key"
                type="password"
                autoFocus
                autoComplete="off"
                spellCheck={false}
                placeholder="sutra_…"
                value={key}
                onChange={(e) => setKey(e.target.value)}
                required
                disabled={busy}
                className="h-11 font-mono"
              />
            </div>
            {(error || auth.status === "error") && (
              <p className="rounded-lg border border-destructive/30 bg-destructive/[0.07] px-3 py-2 text-sm text-destructive" role="alert">
                {error ?? auth.error}
              </p>
            )}
            <Button type="submit" size="lg" className="w-full" loading={busy} disabled={auth.status === "loading" || !key.trim()}>
              Sign in
            </Button>
          </form>
          <p className="mt-6 text-xs leading-5 text-muted-foreground">
            No key yet? Ask an admin to create one in Settings, or use the bootstrap key the server prints when it starts.
          </p>
        </div>
      </div>
    </div>
  );
}
