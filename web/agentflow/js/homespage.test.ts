import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, button, findAll, flush, modalStub } from './testkit';
import { moveText } from './freebuffcard';
import { checkNote, SeatsPage } from './homespage';
import { movedLine } from './openinglines';
import { providerSignInNote } from './providersignin';
import { homeNote, seatWord } from './seathome';
import { seatShares, seatsHeadline } from './seatstatus';
import { seatTabFromSearch } from './seattabs';
import type { Computer, Home, HomePlace, HomeSeat, HomesView, Provider } from './workapi';

installFakeDom();

const JOB = { stage: 1, project: 'p', effort: 1, name: 'a.go', role: 'worker', last_output: 0 };
const COMPUTERS: Computer[] = [{ name: 'laptop', here: true, off: false }, { name: 'box', here: false, off: false }, { name: 'builder', here: false, off: true }];

function seat(callsign: string, busy = false): HomeSeat {
  return { callsign, open: true, job: busy ? JOB : undefined };
}

function home(over: Partial<Home> = {}): Home {
  return { name: 'home-1', title: 'Home 1', provider: 'freebuff', account: 'a@example.com', signed_in: 'a@example.com', state: 'ready', seats: [seat('fb-1a', true), seat('fb-1b')], ...over };
}

function place(over: Partial<HomePlace> = {}): HomePlace {
  return { at: 'laptop', to: 'laptop', pinned: false, moving: false, ...over };
}

function key(over: Partial<Provider> = {}): Provider {
  return { name: 'reflection', beam: true, on: true, models: ['Beam-1.0'], seats: 2, jobs: [], ...over };
}

function counts(homes: Home[], providers: Provider[] = []): number[] {
  return seatShares(homes, providers).map((s) => s.count);
}

test('the page counts what is busy, free and not available', () => {
  eq(counts([home(), home({ state: 'off' })]), [1, 1, 2]);
  eq(counts([home({ seats: [seat('fb-1a'), { callsign: 'fb-1b', open: false }] })]), [0, 1, 1]);
  eq(counts([home({ state: 'away', there: 'ready' }), home({ state: 'away' })]), [1, 1, 2]);
  eq(counts([], [key({ jobs: [JOB] }), key({ until: 1 }), key({ on: false }), key({ models: [] })]), [1, 1, 4]);
});

test('a seat says why it gets no work', () => {
  const ready = home();
  eq(seatWord(ready, ready.seats[1]), 'Free');
  eq(seatWord(ready, { callsign: 'x', open: false }), 'Not running');
  const stuck = { ...seat('x'), stuck: 'Its account is in use elsewhere' };
  eq(seatWord(ready, stuck), 'Its account is in use elsewhere');
  eq(counts([home({ seats: [stuck] })]), [0, 0, 1]);
  const spent = { ...seat('x'), until: 1 };
  eq(seatWord(ready, spent).startsWith('No hours left until '), true);
  eq(counts([home({ seats: [spent, { ...seat('y', true), until: 1 }] })]), [1, 0, 1]);
  const out = home({ state: 'signed_out' });
  eq(seatWord(out, out.seats[1]), 'Waits for the sign-in');
});

test('the line at the top speaks about the open tab, and a home that is switched off is no problem', () => {
  eq(seatsHeadline('freebuff', [home(), home({ state: 'off' })]), { kind: 'fine', head: '1 of 2 Freebuff seats is busy.', text: 'Nothing needs you.' });
  eq(seatsHeadline('freebuff', [home(), home({ title: 'Home 2', state: 'away', there: 'signed_out', node: 'box' })]).head, 'Home 2 needs you to sign in on box.');
  eq(seatsHeadline('freebuff', [home({ place: place({ silent: true }) })]).kind, 'waits');
  eq(seatsHeadline('freebuff', [home(), home({ title: 'Home 2', state: 'resting', until: 1 })]).kind, 'waits');
  eq(seatsHeadline('grok', [home({ provider: 'grok', state: 'off' })]).head, 'All Grok seats are switched off.');
  eq(seatsHeadline('codex', []).head, 'AF cannot use Codex seats yet.');
  eq(seatsHeadline('beam', [], [key(), key({ name: 'r3', account: 'three', until: 1 })]).text, 'Nothing needs you. three is used up and comes back by itself.');
  eq(seatsHeadline('others', []).head, 'There are no other seats yet.');
});

