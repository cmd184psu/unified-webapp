import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll, flush } from './testkit';
import { WallOfWork, wallCards, type WallCard } from './wallofwork';
import type { HomesView, SeatJob } from './workapi';

function job(over: Partial<SeatJob> = {}): SeatJob {
  return { stage: 12, project: 'shelf', effort: 7, name: 'a.go', role: 'worker', last_output: 1700000000000, ...over };
}

const view: HomesView = {
  homes: [
    {
      name: 'home-1', title: 'Home 1', account: 'a@example.com', signed_in: 'a@example.com', state: 'ready',
      seats: [
        { callsign: 'fb-1a', open: true, job: job({ stage: 12, project: 'shelf', name: 'a.go', last_output: 1700000000000 }) },
        { callsign: 'fb-1b', open: true },
      ],
    },
    {
      name: 'home-2', title: 'Home 2', account: 'b@example.com', signed_in: 'b@example.com', state: 'away', node: 'builder',
      seats: [
        { callsign: 'fb-2a', open: true, peer: 'builder', job: job({ stage: 21, project: 'laps', name: 'main.go', role: 'reviewer', last_output: 1700000001000 }) },
      ],
    },
  ],
  providers: [
    { name: 'opencode', models: ['deepseek'], seats: 2, jobs: [job({ stage: 41, project: 'game', task: 'T3', name: 'src/a.go', last_output: 1700000002000 })] },
    { name: 'gpu', models: ['m'], seats: 1, node: 'builder', jobs: [job({ stage: 42, project: 'laps', task: 'T4', name: 'src/b.go', last_output: 1700000003000 })] },
  ],
  terminals: [],
  checks: [],
};

const cardsWanted: WallCard[] = [
  { what: 'Writing a.go', seat: 'fb-1a', provider: 'Home 1', computer: 'local', project: 'shelf', last_output: 1700000000000, action: 'watch', stage: 12, peer: '', task: '' },
  { what: 'Checking main.go', seat: 'fb-2a', provider: 'Home 2', computer: 'builder', project: 'laps', last_output: 1700000001000, action: 'watch', stage: 21, peer: 'builder', task: '' },
  { what: 'Writing src/a.go', seat: 'opencode', provider: 'opencode', computer: 'local', project: 'game', last_output: 1700000002000, action: 'output', stage: 41, peer: '', task: 'T3' },
  { what: 'Writing src/b.go', seat: 'gpu', provider: 'gpu', computer: 'builder', project: 'laps', last_output: 1700000003000, action: 'output', stage: 42, peer: 'builder', task: 'T4' },
];

test('TestWallOfWorkCards', async () => {
  eq(wallCards(view), cardsWanted, 'one card per running job, with its provider and computer');

  installFakeDom();
  const prevFetch = (globalThis as unknown as { fetch: unknown }).fetch;
  (globalThis as unknown as { fetch: unknown }).fetch = () =>
    Promise.resolve({ ok: true, status: 200, statusText: 'OK', json: () => Promise.resolve(view) });
  try {
    const host = new FakeEl('DIV');
    const page = new WallOfWork();
    page.mount(asEl(host));
    for (let n = 0; n < 8; n++) await flush();
    page.dispose();

    const cards = findAll(host, (e) => e.hasAttribute('data-wall-card'));
    eq(cards.length, 4, 'one closed card per running job');
    const want = cardsWanted;
    for (let i = 0; i < cards.length; i++) {
      const card = cards[i];
      const text = card.textContent;
      eq(card.tagName, 'BUTTON', `card ${i} opens its job when pressed`);
      for (const word of [want[i].what, want[i].seat, want[i].provider, want[i].computer, want[i].project]) {
        ok(text.includes(word), `card ${i} shows ${word}: ${text}`);
      }
      const age = findAll(card, (e) => e.hasAttribute('data-since'));
      eq(age.map((e) => e.getAttribute('data-since')), [String(want[i].last_output)], `card ${i} shows when it last wrote`);
      eq(findAll(card, (e) => e.tagName === 'PRE' || e.className.includes('output')).length, 0, `card ${i} shows no output`);
      eq(card.getAttribute('data-do'), want[i].action, `card ${i} opens the right live view`);
      eq(card.getAttribute('data-seat'), want[i].seat, `card ${i} names its seat`);
      eq(card.getAttribute('data-peer'), want[i].peer, `card ${i} names the peer node for a remote job`);
    }
    eq(cards[1].getAttribute('data-do'), 'watch', 'a remote card opens the remote seat terminal');
    eq(cards[1].getAttribute('data-peer'), 'builder', 'a remote card uses the peer node');
    eq([cards[2].getAttribute('data-stage'), cards[2].getAttribute('data-task')], ['41', 'T3'], 'a provider card opens its stage stream');
    eq(cards[3].getAttribute('data-peer'), 'builder', 'a peer provider card names its peer node');
    ok(cards[3].textContent.includes('builder'), `a peer provider card shows its computer: ${cards[3].textContent}`);
  } finally {
    (globalThis as unknown as { fetch: unknown }).fetch = prevFetch;
  }
});

void run('wallofwork');
