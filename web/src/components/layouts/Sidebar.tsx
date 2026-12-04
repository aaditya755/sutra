import { Link, NavLink, useMatch } from "react-router-dom";
import {
  Cpu,
  BarChart3,
  BookOpen,
  CalendarClock,
  Gauge,
  LayoutDashboard,
  Layers,
  LogOut,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Settings,
  Sun,
  Workflow,
  type LucideIcon,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { SelectField } from "@/components/ui/select";
import { Logo, LogoMark } from "@/components/brand/Logo";
import { toggleTheme, useTheme } from "@/app/provider/ThemeProvider";
import { toggleSidebarCollapsed, useSidebarCollapsed } from "./sidebarStore";
import { logout, useAuth } from "../../feature/auth/authStore";
import { allows, type Action } from "../../feature/auth/permissions";
import { setNamespace, useCanSwitchNamespace, useNamespace, useNamespaces } from "../../feature/namespace/namespaceStore";

import { CreateNamespaceDialog } from "../../feature/namespace/CreateNamespaceDialog";

interface NavItem {
  label: string;
  to: string;
  icon: LucideIcon;
  end?: boolean;
  /** Hidden unless the user may perform this action. */
  action?: Action;
}

interface NavSection {
  title?: string;
  items: NavItem[];
}

export const NAV_SECTIONS: NavSection[] = [
  { items: [{ label: "Overview", to: "/console", icon: LayoutDashboard, end: true }] },
  {
    title: "Runs",
    items: [
      { label: "Workflows", to: "/console/workflows", icon: Workflow },
      { label: "Schedules", to: "/console/schedules", icon: CalendarClock },
      { label: "Bulk operations", to: "/console/bulk", icon: Layers },
    ],
  },
  { title: "Capacity", items: [{ label: "Queues & limits", to: "/console/queues", icon: Gauge }, {label: "Workers", to: "/console/workers", icon: Cpu}, { label: "Usage", to: "/console/usage", icon: BarChart3 }] },
  { title: "Admin", items: [{ label: "Settings", to: "/console/settings", icon: Settings, action: "settings.manage" }] },
];

/** Kept for the login page and older imports. */
export function BrandMark() {
  return <Logo withTagline />;
}

/**
 * Computed here (not via NavLink's className function) because a function
 * className breaks inside a Radix `asChild` Slot (rail mode's Tooltip).
 */
function useNavActive(to: string, end?: boolean): boolean {
  return Boolean(useMatch({ path: to, end: end ?? false }));
}

function RailTip({ show, label, children }: { show?: boolean; label: string; children: React.ReactElement }) {
  if (!show) return children;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  );
}

function NavLinkRow({ label, to, icon: Icon, end, onNavigate, rail }: NavItem & { onNavigate?: () => void; rail?: boolean }) {
  const active = useNavActive(to, end);
  return (
    <RailTip show={rail} label={label}>
      <NavLink
        to={to}
        end={end}
        onClick={onNavigate}
        aria-current={active ? "page" : undefined}
        className={cn(
          "group relative flex items-center gap-3 rounded-lg py-2 text-[13.5px] font-medium transition-colors",
          rail ? "justify-center px-0" : "px-3",
          active
            ? "bg-sidebar-accent text-white"
            : "text-sidebar-muted hover:bg-sidebar-accent/60 hover:text-sidebar-foreground",
        )}
      >
        {active && <span className="absolute inset-y-1.5 left-0 w-[3px] rounded-full bg-thread" aria-hidden />}
        <Icon className={cn("h-[18px] w-[18px] shrink-0", active && "text-thread")} />
        {!rail && <span className="truncate">{label}</span>}
      </NavLink>
    </RailTip>
  );
}

