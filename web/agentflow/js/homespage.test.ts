import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, button, findAll, flush, modalStub } from './testkit';
import { checkNote, homeNote, seatsHeadline, seatShares, seatWord, SeatsPage } from './homespage';
import { movedLine } from './openinglines';
import type { Home, HomeSeat, Provider } from './workapi';

installFakeDom();

function seat(callsign: string, busy = false): HomeSeat {
  return { callsign, open: true, job: busy ? { stage: 1, project: 'p', effort: 1, name: 'a.go', role: 'worker', last_output: 0 } : undefined };
}

function home(over: Partial<Home>): Home {
  return { name: 'home-1', title: 'Home 1', account: 'a@example.com', signed_in: 'a@example.com', state: 'ready', seats: [seat('fb-1a', true), seat('fb-1b')], ...over };
}

test('the page counts what is busy, free and not available', () => {
  const homes = [home({}), home({ state: 'off' })];
  eq(seatShares(homes).map((s) => s.count), [1, 1, 2]);
  eq(seatsHeadline(homes).head, '1 of 2 seats is busy.');
  eq(seatsHeadline(homes).text, 'Nothing needs you. Home 1 is switched off.');
});

test('a seat that is not running is not free', () => {
  const homes = [home({ seats: [seat('fb-1a'), { callsign: 'fb-1b', open: false }] })];
  eq(seatShares(homes).map((s) => s.count), [0, 1, 1]);
});

test('only the seat of a home that gets work is called free', () => {
  const ready = home({});
  const out = home({ state: 'signed_out' });
  eq(seatWord(ready, ready.seats[1]), 'Free');
  eq(seatWord(out, out.seats[1]), 'Not available');
  eq(seatWord(ready, { callsign: 'fb-1c', open: false }), 'Not running');
});

test('a seat without hours says when it is back and is not counted as free', () => {
  const spent = { ...seat('fb-1b'), until: 1 };
  const ready = home({ seats: [seat('fb-1a'), spent] });
  eq(seatWord(ready, spent).startsWith('No hours left until '), true);
  eq(seatShares([ready]).map((s) => s.count), [0, 1, 1]);
  eq(seatShares([home({ seats: [{ ...seat('fb-1a', true), until: 1 }] })]).map((s) => s.count), [1, 0, 0]);
});

test('the seats of a provider without terminals count like those of a home', () => {
  const job = { stage: 1, project: 'p', effort: 1, role: 'worker', last_output: 0 };
  const works: Provider = { name: 'opencode', models: ['m'], seats: 2, jobs: [job] };
  const spent: Provider = { name: 'beam', models: ['m'], seats: 2, until: 1, jobs: [] };
  const unused: Provider = { name: 'other', models: [], seats: 3, jobs: [] };
  eq(seatShares([home({})], [works, spent, unused]).map((s) => s.count), [2, 2, 2]);
  eq(seatsHeadline([home({})], [works]).head, '2 of 4 seats are busy.');
});

test('a signed-out home needs the owner, a resting one does not', () => {
  eq(seatsHeadline([home({}), home({ title: 'Home 2', state: 'signed_out' })]).head, 'Home 2 needs you to sign in.');
  eq(seatsHeadline([home({}), home({ title: 'Home 2', state: 'signed_out' })]).kind, 'needs');
  eq(seatsHeadline([home({ state: 'signed_out' })]).head, 'Sign in to your accounts.');
  eq(seatsHeadline([home({}), home({ title: 'Home 2', state: 'resting', until: 1 })]).kind, 'waits');
  eq(seatsHeadline([]).head, 'There are no seats yet.');
});

test('a home signed in with another account says so', () => {
  eq(homeNote(home({ signed_in: 'b@example.com' })), 'Signed in as b@example.com, not a@example.com. Two homes on one account share one limit.');
  eq(homeNote(home({})), '');
  eq(homeNote(home({ state: 'off' })), 'Switched off. Its 2 seats are not used.');
});

