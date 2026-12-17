import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll, modalStub } from './testkit';
import { SeatsPage } from './seatspage';
import type { CoordStatus, ExternalSeat } from './api';

installFakeDom();

const seat = (over: Partial<ExternalSeat> = {}): ExternalSeat => ({ callsign: 'deepseek4', session: 'deepseek4', running: true, since: '2026-11-20T08:00:00Z', ready: true, feed: true, nudge: true, queue_file: '/q/deepseek4.md', current: 'TASK-444', ...over });
const status: CoordStatus = { enabled: true, dry_run: true, me: 'coord-fs3', base: 'feature/x', watch: [],
  last_run: { started: '2026-11-20T08:00:00Z', finished: '2026-11-20T08:00:05Z', dry: true, decisions: [{ kind: 'fed', task: 'TASK-445', seat: 'deepseek4', detail: 'next' }] } };

test('the page lists the seats, their state and the last pass, and Nudge nudges', async () => {
  const host = new FakeEl('DIV');
  const nudged: string[] = [];
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [seat(), seat({ callsign: 'fb-beam', session: 'freebuff-beam', halt: 'in use elsewhere', nudge: true })],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
    nudgeSeat: async (cs: string) => { nudged.push(cs); return { nudged: cs }; },
    coordRun: async () => status.last_run!,
  });
  await p.load();
  ok(host.textContent.includes('deepseek4') && host.textContent.includes('task TASK-444'), host.textContent);
  ok(host.textContent.includes('waits for the owner: in use elsewhere'), host.textContent);
  ok(host.textContent.includes('fed TASK-445'), host.textContent);
  const btns = findAll(host, (e) => e.getAttribute('data-role') === 'seat-nudge');
  eq(btns.length, 2);
  btns[0].click();
  await new Promise((r) => setTimeout(r, 0));
  eq(nudged.join(','), 'deepseek4');
});

test('a server without the module says it is off', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => { throw new Error('the coordinator module is off'); },
    externalSeats: async () => [], seatQueue: async () => ({ callsign: '', text: '' }), nudgeSeat: async () => ({ nudged: '' }), coordRun: async () => status.last_run!,
  });
  await p.load();
  ok(host.textContent.includes('module is off'), host.textContent);
});

test('a blocked seat renders a blocked badge carrying the block reason', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [seat({ blocked: 'needs input from owner' } as never)],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }),
    coordRun: async () => status.last_run!,
  });
  await p.load();
  const badges = findAll(host, (e) => e.getAttribute('data-role') === 'seat-blocked');
  eq(badges.length, 1);
  ok(badges[0].textContent === 'Blocked', badges[0].textContent);
  ok(badges[0].className.includes('badge-blocked'), badges[0].className);
  ok(badges[0].getAttribute('title') === 'needs input from owner', badges[0].getAttribute('title') ?? '');

  // Independent case: a different blocked seat via a different block source.
  const host2 = new FakeEl('DIV');
  const p2 = new SeatsPage(asEl(host2), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [seat({ state: 'blocked', reason: 'no capacity' } as never)],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }),
    coordRun: async () => status.last_run!,
  });
  await p2.load();
  const badges2 = findAll(host2, (e) => e.getAttribute('data-role') === 'seat-blocked');
  eq(badges2.length, 1);
  ok(badges2[0].textContent === 'Blocked', badges2[0].textContent);
  ok(badges2[0].className.includes('badge-blocked'), badges2[0].className);
  ok(badges2[0].getAttribute('title') === 'no capacity', badges2[0].getAttribute('title') ?? '');

});

test('a labeled seat shows its family', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [seat({ family: 'deepseek' } as never)],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }),
    coordRun: async () => status.last_run!,
  });
  await p.load();
  const fams = findAll(host, (e) => e.getAttribute('data-role') === 'seat-family');
  eq(fams.length, 1);
  ok(fams[0].textContent === 'deepseek', fams[0].textContent);
});

test('an unlabeled queue seat shows the hint', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [seat()],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }),
    coordRun: async () => status.last_run!,
  });
  await p.load();
  ok(host.textContent.includes('the model is chosen in the TUI: label it so reviews stay independent'), host.textContent);
});

import { SeatTerminalWorkspace } from './seatsterminals';

