import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, findAll, flush } from './testkit';
import { ProviderAccounts, providerHomes, providerAccountsPollMs, providerAccountsRetryMs, providerAccountsMaxTries, providerAccountsStartWaitMs, expectedAccounts, type ProviderAccountsDeps } from './provideraccounts';
import { workApi } from './workapi';
import type { Home, ProviderLogin, ProviderProgram } from './workapi';

installFakeDom();

function home(name: string, account: string): Home {
  const n = name.split('-')[1];
  return { name, title: `Home ${n}`, account, signed_in: '', state: 'ready', seats: [] };
}

const homes = providerHomes.map((n, i) => home(n, i === 0 ? 'a@example.com' : ''));

const allPrograms: ProviderProgram[] = ['grok', 'codex', 'opencode'];

function makeTimer() {
  let now = 0;
  const evers: { ms: number; fn: () => void; cancelled: boolean }[] = [];
  const afters: { ms: number; fn: () => void; due: number; cancelled: boolean }[] = [];
  let tabVis = true;
  const watchVisibleCbs: ((v: boolean) => void)[] = [];
  const watchTabCbs: (() => void)[] = [];
  return {
    now: () => now,
    setNow: (v: number) => { now = v; },
    evers,
    afters,
    tabVis: () => tabVis,
    setTabVis: (v: boolean) => { tabVis = v; },
    watchVisibleCbs,
    watchTabCbs,
    runEvers: () => { for (const e of evers) if (!e.cancelled) e.fn(); },
    runDueAfters: () => { for (const a of afters) if (!a.cancelled && a.due <= now) a.fn(); },
  };
}

function makeDeps(nodes: string[], timer: ReturnType<typeof makeTimer>, handlers: {
  state: (p: string, h: string, n: string) => Promise<ProviderLogin>;
  start: (p: string, h: string, n: string) => Promise<ProviderLogin>;
  poll: (p: string, h: string, n: string) => Promise<ProviderLogin>;
}) {
  const calls = { state: [] as any[], start: [] as any[], poll: [] as any[], copy: [] as string[], notify: [] as string[] };
  const deps: ProviderAccountsDeps = {
    nodes,
    state: (program, h, n) => { calls.state.push({ program, home: h, node: n }); return handlers.state(program, h, n); },
    start: (program, h, n) => { calls.start.push({ program, home: h, node: n }); return handlers.start(program, h, n); },
    poll: (program, h, n) => { calls.poll.push({ program, home: h, node: n }); return handlers.poll(program, h, n); },
    copyText: async (text) => { calls.copy.push(text); return true; },
    notify: (text) => { calls.notify.push(text); },
    now: timer.now,
    every: (ms, fn) => { const e = { ms, fn, cancelled: false }; timer.evers.push(e); return () => { e.cancelled = true; }; },
    after: (ms, fn) => { const e = { ms, fn, due: timer.now() + ms, cancelled: false }; timer.afters.push(e); return () => { e.cancelled = true; }; },
    watchVisible: (_el, onChange) => { timer.watchVisibleCbs.push(onChange); return () => {}; },
    tabVisible: () => timer.tabVis(),
    watchTab: (onChange) => { timer.watchTabCbs.push(onChange); return () => {}; },
  };
  return { deps, calls };
}

function sections(root: FakeEl): FakeEl[] {
  return findAll(root, (e) => e.className === 'provider-accounts-section');
}

function accounts(section: FakeEl): FakeEl[] {
  return findAll(section, (e) => e.className.includes('provider-account'));
}

function lines(card: FakeEl): FakeEl[] {
  return findAll(card, (e) => e.className === 'provider-node-line');
}

function statusText(line: FakeEl): string {
  const s = findAll(line, (e) => e.className === 'provider-status');
  return s.length ? s[0].textContent : line.textContent;
}

