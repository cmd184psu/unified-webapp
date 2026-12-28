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
  { what: 'Writing a.go', seat: 'fb-1a', maker: 'Freebuff', account: 'Home 1', computer: 'local', project: 'shelf', last_output: 1700000000000, action: 'watch', stage: 12, peer: '', task: '' },
  { what: 'Checking main.go', seat: 'fb-2a', maker: 'Freebuff', account: 'Home 2', computer: 'builder', project: 'laps', last_output: 1700000001000, action: 'watch', stage: 21, peer: 'builder', task: '' },
  { what: 'Writing src/a.go', seat: 'opencode', maker: 'Opencode', account: 'opencode', computer: 'local', project: 'game', last_output: 1700000002000, action: 'output', stage: 41, peer: '', task: 'T3' },
  { what: 'Writing src/b.go', seat: 'gpu', maker: 'Gpu', account: 'gpu', computer: 'builder', project: 'laps', last_output: 1700000003000, action: 'output', stage: 42, peer: 'builder', task: 'T4' },
];

/** mountWall shows the Wall of work for a view and hands its host to check, then closes it. */
async function mountWall(feed: HomesView, check: (host: FakeEl) => void): Promise<void> {
  installFakeDom();
  const prevFetch = (globalThis as unknown as { fetch: unknown }).fetch;
  (globalThis as unknown as { fetch: unknown }).fetch = () =>
    Promise.resolve({ ok: true, status: 200, statusText: 'OK', json: () => Promise.resolve(feed) });
  try {
    const host = new FakeEl('DIV');
    const page = new WallOfWork();
    page.mount(asEl(host));
    for (let n = 0; n < 8; n++) await flush();
    check(host);
    page.dispose();
  } finally {
    (globalThis as unknown as { fetch: unknown }).fetch = prevFetch;
  }
}

test('TestWallOfWorkCards', async () => {
  eq(wallCards(view), cardsWanted, 'one card per running job, with its maker, account and computer');

  await mountWall(view, (host) => {
    const cards = findAll(host, (e) => e.hasAttribute('data-wall-card'));
    eq(cards.length, 4, 'one closed card per running job');
    const want = cardsWanted;
    for (let i = 0; i < cards.length; i++) {
      const card = cards[i];
      const text = card.textContent;
      eq(card.tagName, 'BUTTON', `card ${i} opens its job when pressed`);
      for (const word of [want[i].what, want[i].seat, want[i].maker, want[i].account, want[i].computer, want[i].project]) {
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
  });
});

// Shows: every card names its maker Freebuff, Grok, Codex or Beam, its home or account, its seat and its computer.
test('TestWallMakerAndComputer', async () => {
  const makers: HomesView = {
    homes: [
      { name: 'home-1', title: 'Freebuff home', account: 'fb@example.com', signed_in: 'fb@example.com', state: 'ready', seats: [{ callsign: 'fb-1a', open: true, job: job({ stage: 11 }) }] },
      { name: 'home-2', title: 'Grok home', account: 'grok@example.com', signed_in: 'grok@example.com', state: 'ready', provider: 'grok', seats: [{ callsign: 'gk-2a', open: true, job: job({ stage: 22 }) }] },
      { name: 'home-3', title: 'Codex home', account: 'codex@example.com', signed_in: 'codex@example.com', state: 'ready', provider: 'codex', seats: [{ callsign: 'cx-3a', open: true, job: job({ stage: 33 }) }] },
    ],
    providers: [
      { name: 'beam', models: ['Beam 1.0'], seats: 1, jobs: [job({ stage: 44, project: 'laps' })] },
    ],
    terminals: [],
    checks: [],
  };

  const cards = wallCards(makers);
  eq(cards.map((c) => c.maker), ['Freebuff', 'Grok', 'Codex', 'Beam'], 'each job names its maker');
  eq(cards.map((c) => c.account), ['Freebuff home', 'Grok home', 'Codex home', 'beam'], 'each job names its home or account');
  eq(cards.map((c) => c.seat), ['fb-1a', 'gk-2a', 'cx-3a', 'beam'], 'each job names its seat');
  eq(cards.map((c) => c.computer), ['local', 'local', 'local', 'local'], 'each job names its computer');

  await mountWall(makers, (host) => {
    const shown = findAll(host, (e) => e.hasAttribute('data-wall-card'));
    eq(shown.length, 4, 'one card per job');
    for (let i = 0; i < shown.length; i++) {
      const card = shown[i];
      const want = cards[i];
      eq(card.getAttribute('data-maker'), want.maker, `card ${i} marks its maker`);
      for (const word of [want.maker, want.account, want.seat, want.computer]) {
        ok(card.textContent.includes(word), `card ${i} shows ${word}: ${card.textContent}`);
      }
      const labels = findAll(card, (e) => e.hasAttribute('data-maker'));
      eq(labels.map((e) => e.getAttribute('data-maker')), [want.maker], `card ${i} shows one maker label`);
      eq(labels.map((e) => e.textContent), [want.maker], `card ${i} writes the maker on its label`);
      ok(labels[0].className.includes('badge'), `card ${i} shows the maker as a label: ${labels[0].className}`);
    }
  });
});

void run('wallofwork');
