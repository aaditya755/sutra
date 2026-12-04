import { lazy, Suspense, type ReactNode } from "react";
import { createBrowserRouter, Navigate, useLocation } from "react-router-dom";
import AppLayout from "../../components/layouts/AppLayout";
import { RouteError } from "../../components/ErrorBoundary";
import { RequireAuth } from "../../feature/auth/RequireAuth";
import type { RouteHandle } from "../../components/layouts/Breadcrumbs";

// Route-level code splitting: each page ships in its own chunk, loaded on demand.
// The landing page (and its animation library) is its own chunk, so the console never loads it.
const LandingPage = lazy(() => import("../../pages/LandingPage"));
const GuidePage = lazy(() => import("../../pages/GuidePage"));
const LoginPage = lazy(() => import("../../pages/LoginPage"));
const OverviewPage = lazy(() => import("../../pages/OverviewPage"));
const WorkflowsPage = lazy(() => import("../../pages/WorkflowsPage"));
const WorkflowDetailPage = lazy(() => import("../../pages/WorkflowDetailPage"));
const SchedulesPage = lazy(() => import("../../pages/SchedulesPage"));
const ScheduleFormPage = lazy(() => import("../../pages/ScheduleFormPage"));
const ScheduleDetailPage = lazy(() => import("../../pages/ScheduleDetailPage"));
const WorkersPage = lazy(() => import("../../pages/WorkersPage"));
const QueuesPage = lazy(() => import("../../pages/QueuesPage"));
const UsagePage = lazy(() => import("../../pages/UsagePage"));
const BulkOperationsPage = lazy(() => import("../../pages/BulkOperationsPage"));
const BulkOperationPage = lazy(() => import("../../pages/BulkOperationPage"));
const SettingsPage = lazy(() => import("../../pages/SettingsPage"));
const NotFoundPage = lazy(() => import("../../pages/NotFoundPage"));

const handle = (crumb: RouteHandle["crumb"]): RouteHandle => ({ crumb });

/** Pages outside the console layout still need a Suspense boundary for their lazy chunk. */
function Standalone({ children, dark }: { children: ReactNode; dark?: boolean }) {
  return <Suspense fallback={<div className={dark ? "min-h-screen bg-[oklch(0.13_0.03_280)]" : "min-h-screen bg-background"} />}>{children}</Suspense>;
}

/** Old links (/workflows/x, /schedules, ...) moved under /console. */
function LegacyRedirect() {
  const { pathname, search, hash } = useLocation();
  return <Navigate to={`/console${pathname}${search}${hash}`} replace />;
}

export const router = createBrowserRouter(
  [
    { path: "/", errorElement: <RouteError />, element: <Standalone dark><LandingPage /></Standalone> },
    { path: "/guide", errorElement: <RouteError />, element: <Standalone dark><GuidePage /></Standalone> },
    { path: "/login", errorElement: <RouteError />, element: <Standalone><LoginPage /></Standalone> },
    { path: "/workflows/*", element: <LegacyRedirect /> },
    { path: "/schedules/*", element: <LegacyRedirect /> },
    { path: "/queues", element: <LegacyRedirect /> },
    { path: "/settings", element: <LegacyRedirect /> },
    {
      path: "/console",
      element: <RequireAuth />,
      errorElement: <RouteError />,
      children: [
        {
          element: <AppLayout />,
          handle: handle("Overview"),
          children: [
            { index: true, element: <OverviewPage /> },
            {
              path: "workflows",
              handle: handle("Workflows"),
              children: [
                { index: true, element: <WorkflowsPage /> },
                { path: ":wid", handle: handle((p) => p.wid ?? "Workflow"), element: <WorkflowDetailPage /> },
              ],
            },
            {
              path: "schedules",
              handle: handle("Schedules"),
              children: [
                { index: true, element: <SchedulesPage /> },
                { path: "new", handle: handle("New"), element: <ScheduleFormPage /> },
                {
                  path: ":id",
                  handle: handle((p) => p.id ?? "Schedule"),
                  children: [
                    { index: true, element: <ScheduleDetailPage /> },
                    { path: "edit", handle: handle("Edit"), element: <ScheduleFormPage /> },
                  ],
                },
              ],
            },
            {
              path: "bulk",
              handle: handle("Bulk operations"),
              children: [
                { index: true, element: <BulkOperationsPage /> },
                { path: ":id", handle: handle((p) => (p.id ?? "Operation").slice(0, 8)), element: <BulkOperationPage /> },
              ],
            },
            { path: "workers", handle: handle("Workers"), element: <WorkersPage /> },
            { path: "queues", handle: handle("Queues & limits"), element: <QueuesPage /> },
            { path: "usage", handle: handle("Usage"), element: <UsagePage /> },
            { path: "settings", handle: handle("Settings"), element: <SettingsPage /> },
            { path: "*", element: <NotFoundPage /> },
          ],
        },
      ],
    },
    { path: "*", element: <Standalone><NotFoundStandalone /></Standalone> },
  ],
  { basename: import.meta.env.BASE_URL },
);

function NotFoundStandalone() {
  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-6">
      <NotFoundPage />
    </div>
  );
}
