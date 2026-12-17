import { mount, setText, ticker } from './lib';

type Phase = 'work' | 'frozen' | 'b' | 'bdone' | 'late';
customElements.define('sutra-lease', class extends HTMLElement {
  connectedCallback() {
    const card = (n: string) => `<div class="card" data-ref="${n}"><b>Worker ${n.toUpperCase()}</b><span data-ref="${n}s"></span></div>`;
    const ref = mount(this, `
      <div class="lease">${card('a')}<div class="card task" data-ref="task"><b>Ship order-42</b><span data-ref="token"></span><i class="bar"><u data-ref="bar"></u></i><span data-ref="left"></span></div>${card('b')}</div>
      <p class="say" data-ref="say" role="status"></p>
      <div class="controls"><button class="go" data-ref="act" type="button"></button></div>`);
    let phase: Phase = 'work', left = 5, t = 0;
    const draw = () => {
      const view: Record<Phase, [string, string, string, string, string]> = {
        work: ['shipping, holds key 7f3a', 'free', 'key 7f3a', 'Worker A holds the task. Each heartbeat renews its claim.', 'Freeze worker A'],
        frozen: ['frozen', 'free', 'key 7f3a', 'Worker A stopped answering. Nobody else may touch the task until its claim runs out.', 'Waiting for the claim to end'],
        b: ['frozen', 'shipping, holds key c91e', 'key c91e', 'The claim ended, so worker B took the task and got a new key.', 'Worker B is shipping'],
        bdone: ['frozen', 'done, result saved', 'finished with key c91e', 'Worker B finished. Now worker A wakes up and still thinks the task is its own.', 'Wake worker A'],
        late: ['rejected: LEASE_LOST', 'done, result saved', 'finished with key c91e', 'Worker A sent its result with the old key 7f3a. Sutra refused it, so the saved result did not change.', 'Start over'],
      };
      const [a, b, token, say, act] = view[phase];
      setText(ref('as'), a); setText(ref('bs'), b); setText(ref('token'), token); setText(ref('say'), say); setText(ref('act'), act);
      ref('a').dataset.state = phase === 'work' ? 'running' : 'dead';
      ref('b').dataset.state = phase === 'b' ? 'running' : phase === 'bdone' || phase === 'late' ? 'saved' : '';
      ref('task').dataset.owner = phase === 'work' || phase === 'frozen' ? 'a' : 'b';
      ref<HTMLButtonElement>('act').disabled = phase === 'frozen' || phase === 'b';
      ref('bar').style.width = `${phase === 'bdone' || phase === 'late' ? 0 : left * 20}%`;
      setText(ref('left'), phase === 'bdone' || phase === 'late' ? 'no claim needed' : `claim ends in ${Math.ceil(left)}s`);
    };
    ref('act').onclick = () => {
      if (phase === 'work') phase = 'frozen';
      else if (phase === 'bdone') phase = 'late';
      else if (phase === 'late') { phase = 'work'; left = 5; }
      t = 0; draw();
    };
    ticker(this, 250, () => {
      t += 250;
      if (phase === 'work' || phase === 'b') left = left <= 3.5 ? 5 : left - 0.25; // a heartbeat renews it
      if (phase === 'frozen' && (left -= 0.25) <= 0) { phase = 'b'; left = 5; t = 0; }
      if (phase === 'b' && t > 4000) phase = 'bdone';
      draw();
    });
    draw();
  }
});
