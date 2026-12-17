import { mount, setText } from './lib';

// Each run needs 2.5 hours, and the schedule fires every hour. [start, end, fire, how it ended]
type Bar = [number, number, number, string];
const POLICIES: Record<string, { say: string; bars: Bar[]; missed: number[] }> = {
  SKIP: { say: 'A fire that finds a run still open is skipped. This is the default and suits most jobs.', bars: [[0, 2.5, 0, ''], [3, 5, 3, '']], missed: [1, 2, 4] },
  BUFFER_ONE: { say: 'One fire waits its turn and starts as soon as the open run ends. Extra fires are dropped.', bars: [[0, 2.5, 0, ''], [2.5, 5, 1, '']], missed: [2, 4] },
  ALLOW_ALL: { say: 'Every fire starts a run, even if others are open. Use it only when runs do not affect each other.', bars: [[0, 2.5, 0, ''], [1, 3.5, 1, ''], [2, 4.5, 2, ''], [3, 5, 3, ''], [4, 5, 4, '']], missed: [] },
  CANCEL_OTHER: { say: 'The open run is asked to stop and can clean up. Then the new run starts.', bars: [[0, 1.2, 0, 'stop'], [1.2, 2.2, 1, 'stop'], [2.2, 3.2, 2, 'stop'], [3.2, 4.2, 3, 'stop'], [4.2, 5, 4, '']], missed: [] },
  TERMINATE_OTHER: { say: 'The open run is stopped at once, with no cleanup. Then the new run starts.', bars: [[0, 1, 0, 'stop'], [1, 2, 1, 'stop'], [2, 3, 2, 'stop'], [3, 4, 3, 'stop'], [4, 5, 4, '']], missed: [] },
};
const NOTE: Record<string, string> = { BUFFER_ONE: ' The 3:00 fire is now the one waiting.' };
customElements.define('sutra-overlap', class extends HTMLElement {
  connectedCallback() {
    const names = Object.keys(POLICIES);
    const ref = mount(this, `
      <div class="pick" role="group" aria-label="Overlap policy">${names.map((n) => `<button type="button" data-p="${n}">${n}</button>`).join('')}</div>
      <div class="hours" data-ref="hours"></div>
      <p class="say" data-ref="say" role="status"></p>`);
    const draw = (name: string) => {
      const p = POLICIES[name];
      this.querySelectorAll<HTMLElement>('[data-p]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.p === name)));
      ref('hours').innerHTML = [0, 1, 2, 3, 4].map((h) => `<span class="tick${p.missed.includes(h) ? ' missed' : ''}" style="left:${h * 20}%">${h}:00${p.missed.includes(h) ? ' skipped' : ''}</span>`).join('')
        + p.bars.map(([a, b, f, end], i) => `<span class="run ${end}" style="left:${a * 20}%;width:${(b - a) * 20}%;top:${2.2 + i * 1.9}rem;--i:${i}">${f}:00 run</span>`).join('');
      setText(ref('say'), p.say + (NOTE[name] ?? ''));
    };
    this.addEventListener('click', (e) => { const n = (e.target as HTMLElement).dataset?.p; if (n) draw(n); });
    draw('SKIP');
  }
});