test('managed seats show state and current stage, and Open terminal creates a tab', async () => {
  const stub = modalStub();
  try {
    const host = new FakeEl('DIV');
    const opened: any[] = [];
    const ws = new SeatTerminalWorkspace({ factory: (h, url, status) => ({ url, disposed: 0 } as any), url: (t: any) => `ws://x/${t.callsign}` });
    const managed = [{ callsign: 'qs', node: 'local', provider: 'p', backend: 'b', profile: 'freebuff', session: 'qsess', desired_state: 'running', state: 'running', status: 'running', needs_attention: false, terminal: 'tmux attach -t qsess', terminal_link: 'tmux attach -t qsess', terminal_url: 'tmux attach -t qsess', attach: 'tmux attach -t qsess', current_stage: 7, effort: 3, task: 'TASK-444', role: 'reviewer', started: Date.now() - 125000 } as any];
    const p = new SeatsPage(asEl(host), {
      seatTasks: async () => [],
      createSeatTask: async () => { throw new Error('unused'); },
      setSeatTaskState: async () => { throw new Error('unused'); },
      deleteSeatTask: async () => { throw new Error('unused'); },
      coordStatus: async () => status,
      externalSeats: async () => [],
      seatQueue: async (cs: string) => ({ callsign: cs, text: '' }),
      nudgeSeat: async (cs: string) => ({ nudged: cs }),
      coordRun: async () => status.last_run!,
      managedSeats: async () => managed,
      startManagedSeat: async (cs: string) => ({ ...managed[0], state: 'running' } as any),
      stopManagedSeat: async (cs: string) => ({ ...managed[0], state: 'stopped' } as any),
      restartManagedSeat: async (cs: string) => ({ ...managed[0], state: 'running' } as any),
      deleteManagedSeat: async (cs: string) => undefined,
      createManagedSeat: async (s: any) => s,
      updateManagedSeat: async (cs: string, s: any) => s,
      terminalWorkspace: ws,
    }, ws);
    // make ws.open record
    const origOpen = ws.open.bind(ws);
    ws.open = (tab: any) => { opened.push(tab); origOpen(tab); };
    await p.load();
    ok(host.textContent.includes('qs'), host.textContent);
    ok(host.textContent.includes('running'), host.textContent);
    ok(host.textContent.includes('current stage: 7'), host.textContent);
    ok(host.textContent.includes('task TASK-444'), host.textContent);
    ok(host.textContent.includes('role reviewer'), host.textContent);
    ok(/elapsed \d+[ms]/.test(host.textContent), host.textContent);
    const elapsed = findAll(host, (e) => e.getAttribute('data-role') === 'elapsed');
    eq(elapsed.length, 1);
    ok(/elapsed \d+[ms]/.test(elapsed[0].textContent), elapsed[0].textContent);
    const btn = findAll(host, (e) => e.textContent === 'Open terminal')[0];
    ok(!!btn, 'open terminal button');
    btn.click();
    eq(opened.length, 1);
    eq(opened[0].callsign, 'qs');
  } finally {
    stub.restore();
  }
});

test('Open terminal shows the seat in a lightbox, Close leaves the seat running, and it opens again', async () => {
  const stub = modalStub();
  try {
    const host = new FakeEl('DIV');
    const viewers: { disconnected: number; inPage: boolean }[] = [];
    const ws: SeatTerminalWorkspace = new SeatTerminalWorkspace({
      factory: (_h, _url, status) => { const v = { disconnected: 0, inPage: ws.el.parentNode !== null, disconnect() { this.disconnected++; }, dispose() {}, sendLine() {}, sendBytes() {}, resize() {} }; viewers.push(v); status?.('connected'); return v as never; },
      url: (t: any) => `ws://x/${t.callsign}`,
    });
    const managed = [{ callsign: 'qs', node: 'local', provider: 'freebuff', session: 'qs', desired_state: 'running', state: 'running', status: 'running', needs_attention: false, terminal: 'termctl attach qs' } as any];
    const p = new SeatsPage(asEl(host), {
      seatTasks: async () => [], createSeatTask: async () => { throw new Error('unused'); }, setSeatTaskState: async () => { throw new Error('unused'); }, deleteSeatTask: async () => { throw new Error('unused'); },
      managedSeats: async () => managed,
      startManagedSeat: async () => managed[0], stopManagedSeat: async () => managed[0], restartManagedSeat: async () => managed[0],
      deleteManagedSeat: async () => undefined, createManagedSeat: async (s: any) => s, updateManagedSeat: async (_cs: string, s: any) => s,
      terminalWorkspace: ws,
    } as any, ws);
    await p.load();
    const overlays = () => findAll(stub.body, (e) => e.className === 'ui-modal-overlay');
    const workspaces = (root: FakeEl) => findAll(root, (e) => e.getAttribute('data-role') === 'seat-terminal-workspace');
    const openButton = () => findAll(host, (e) => e.getAttribute('data-role') === 'managed-open-terminal')[0];

    eq(overlays().length, 0, 'nothing is open before the click');
    eq(workspaces(host).length, 0, 'the terminal is not squeezed into the page');

    openButton().click();
    eq(overlays().length, 1, 'Open terminal opens a lightbox');
    eq(workspaces(overlays()[0]).length, 1, 'the terminal is inside the lightbox');
    eq(findAll(stub.body, (e) => e.className === 'ui-modal-panel seat-terminal-lightbox').length, 1, 'the lightbox panel carries its own size class');
    eq(viewers.length, 1, 'the seat is attached once');
    ok(viewers[0].inPage, 'the terminal is created once the lightbox is in the page, so it measures its real size');

    await p.load();
    eq(overlays().length, 1, 'redrawing the page leaves the lightbox alone');

    findAll(stub.body, (e) => e.getAttribute('data-role') === 'seat-terminal-close')[0].click();
    eq(overlays().length, 0, 'Close closes the lightbox');
    eq(viewers[0].disconnected, 1, 'closing detaches the viewer; the seat session keeps running');

    openButton().click();
    eq(overlays().length, 1, 'the lightbox opens again');
    eq(viewers.length, 2, 'reopening reattaches to the seat');
  } finally {
    stub.restore();
  }
});

