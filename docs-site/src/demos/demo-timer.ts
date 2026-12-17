import { mount, setText } from './lib';

const DAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday'];
customElements.define('sutra-timer', class extends HTMLElement {
  connectedCallback() {
    const ref = mount(this, `
      <ol class="days">${DAYS.map((d, i) => `<li><b>${d}</b>${i === 3 ? '<span>wake up at 09:00</span>' : i === 0 ? '<span>Sleep 3 days</span>' : ''}</li>`).join('')}</ol>
      <div class="split"><div class="card" data-ref="srv"><b>Sutra servers and workers</b><span data-ref="srvs"></span></div><div class="card"><b>Row in PostgreSQL</b><span data-ref="row"></span></div></div>
      <p class="say" data-ref="say" role="status"></p>
      <div class="controls"><button class="go" data-ref="day" type="button">Next day</button><button data-ref="power" type="button"></button></div>`);
    const days = [...this.querySelectorAll<HTMLElement>('.days li')];
    let day = 0, on = true, fired = -1;
    const draw = (say: string) => {
      days.forEach((d, i) => { d.dataset.state = i === fired ? 'saved' : i === day ? (on ? 'running' : 'dead') : i < day ? 'past' : ''; });
      ref('srv').dataset.state = on ? 'running' : 'dead';
      setText(ref('srvs'), on ? (fired >= 0 ? 'running the next step' : 'running, not holding this workflow') : 'all stopped');
      setText(ref('row'), fired >= 0 ? `timer fired on ${DAYS[fired]}` : 'timer due Thursday 09:00');
      setText(ref('power'), on ? 'Stop every server' : 'Start them again');
      setText(ref('day'), day === 4 || fired >= 0 ? 'Start over' : 'Next day');
      setText(ref('say'), say);
    };
    const fire = (late = false) => { fired = day; draw(!late ? 'It is Thursday. The timer fires and the workflow continues.' : 'The servers are back. The timer was already due, so it fires right away.'); };
    ref('day').onclick = () => {
      if (day === 4 || fired >= 0) { day = 0; fired = -1; on = true; return draw('The workflow called Sleep for three days. Move time forward, or stop the servers first.'); }
      day++;
      if (day >= 3 && on) return fire();
      draw(on ? 'Still sleeping. This costs one row in PostgreSQL and no worker time.' : day >= 3 ? 'The timer is due, but everything is off. Start the servers to see what happens.' : 'Everything is off, and the row is still there.');
    };
    ref('power').onclick = () => {
      on = !on;
      if (on && day >= 3 && fired < 0) return fire(true);
      draw(on ? 'Back up. The timer is still due on Thursday.' : 'You stopped every server and worker. The timer does not live in their memory.');
    };
    draw('The workflow called Sleep for three days. Move time forward, or stop the servers first.');
  }
});