test('a home signed in with another account says so', () => {
  eq(homeNote(home({ signed_in: 'b@example.com' })), 'Signed in as b@example.com, not a@example.com. Two homes on one account share one limit.');
  eq(homeNote(home()), '');
  eq(homeNote(home({ state: 'off' })), 'Switched off. Its 2 seats are not used.');
});

test('a home that moves says where it goes, what it waits for, and what can be done', () => {
  eq(moveText(home({ place: place() }), COMPUTERS), null);
  eq(moveText(home({ place: place({ to: 'box', moving: true }) }), COMPUTERS), { text: 'Moves to box when its job is done.', warn: false, act: 'now' });
  eq(moveText(home({ seats: [], place: place({ to: 'box', moving: true }) }), COMPUTERS)?.text, 'Moving to box. Ready in a few seconds.');
  eq(moveText(home({ place: place({ to: 'builder', moving: true }) }), COMPUTERS)?.text, 'builder is off. The home goes there when it is back.');
  const silent = moveText(home({ place: place({ at: 'box', silent: true, moving: true, free: 1 }) }), COMPUTERS);
  eq([silent?.act, silent?.text.startsWith('box does not answer and may still use this home. AF waits until ')], ['take', true]);
  eq(moveText(home({ state: 'away', there: 'signed_out', place: place({ at: 'box', to: 'box' }) }), COMPUTERS)?.act, 'signin');
});

test('a dragged line lands where it is dropped', () => {
  eq(movedLine(['a', 'b', 'c'], 2, 0), ['c', 'a', 'b']);
  eq(movedLine(['a', 'b', 'c'], 0, 2), ['b', 'c', 'a']);
});

test('a running check says which computer runs it, and for which project', () => {
  eq(checkNote({ node: 'builder', project: 'game', name: 'The score page', for: 'laptop', since: 0 }), 'on builder · game · started ');
});

test('a sign-in on another computer says how it stands', () => {
  eq(providerSignInNote({ state: 'waiting' }, 'box'), 'Waiting for you to sign in…');
  eq(providerSignInNote({ state: 'not_answering' }, 'box'), 'box does not answer. AF keeps asking.');
  eq(providerSignInNote({ state: 'failed', reason: 'it ran out' }, 'box'), 'The sign-in failed: it ran out. Close this and try again.');
});

interface Sent { method: string; path: string; body: unknown }
type Init = { method?: string; body?: string };
type Globals = Record<string, unknown>;

/** Opened is the page in a browser that stands on an address, with a server that answers with one view. */
class Opened {
  readonly sent: Sent[] = [];
  readonly host = new FakeEl('DIV');
  readonly page: SeatsPage;
  search: string;
  private readonly before: Globals = {};

  constructor(private view: HomesView, search: string) {
    this.search = search;
    const g = globalThis as unknown as Globals;
    for (const name of ['window', 'fetch']) this.before[name] = g[name];
    g.window = { location: { search, hash: '', pathname: '/' }, history: { replaceState: this.go.bind(this) }, addEventListener: nothing, removeEventListener: nothing };
    g.fetch = this.answer.bind(this);
    this.page = new SeatsPage();
    this.page.mount(asEl(this.host));
  }

  private go(_data: unknown, _title: string, url: string): void {
    this.search = url.slice(url.indexOf('?'));
  }

  private answer(path: string, init: Init = {}): Promise<unknown> {
    const method = init.method ?? 'GET';
    if (method !== 'GET') this.sent.push({ method, path, body: init.body ? JSON.parse(init.body) : undefined });
    const login = path.includes('node=box') ? { state: 'signed_in', email: 'codex@example.com' } : { state: 'none' };
    const body = path.startsWith('/api/provider-logins/') ? login : this.view;
    return Promise.resolve({ ok: true, status: 200, statusText: '', json: () => Promise.resolve(body) });
  }

