import { mount, setText, ticker } from './lib';
import { STEPS, orderMarkup } from './order-markup';

const TICK = 100;
const WORK = 2600;   // how long an activity takes here
const LEASE = 3000;  // a real lease is set by your timeouts
const RESULT = ['"receipt-42"', '"maya"', 'fired', '"TRK-42"'];
type Mode = 'idle' | 'run' | 'dead' | 'pause' | 'done';

class OrderDemo extends HTMLElement {
  connectedCallback() {
    const ref = mount(this, orderMarkup);
    const lines = [...this.querySelectorAll<HTMLElement>('[data-step]')];
    const [go, kill, approve, say, rows, fill] = ['go', 'kill', 'approve', 'say', 'rows', 'fill'].map((n) => ref(n));
    let mode: Mode = 'idle';
    let step = 0, t = 0, worker = 1, alive = true, approved = false, crashes = 0;
    let attempts = [0, 0, 0, 0];
    const waiting = () => step === 1 || step === 2;

    const draw = () => {
      lines.forEach((l, i) => {
        l.dataset.state = i < step ? 'saved' : mode === 'idle' || i > step || mode === 'done' ? 'idle'
          : mode === 'dead' ? 'dead' : waiting() ? 'waiting' : 'running';
        const at = l.querySelector<HTMLElement>('.at')!;
        setText(at, i !== step || mode === 'idle' || mode === 'done' ? ''
          : mode === 'dead' ? `worker-${worker} is gone` : waiting() ? (step === 1 ? 'waiting for a person' : 'sleeping 3 days') : `worker-${worker}`);
      });
      fill.style.setProperty('--p', String(mode === 'done' ? 1 : step / 4));
      setText(go, mode === 'idle' ? 'Start the order' : mode === 'done' ? 'Run it again' : mode === 'pause' ? 'Continue' : 'Pause');
      (go as HTMLButtonElement).disabled = mode === 'dead';
      (kill as HTMLButtonElement).disabled = mode !== 'run' || !alive;
      (approve as HTMLButtonElement).disabled = mode !== 'run' || step !== 1 || approved;
      const want = Math.min(step, 4);
      if (rows.childElementCount !== want || rows.querySelector('.empty')) {
        if (!want) rows.innerHTML = '<li class="empty">Nothing yet</li>';
        else {
          rows.querySelector('.empty')?.remove();
          for (let i = rows.childElementCount; i < want; i++)
            rows.insertAdjacentHTML('beforeend', `<li><b>${STEPS[i]}</b><span>${RESULT[i]}</span>${attempts[i] > 1 ? `<em>attempt ${attempts[i]}</em>` : ''}</li>`);
        }
      }
    };

    const enter = (s: number) => {
      step = s; t = 0; attempts[s] = 1;
      if (s === 0) setText(say, 'The worker is charging the card. Try killing it now, or let it finish first.');
      if (s === 1) setText(say, 'The charge is saved. Approve the order to continue. No worker is busy while it waits.');
      if (s === 2) setText(say, 'Approved. Sleeping for three days. The timer is a row in PostgreSQL, so restarts do not matter.');
      if (s === 3) setText(say, `worker-${worker} is shipping the order. Kill it here and watch the charge stay saved.`);
      if (s === 4) {
        mode = 'done';
        const again = attempts.reduce((a, b) => a + b - 1, 0);
        setText(say, !crashes ? 'Done. Every step is saved. Run it again and kill the worker this time.'
          : again ? 'Done, even though the worker died. Only the step that was cut off ran again.'
            : 'Done. The worker died while the order was waiting, so there was nothing to run again.');
      }
    };
    const replace = () => { worker++; alive = true; };

    const tick = () => {
      if (mode !== 'run' && mode !== 'dead') return;
      t += TICK;
      if (mode === 'dead') {
        const left = Math.ceil((LEASE - t) / 1000);
        if (left > 0) return setText(say, `worker-${worker} died. Its claim on this step ends in ${left}s. Then another worker can take over.`);
        replace(); mode = 'run'; t = 0; attempts[step]++;
        setText(say, `worker-${worker} took over and is running ${STEPS[step]} again. ${step ? 'Charge is not run again: its result is saved.' : 'It sends the same idempotency key, so the payment provider can ignore a duplicate.'}`);
      } else if (step === 1 ? approved : t > WORK) {
        if (!alive) replace();
        enter(step + 1);
      }
      draw();
    };

    go.onclick = () => {
      if (mode === 'idle' || mode === 'done') {
        rows.innerHTML = ''; attempts = [0, 0, 0, 0]; approved = false; worker = 1; alive = true; crashes = 0; mode = 'run'; enter(0);
      } else if (mode === 'pause') mode = 'run';
      else if (mode === 'run') mode = 'pause';
      draw();
    };
    kill.onclick = () => {
      crashes++; alive = false;
      if (waiting()) setText(say, `worker-${worker} died, but it was not holding this order. Another worker continues when the wait ends.`);
      else { mode = 'dead'; t = 0; }
      draw();
    };
    approve.onclick = () => { approved = true; draw(); };
    ticker(this, TICK, tick);
    draw();
  }
}
customElements.define('sutra-order', OrderDemo);