test('each managed seat shows the account it is signed in as, or says it is not signed in', async () => {
  const host = new FakeEl('DIV');
  const managed = [
    { callsign: 'fb-1', node: 'local', provider: 'freebuff', session: 'fb-1', state: 'running', account_email: 'one@example.com', account_name: 'One' } as any,
    { callsign: 'fb-2', node: 'local', provider: 'freebuff', session: 'fb-2', state: 'stopped', account_email: '', account_name: '' } as any,
  ];
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [], createSeatTask: async () => { throw new Error('unused'); }, setSeatTaskState: async () => { throw new Error('unused'); }, deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status, externalSeats: async () => [], seatQueue: async (cs: string) => ({ callsign: cs, text: '' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }), coordRun: async () => status.last_run!, managedSeats: async () => managed,
  });
  await p.load();
  const rows = findAll(host, (e) => e.getAttribute('data-role') === 'managed-seat');
  eq(rows.length, 2, 'both seats are listed');
  const account = (row: FakeEl) => findAll(row, (e) => e.getAttribute('data-role') === 'managed-seat-account')[0];
  ok(account(rows[0]) && account(rows[0]).textContent.includes('one@example.com'), 'the signed-in seat shows its email');
  ok(account(rows[1]) && /not signed in/i.test(account(rows[1]).textContent), 'a seat with no login says so: ' + (account(rows[1]) ? account(rows[1]).textContent : 'no account element'));
  ok(!account(rows[1]).textContent.includes('@'), 'no email is invented for it');
});

test('a needs-attention managed seat is flagged with a terminal link', async () => {
  const host = new FakeEl('DIV');
  const managed = [{ callsign: 'qs', node: 'local', provider: 'p', session: 'qsess', state: 'needs_attention', needs_attention: true, terminal: 'tmux attach -t qsess', current_stage: 3 } as any];
  const p = new SeatsPage(asEl(host), {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    coordStatus: async () => status,
    externalSeats: async () => [],
    seatQueue: async (cs: string) => ({ callsign: cs, text: '' }),
    nudgeSeat: async (cs: string) => ({ nudged: cs }),
    coordRun: async () => status.last_run!,
    managedSeats: async () => managed,
  });
  await p.load();
  const flags = findAll(host, (e) => e.getAttribute('data-role') === 'needs-attention');
  eq(flags.length, 1);
  const links = findAll(host, (e) => e.getAttribute('data-role') === 'terminal-link');
  eq(links.length, 1);
});

test('a needs-attention seat terminal link opens a terminal tab', async () => {
  const stub = modalStub();
  try {
    const host = new FakeEl('DIV');
    const opened: any[] = [];
    const ws = new SeatTerminalWorkspace({ factory: (h, url, status) => ({ url, disposed: 0 } as any), url: (t: any) => `ws://x/${t.callsign}` });
    const managed = [{ callsign: 'qs', node: 'local', provider: 'p', session: 'qsess', state: 'needs_attention', needs_attention: true, terminal: 'tmux attach -t qsess', terminal_link: 'tmux attach -t qsess', current_stage: 3 } as any];
    const p = new SeatsPage(asEl(host), {
      seatTasks: async () => [],
      createSeatTask: async () => { throw new Error('unused'); },
      setSeatTaskState: async () => { throw new Error('unused'); },
      deleteSeatTask: async () => { throw new Error('unused'); },
      coordStatus: async () => status,
      externalSeats: async () => [],
      seatQueue: async (cs: string) => ({ callsign: cs, text: '' }),
      nudgeSeat: async (cs: string) => ({ nudged: cs }),
      coordRun: async () => status.last_run!,
      managedSeats: async () => managed,
      terminalWorkspace: ws,
    }, ws);
    const origOpen = ws.open.bind(ws);
    ws.open = (tab: any) => { opened.push(tab); origOpen(tab); };
    await p.load();
    const link = findAll(host, (e) => e.getAttribute('data-role') === 'terminal-link')[0];
    ok(!!link, 'terminal link present');
    link.click();
    eq(opened.length, 1);
    eq(opened[0].callsign, 'qs');
    // closing the viewer does not remove the tab's session
    ws.close();
    ok(host.textContent.includes('qs'), host.textContent);
  } finally {
    stub.restore();
  }
});

void run('agentflow-seatspage');
