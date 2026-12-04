import { useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import { Link } from "react-router-dom";
import { Reveal, SectionTitle } from "./Reveal";

// Adapted from examples/hello/main.go.
const CODE = `// OrderWorkflow charges an order, waits for approval (a signal), sleeps, then ships.
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
	opts := sutra.ActivityOptions{StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 200 * time.Millisecond, MaxAttempts: 5}}

	receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	var approver string
	sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver)

	if err := sutra.Sleep(ctx, 2*time.Second); err != nil { // durable: survives restarts
		return "", err
	}

	tracking, err := sutra.ExecuteActivity[string](ctx, "Ship", o.ID, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s approved by %s, shipped %s", receipt, approver, tracking), nil
}`;

const KEYWORDS = new Set(["func", "return", "if", "var", "nil", "err", "string", "error", "int", "package", "import", "for", "range"]);
const TOKEN = /(\/\/[^\n]*)|("(?:[^"\\]|\\.)*"|`[^`]*`)|(\b\d+\b)|([A-Za-z_]\w*)|(\s+)|(.)/g;

/** A tiny Go highlighter: comments, strings, numbers, keywords, calls, types. */
function highlight(code: string): ReactNode[] {
  const out: ReactNode[] = [];
  let m: RegExpExecArray | null;
  let i = 0;
  TOKEN.lastIndex = 0;
  while ((m = TOKEN.exec(code))) {
    const [text, comment, str, num, ident] = m;
    const next = code[TOKEN.lastIndex];
    let cls = "";
    if (comment) cls = "text-white/40 italic";
    else if (str) cls = "text-emerald-300";
    else if (num) cls = "text-orange-300";
    else if (ident) {
      if (KEYWORDS.has(ident)) cls = "text-violet-300";
      else if (ident === "sutra") cls = "text-thread";
      else if (next === "(" || next === "[") cls = "text-sky-300";
      else if (/^[A-Z]/.test(ident)) cls = "text-amber-100";
    }
    out.push(cls ? <span key={i++} className={cls}>{text}</span> : text);
  }
  return out;
}

export function CodeSample() {
  const [copied, setCopied] = useState(false);
  return (
    <section id="code" className="relative mx-auto max-w-5xl scroll-mt-20 px-5 py-24 sm:px-8">
      <SectionTitle
        eyebrow="Plain Go"
        title="A workflow you can actually run"
        sub="Charge, wait for an approval signal, then ship. Sutra saves each completed step so a worker restart can resume the run."
      />
      <Reveal className="mt-12">
        <div className="overflow-hidden rounded-2xl border border-white/10 bg-[oklch(0.14_0.03_280)] shadow-[0_30px_80px_-40px_oklch(0.3_0.2_285/70%)]">
          <div className="flex items-center gap-2 border-b border-white/10 px-4 py-2.5">
            <span className="h-2.5 w-2.5 rounded-full bg-white/15" />
            <span className="h-2.5 w-2.5 rounded-full bg-white/15" />
            <span className="h-2.5 w-2.5 rounded-full bg-white/15" />
            <span className="ml-2 min-w-0 truncate font-mono text-xs text-white/45">OrderWorkflow · examples/hello/main.go</span>
            <button
              type="button"
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(CODE);
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1600);
                } catch {
                  /* clipboard blocked */
                }
              }}
              className="ml-auto inline-flex items-center gap-1.5 rounded-md border border-white/10 px-2 py-1 text-xs text-white/70 transition-colors hover:bg-white/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-thread"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-300" /> : <Copy className="h-3.5 w-3.5" />}
              {copied ? "Copied" : "Copy"}
            </button>
          </div>
          <pre className="overflow-x-auto p-5 font-mono text-[12.5px] leading-6 text-white/85 [tab-size:4]">
            <code>{highlight(CODE)}</code>
          </pre>
        </div>
        <div className="mt-5 grid gap-3 text-sm text-white/65 sm:grid-cols-3">
          <p><span className="mr-2 font-mono text-thread">01</span> Register the workflow and activities on an <strong className="font-medium text-white">orders</strong> worker.</p>
          <p><span className="mr-2 font-mono text-thread">02</span> Start a run with a stable workflow ID and queue <strong className="font-medium text-white">orders</strong>.</p>
          <p><span className="mr-2 font-mono text-thread">03</span> Send the <strong className="font-medium text-white">approve</strong> signal and read the result.</p>
        </div>
        <p className="mt-5 text-sm text-white/50">Adapted from the runnable example, which also includes worker setup, start, signal and result handling. <Link to="/guide#first-run" className="font-medium text-thread underline-offset-4 hover:underline focus-visible:underline">Follow the quick start →</Link></p>
      </Reveal>
    </section>
  );
}
