import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll } from './testkit';
import { SeatsPage, policyLine, seatState } from './seatspage';
import { dispatch } from './events';
import type { CoordStatus, ExternalSeat, RemoteSeat, SeatInput } from './api';

installFakeDom();

const seat = (over: Partial<ExternalSeat> = {}): ExternalSeat => ({
  callsign: 'deepseek4',
  session: 'deepseek4',
  running: true,
  since: '2026-11-20T08:00:00Z',
  ready: true,
  feed: true,
  nudge: false,
  queue_file: '/q/deepseek4.md',
  current: 'TASK-444',
  kind: 'freebuff',
  where: 'tmux deepseek4',
  policy: { enabled: false, trigger: 'idle', idle_minutes: 60, min_gap_minutes: 60, max_per_hour: 1 },
  suggested: { status: 'TASK-724  text view', message: 'Read your queue file /q/deepseek4.md (callsign deepseek4)' },
  ...over,
});
const status: CoordStatus = {
  enabled: true, dry_run: true, me: 'coord-fs3', base: 'feature/x', watch: [],
  last_run: { started: '2026-11-20T08:00:00Z', finished: '2026-11-20T08:00:05Z', dry: true, decisions: [{ kind: 'fed', task: 'TASK-445', seat: 'deepseek4', detail: 'next' }] },
};

const deps = (seats: ExternalSeat[], over: Record<string, unknown> = {}) => ({
  coordStatus: async () => status,
  coordRun: async () => status.last_run!,
  externalSeats: async () => seats,
  seatQueue: async (cs: string) => ({ callsign: cs, text: '# Queue' }),
  nudgeSeat: async (cs: string) => ({ nudged: cs }),
  saveSeat: async (s: SeatInput) => seat({ callsign: s.callsign, kind: s.kind ?? 'other', where: s.where ?? '' }),
  deleteSeat: async (cs: string) => ({ deleted: cs }),
  pauseSeat: async (cs: string, paused: boolean) => ({ callsign: cs, paused }),
  copy: async () => true,
  ...over,
});

test('every seat gets a card with its paste message and status', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([seat(), seat({ callsign: 'opus-gui', kind: 'gui', where: 'freemilk', nudge: true, suggested: { status: 'current: TASK-654', message: 'Read the GUI queue again' } })]));
  await p.load();
  eq(findAll(host, (e) => e.getAttribute('data-seat') !== null).length >= 2, true, 'both seats rendered');
  ok(host.textContent.includes('Read your queue file /q/deepseek4.md'), host.textContent);
  ok(host.textContent.includes('Read the GUI queue again'), host.textContent);
  ok(host.textContent.includes('status: TASK-724  text view'), host.textContent);
  ok(host.textContent.includes('state unknown (no terminal)'), host.textContent);
});

test('Copy writes exactly the suggested message', async () => {
  const host = new FakeEl('DIV');
  const copied: string[] = [];
  const p = new SeatsPage(asEl(host), deps([seat()], { copy: async (m: string) => { copied.push(m); return true; } }));
  await p.load();
  const copy = findAll(host, (e) => e.getAttribute('data-role') === 'seat-copy')[0];
  copy.click();
  await new Promise((r) => setTimeout(r, 0));
  eq(copied.join('|'), 'Read your queue file /q/deepseek4.md (callsign deepseek4)');
});

test('an empty queue says nothing to send and offers no copy button', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([seat({ suggested: { status: 'queue empty: nothing to send', message: '' } })]));
  await p.load();
  ok(host.textContent.includes('nothing to send'), host.textContent);
  eq(findAll(host, (e) => e.getAttribute('data-role') === 'seat-copy').length, 0);
});

test('Pause nudges posts the opposite of the current state', async () => {
  const host = new FakeEl('DIV');
  const calls: string[] = [];
  const p = new SeatsPage(asEl(host), deps([seat()], {
    pauseSeat: async (cs: string, paused: boolean) => { calls.push(`${cs}:${paused}`); return {}; },
  }));
  await p.load();
  findAll(host, (e) => e.getAttribute('data-role') === 'seat-pause')[0].click();
  await new Promise((r) => setTimeout(r, 0));
  eq(calls.join(','), 'deepseek4:true');
});

test('the form registers a seat with its policy', async () => {
  const host = new FakeEl('DIV');
  const saved: SeatInput[] = [];
  const p = new SeatsPage(asEl(host), deps([], { saveSeat: async (s: SeatInput) => { saved.push(s); return seat({ callsign: s.callsign }); } }));
  await p.load();
  const field = (name: string) => findAll(host, (e) => e.getAttribute('data-field') === name)[0];
  field('callsign').value = 'muse';
  field('kind').value = 'opencode';
  field('where').value = 'tmux muse';
  field('provider').value = 'local service';
  findAll(host, (e) => e.getAttribute('data-role') === 'seat-add')[0].click();
  await new Promise((r) => setTimeout(r, 0));
  eq(saved.length, 1, 'one seat saved');
  eq(saved[0].callsign, 'muse');
  eq(saved[0].kind, 'opencode');
  eq(saved[0].provider, 'local service');
  eq(saved[0].policy?.enabled, false);
});