test('a home on another node says so, and its seats count when they can be given work', () => {
  eq(homeNote(home({ state: 'away', node: 'box', signed_in: '' })), 'box uses it now.');
  eq(homeNote(home({ state: 'away', there: 'signed_out', node: 'box' })), 'box uses it now. Sign in on box.');
  eq(homeNote(home({ state: 'away', there: 'off', node: 'box' })), 'box uses it now. It is switched off there.');
  eq(homeNote(home({ state: 'leaving', node: 'box' })), 'Moves to box when its last jobs are done.');
  eq(seatShares([home({}), home({ state: 'away', there: 'ready', node: 'box' })]).map((s) => s.count), [2, 2, 0]);
  eq(seatShares([home({}), home({ state: 'away', node: 'box' })]).map((s) => s.count), [1, 1, 2]);
});

test('a dragged line lands where it is dropped', () => {
  eq(movedLine(['a', 'b', 'c'], 2, 0), ['c', 'a', 'b']);
  eq(movedLine(['a', 'b', 'c'], 0, 2), ['b', 'c', 'a']);
});

test('a running check says which computer runs it, and for which project', () => {
  eq(checkNote({ node: 'builder', project: 'game', name: 'The score page', for: 'laptop', since: 0 }), 'on builder · game · started ');
});

interface Watched {
  cb: (entries: { isIntersecting: boolean }[]) => void;
  target: FakeEl;
}

function isInside(el: FakeEl, root: FakeEl): boolean {
  let node: FakeEl | null = el;
  while (node) {
    if (node === root) return true;
    node = node.parentNode;
  }
  return false;
}

// showWatched tells each watcher whether its element is on the page, as a browser does.
function showWatched(watched: Watched[], host: FakeEl): void {
  for (const w of watched) w.cb([{ isIntersecting: isInside(w.target, host) }]);
}

test('the open sub-tab shows an Open link with the live address in a new tab, and none before an address exists', async () => {
  installFakeDom();
  const place = installPlace('?tab=grok');
  const g = globalThis as unknown as Record<string, unknown>;
  const prevFetch = g.fetch;
  const prevObserver = g.IntersectionObserver;
  const watched: Watched[] = [];
  g.IntersectionObserver = class {
    private readonly cb: (entries: { isIntersecting: boolean }[]) => void;
    constructor(cb: (entries: { isIntersecting: boolean }[]) => void) { this.cb = cb; }
    observe(el: FakeEl): void { watched.push({ cb: this.cb, target: el }); }
    disconnect(): void {}
  };
  const login = { state: 'waiting', url: 'https://login.example/auth' };
  g.fetch = (path: string) => {
    let body: unknown = login;
    if (path === '/api/homes') body = { homes: [], terminals: [], checks: [], nodes: ['n1'] };
    else if (path.includes('?node=') && !path.includes('/poll')) body = { state: 'none' };
    return Promise.resolve({ ok: true, status: 200, statusText: 'OK', json: () => Promise.resolve(body) });
  };
  try {
    const host = new FakeEl('DIV');
    const page = new SeatsPage();
    page.mount(asEl(host));
    for (let n = 0; n < 8; n++) await flush();
    const programSections = findAll(host, (e) => e.className === 'provider-accounts-section');
    eq(programSections.map((s) => s.getAttribute('data-program')), ['grok'], 'only the Grok accounts are on the Grok sub-tab');
    const openLinks = () => findAll(host, (e) => e.tagName === 'A' && e.getAttribute('data-role') === 'open');
    eq(openLinks().length, 0, 'no Open link before the section is shown');
    showWatched(watched, host);
    for (let n = 0; n < 12; n++) await flush();
    const links = openLinks();
    eq(links.length, 4, 'one Open link for every line with an address');
    for (const a of links) {
      eq(a.getAttribute('href'), 'https://login.example/auth', 'Open href');
      eq(a.getAttribute('target'), '_blank', 'Open uses a new tab');
      eq(a.getAttribute('rel'), 'noopener noreferrer', 'Open keeps the opener out of the new tab');
    }
    page.dispose();
  } finally {
    g.fetch = prevFetch;
    g.IntersectionObserver = prevObserver;
    place.close();
  }
});

