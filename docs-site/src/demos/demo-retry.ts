import { mount, setText } from './lib';

const span = (s: number) => s < 60 ? `${+s.toFixed(1)}s` : s < 3600 ? `${+(s / 60).toFixed(1)} min` : `${+(s / 3600).toFixed(1)} h`;
customElements.define('sutra-retry', class extends HTMLElement {
  connectedCallback() {
    const slider = (name: string, label: string, min: number, max: number, step: number, value: number) =>
      `<label><span>${label} <output data-ref="${name}o"></output></span><input data-ref="${name}" type="range" min="${min}" max="${max}" step="${step}" value="${value}"></label>`;
    const ref = mount(this, `
      <div class="sliders">
        ${slider('first', 'First wait', 1, 30, 1, 1)}${slider('grow', 'Wait grows by', 1, 4, 0.5, 2)}${slider('max', 'Attempts allowed', 1, 12, 1, 6)}${slider('ok', 'The service works again on attempt', 1, 12, 1, 5)}
      </div>
      <ol class="tries" data-ref="tries"></ol>
      <p class="say" data-ref="say" role="status"></p>
      <pre class="made" aria-label="The same policy in Go"><code data-ref="code"></code></pre>`);
    const num = (n: string) => Number(ref<HTMLInputElement>(n).value);
    const draw = () => {
      const [first, grow, max, ok] = ['first', 'grow', 'max', 'ok'].map(num);
      setText(ref('firsto'), span(first)); setText(ref('growo'), `${grow}x`); setText(ref('maxo'), String(max)); setText(ref('oko'), String(ok));
      const last = Math.min(max, ok);
      const waits = Array.from({ length: last - 1 }, (_, i) => Math.min(first * grow ** i, first * 100));
      const longest = Math.max(1, ...waits);
      ref('tries').innerHTML = Array.from({ length: last }, (_, i) => {
        const good = i + 1 === ok;
        return `<li data-state="${good ? 'saved' : 'dead'}"><b>${i + 1}</b>${i < last - 1 ? `<i style="flex-grow:${(0.25 + waits[i] / longest).toFixed(3)}"><em>${span(waits[i])}</em></i>` : ''}</li>`;
      }).join('');
      const total = span(waits.reduce((a, b) => a + b, 0));
      setText(ref('say'), ok <= max
        ? (last === 1 ? 'It works the first time, so there is no wait.' : `Attempt ${ok} works, after ${total} of waiting. Your workflow sees only the good result.`)
        : `All ${max} ${max === 1 ? 'attempt' : 'attempts'} failed after ${total} of waiting. Your workflow gets the error and decides what to do.`);
      setText(ref('code'), `RetryPolicy: &sutra.RetryPolicy{\n    InitialInterval:    ${first} * time.Second,\n    BackoffCoefficient: ${grow},\n    MaxAttempts:        ${max},\n}`);
    };
    this.addEventListener('input', draw);
    draw();
  }
});
