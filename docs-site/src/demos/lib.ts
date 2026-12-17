// Small helpers shared by the interactive demos. No framework: each demo is a custom element.
export const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

/** Turn an HTML string into the element's content and return a finder for its data-ref nodes. */
export function mount(el: HTMLElement, html: string) {
  el.innerHTML = html;
  return refs(el);
}
export function refs(el: HTMLElement) {
  return <T extends HTMLElement = HTMLElement>(name: string) => el.querySelector<T>(`[data-ref="${name}"]`)!;
}
export const setText = (el: HTMLElement, text: string) => { if (el.textContent !== text) el.textContent = text; };

/** Call fn every ms while the element is on the page and on screen. */
export function ticker(el: HTMLElement, ms: number, fn: () => void) {
  let visible = false;
  new IntersectionObserver(([e]) => { visible = e.isIntersecting; }).observe(el);
  const id = setInterval(() => {
    if (!el.isConnected) return clearInterval(id);
    if (visible && !document.hidden) fn();
  }, ms);
}