  async press(el: FakeEl): Promise<void> {
    this.page.handleEvent({ type: 'click', target: el } as unknown as Event);
    await settle();
  }

  tab(id: string): Promise<void> {
    return this.press(byAttr(this.host, 'data-tab', id)[0]);
  }

  card(name: string): FakeEl {
    return (byAttr(this.host, 'data-home-card', name)[0] ?? byAttr(this.host, 'data-provider-card', name)[0]);
  }

  close(): void {
    this.page.dispose();
    Object.assign(globalThis as unknown as Globals, this.before);
  }
}

function nothing(): void {}

async function settle(): Promise<void> {
  for (let n = 0; n < 10; n++) await flush();
}

async function withPage(view: Partial<HomesView>, search: string, check: (o: Opened) => Promise<void>): Promise<void> {
  const stub = modalStub();
  const o = new Opened({ homes: [], terminals: [], checks: [], computers: COMPUTERS, ...view }, search);
  await settle();
  try {
    await check(o);
  } finally {
    o.close();
    stub.restore();
  }
}

function openTab(o: Opened): string | null {
  return byAttr(o.host, 'aria-selected', 'true')[0].getAttribute('data-tab');
}

test('there is a tab for each maker, and the open one is kept in the address', () => withPage({}, '', async (o) => {
  eq(byAttr(o.host, 'data-do', 'tab').map((t) => t.textContent), ['Freebuff', 'Grok', 'Codex', 'Beam', 'Others']);
  eq(openTab(o), 'freebuff');
  await o.tab('beam');
  eq([openTab(o), o.search], ['beam', '?tab=beam']);
  eq([seatTabFromSearch('?tab=beam'), seatTabFromSearch('?tab=nothing')], ['beam', 'freebuff']);
}));

test('a tab with a home that needs the owner has a mark, whichever tab is open', () => withPage({ homes: [home({ state: 'signed_out' })] }, '?tab=beam', async (o) => {
  const marked = byAttr(o.host, 'data-do', 'tab').filter((t) => findAll(t, (e) => e.className === 'tab-mark').length > 0);
  eq(marked.map((t) => t.getAttribute('data-tab')), ['freebuff']);
}));

test('an account of two computers has one card with a row for each, and shows only its maker', () => {
  const homes = [home({ seats: [seat('fb-1a')] }), home({ provider: 'grok', state: 'ready', seats: [seat('gk-1a', true)] }), home({ provider: 'grok', node: 'box', state: 'signed_out', signed_in: '', seats: [seat('gk-1a'), seat('gk-1b')] })];
  return withPage({ homes }, '?tab=grok', async (o) => {
    eq(byAttr(o.host, 'data-home-card', 'home-1').length, 1);
    const card = o.card('home-1');
    eq(findAll(card, (e) => e.className.startsWith('on-computer')).map((r) => r.getAttribute('data-computer')), ['laptop', 'box', 'builder']);
    ok(card.textContent.includes('Home 1 Grok') && card.textContent.includes('Not signed in here. 2 seats wait for it.'), card.textContent);
    eq(byAttr(card, 'data-seat', 'fb-1a').length, 0, 'no Freebuff seat on the Grok card');
    eq(byAttr(card, 'data-do', 'pace').length, 0, 'Grok has no pace');
    eq(byAttr(card, 'data-do', 'provider-signin')[0].getAttribute('data-node'), 'box');
    eq(byAttr(card, 'data-seat', 'gk-1a')[0].getAttribute('data-do'), 'watch');
  });
});

test('Works on names the computer AF chose, and a chosen computer is sent with the mark', () => {
  const stands = home({ place: place(), seats: [{ ...seat('fb-1-beam'), model: 'Beam 1.0' }] });
  return withPage({ homes: [stands] }, '', async (o) => {
    const select = byAttr(o.host, 'data-works-on', 'home-1')[0];
    const options = findAll(select, (e) => e.tagName === 'OPTION');
    eq(options.map((e) => e.textContent), ['Automatic: now on laptop', 'laptop', 'box', 'builder (off)']);
    eq(options.map((e) => e.hasAttribute('disabled')), [false, false, false, true]);
    ok(o.card('home-1').textContent.includes('fb-1-beam · Beam'), 'the seat names its model');
    await o.page.place(stands, 'box');
    await o.page.place(stands, '');
    eq(o.sent, [{ method: 'PUT', path: '/api/nodes/homes/home-1', body: { node: 'box', pin: true } }, { method: 'PUT', path: '/api/nodes/homes/home-1', body: { node: 'laptop', pin: false } }]);
  });
});

