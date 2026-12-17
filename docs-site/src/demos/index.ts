// Load a demo's code only when that demo comes near the screen.
const demos = import.meta.glob('./demo-*.ts');
const near = new IntersectionObserver((entries) => {
  for (const e of entries) {
    if (!e.isIntersecting) continue;
    near.unobserve(e.target);
    demos[`./demo-${e.target.localName.slice('sutra-'.length)}.ts`]?.();
  }
}, { rootMargin: '400px' });
document.querySelectorAll('.demo').forEach((el) => near.observe(el));
