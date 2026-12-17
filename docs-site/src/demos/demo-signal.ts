import { mount, setText } from './lib';

customElements.define('sutra-signal', class extends HTMLElement {
  connectedCallback() {
    const ref = mount(this, `
      <div class="mail">
        <div class="card"><b>Your app</b><span>calls SignalWorkflow</span></div>
        <div class="box"><p class="side-title">Mailbox for order-42</p><div class="letters" data-ref="box"></div></div>
        <div class="card" data-ref="wf"><b>The workflow</b><span data-ref="got"></span></div>
      </div>
      <p class="say" data-ref="say" role="status"></p>
      <div class="controls"><button class="go" data-ref="send" type="button">Send a message</button><button data-ref="take" type="button">Reach the next Receive</button></div>`);
    let sent = 0, waiting = false;
    const box: number[] = [], got: number[] = [];
    const draw = (say: string) => {
      ref('box').innerHTML = box.length ? box.map((n) => `<span>item ${n}</span>`).join('') : '<em>empty</em>';
      setText(ref('got'), waiting ? 'waiting in Receive' : got.length ? `received ${got.slice(-6).map((n) => `item ${n}`).join(', ')}` : 'busy charging the card');
      ref('wf').dataset.state = waiting ? 'waiting' : got.length ? 'saved' : 'running';
      ref<HTMLButtonElement>('take').disabled = waiting;
      ref<HTMLButtonElement>('send').disabled = box.length >= 5;
      setText(ref('say'), say);
    };
    ref('send').onclick = () => {
      sent++;
      if (waiting) { waiting = false; got.push(sent); return draw(`The workflow was waiting, so item ${sent} woke it up.`); }
      box.push(sent);
      draw(box.length >= 5 ? 'Five messages are waiting and none is lost. Let the workflow read some.' : `The workflow is busy, so item ${sent} waits in the mailbox. It is safe in PostgreSQL.`);
    };
    ref('take').onclick = () => {
      const n = box.shift();
      if (n === undefined) { waiting = true; return draw('The mailbox is empty, so the workflow waits here. No worker is busy. Send a message to wake it.'); }
      got.push(n);
      draw(`The workflow received item ${n}, the oldest one. It is never delivered twice.`);
    };
    draw('The workflow is busy with another step. Send it a message anyway.');
  }
});
