import { Fragment } from "react";
import { Link, useLocation, useMatches, type Params } from "react-router-dom";
import { getWorkflowListReturn } from "@/feature/workflows/paging";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "../ui/breadcrumb";
import { cn } from "@/lib/utils";

/** A route may declare `handle: { crumb }` to appear in the breadcrumb trail. */
export type CrumbFn = (params: Params<string>) => string;
export interface RouteHandle {
  crumb?: string | CrumbFn;
}

interface Crumb {
  label: string;
  pathname: string;
}

export function Breadcrumbs() {
  const matches = useMatches();
  const location = useLocation();
  const workflowReturn = location.pathname.startsWith("/console/workflows/") ? getWorkflowListReturn(location.state) : null;

  const crumbs: Crumb[] = matches
    .filter((m) => (m.handle as RouteHandle | undefined)?.crumb)
    .map((m) => {
      const crumb = (m.handle as RouteHandle).crumb!;
      return {
        label: typeof crumb === "function" ? crumb(m.params) : crumb,
        pathname: m.pathname,
      };
    });

  if (crumbs.length === 0) return null;

  return (
    <Breadcrumb>
      <BreadcrumbList className="flex-nowrap">
        {crumbs.map((crumb, i) => {
          const isLast = i === crumbs.length - 1;
          return (
            <Fragment key={crumb.pathname}>
              {i > 0 && <BreadcrumbSeparator className="hidden sm:inline-flex" />}
              <BreadcrumbItem className={cn("min-w-0", !isLast && "hidden sm:inline-flex")}>
                {isLast ? (
                  <BreadcrumbPage className="truncate">{crumb.label}</BreadcrumbPage>
                ) : (
                  <BreadcrumbLink asChild>
                    <Link to={crumb.pathname === "/console/workflows" && workflowReturn ? workflowReturn.to : crumb.pathname} state={crumb.pathname === "/console/workflows" && workflowReturn ? { workflowsPaging: workflowReturn.paging } : undefined} className="truncate">
                      {crumb.label}
                    </Link>
                  </BreadcrumbLink>
                )}
              </BreadcrumbItem>
            </Fragment>
          );
        })}
      </BreadcrumbList>
    </Breadcrumb>
  );
}
