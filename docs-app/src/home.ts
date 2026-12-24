// homepage rollout demo, published to docs/assets/home.js
import { FlagdCore } from '@openfeature/flagd-core';

declare const document$: { subscribe(fn: () => void): void };

const USERS = 120;
const FLAG = '<svg viewBox="-4 -106 58 110" aria-hidden="true"><path d="M0 2V-102"/><path d="M0 0H46L34 16L46 32H0Z"/></svg>';
const core = new FlagdCore();
const quiet = { debug() {}, info() {}, warn() {}, error() {} };

function rollout(pct: number) {
  core.setConfigurations(
    JSON.stringify({
      flags: {
        'new-checkout': {
          state: 'ENABLED',
          variants: { on: true, off: false },
          defaultVariant: 'off',
          targeting: { fractional: [['on', pct], ['off', 100 - pct]] },
        },
      },
    }),
  );
}

const isOn = (user: string) =>
  core.resolveBooleanEvaluation('new-checkout', false, { targetingKey: user }, quiet).value;

document$.subscribe(() => {
  const field = document.querySelector<HTMLElement>('[data-fh-field]');
  const input = document.querySelector<HTMLInputElement>('#fh-rollout');
  if (!field || !input) return;
  field.innerHTML = FLAG.repeat(USERS);

  const render = () => {
    const pct = Number(input.value);
    let on = 0;
    rollout(pct);
    [...field.children].forEach((flag, n) => {
      const hit = isOn(`user-${n + 1}`);
      flag.classList.toggle('on', hit);
      if (hit) on++;
    });
    const summary = `${on} of ${USERS} users get the new checkout.`;
    document.querySelectorAll('[data-fh-pct]').forEach((el) => (el.textContent = String(pct)));
    document.querySelector('[data-fh-rest]')!.textContent = String(100 - pct);
    document.querySelector('[data-fh-summary]')!.textContent = summary;
    field.setAttribute('aria-label', summary);
  };

  input.addEventListener('input', render);
  render();
  field.closest('.fh-rollout')!.classList.add('fh-ready');
});
