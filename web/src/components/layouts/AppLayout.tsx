import { Suspense, useState } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { Sidebar } from "./Sidebar";
import { Topbar } from "./Topbar";
import { Toaster } from "../ui/sonner";
import { TooltipProvider } from "../ui/tooltip";
import { Skeleton } from "../ui/skeleton";

function RouteFallback() {
  return (
    <div className="mx-auto w-full max-w-6xl space-y-6 px-4 py-8 sm:px-6 lg:px-10">
      <Skeleton className="h-8 w-64" />
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 6 }).map((_, i) => (
          <Skeleton key={i} className="h-28 w-full rounded-xl" />
        ))}
      </div>
    </div>
  );
}

function AppLayout() {
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const location = useLocation();

  return (
        <TooltipProvider delayDuration={200}>
          <div className="flex min-h-screen bg-background">
            <a
              href="#main-content"
              className="focus-ring fixed left-3 top-3 z-[100] -translate-y-20 rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground transition-transform focus:translate-y-0"
            >
              Skip to main content
            </a>
            <Sidebar open={mobileNavOpen} onClose={() => setMobileNavOpen(false)} />
            <div className="flex min-w-0 flex-1 flex-col">
              <Topbar onMenuClick={() => setMobileNavOpen(true)} />
              <main id="main-content" tabIndex={-1} className="min-w-0 flex-1 outline-none">
                <Suspense key={location.pathname} fallback={<RouteFallback />}>
                  {/* A short fade/rise on every route change (CSS, so the console needs no
                      animation library; off with reduced motion via global.css). */}
                  <div key={location.pathname} className="animate-in fade-in slide-in-from-bottom-1 duration-200 ease-out">
                    <Outlet />
                  </div>
                </Suspense>
              </main>
            </div>
            <Toaster />
          </div>
        </TooltipProvider>
  );
}

export default AppLayout;
