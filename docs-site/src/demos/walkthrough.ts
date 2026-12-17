import { mount, setText } from './lib';

type Step = [title: string, detail: string, action?: string];

// Nothing runs on a server. Readers advance the simulation at their own pace.
export function walkthrough(name: string, steps: Step[]) {
  customElements.define(name, class extends HTMLElement {
    connectedCallback() {
      const ref = mount(this, `
        <div role="status" aria-atomic="true">
          <p class="side-title" data-ref="count"></p>
          <div class="card" data-ref="card"><b data-ref="title"></b><span data-ref="detail"></span></div>
        </div>
        <div class="controls">
          <button type="button" class="go" data-ref="next"></button>
          <button type="button" data-ref="back">Back</button>
        </div>`);
      let index = 0;
      const back = ref<HTMLButtonElement>('back');
      const render = () => {
        const [title, detail, action] = steps[index];
        setText(ref('count'), `Simulation · Step ${index + 1} of ${steps.length}`);
        setText(ref('title'), title);
        setText(ref('detail'), detail);
        setText(ref('next'), action ?? 'Run again');
        ref('card').dataset.state = action ? 'waiting' : 'saved';
        back.disabled = index === 0;
      };
      ref('next').onclick = () => { index = (index + 1) % steps.length; render(); };
      back.onclick = () => { index--; render(); };
      render();
    }
  });
}