test('policy and state lines read the owner settings', () => {
  eq(policyLine({ enabled: false, trigger: 'idle', idle_minutes: 60, min_gap_minutes: 60, max_per_hour: 1 }), 'nudges off');
  eq(policyLine({ enabled: true, paused: true, trigger: 'idle', idle_minutes: 60, min_gap_minutes: 60, max_per_hour: 1 }), 'nudges paused');
  eq(policyLine({ enabled: true, trigger: 'both', idle_minutes: 30, min_gap_minutes: 60, max_per_hour: 2, quiet_hours: '22:00-07:00' }),
    'nudges on (both, after 30m idle, gap 60m, max 2/h, quiet 22:00-07:00)');
  eq(seatState(seat({ halt: 'in use elsewhere' })), 'waits for the owner: in use elsewhere');
  eq(seatState(seat({ running: false })), 'no session');
});

test('a server without the module says it is off', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([], { coordStatus: async () => { throw new Error('the coordinator module is off'); } }));
  await p.load();
  ok(host.textContent.includes('module is off'), host.textContent);
});

test('seat updates retain registration fields, open queue and controls', async () => {
  const host = new FakeEl('DIV');
  const data = [seat(), seat({ callsign: 'other' })];
  let reads = 0;
  let reports = 0;
  const p = new SeatsPage(asEl(host), deps([], {
    externalSeats: async () => { reads++; return data; },
    coordStatus: async () => { reports++; return status; },
  }));
  const stop = p.mount();
  try {
    await new Promise(resolve => setTimeout(resolve, 0));
    const field = () => findAll(host, e => e.getAttribute('data-field') === 'where')[0];
    const role = (name: string) => findAll(host, e => e.getAttribute('data-role') === name)[0];
    const register = field();
    register.value = 'a draft tmux session';
    const copy = role('seat-copy');
    const message = role('seat-message');
    const queue = role('seat-queue');
    queue.click();
    await new Promise(resolve => setTimeout(resolve, 0));
    const queueText = role('seat-queue-text');
    eq(queueText.textContent, '# Queue');
    eq(queueText.hasAttribute('hidden'), false);
    dispatch(JSON.stringify({ type: 'task.update', project: 'game', effort: 3, task: 'T1' }));
    dispatch(JSON.stringify({ type: 'state.changed' }));
    eq(reads, 1);
    data[0] = seat({ current: 'TASK-222' });
    dispatch(JSON.stringify({ type: 'seats.update', seat: 'deepseek4' }));
    await new Promise(resolve => setTimeout(resolve, 0));
    eq(reports, 1, 'a seat change does not refetch the coordinator report');
    ok(host.textContent.includes('TASK-222'), 'changed seat status refreshed');
    ok(field() === register && field().value === 'a draft tmux session', 'live seat update preserves registration input and draft');
    ok(role('seat-copy') === copy && role('seat-message') === message && role('seat-queue') === queue, 'focused card controls remain attached');
    ok(role('seat-queue-text') === queueText && !queueText.hasAttribute('hidden'), 'queue stays open');
    data.shift();
    await p.load(true);
    eq(queueText.hasAttribute('hidden'), true, 'removed seat closes its queue');
  } finally {
    stop();
  }
});

test('stale or post-navigation reads cannot replace the visible state', async () => {
  const host = new FakeEl('DIV');
  const pending: Array<(seats: ExternalSeat[]) => void> = [];
  const p = new SeatsPage(asEl(host), deps([], { externalSeats: () => new Promise(resolve => pending.push(resolve)) }));
  const stop = p.mount();
  const newer = p.load(true);
  pending[1]([seat({ current: 'new data' })]);
  await newer;
  pending[0]([seat({ current: 'stale data' })]);
  await new Promise(resolve => setTimeout(resolve, 0));
  ok(host.textContent.includes('new data') && !host.textContent.includes('stale data'), 'newest read wins');
  const last = p.load(true);
  stop();
  host.textContent = 'another page';
  pending[2]([seat()]);
  await last;
  eq(host.textContent, 'another page');
});

test('late queue response cannot overwrite the next selected seat', async () => {
  const pending: Array<(res: {callsign: string; text: string}) => void> = [];
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([seat(), seat({ callsign: 'other' })], {
    seatQueue: () => new Promise(resolve => pending.push(resolve)),
  }));
  await p.load();
  const buttons = findAll(host, e => e.getAttribute('data-role') === 'seat-queue');
  buttons[0].click();
  buttons[1].click();
  pending[1]({ callsign: 'other', text: 'second queue' });
  await new Promise(resolve => setTimeout(resolve, 0));
  pending[0]({ callsign: 'deepseek4', text: 'first queue' });
  await new Promise(resolve => setTimeout(resolve, 0));
  eq(findAll(host, e => e.getAttribute('data-role') === 'seat-queue-text')[0].textContent, 'second queue');
});