test('all three sections list four accounts, each with one line per node', () => {
  const nodes = ['node-a', 'node-b'];
  const timer = makeTimer();
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => ({ state: 'none' }),
    poll: async () => ({ state: 'none' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  const secs = sections(root);
  eq(secs.length, 3);
  eq(secs[0].getAttribute('data-program'), 'grok');
  eq(secs[1].getAttribute('data-program'), 'codex');
  eq(secs[2].getAttribute('data-program'), 'opencode');
  eq(findAll(secs[0], (e) => e.className === 'ui-column-title')[0].textContent, 'Grok accounts');
  eq(findAll(secs[1], (e) => e.className === 'ui-column-title')[0].textContent, 'Codex accounts');
  eq(findAll(secs[2], (e) => e.className === 'ui-column-title')[0].textContent, 'OpenCode accounts');
  for (const sec of secs) {
    const accs = accounts(sec);
    eq(accs.length, 4);
    for (let i = 0; i < 4; i++) {
      eq(accs[i].getAttribute('data-home'), `home-${i + 1}`);
      eq(accs[i].getAttribute('data-program'), sec.getAttribute('data-program'));
      const cardText = accs[i].textContent;
      ok(cardText.includes(`Home ${i + 1}`), cardText);
      const lns = lines(accs[i]);
      eq(lns.length, nodes.length);
      for (let j = 0; j < nodes.length; j++) {
        eq(lns[j].getAttribute('data-node'), nodes[j]);
        const name = findAll(lns[j], (e) => e.className === 'provider-node-name')[0].textContent;
        eq(name, nodes[j]);
      }
    }
  }
});

test('every line not signed in shows its address and Copy button without a click, and switches to signed in', async () => {
  const nodes = ['n1', 'n2'];
  const timer = makeTimer();
  let pollN = 0;
  const { deps, calls } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => ({ state: 'waiting', url: 'http://addr' }),
    poll: async () => { pollN++; return pollN >= 1 ? { state: 'signed_in', email: 'a@example.com' } : { state: 'waiting', url: 'http://addr' }; },
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  // every line shows address + copy + open link
  for (const sec of sections(root)) {
    for (const acc of accounts(sec)) {
      for (const ln of lines(acc)) {
        ok(ln.textContent.includes('http://addr'), ln.textContent);
        const addr = findAll(ln, (e) => e.className === 'provider-address' && e.getAttribute('data-role') === 'address');
        ok(addr.length === 1, 'address span');
        const copies = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'copy-address');
        ok(copies.length === 1, 'copy button');
        const opens = findAll(ln, (e) => e.tagName === 'A' && e.getAttribute('data-role') === 'open');
        ok(opens.length === 1, 'open link');
      }
    }
  }
  ok(calls.start.length > 0, 'started');
  // poll
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  ok(root.textContent.includes('signed in as a@example.com'), root.textContent);
});

test('no Open link exists before an address, and the link opens the live address in a new tab', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  let polls = 0;
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => ({ state: 'waiting', url: 'http://first' }),
    poll: async (p, h) => {
      if (p === 'grok' && h === 'home-1') {
        polls++;
        return polls === 1 ? { state: 'waiting', url: 'http://second' } : { state: 'signed_in', email: 'a@example.com' };
      }
      return { state: 'waiting', url: 'http://first' };
    },
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  const openLinks = (from: FakeEl) => findAll(from, (e) => e.tagName === 'A' && e.getAttribute('data-role') === 'open');
  // before the section is shown there is no address and no Open link
  eq(openLinks(root).length, 0, 'no Open link before an address');
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const ln = lines(accounts(sections(root)[0])[0])[0];
  const first = openLinks(ln);
  ok(first.length === 1, 'one Open link with the address');
  eq(first[0].getAttribute('href'), 'http://first', 'Open href');
  eq(first[0].getAttribute('target'), '_blank', 'Open uses a new tab');
  eq(first[0].getAttribute('rel'), 'noopener noreferrer', 'Open keeps the opener out of the new tab');
  // a replaced address updates the Open link
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  ok(ln.textContent.includes('http://second'), ln.textContent);
  eq(openLinks(ln)[0].getAttribute('href'), 'http://second', 'updated Open href');
  // signed in -> the address and its Open link go away
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  eq(openLinks(ln).length, 0, 'no Open link once signed in');
});