interface FakePlace {
  location: { search: string; hash: string; href: string; pathname: string; origin: string; protocol: string; host: string };
  close: () => void;
}

function queryOf(url: string): string {
  const at = url.indexOf('?');
  return at >= 0 ? url.slice(at) : '';
}

function installPlace(initialSearch = ''): FakePlace {
  const g = globalThis as unknown as Record<string, unknown>;
  const prevWindow = g.window;
  const prevLocation = g.location;
  let search = initialSearch;
  const location = {
    get search() { return search; },
    set search(v: string) { search = v === '' || v.startsWith('?') ? v : `?${v}`; },
    get href() { return `http://localhost/${search}`; },
    set href(v: string) { search = queryOf(v); },
    hash: '', pathname: '/', origin: 'http://localhost', protocol: 'http:', host: 'localhost',
  };
  const apply = (_data: unknown, _title: string, url?: string): void => {
    if (typeof url === 'string') search = queryOf(url);
  };
  const history = { replaceState: apply, pushState: apply };
  g.window = { location, history, addEventListener: () => {}, removeEventListener: () => {} };
  g.location = location;
  return {
    location,
    close: () => {
      g.window = prevWindow;
      g.location = prevLocation;
    },
  };
}

function fakeHomesFetch(view: unknown): (path: string) => Promise<unknown> {
  return (path: string) => {
    let body: unknown = {};
    if (path === '/api/homes') body = view;
    else if (path.startsWith('/api/provider-logins/')) body = { state: 'none' };
    return Promise.resolve({ ok: true, status: 200, statusText: 'OK', json: () => Promise.resolve(body) });
  };
}

interface SeatsHarness {
  host: FakeEl;
  page: SeatsPage;
  place: FakePlace;
  reload: () => Promise<SeatsHarness>;
  close: () => void;
}

async function openSeats(view: unknown, search = ''): Promise<SeatsHarness> {
  installFakeDom();
  const place = installPlace(search);
  const g = globalThis as unknown as Record<string, unknown>;
  const prevFetch = g.fetch;
  g.fetch = fakeHomesFetch(view);
  let page = new SeatsPage();
  let host = new FakeEl('DIV');
  const mount = async (): Promise<void> => {
    page = new SeatsPage();
    host = new FakeEl('DIV');
    page.mount(asEl(host));
    for (let n = 0; n < 8; n++) await flush();
  };
  await mount();
  let closed = false;
  const harness: SeatsHarness = {
    get host() { return host; },
    get page() { return page; },
    place,
    async reload() {
      page.dispose();
      await mount();
      return harness;
    },
    close() {
      if (closed) return;
      closed = true;
      page.dispose();
      g.fetch = prevFetch;
      place.close();
    },
  };
  return harness;
}

function tabBar(host: FakeEl): FakeEl | null {
  const bars = findAll(host, (e) => e.getAttribute('role') === 'tablist' || e.className.split(' ').includes('tab-bar'));
  return bars[0] ?? null;
}

function tabButtons(host: FakeEl): FakeEl[] {
  const bar = tabBar(host);
  return bar ? findAll(bar, (e) => e.tagName === 'BUTTON' && e.getAttribute('role') === 'tab') : [];
}