test('peer seats appear as remote tabs after the inventory call', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([], {
    peers: async () => ({ peers: [{ name: 'builder', base_url: 'http://builder', host_header: '', enabled: true, protocol: 1 }] }),
    peerSeats: async () => ({ node: 'builder', seats: [{
      node: 'builder', callsign: 'remote', kind: 'freebuff', feed: true, nudge: false, running: true, ready: true,
      policy: { enabled: false, trigger: 'idle', idle_minutes: 0, min_gap_minutes: 0, max_per_hour: 0 },
      status: 'ready', queue_name: 'remote.md',
    }] }),
  }));
  await p.load();
  const tabs = findAll(host, e => e.getAttribute('data-role') === 'seat-terminal-tab');
  eq(tabs.length, 1, 'the peer seat became a sub-tab after its inventory loaded');
  eq(tabs[0].getAttribute('data-seat'), 'peer:builder:remote', 'the tab carries its node and stable seat ID');
});

test('remote seats load, nudge with a stable id, pause and register on the peer', async () => {
  const host = new FakeEl('DIV');
  const calls: string[] = [];
  const ids: string[] = [];
  const remote: RemoteSeat = {
    node: 'builder', callsign: 'builder-seat', kind: 'freebuff', running: true, ready: true,
    feed: true, nudge: true, policy: { enabled: true, trigger: 'idle', idle_minutes: 60, min_gap_minutes: 60, max_per_hour: 1 },
    queue_name: 'builder.md', status: 'ready', current: 'TASK-9',
  };
  const p = new SeatsPage(asEl(host), deps([], {
    peers: async () => ({ peers: [{ name: 'builder', base_url: 'http://b', host_header: '', enabled: true, protocol: 1 }] }),
    peerSeats: async () => ({ node: 'builder', seats: [remote], provider_editable: true }),
    peerSeatStages: async () => ({ node: 'builder', stages: [] }),
    peerSeatNudge: async (_name: string, _cs: string, id: string) => {
      ids.push(id);
      return { node: 'builder', callsign: 'builder-seat', request_id: id, status: 'delivered', delivered: true, typed: true, at: '2026-11-20T08:00:00Z' };
    },
    peerSeatPause: async (name: string, cs: string, paused: boolean) => {
      calls.push(`pause:${name}/${cs}:${paused}`);
      return remote;
    },
    peerSeatSave: async (name: string, s: SeatInput) => {
      calls.push(`save:${name}/${s.callsign}/${s.where}/${s.provider}`);
      return remote;
    },
    peerSeatQueue: async () => ({ callsign: 'builder-seat', text: '# remote queue' }),
    peerSeatDelete: async () => ({ deleted: 'builder-seat' }),
    peerSeatAnswer: async () => ({ stage: 1, answered: true }),
    peerSeatCancel: async () => ({ stage: 1, cancelled: true }),
    newPeerRequestID: () => 'a'.repeat(32),
  }));
  await p.load();
  ok(host.textContent.includes('Remote seats'), host.textContent);
  ok(host.textContent.includes('builder-seat (freebuff) on builder'), host.textContent);

  const button = (role: string) => findAll(host, (e) => e.getAttribute('data-role') === role)[0];
  button('remote-nudge').click();
  await new Promise((r) => setTimeout(r, 0));
  eq(ids.join(','), 'a'.repeat(32));
  button('remote-pause').click();
  await new Promise((r) => setTimeout(r, 0));
  eq(calls[0], 'pause:builder/builder-seat:true');

  const field = (name: string) => findAll(host, (e) => e.getAttribute('data-field') === name)[0];
  field('remote-callsign').value = 'muse';
  field('remote-where').value = 'tmux muse';
  field('remote-provider').value = 'peer service';
  button('remote-add').click();
  await new Promise((r) => setTimeout(r, 0));
  ok(calls.includes('save:builder/muse/tmux muse/peer service'), calls.join(','));
});

test('legacy peer kind-as-provider is unknown and provider editing is unavailable', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatsPage(asEl(host), deps([], {
    peers: async () => ({ peers: [{ name: 'builder', base_url: 'http://builder', host_header: '', enabled: true, protocol: 1 }] }),
    peerSeats: async () => ({ node: 'builder', seats: [{
      node: 'builder', callsign: 'gui', kind: 'gui', running: false, ready: false, feed: false, nudge: false,
      policy: seat().policy, status: 'registered',
    }] }),
    peerSeatTerminalInfo: async () => ({ node:'builder', callsign:'gui', kind:'gui', provider:'gui', terminal:false }),
  }));
  await p.load();
  findAll(host, e => e.getAttribute('data-seat') === 'peer:builder:gui')[0].click();
  await new Promise(r => setTimeout(r, 0));
  const meta = findAll(host, e => e.getAttribute('data-role') === 'seat-terminal-meta')[0].textContent;
  ok(meta.includes('Provider not configured') && meta.includes('gui'), meta);
  ok(findAll(host, e => e.getAttribute('data-field') === 'remote-provider')[0].disabled, 'old peer provider input disabled');
  eq(findAll(host, e => e.getAttribute('data-role') === 'remote-provider-edit').length, 0);
});

void run('agentflow-seatspage');
