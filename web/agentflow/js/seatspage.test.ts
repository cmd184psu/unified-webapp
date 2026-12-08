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

void run('agentflow-seatspage');