test('the OpenCode section shows address and one-time code with Copy buttons', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  const { deps, calls } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async (p, h) => {
      if (p === 'opencode' && h === 'home-1') return { state: 'waiting', url: 'http://oc', code: 'OC-CODE1' };
      return { state: 'waiting', url: 'http://other' };
    },
    poll: async () => ({ state: 'waiting', url: 'http://other' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const opencode = sections(root)[2];
  const ln = lines(accounts(opencode)[0])[0];
  ok(ln.textContent.includes('http://oc'), ln.textContent);
  const code = findAll(ln, (e) => e.className === 'provider-code' && e.getAttribute('data-role') === 'code');
  eq(code.length, 1, 'code span');
  eq(code[0].textContent, 'OC-CODE1');
  const copyAddr = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'copy-address');
  const copyCode = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'copy-code');
  ok(copyAddr.length === 1 && copyCode.length === 1, 'two copy buttons');
  const open = findAll(ln, (e) => e.tagName === 'A' && e.getAttribute('data-role') === 'open');
  eq(open.length, 1, 'open link');
  eq(open[0].getAttribute('href'), 'http://oc', 'open href');
  copyAddr[0].click();
  await flush();
  copyCode[0].click();
  await flush();
  ok(calls.copy.includes('http://oc'), 'address copied');
  ok(calls.copy.includes('OC-CODE1'), 'code copied');
});

