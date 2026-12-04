import { Menu } from "lucide-react";
import { Link } from "react-router-dom";
import { LogoMark } from "@/components/brand/Logo";
import { useNamespace } from "../../feature/namespace/namespaceStore";
import { Button } from "../ui/button";
import { Breadcrumbs } from "./Breadcrumbs";

/** Sticky top bar: mobile menu + breadcrumbs; the namespace on the right for small screens. */
export function Topbar({ onMenuClick }: { onMenuClick: () => void }) {
  const ns = useNamespace();
  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b bg-background/85 px-4 backdrop-blur-md sm:px-6 lg:px-10">
      <Button variant="ghost" size="icon" className="-ml-2 lg:hidden" onClick={onMenuClick} aria-label="Open navigation">
        <Menu />
      </Button>
      <Link to="/console" className="lg:hidden" aria-label="Sutra console home">
        <LogoMark className="h-7 w-7" />
      </Link>
      <div className="min-w-0 flex-1 overflow-hidden">
        <Breadcrumbs />
      </div>
      <span className="inline-flex max-w-[40%] shrink-0 items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-[11px] shadow-card lg:hidden" title="Namespace">
        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-thread" aria-hidden />
        <span className="truncate font-mono">{ns}</span>
      </span>
    </header>
  );
}