function tabButton(host: FakeEl, id: string): FakeEl {
  const found = findAll(host, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-tab') === id);
  if (found.length === 0) throw new Error(`no sub-tab for ${id}`);
  return found[0];
}

function tabActive(el: FakeEl): boolean {
  return el.getAttribute('aria-selected') === 'true' || el.className.split(' ').includes('active');
}

async function pressTab(page: SeatsPage, el: FakeEl): Promise<void> {
  el.click();
  page.handleEvent({ type: 'click', target: el } as unknown as Event);
  for (let n = 0; n < 8; n++) await flush();
}

function tabParam(place: FakePlace): string {
  return new URLSearchParams(place.location.search).get('tab') ?? '';
}

function computerGroup(host: FakeEl, computer: string): FakeEl {
  const found = findAll(host, (e) => e.getAttribute('data-computer') === computer);
  if (found.length === 0) throw new Error(`no computer group ${computer}`);
  return found[0];
}

function elShape(el: FakeEl): unknown {
  const attrs: Array<[string, string | null]> = [];
  for (const key of el.attrs.keys()) {
    if (key === 'data-seat' || key === 'data-peer' || key === 'title' || key === 'data-home-card') continue;
    attrs.push([key, el.getAttribute(key)]);
  }
  attrs.sort((a, b) => a[0].localeCompare(b[0]));
  const children: unknown[] = [];
  for (const child of el.childNodes) if (child instanceof FakeEl) children.push(elShape(child));
  return { tag: el.tagName, class: el.className, attrs, children };
}

function seatHome(over: Partial<Home>): Home {
  return { name: 'home-2', title: 'Home 2', account: 'a@example.com', signed_in: 'a@example.com', state: 'ready', provider: 'grok', seats: [seat('gk-2a')], ...over };
}

// Shows: Seats page has one sub-tab per provider.
test('TestSeatsSubTabsPerProvider', async () => {
  const view = { homes: [], terminals: [], checks: [], providers: [] };
  const h = await openSeats(view, '');
  try {
    const bar = tabBar(h.host);
    ok(bar !== null, 'the Seats page has a sub-tab bar');
    const tabs = tabButtons(h.host);
    eq(tabs.map((t) => t.getAttribute('data-tab')), ['freebuff', 'grok', 'codex', 'api'], 'one sub-tab per provider');
    eq(tabs.map((t) => t.textContent), ['Freebuff', 'Grok', 'Codex', 'API providers'], 'sub-tab names');
    eq(tabs.filter(tabActive).length, 1, 'exactly one sub-tab is open');
    eq(tabActive(tabs[0]), true, 'the Freebuff sub-tab is open first');
  } finally { h.close(); }
});

// Shows: each sub-tab shows what the page shows today for its provider, accounts and sign-ins included.
test('TestSeatsSubTabShowsItsProviderAccounts', async () => {
  const free = home({ name: 'home-1', provider: 'freebuff' });
  const grok = seatHome({ name: 'home-2', node: 'laptop' });
  const providers = [{ name: 'opencode', models: ['m'], seats: 1, jobs: [] }];
  const view = { homes: [free, grok], terminals: [], checks: [], providers, nodes: [] };
  const s = await openSeats(view, '');
  try {
    const programs = (): Array<string | null> =>
      findAll(s.host, (e) => e.className === 'provider-accounts-section').map((e) => e.getAttribute('data-program'));
    eq(programs(), [], 'the Freebuff sub-tab shows no Grok, Codex or OpenCode sign-ins');
    eq(byAttr(s.host, 'data-home-card', 'home-1').length, 1, 'the Freebuff tab shows the Freebuff home');
    await pressTab(s.page, tabButton(s.host, 'grok'));
    eq(programs(), ['grok'], 'the Grok sub-tab shows the Grok accounts');
    eq(byAttr(s.host, 'data-home-card', 'home-2').length, 1, 'the Grok sub-tab shows the Grok home');
    await pressTab(s.page, tabButton(s.host, 'codex'));
    eq(programs(), ['codex'], 'the Codex sub-tab shows the Codex accounts');
    await pressTab(s.page, tabButton(s.host, 'api'));
    eq(programs(), ['opencode'], 'the API providers sub-tab shows the OpenCode accounts');
    eq(byAttr(s.host, 'data-provider-card', 'opencode').length, 1, 'the API providers sub-tab keeps its provider cards');
    eq(byAttr(s.host, 'data-home-card', 'home-1').length, 0, 'no Freebuff home is on the API providers tab');
  } finally { s.close(); }
});

// Shows: Sub-tabs persist after reload and are nameable by link.
test('TestSeatsSubTabsPersistAndLinkable', async () => {
  const homes = [home({ name: 'home-1', provider: 'freebuff' }), seatHome({ node: 'laptop' })];
  const providers = [{ name: 'opencode', models: ['m'], seats: 1, jobs: [] }];
  const view = { homes, terminals: [], checks: [], providers };
  const h = await openSeats(view, '');
  try {
    eq(tabActive(tabButton(h.host, 'freebuff')), true, 'Freebuff is open by default');
    await pressTab(h.page, tabButton(h.host, 'grok'));
    eq(tabParam(h.place), 'grok', 'the address names the open tab');
    eq(tabActive(tabButton(h.host, 'grok')), true, 'the Grok tab is open');
    ok(byAttr(h.host, 'data-home-card', 'home-2').length === 1, 'the Grok home is shown');
    await h.reload();
    eq(tabActive(tabButton(h.host, 'grok')), true, 'the Grok tab is open again after reload');
    eq(tabParam(h.place), 'grok', 'the address still names the Grok tab');
    ok(byAttr(h.host, 'data-home-card', 'home-2').length === 1, 'the Grok home is shown after reload');
    eq(byAttr(h.host, 'data-home-card', 'home-1').length, 0, 'the Freebuff home is not on the Grok tab');
    await pressTab(h.page, tabButton(h.host, 'api'));
    eq(tabParam(h.place), 'api', 'the address names the API providers tab');
    ok(byAttr(h.host, 'data-provider-card', 'opencode').length === 1, 'the API providers tab shows provider cards');
  } finally { h.close(); }
  const linked = await openSeats(view, '?tab=grok');
  try {
    eq(tabActive(tabButton(linked.host, 'grok')), true, 'a link with ?tab=grok opens the Grok tab');
    ok(byAttr(linked.host, 'data-home-card', 'home-2').length === 1, 'the Grok home is shown from the link');
    eq(byAttr(linked.host, 'data-home-card', 'home-1').length, 0, 'the Freebuff home is not on the linked Grok tab');
  } finally { linked.close(); }
});

// Shows: Grok tab shows homes like Freebuff without Fast/Efficient choice.
test('TestGrokTabCardsLikeFreebuffNoPace', async () => {
  const free = home({ name: 'home-1', provider: 'freebuff', fast: true });
  const grokA = seatHome({ name: 'home-2', title: 'Home 2', node: 'laptop', fast: true, seats: [seat('gk-2a'), seat('gk-2b', true)] });
  const grokB = seatHome({ name: 'home-3', title: 'Home 3', node: 'desktop', seats: [seat('gk-3a')] });
  const view = { homes: [free, grokA, grokB], terminals: [], checks: [] };
  const h = await openSeats(view, '?tab=grok');
  try {
    eq(byAttr(h.host, 'data-home-card', 'home-1').length, 0, 'the Freebuff home is not on the Grok tab');
    const card = byAttr(h.host, 'data-home-card', 'home-2')[0];
    ok(card !== undefined, 'the Grok home card is shown');
    ok(card.className.split(' ').includes('ui-card') && card.className.split(' ').includes('home-card'), `the Grok card uses the Freebuff card class: ${card.className}`);
    ok(byAttr(card, 'data-seat', 'gk-2a').length === 1 && byAttr(card, 'data-seat', 'gk-2b').length === 1, 'the Grok seats are in the card');
    eq(byAttr(h.host, 'data-do', 'pace').length, 0, 'the Grok tab shows no Fast/Efficient choice');
    eq(findAll(card, (e) => e.className.split(' ').includes('pace-choice')).length, 0, 'the Grok card has no pace choice');
    const laptop = computerGroup(h.host, 'laptop');
    const desktop = computerGroup(h.host, 'desktop');
    ok(findAll(laptop, (e) => e.getAttribute('data-home-card') === 'home-2').length === 1, 'home-2 is in the laptop group');
    ok(findAll(laptop, (e) => e.getAttribute('data-home-card') === 'home-3').length === 0, 'home-3 is not in the laptop group');
    ok(findAll(desktop, (e) => e.getAttribute('data-home-card') === 'home-3').length === 1, 'home-3 is in the desktop group');
    ok(laptop.textContent.includes('laptop') && desktop.textContent.includes('desktop'), 'each group names its computer');
  } finally { h.close(); }
  const fb = await openSeats(view, '?tab=freebuff');
  try {
    const freeCard = byAttr(fb.host, 'data-home-card', 'home-1')[0];
    ok(freeCard !== undefined, 'the Freebuff home card is shown');
    eq(byAttr(freeCard, 'data-do', 'pace').length, 2, 'the Freebuff card keeps Fast and Efficient');
    eq(byAttr(fb.host, 'data-home-card', 'home-2').length, 0, 'the Grok home is not on the Freebuff tab');
  } finally { fb.close(); }
});

// Shows: Grok seats look like Freebuff seats.
test('TestGrokSeatsLookLikeFreebuff', async () => {
  const free = home({ name: 'home-1', provider: 'freebuff', seats: [seat('fb-1a'), seat('fb-1b', true)] });
  const grok = seatHome({ name: 'home-2', title: 'Home 2', node: 'laptop', seats: [seat('gk-2a'), seat('gk-2b', true)] });
  const view = { homes: [free, grok], terminals: [], checks: [] };
  const fb = await openSeats(view, '?tab=freebuff');
  let freeIdle: FakeEl = new FakeEl('DIV');
  let freeBusy: FakeEl = new FakeEl('DIV');
  try {
    const freeCard = byAttr(fb.host, 'data-home-card', 'home-1')[0];
    ok(freeCard !== undefined, 'the Freebuff home card is shown');
    freeIdle = byAttr(freeCard, 'data-seat', 'fb-1a')[0];
    freeBusy = byAttr(freeCard, 'data-seat', 'fb-1b')[0];
    ok(freeIdle !== undefined && freeBusy !== undefined, 'the Freebuff seats are shown');
    eq(byAttr(fb.host, 'data-home-card', 'home-2').length, 0, 'the Grok home is not on the Freebuff tab');
  } finally { fb.close(); }
  const gk = await openSeats(view, '?tab=grok');
  try {
    eq(tabActive(tabButton(gk.host, 'grok')), true, 'the Grok tab is open');
    eq(byAttr(gk.host, 'data-home-card', 'home-1').length, 0, 'the Freebuff home is not on the Grok tab');
    const grokCard = byAttr(gk.host, 'data-home-card', 'home-2')[0];
    ok(grokCard !== undefined, 'the Grok home card is shown');
    const grokIdle = byAttr(grokCard, 'data-seat', 'gk-2a')[0];
    const grokBusy = byAttr(grokCard, 'data-seat', 'gk-2b')[0];
    ok(grokIdle !== undefined && grokBusy !== undefined, 'the Grok seats are shown');
    eq(grokIdle.tagName, 'BUTTON', 'a Grok seat is a button');
    eq(grokIdle.className, freeIdle.className, 'a Grok seat has the Freebuff seat class');
    eq(grokBusy.className, freeBusy.className, 'a busy Grok seat has the Freebuff busy seat class');
    eq(elShape(grokIdle), elShape(freeIdle), 'a Grok seat has the Freebuff seat look');
    eq(elShape(grokBusy), elShape(freeBusy), 'a busy Grok seat has the Freebuff seat look');
  } finally { gk.close(); }
});

// Shows: A Grok seat's output can be watched live.
test('TestGrokSeatTerminalWatchable', async () => {
  const grok = seatHome({ name: 'home-2', title: 'Home 2', seats: [seat('gk-2a', true)] });
  const view = { homes: [grok], terminals: [], checks: [] };
  const h = await openSeats(view, '?tab=grok');
  try {
    eq(tabActive(tabButton(h.host, 'grok')), true, 'the Grok tab is open');
    const tiles = byAttr(h.host, 'data-seat', 'gk-2a');
    eq(tiles.length, 1, 'one tile for the Grok seat');
    const tile = tiles[0];
    eq(tile.tagName, 'BUTTON', 'the Grok seat is a button');
    ok(tile.className.split(' ').includes('seat-tile'), `the Grok seat uses the seat tile class: ${tile.className}`);
    eq(tile.getAttribute('data-do'), 'watch', 'the Grok seat opens its live terminal');
    eq(tile.getAttribute('data-peer'), '', 'the Grok seat is on this computer by default');
    eq(tile.hasAttribute('disabled'), false, 'an open Grok seat can be watched');
    eq(tile.getAttribute('title'), 'Open the terminal of gk-2a', 'the tooltip names the terminal');
  } finally { h.close(); }
});

interface Sent { method: string; path: string; body: unknown }
type Init = { method?: string; body?: string };
type Reply = (path: string, init: Init) => unknown;

function answer(body: unknown): Promise<unknown> {
  return Promise.resolve({ ok: true, status: 200, statusText: '', json: () => Promise.resolve(body) });
}

function recordCall(sent: Sent[], reply: Reply, path: string, init: Init = {}): Promise<unknown> {
  sent.push({ method: init.method ?? 'GET', path, body: init.body ? JSON.parse(init.body) : undefined });
  return answer(reply(path, init));
}

/** stubFetch answers fetch for one test, records what was sent, and returns the way to restore it. */
function stubFetch(reply: Reply): { sent: Sent[]; restore: () => void } {
  const prev = (globalThis as unknown as { fetch: unknown }).fetch;
  const sent: Sent[] = [];
  (globalThis as unknown as { fetch: unknown }).fetch = (path: string, init: Init = {}): Promise<unknown> => recordCall(sent, reply, path, init);
  return { sent, restore: () => { (globalThis as unknown as { fetch: unknown }).fetch = prev; } };
}

async function settle(): Promise<void> {
  for (let n = 0; n < 8; n++) await flush();
}

async function mountSeats(): Promise<{ page: SeatsPage; host: FakeEl }> {
  const page = new SeatsPage();
  const host = new FakeEl('DIV');
  page.mount(asEl(host));
  await settle();
  return { page, host };
}

function clock(at: number): string {
  return new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

async function pageUsedUpModels(): Promise<void> {
  const until = new Date(2026, 11, 27, 14, 5).getTime();
  const until2 = new Date(2026, 11, 27, 16, 40).getTime();
  const restUntil = new Date(2026, 11, 27, 18, 15).getTime();
  const view = {
    homes: [
      home({ name: 'home-1', title: 'Home 1', used_up: [{ model: 'DeepSeek', until }, { model: 'Beam 1.0', until: until2 }] }),
      home({ name: 'home-2', title: 'Home 2', state: 'resting', until: restUntil }),
    ],
    terminals: [], checks: [],
  };
  const { restore } = stubFetch(() => view);
  try {
    const { page, host } = await mountSeats();
    try {
      ok(host.textContent.includes(`DeepSeek used up until ${clock(until)}`), host.textContent);
      ok(host.textContent.includes(`Beam 1.0 used up until ${clock(until2)}`), host.textContent);
      ok(host.textContent.includes(`Cooling down until ${clock(restUntil)}`), host.textContent);
    } finally {
      page.dispose();
    }
  } finally {
    restore();
  }
}

test('TestLimitPageUsedUpModels', pageUsedUpModels);

async function clearUsedUp(): Promise<void> {
  const until = new Date(2026, 11, 27, 14, 5).getTime();
  let view = {
    homes: [home({ name: 'home-1', title: 'Home 1', used_up: [{ model: 'DeepSeek', until }] })],
    terminals: [], checks: [],
  };
  function reply(path: string, init: Init): unknown {
    if (path === '/api/homes/home-1/used-up/clear' && init.method === 'POST') {
      view = { ...view, homes: [home({ name: 'home-1', title: 'Home 1', used_up: [] })] };
    }
    return view;
  }
  const { sent, restore } = stubFetch(reply);
  try {
    const { page, host } = await mountSeats();
    try {
      const rows = byAttr(host, 'data-used-up-model', 'DeepSeek');
      eq(rows.length, 1, 'the used-up model has a row');
      const clear = button(rows[0], 'Clear');
      page.handleEvent({ type: 'click', target: asEl(clear) } as unknown as Event);
      await settle();
      eq(sent.filter((s) => s.method === 'POST'), [{ method: 'POST', path: '/api/homes/home-1/used-up/clear', body: { model: 'DeepSeek' } }], 'the clear request');
      eq(byAttr(host, 'data-used-up-model', 'DeepSeek').length, 0, 'the cleared row is gone');
      eq(byAttr(host, 'data-do', 'clear-used-up').length, 0, 'the Clear button is gone');
      ok(!host.textContent.includes('DeepSeek used up until'), host.textContent);
    } finally {
      page.dispose();
    }
  } finally {
    restore();
  }
}

test('TestLimitClearButton', clearUsedUp);

test('two providers with the same home name show only their own seats and sign-in', async () => {
  const free = home({ name: 'home-1', provider: 'freebuff', account: 'fb@example.com', signed_in: 'fb@example.com', seats: [seat('home-1-a')] });
  const grok = seatHome({ name: 'home-1', provider: 'grok', account: 'grok@example.com', signed_in: 'grok@example.com', seats: [seat('grok-home-1-a'), seat('grok-home-1-b')] });
  const view = { homes: [free, grok], terminals: [], checks: [] };
  const fb = await openSeats(view, '?tab=freebuff');
  try {
    const card = byAttr(fb.host, 'data-home-card', 'home-1')[0];
    ok(card !== undefined, 'the Freebuff home-1 card is shown');
    eq(byAttr(card, 'data-seat', 'home-1-a').length, 1, 'the Freebuff card shows the Freebuff seat');
    eq(byAttr(card, 'data-seat', 'grok-home-1-a').length, 0, 'the Freebuff card shows no Grok seat');
    ok(card.textContent.includes('fb@example.com'), 'the Freebuff card shows its sign-in');
  } finally { fb.close(); }
  const gk = await openSeats(view, '?tab=grok');
  try {
    const card = byAttr(gk.host, 'data-home-card', 'home-1')[0];
    ok(card !== undefined, 'the Grok home-1 card is shown');
    eq(byAttr(card, 'data-seat', 'home-1-a').length, 0, 'the Grok card shows no Freebuff seat');
    ok(byAttr(card, 'data-seat', 'grok-home-1-a').length === 1 && byAttr(card, 'data-seat', 'grok-home-1-b').length === 1, 'the Grok card shows its own seats');
    ok(card.textContent.includes('grok@example.com'), 'the Grok card shows its sign-in');
  } finally { gk.close(); }
});

test('a pace change on a provider home names its provider', async () => {
  const free = home({ name: 'home-1', provider: 'freebuff', fast: false });
  const view = { homes: [free], terminals: [], checks: [] };
  const stub = modalStub();
  const { sent, restore } = stubFetch(() => view);
  try {
    const { page, host } = await mountSeats();
    try {
      const fast = byAttr(host, 'data-do', 'pace').find((b) => b.getAttribute('data-fast') === 'true');
      ok(fast !== undefined, 'the Freebuff home has a Fast button');
      if (fast === undefined) return;
      page.handleEvent({ type: 'click', target: asEl(fast) } as unknown as Event);
      await settle();
      eq(sent.filter((s) => s.method === 'PUT'), [{ method: 'PUT', path: '/api/homes/home-1?provider=freebuff', body: { fast: true } }], 'the pace request names the provider');
    } finally { page.dispose(); }
  } finally { restore(); stub.restore(); }
});

void run('homespage');
