// The order demo's HTML. The landing page also prints it at build time, so the
// code is readable without JavaScript.
const k = (s: string) => `<i class="k">${s}</i>`;
const s = (t: string) => `<i class="s">"${t}"</i>`;
const f = (t: string) => `<i class="f">${t}</i>`;
export const STEPS = ['Charge', 'approve', 'timer', 'Ship'] as const;

const line = (code: string, step = -1) =>
  `<div class="ln"${step < 0 ? '' : ` data-step="${step}"`}>${step < 0 ? '' : '<span class="bead"></span>'}<code>${code}</code>${step < 0 ? '' : '<span class="at"></span>'}</div>`;

export const orderMarkup = `
<div class="order-code" role="group" tabindex="0" aria-label="Workflow code">
  <div class="thread" aria-hidden="true"><span data-ref="fill"></span></div>
  ${line(`${k('func')} ${f('OrderWorkflow')}(ctx sutra.Context, o Order) (string, error) {`)}
  ${line(`  receipt, err := sutra.${f('ExecuteActivity')}[string](ctx, ${s('Charge')}, o, opts).${f('Get')}(ctx)`, 0)}
  ${line(`  ${k('if')} err != nil { ${k('return')} "", err }`)}
  ${line(`  sutra.${f('GetSignalChannel')}(ctx, ${s('approve')}).${f('Receive')}(ctx, &amp;approver)`, 1)}
  ${line(`  sutra.${f('Sleep')}(ctx, 3*24*time.Hour)`, 2)}
  ${line(`  tracking, err := sutra.${f('ExecuteActivity')}[string](ctx, ${s('Ship')}, o, opts).${f('Get')}(ctx)`, 3)}
  ${line(`  ${k('return')} receipt + ", " + tracking, err`)}
  ${line('}')}
</div>
<div class="order-side">
  <p class="side-title">Saved in PostgreSQL</p>
  <ol class="rows" data-ref="rows"><li class="empty">Nothing yet</li></ol>
</div>
<p class="say" data-ref="say" role="status">An order has four steps. Start it, then stop the worker halfway.</p>
<div class="controls">
  <button class="go" data-ref="go" type="button">Start the order</button>
  <button class="kill" data-ref="kill" type="button" disabled>Kill the worker</button>
  <button data-ref="approve" type="button" disabled>Approve the order</button>
</div>`;
