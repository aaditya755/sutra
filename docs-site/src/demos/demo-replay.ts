import { mount, setText } from './lib';

// What happens on each click: the line being read, what it does, and whether work really happens.
const SCENES: { line: number; saved: number; real: boolean; run: string; say: string }[] = [
  { line: -1, saved: 0, real: false, run: 'First run', say: 'A worker is about to run this function from the top. Nothing is saved yet.' },
  { line: 0, saved: 1, real: true, run: 'First run', say: 'Charge runs for real. The payment provider is called, and "receipt-42" is saved as step 1.' },
  { line: 1, saved: 1, real: false, run: 'First run', say: 'Sleep saves a timer. The worker stops here and is free to do other work.' },
  { line: -1, saved: 2, real: false, run: 'Three days later', say: 'The timer fires. The old worker is gone, so a new one runs the same function from the top.' },
  { line: 0, saved: 2, real: false, run: 'Second run', say: 'Charge is already in the journal. Sutra hands back "receipt-42" at once. Nobody is charged again.' },
  { line: 1, saved: 2, real: false, run: 'Second run', say: 'The timer already fired, so Sleep returns at once.' },
  { line: 2, saved: 3, real: true, run: 'Second run', say: 'Ship has no saved result, so it runs for real. This is how the workflow carries on where it stopped.' },
];
const CODE = ['receipt := ExecuteActivity("Charge")', 'Sleep(3 * 24 * time.Hour)', 'tracking := ExecuteActivity("Ship")'];
const ROWS = ['<b>1 Charge</b><span>"receipt-42"</span>', '<b>2 timer</b><span>fired</span>', '<b>3 Ship</b><span>"TRK-42"</span>'];

customElements.define('sutra-replay', class extends HTMLElement {
  connectedCallback() {
    const ref = mount(this, `
      <div class="split">
        <div><p class="side-title" data-ref="run"></p><div class="mini-code">${CODE.map((c) => `<div><code>${c}</code><span></span></div>`).join('')}</div></div>
        <div><p class="side-title">The journal</p><ol class="rows">${ROWS.map((r) => `<li>${r}</li>`).join('')}</ol></div>
      </div>
      <p class="say" data-ref="say" role="status"></p>
      <div class="controls"><button class="go" data-ref="next" type="button">Next</button><button data-ref="back" type="button">Back</button><span class="count" data-ref="count"></span></div>`);
    const lines = [...this.querySelectorAll<HTMLElement>('.mini-code > div')];
    const rows = [...this.querySelectorAll<HTMLElement>('.rows li')];
    let i = 0;
    const draw = () => {
      const s = SCENES[i];
      setText(ref('run'), s.run); setText(ref('say'), s.say); setText(ref('count'), `${i + 1} of ${SCENES.length}`);
      setText(ref('next'), i === SCENES.length - 1 ? 'Start over' : 'Next');
      ref<HTMLButtonElement>('back').disabled = i === 0;
      lines.forEach((l, n) => {
        l.dataset.state = n === s.line ? (s.real ? 'running' : i > 3 ? 'saved' : 'waiting') : '';
        setText(l.querySelector('span')!, n !== s.line ? '' : s.real ? 'runs for real' : i > 3 ? 'from the journal' : 'waits');
      });
      rows.forEach((r, n) => { r.classList.toggle('off', n >= s.saved); });
    };
    ref('next').onclick = () => { i = (i + 1) % SCENES.length; draw(); };
    ref('back').onclick = () => { i = Math.max(0, i - 1); draw(); };
    draw();
  }
});
