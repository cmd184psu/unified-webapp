import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll } from './testkit';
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
});

void run('agentflow-seatspage');

// Open terminal opens a tab in the terminal workspace; if the workspace's panel is not in the
// page nobody can see it, and the page redraws itself on every load, so it has to be part of
// what each render builds.
async function workspaceInPage(withCoord: boolean): Promise<void> {
  const host = new FakeEl('DIV');
  const ws = new SeatTerminalWorkspace({ factory: (h, url, status) => ({ url, disposed: 0 } as any), url: (t: any) => `ws://x/${t.callsign}` });
  const managed = [{ callsign: 'qs', node: 'local', provider: 'freebuff', session: 'qs', desired_state: 'running', state: 'running', status: 'running', needs_attention: false, terminal: 'termctl attach qs' } as any];
  const deps: any = {
    seatTasks: async () => [],
    createSeatTask: async () => { throw new Error('unused'); },
    setSeatTaskState: async () => { throw new Error('unused'); },
    deleteSeatTask: async () => { throw new Error('unused'); },
    managedSeats: async () => managed,
    startManagedSeat: async () => managed[0], stopManagedSeat: async () => managed[0], restartManagedSeat: async () => managed[0],
    deleteManagedSeat: async () => undefined, createManagedSeat: async (s: any) => s, updateManagedSeat: async (_cs: string, s: any) => s,
    terminalWorkspace: ws,
  };
  if (withCoord) {
    deps.coordStatus = async () => status;
    deps.externalSeats = async () => [];
    deps.seatQueue = async (cs: string) => ({ callsign: cs, text: '' });
    deps.nudgeSeat = async (cs: string) => ({ nudged: cs });
    deps.coordRun = async () => status.last_run!;
  }
  const p = new SeatsPage(asEl(host), deps, ws);
  const inPage = () => findAll(host, (e) => e.getAttribute('data-role') === 'seat-terminal-workspace').length;
  await p.load();
  eq(inPage(), 1, 'the terminal workspace is in the page after load');
  findAll(host, (e) => e.textContent === 'Open terminal')[0].click();
  eq(inPage(), 1, 'the terminal workspace is in the page after Open terminal');
  await p.load();
  eq(inPage(), 1, 'the terminal workspace survives a reload');
}

test('the terminal workspace is part of the page (coordinator on)', async () => { await workspaceInPage(true); });
test('the terminal workspace is part of the page (managed seats only)', async () => { await workspaceInPage(false); });
