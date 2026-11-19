import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight } from "lucide-react";
import { Logo } from "@/components/brand/Logo";
import { cn } from "@/lib/utils";
import { DOCS_URL } from "./links";

const LINKS = [
  ["How it works", "#how"],
  ["Workflow lab", "#demo"],
  ["Guarantees", "#guarantees"],
  ["Architecture", "#architecture"],
  ["The name", "#name"],
] as const;

export function LandingNav() {
  const [scrolled, setScrolled] = useState(false);
  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 12);
    on();
    window.addEventListener("scroll", on, { passive: true });
    return () => window.removeEventListener("scroll", on);
  }, []);
  return (
    <header className={cn("fixed inset-x-0 top-0 z-50 transition-colors", scrolled ? "border-b border-white/10 bg-[oklch(0.13_0.03_280/80%)] backdrop-blur-md" : "border-b border-transparent")}>
      <div className="mx-auto flex h-16 max-w-6xl items-center gap-6 px-5 sm:px-8">
        <Link to="/" aria-label="Sutra home">
          <Logo tone="onDark" />
        </Link>
        <nav className="hidden items-center gap-6 text-sm text-white/60 md:flex" aria-label="Page sections">
          {LINKS.map(([label, href]) => (
            <a key={href} href={href} className="transition-colors hover:text-white">
              {label}
            </a>
          ))}
          <a href={DOCS_URL} target="_blank" rel="noreferrer" className="transition-colors hover:text-white">
            Docs
          </a>
        </nav>
        <Link
          to="/console"
          className="ml-auto inline-flex h-9 items-center gap-1.5 rounded-lg border border-white/15 bg-white/5 px-3.5 text-sm font-medium text-white transition-colors hover:border-thread/50 hover:bg-white/10"
        >
          Open console <ArrowRight className="h-4 w-4" />
        </Link>
      </div>
    </header>
  );
}
