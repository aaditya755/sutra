import { Link } from "react-router-dom";
import { Logo } from "@/components/brand/Logo";
import { DOCS_URL } from "./links";

export function Footer() {
  return (
    <footer className="relative border-t border-white/10">
      <div className="mx-auto flex max-w-6xl flex-col gap-8 px-5 py-12 sm:px-8 md:flex-row md:items-end md:justify-between">
        <div className="max-w-md">
          <Logo tone="onDark" />
          <p className="mt-4 text-sm leading-6 text-white/50">
            <span lang="sa" className="font-deva text-thread">सूत्र</span> - "thread", from the Sanskrit root <em>siv</em>, "to sew". The thread that holds every step of a long job
            together.
          </p>
        </div>
        <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm text-white/55">
          <Link to="/console" className="hover:text-white">
            Console
          </Link>
          <a href={DOCS_URL} target="_blank" rel="noreferrer" className="hover:text-white">
            Docs
          </a>
          <a href="#how" className="hover:text-white">
            How it works
          </a>
          <span className="text-white/30">Self-hosted at example</span>
        </div>
      </div>
    </footer>
  );
}
