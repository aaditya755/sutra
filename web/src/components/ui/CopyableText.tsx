import { toast } from "sonner";

export interface CopyableTextProps {
  text: string;
  className?: string;
}

/** Truncated text with a hover tooltip showing the full value and click-to-copy. */
export function CopyableText({ text, className = "" }: CopyableTextProps) {
  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      toast.success("Copied to clipboard", { duration: 2000 });
    } catch {
      toast.error("Couldn't copy to clipboard");
    }
  };

  return (
    <span className="group relative inline-block max-w-full align-middle">
      <button
        type="button"
        onClick={handleCopy}
        className={`block max-w-full truncate text-left decoration-dotted underline-offset-2 hover:underline ${className}`}
      >
        {text}
      </button>
      <span
        role="tooltip"
        className="pointer-events-none absolute bottom-full left-0 z-10 mb-1 hidden max-w-xs whitespace-normal break-all rounded-md border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-lg group-hover:block"
      >
        {text}
      </span>
    </span>
  );
}