function NamespaceSwitcher({ rail }: { rail?: boolean }) {
  const { who } = useAuth();
  const ns = useNamespace();
  const multi = useCanSwitchNamespace();
  const list = useNamespaces(multi);
  if (rail) {
    return (
      <RailTip show label={`Namespace: ${ns}`}>
        <div className="mx-auto flex h-9 w-9 items-center justify-center rounded-lg border border-sidebar-border bg-sidebar-accent/50 font-mono text-xs font-semibold uppercase text-thread">
          {ns.slice(0, 2)}
        </div>
      </RailTip>
    );
  }
  const options = (list.data ?? []).map((n) => ({ value: n.name, label: n.name }));
  if (ns && !options.some((o) => o.value === ns)) options.unshift({ value: ns, label: ns });
  return (
    <div>
      <p className="mb-1.5 px-1 text-[10px] font-semibold uppercase tracking-[0.16em] text-sidebar-muted">Namespace</p>
      {multi ? (
        <SelectField
          id="namespace-select"
          label="Namespace"
          value={ns || undefined}
          onChange={(value) => setNamespace(value)}
          options={options}
          placeholder={list.isLoading ? "Loading…" : "Pick a namespace"}
          className="h-9 border-sidebar-border bg-sidebar-accent/60 font-mono text-xs text-sidebar-foreground shadow-none hover:bg-sidebar-accent focus:ring-thread/60 [&>svg]:text-sidebar-muted"
        />
      ) : (
        <div className="flex h-9 items-center rounded-lg border border-sidebar-border bg-sidebar-accent/60 px-3 font-mono text-xs text-sidebar-foreground" title="This key works in one namespace">
          {ns}
        </div>
      )}
      {multi && who?.role === "admin" && <div className="mt-1"><CreateNamespaceDialog /></div>}
    </div>
  );
}

function NavItems({ onNavigate, rail }: { onNavigate?: () => void; rail?: boolean }) {
  const { who } = useAuth();
  return (
    <nav aria-label="Console navigation" className={cn("flex-1 overflow-y-auto py-3", rail ? "px-2" : "px-3")}>
      {NAV_SECTIONS.map((section, i) => {
        const items = section.items.filter((item) => !item.action || allows(who, item.action));
        if (items.length === 0) return null;
        return (
          <div key={section.title ?? i} className={cn("space-y-0.5", i > 0 && "mt-5")}>
            {section.title && !rail && (
              <p className="px-3 pb-1.5 text-[10px] font-semibold uppercase tracking-[0.16em] text-sidebar-muted">{section.title}</p>
            )}
            {section.title && rail && <div className="mx-3 mb-2 border-t border-sidebar-border" />}
            {items.map((item) => (
              <NavLinkRow key={item.to} {...item} onNavigate={onNavigate} rail={rail} />
            ))}
          </div>
        );
      })}
    </nav>
  );
}

function FooterButton({ icon: Icon, label, onClick, rail, to }: { icon: LucideIcon; label: string; onClick?: () => void; rail?: boolean; to?: string }) {
  const cls = cn(
    "flex h-9 items-center gap-2.5 rounded-lg text-[13px] font-medium text-sidebar-muted transition-colors hover:bg-sidebar-accent/60 hover:text-sidebar-foreground",
    rail ? "w-9 justify-center" : "w-full px-3",
  );
  const inner = (
    <>
      <Icon className="h-4 w-4 shrink-0" />
      {!rail && <span className="truncate">{label}</span>}
    </>
  );
  return (
    <RailTip show={rail} label={label}>
      {to ? (
        <Link to={to} className={cls} aria-label={label}>
          {inner}
        </Link>
      ) : (
        <button type="button" onClick={onClick} className={cls} aria-label={label}>
          {inner}
        </button>
      )}
    </RailTip>
  );
}

