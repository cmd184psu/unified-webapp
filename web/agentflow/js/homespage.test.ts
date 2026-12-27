import { test, run, eq, installFakeDom, FakeEl, asEl, findAll, flush } from './testkit';
import { SeatsPage, checkNote, homeNote, seatsHeadline, seatShares, seatWord } from './homespage';
import { movedLine } from './openinglines';
import type { Home, HomeSeat, Provider } from './workapi';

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

test('the Seats page shows an Open link with the live address in a new tab, and none before an address exists', async () => {
  installFakeDom();
  const prevFetch = (globalThis as unknown as { fetch: unknown }).fetch;
  const prevObserver = (globalThis as unknown as { IntersectionObserver: unknown }).IntersectionObserver;
  const observer: { cb: ((entries: { isIntersecting: boolean }[]) => void) | null } = { cb: null };
  (globalThis as unknown as { IntersectionObserver: unknown }).IntersectionObserver = class {
    constructor(cb: (entries: { isIntersecting: boolean }[]) => void) { observer.cb = cb; }
    observe(): void {}
    disconnect(): void {}
  };
  const login = { state: 'waiting', url: 'https://login.example/auth' };
  (globalThis as unknown as { fetch: unknown }).fetch = (path: string) => {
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
    eq(programSections.map((s) => s.getAttribute('data-program')), ['grok', 'codex', 'opencode'], 'account sections');
    const openLinks = () => findAll(host, (e) => e.tagName === 'A' && e.getAttribute('data-role') === 'open');
    eq(openLinks().length, 0, 'no Open link before the section is shown');
    observer.cb?.([{ isIntersecting: true }]);
    for (let n = 0; n < 12; n++) await flush();
    const links = openLinks();
    eq(links.length, 12, 'one Open link for every line with an address');
    for (const a of links) {
      eq(a.getAttribute('href'), 'https://login.example/auth', 'Open href');
      eq(a.getAttribute('target'), '_blank', 'Open uses a new tab');
      eq(a.getAttribute('rel'), 'noopener noreferrer', 'Open keeps the opener out of the new tab');
    }
    page.dispose();
  } finally {
    (globalThis as unknown as { fetch: unknown }).fetch = prevFetch;
    (globalThis as unknown as { IntersectionObserver: unknown }).IntersectionObserver = prevObserver;
  }
});

void run('homespage');