test('the page is not drawn again while the list of computers is open', () => withPage({ homes: [home({ place: place() })] }, '', async (o) => {
  const before = byAttr(o.host, 'data-works-on', 'home-1')[0];
  o.page.choosing(true);
  await o.tab('grok');
  ok(byAttr(o.host, 'data-works-on', 'home-1')[0] === before, 'the open list is still there');
  o.page.choosing(false);
  eq(byAttr(o.host, 'data-works-on', 'home-1').length, 0);
}));

test('a home that waits for its jobs can be moved now', () => withPage({ homes: [home({ state: 'leaving', place: place({ to: 'box', moving: true }) })] }, '', async (o) => {
  await o.press(button(o.host, 'Move it now'));
  eq(o.sent, [{ method: 'PUT', path: '/api/nodes/homes/home-1', body: { node: 'box', now: true } }]);
}));

test('a Beam account shows its name and is switched off for one computer only', () => {
  const providers = [key({ account: 'one', jobs: [{ ...JOB, stage: 41, task: 'T3' }] }), key({ account: 'one', node: 'box', until: 1 }), key({ name: 'opencode', beam: false })];
  return withPage({ providers }, '?tab=beam', async (o) => {
    eq(byAttr(o.host, 'data-provider-card', 'opencode').length, 0, 'other providers are on their own tab');
    const card = o.card('reflection');
    ok(card.textContent.includes('one Beam') && card.textContent.includes('Used up. AF asks again at '), card.textContent);
    const output = byAttr(card, 'data-do', 'output')[0];
    eq([output.getAttribute('data-stage'), output.getAttribute('data-task')], ['41', 'T3']);
    await o.page.flipProvider({ ...providers[1], node: 'box' }, false);
    eq(o.sent, [{ method: 'PUT', path: '/api/providers/reflection/switch', body: { node: 'box', on: false } }]);
    await o.tab('others');
    ok(o.card('opencode').textContent.includes('Free'), 'the other provider has free seats');
  });
});

test('a Grok home is switched on the computer it is on', () => withPage({}, '?tab=grok', async (o) => {
  await o.page.flip(home({ provider: 'grok', node: 'box' }), true);
  eq(o.sent, [{ method: 'PUT', path: '/api/homes/home-1?provider=grok', body: { on: true, node: 'box' } }]);
}));

test('a Codex account says where it is signed in, and that AF cannot use it yet', () => withPage({}, '?tab=codex', async (o) => {
  await settle();
  const card = o.card('home-1');
  ok(card.textContent.includes('Signed in. AF cannot use its seats yet.') && card.textContent.includes('codex@example.com'), card.textContent);
  eq(byAttr(card, 'data-do', 'provider-signin').map((b) => b.getAttribute('data-node')), ['laptop']);
}));

test('a used-up model has a row and can be cleared', () => withPage({ homes: [home({ used_up: [{ model: 'DeepSeek', until: 1 }] })] }, '', async (o) => {
  const row = byAttr(o.host, 'data-used-up-model', 'DeepSeek')[0];
  ok(row.textContent.includes('DeepSeek used up until '), row.textContent);
  await o.press(button(row, 'Clear'));
  eq(o.sent, [{ method: 'POST', path: '/api/homes/home-1/used-up/clear?provider=freebuff', body: { model: 'DeepSeek' } }]);
}));

test('a pace change names the maker of the home', () => withPage({ homes: [home()] }, '', async (o) => {
    await o.press(byAttr(o.host, 'data-fast', 'true')[0]);
    eq(o.sent, [{ method: 'PUT', path: '/api/homes/home-1?provider=freebuff', body: { fast: true } }]);
}));

void run('homespage');