function SidebarFooter({ rail }: { rail?: boolean }) {
  const { who } = useAuth();
  const theme = useTheme();
  const isDark = theme === "dark";
  return (
    <div className={cn("space-y-1 border-t border-sidebar-border py-3", rail ? "flex flex-col items-center px-2" : "px-3")}>
      <FooterButton icon={BookOpen} label="Docs" to="/guide" rail={rail} />
      <FooterButton icon={isDark ? Sun : Moon} label={isDark ? "Light theme" : "Dark theme"} onClick={toggleTheme} rail={rail} />
      {!who?.auth_off && <FooterButton icon={LogOut} label="Sign out" onClick={logout} rail={rail} />}
      {!rail && who && (
        <div className="mt-2 flex items-center gap-2.5 rounded-lg bg-sidebar-accent/50 px-3 py-2">
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-thread/20 font-display text-xs font-semibold uppercase text-thread">
            {(who.auth_off ? "A" : who.name || "?").slice(0, 1)}
          </span>
          <span className="min-w-0 leading-tight">
            <span className="block truncate text-[13px] font-medium text-sidebar-foreground">{who.auth_off ? "Auth off" : who.name}</span>
            <span className="block text-[11px] text-sidebar-muted">
              {who.role}
              {who.namespace === "*" ? " · all namespaces" : ""}
            </span>
          </span>
        </div>
      )}
    </div>
  );
}

/**
 * The console navigation: an ink column with the logo, namespace switcher,
 * nav, and theme / sign-out. On large screens it can collapse to an icon rail;
 * on small screens it is a slide-in drawer (`open` / `onClose`).
 */
export function Sidebar({ open, onClose }: { open: boolean; onClose: () => void }) {
  const collapsed = useSidebarCollapsed();

  return (
    <>
      <aside
        className={cn(
          "sticky top-0 hidden h-screen shrink-0 flex-col bg-sidebar text-sidebar-foreground transition-[width] duration-200 lg:flex",
          collapsed ? "w-[68px]" : "w-[252px]",
        )}
      >
        <div className="pointer-events-none absolute inset-x-0 top-0 h-40 bg-[radial-gradient(120%_80%_at_0%_0%,oklch(0.55_0.2_280/22%),transparent_70%)]" aria-hidden />
        <div className={cn("relative flex h-16 items-center", collapsed ? "justify-center px-2" : "justify-between px-4")}>
          {collapsed ? <LogoMark /> : <Logo tone="onDark" withTagline />}
          {!collapsed && (
            <button
              onClick={toggleSidebarCollapsed}
              className="rounded-md p-1.5 text-sidebar-muted hover:bg-sidebar-accent hover:text-sidebar-foreground"
              aria-label="Collapse sidebar"
              title="Collapse sidebar"
            >
              <PanelLeftClose className="h-4 w-4" />
            </button>
          )}
        </div>
        <div className={cn("relative", collapsed ? "px-2 pb-2" : "px-4 pb-2")}>
          {collapsed ? (
            <div className="flex flex-col items-center gap-2">
              <button
                onClick={toggleSidebarCollapsed}
                className="rounded-md p-1.5 text-sidebar-muted hover:bg-sidebar-accent hover:text-sidebar-foreground"
                aria-label="Expand sidebar"
                title="Expand sidebar"
              >
                <PanelLeftOpen className="h-4 w-4" />
              </button>
              <NamespaceSwitcher rail />
            </div>
          ) : (
            <NamespaceSwitcher />
          )}
        </div>
        <NavItems rail={collapsed} />
        <SidebarFooter rail={collapsed} />
      </aside>

      <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
        <DialogContent
          hideClose
          className="inset-y-0 left-0 top-0 flex h-dvh w-[min(86vw,288px)] max-w-none translate-x-0 translate-y-0 flex-col gap-0 rounded-none border-0 bg-sidebar p-0 text-sidebar-foreground duration-200 data-[state=closed]:slide-out-to-left data-[state=open]:slide-in-from-left sm:rounded-none lg:hidden"
        >
          <DialogTitle className="sr-only">Main navigation</DialogTitle>
          <DialogDescription className="sr-only">Move between workflows, schedules, queues and settings.</DialogDescription>
          <div className="flex h-16 items-center px-4">
            <Logo tone="onDark" withTagline />
          </div>
          <div className="px-4 pb-2">
            <NamespaceSwitcher />
          </div>
          <NavItems onNavigate={onClose} />
          <SidebarFooter />
        </DialogContent>
      </Dialog>
    </>
  );
}
