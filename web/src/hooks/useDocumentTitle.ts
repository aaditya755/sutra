import { useEffect } from "react";

const SUFFIX = "Sutra Console";

/**
 * Sets `document.title` to `"<title> · Sutra Console"` while the calling
 * component is mounted, restoring the previous title on unmount. Pass a falsy
 * value (e.g. while data is loading) to show just the suffix.
 */
export function useDocumentTitle(title?: string | null) {
  useEffect(() => {
    const previous = document.title;
    document.title = title ? `${title} · ${SUFFIX}` : SUFFIX;
    return () => {
      document.title = previous;
    };
  }, [title]);
}