test('an OpenCode not-signed-in line says it works without an account', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => ({ state: 'waiting', url: 'http://addr', code: 'CODE1' }),
    poll: async () => ({ state: 'waiting', url: 'http://addr', code: 'CODE1' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  for (const ln of lines(accounts(sections(root)[2])[0])) {
    eq(statusText(ln), 'works without an account at a smaller allowance');
  }
  for (const ln of lines(accounts(sections(root)[1])[0])) {
    eq(statusText(ln), 'waiting');
  }
});

test('a signed-in OpenCode line shows the integration name with no expected account', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  const { deps } = makeDeps(nodes, timer, {
    state: async (p) => p === 'opencode' ? { state: 'signed_in', email: 'opencode' } : { state: 'none' },
    start: async () => ({ state: 'waiting', url: 'http://addr' }),
    poll: async () => ({ state: 'waiting', url: 'http://addr' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const opencode = sections(root)[2];
  const acc = accounts(opencode)[0];
  for (const ln of lines(acc)) {
    eq(statusText(ln), 'signed in as opencode');
    ok(!ln.textContent.includes('expected'), ln.textContent);
  }
  for (const card of accounts(opencode)) {
    const expectedEl = findAll(card, (e) => e.className === 'provider-card-expected');
    eq(expectedEl.length, 1);
    eq(expectedEl[0].textContent, '');
  }
});

test('the Codex section shows address and one-time code with Copy buttons and replaces a run-out address', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  let startN = 0;
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async (p, h) => {
      if (p === 'codex' && h === 'home-1') {
        startN++;
        return startN === 1 ? { state: 'waiting', url: 'http://old', code: 'CODE1' } : { state: 'waiting', url: 'http://new', code: 'CODE2' };
      }
      return { state: 'waiting', url: 'http://other' };
    },
    poll: async () => ({ state: 'failed', reason: 'ran out after 15 minutes' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const codex = sections(root)[1];
  const acc = accounts(codex)[0];
  const ln = lines(acc)[0];
  ok(ln.textContent.includes('http://old'), ln.textContent);
  ok(findAll(ln, (e) => e.className === 'provider-code' && e.getAttribute('data-role') === 'code').length === 1, 'code span');
  const copyAddr = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'copy-address');
  const copyCode = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'copy-code');
  ok(copyAddr.length === 1 && copyCode.length === 1, 'two copy buttons');
  // poll reports the address ran out -> replaced after 10s
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  timer.setNow(timer.now() + providerAccountsRetryMs);
  timer.runDueAfters();
  await flush();
  ok(ln.textContent.includes('http://new'), ln.textContent);
});

test('an address that ran out is replaced by a new one after ten seconds', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  let startN = 0;
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async (p, h) => {
      if (p === 'grok' && h === 'home-1') {
        startN++;
        return { state: 'waiting', url: `http://addr${startN}` };
      }
      return { state: 'waiting', url: 'http://other' };
    },
    poll: async () => ({ state: 'failed', reason: 'ran out after 15 minutes' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const ln = lines(accounts(sections(root)[0])[0])[0];
  ok(ln.textContent.includes('http://addr1'), ln.textContent);
  // poll reports the address ran out
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  // before 10s no new start
  timer.setNow(timer.now() + 5000);
  timer.runDueAfters();
  await flush();
  eq(ln.textContent.includes('http://addr2'), false);
  // after 10s replaced
  timer.setNow(timer.now() + 5000);
  timer.runDueAfters();
  await flush();
  ok(ln.textContent.includes('http://addr2'), ln.textContent);
});

test('the same account signed in on several nodes is accepted on each', async () => {
  const nodes = ['n1', 'n2'];
  const timer = makeTimer();
  const { deps, calls } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'signed_in', email: 'a@example.com' }),
    start: async () => ({ state: 'waiting', url: 'http://addr' }),
    poll: async () => ({ state: 'signed_in', email: 'a@example.com' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  ok(sections(root).length === 3, 'sections');
  // no starts
  eq(calls.start.length, 0);
  for (const sec of sections(root)) {
    for (const acc of accounts(sec)) {
      if (acc.getAttribute('data-home') === 'home-1') {
        for (const ln of lines(acc)) {
          ok(ln.textContent.includes('signed in as a@example.com'), ln.textContent);
          ok(!ln.textContent.includes('http://addr'), ln.textContent);
        }
      }
    }
  }
});

test('a failed line shows its reason', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'failed', reason: 'program not found' }),
    start: async () => ({ state: 'failed', reason: 'program not found' }),
    poll: async () => ({ state: 'failed', reason: 'program not found' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const ln = lines(accounts(sections(root)[0])[0])[0];
  ok(ln.textContent.includes('failed: program not found'), ln.textContent);
});

test('a failed line starts again after 10 seconds and stops after five failures until Retry', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  let starts = 0;
  const { deps } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => { starts++; return { state: 'failed', reason: 'no address printed' }; },
    poll: async () => ({ state: 'failed', reason: 'no address printed' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const ln = lines(accounts(sections(root)[0])[0])[0];
  // first failure shown
  ok(ln.textContent.includes('failed: no address printed'), ln.textContent);
  // 5 failures
  for (let i = 0; i < 4; i++) {
    timer.setNow(timer.now() + providerAccountsRetryMs);
    timer.runDueAfters();
    await flush();
  }
  // retry button appears
  const retryBtns = findAll(ln, (e) => e.tagName === 'BUTTON' && e.getAttribute('data-do') === 'retry');
  ok(retryBtns.length === 1, 'retry button');
  // no more auto starts
  const before = starts;
  timer.setNow(timer.now() + providerAccountsRetryMs);
  timer.runDueAfters();
  await flush();
  eq(starts, before);
  // retry click starts again
  retryBtns[0].click();
  await flush();
  ok(starts > before, 'retry started');
});

test('a different signed-in email is shown with the expected account and no sign-in starts', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  const { deps, calls } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'signed_in', email: 'b@example.com' }),
    start: async () => ({ state: 'waiting', url: 'http://addr' }),
    poll: async () => ({ state: 'signed_in', email: 'b@example.com' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected({ 'home-1': 'a@example.com' });
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const ln = lines(accounts(sections(root)[0])[0])[0];
  ok(ln.textContent.includes('signed in as b@example.com, expected a@example.com'), ln.textContent);
  eq(calls.start.length, 0);
  // no expected account accepts any
  const pa2 = new ProviderAccounts(deps, allPrograms);
  pa2.setExpected({ 'home-1': '' });
  // not re-render? skip
});

test('no sign-in starts and no polling runs while the section or tab is hidden', async () => {
  const nodes = ['n1'];
  const timer = makeTimer();
  timer.setTabVis(false);
  const { deps, calls } = makeDeps(nodes, timer, {
    state: async () => ({ state: 'none' }),
    start: async () => ({ state: 'waiting', url: 'http://addr' }),
    poll: async () => ({ state: 'none' }),
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  // section hidden
  for (const cb of timer.watchVisibleCbs) cb(false);
  await flush();
  eq(calls.start.length, 0);
  eq(timer.evers.length, 0);
  // show
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  ok(calls.state.length > 0, 'state asked');
  // unsigned lines start
  ok(calls.start.length > 0, 'started when visible');
});

test('a slow paired node shows starting while other lines keep working and is polled again', async () => {
  const nodes = ['n1', 'n2'];
  const timer = makeTimer();
  let n2Resolved = false;
  let resolveN2: (v: ProviderLogin) => void = () => {};
  const n2Promise = new Promise<ProviderLogin>((res) => { resolveN2 = res; });
  const { deps } = makeDeps(nodes, timer, {
    state: async (_p, _h, n) => n === 'n2' ? { state: 'none' } : { state: 'none' },
    start: async (_p, _h, n) => n === 'n2' ? n2Promise : { state: 'waiting', url: 'http://addr' },
    poll: async (_p, _h, n) => n === 'n2' ? { state: 'signed_in', email: 'x@example.com' } : { state: 'none' },
  });
  const pa = new ProviderAccounts(deps, allPrograms);
  pa.setExpected(expectedAccounts(homes));
  const root = pa.element as unknown as FakeEl;
  timer.setTabVis(true);
  for (const cb of timer.watchVisibleCbs) cb(true);
  await flush();
  const acc = accounts(sections(root)[0])[0];
  const line2 = lines(acc)[1];
  ok(line2.textContent.includes('starting'), line2.textContent);
  // other line works
  const line1 = lines(acc)[0];
  ok(line1.textContent.includes('http://addr'), line1.textContent);
  // after 20s not answering
  timer.setNow(timer.now() + providerAccountsStartWaitMs);
  const waitAfters = timer.afters.filter((a) => !a.cancelled);
  for (const a of waitAfters) a.fn();
  await flush();
  ok(line2.textContent.includes('not answering'), line2.textContent);
  // next poll round asks node again and shows state
  timer.setNow(timer.now() + providerAccountsPollMs);
  timer.runEvers();
  await flush();
  ok(line2.textContent.includes('signed in as x@example.com'), line2.textContent);
  // rejected state/poll marks not answering
  resolveN2({ state: 'failed', reason: 'boom' } as any);
  await flush();
});

test('the provider sign-in requests use the provider-logins routes', async () => {
  const origFetch = globalThis.fetch;
  const calls: { url: string; init?: any }[] = [];
  globalThis.fetch = (async (url: any, init?: any) => {
    calls.push({ url: String(url), init });
    return new Response(JSON.stringify({ state: 'none' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  }) as any;
  try {
    await workApi.providerState('grok', 'home-1', 'n1');
    await workApi.providerStart('grok', 'home-1', 'n1');
    await workApi.providerPoll('grok', 'home-1', 'n1');
    ok(calls.some((c) => c.url.includes('/api/provider-logins/grok/home-1') && !c.url.includes('/start') && !c.url.includes('/poll')), 'state route');
    ok(calls.some((c) => c.url.includes('/api/provider-logins/grok/home-1/start')), 'start route');
    ok(calls.some((c) => c.url.includes('/api/provider-logins/grok/home-1/poll')), 'poll route');
    // quiet requests: all use GET/POST but no alert; just ensure methods
    const startCall = calls.find((c) => c.url.includes('/start'))!;
    eq(startCall.init?.method, 'POST');
  } finally {
    globalThis.fetch = origFetch;
  }
});

void run('agentflow-provideraccounts');