// The "All settings" page: what it shows, what a change sends, and the way back to a default.
import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, byField, button, findAll, flush } from './testkit';
import { SettingsPage } from './settingspage';
import { PeersPanel, type PeerCalls } from './peerspanel';
import { ServicePanel, type ServiceCalls } from './servicepanel';
import { nowText } from './limitspanel';
import type { ComputerLimit, ComputerView, Setting } from './workapi';

installFakeDom();
(document as unknown as { body: FakeEl }).body = new FakeEl('BODY');
// What the shared toast needs of an element.
Object.assign(FakeEl.prototype, { dataset: {}, contains: () => true });
(FakeEl.prototype as unknown as { querySelector: () => null }).querySelector = () => null;
(FakeEl.prototype as unknown as { querySelectorAll: typeof byClass }).querySelectorAll = byClass;

function byClass(this: FakeEl, selector: string): FakeEl[] {
  const name = selector.slice(1);
  return findAll(this, (el) => el.className.split(' ').includes(name));
}

const sent: unknown[] = [];
let refuse = '';
let settings: Setting[] = [];

function fakeFetch(path: string, init: { method?: string; body?: string }): Promise<unknown> {
  if (path === '/api/settings/all') return answer(200, { settings });
  if (path === '/api/computer') return answer(200, computer);
  if (init.method !== 'PUT') return answer(200, { peers: [], active: false, open_stages: 0, status: 'ok' });
  if (refuse) return answer(400, { error: refuse });
  const body = JSON.parse(init.body ?? '{}') as Record<string, unknown>;
  sent.push(body);
  for (const s of settings) if (s.key in body) s.value = typeof body[s.key] === 'string' ? String(body[s.key]) : JSON.stringify(body[s.key]);
  return answer(200, {});
}
(globalThis as unknown as { fetch: unknown }).fetch = fakeFetch;

const limit = (key: string, unit: string, value: number, max: number): ComputerLimit => ({ key, label: key, help: '', unit, min: 5, max, default: 75, value });
const computer: ComputerView = {
  in_use: { processors: 23.4, disk: -1, memory_free: 6.1 * 2 ** 30, memory_total: 24 * 2 ** 30 },
  limits: [],
  busy: '',
};

function answer(status: number, body: unknown): Promise<unknown> {
  return Promise.resolve({ ok: status === 200, status, statusText: '', json: () => Promise.resolve(body) });
}

function setting(over: Partial<Setting>): Setting {
  return { key: 'max_attempts', group: 'Work', label: 'Tries per task', help: 'How many.', kind: 'number', default: '5', value: '5', ...over };
}

async function shown(list: Setting[]): Promise<{ page: SettingsPage; host: FakeEl }> {
  sent.length = 0;
  refuse = '';
  settings = list;
  const page = new SettingsPage();
  const host = new FakeEl('DIV');
  page.mount(asEl(host));
  await settle();
  return { page, host };
}

function hidden(host: FakeEl, key: string): boolean {
  return (byAttr(host, 'data-setting-row', key)[0] as unknown as { hidden: boolean }).hidden;
}

async function settle(): Promise<void> {
  for (let n = 0; n < 8; n++) await flush();
}

async function change(page: SettingsPage, field: FakeEl, value: string): Promise<void> {
  field.value = value;
  for (const type of ['input', 'change']) page.handleEvent({ type, target: field } as unknown as Event);
  await settle();
}

test('a setting that was changed shows its default and goes back to it', async () => {
  const { page, host } = await shown([setting({ value: '9' }), setting({ key: 'stall_minutes', label: 'Minutes of silence', default: '10', value: '10' })]);
  ok(host.textContent.includes('Default: 5'), 'the default of the changed one');
  ok(!host.textContent.includes('Default: 10'), 'nothing about the other');
  page.handleEvent({ type: 'click', target: byAttr(host, 'data-do', 'default')[0] } as unknown as Event);
  await settle();
  eq(sent, [{ max_attempts: '5' }]);
  ok(!host.textContent.includes('Default: 5'), 'it is the default again');
  page.dispose();
});

test('leaving a field saves that setting only', async () => {
  const { page, host } = await shown([setting({}), setting({ key: 'browse_roots', kind: 'folders', label: 'Folders', default: '["/"]', value: '["/opt","/srv"]' })]);
  await change(page, byAttr(host, 'data-keep', 'max_attempts')[0], '7');
  eq(sent, [{ max_attempts: '7' }]);
  page.handleEvent({ type: 'click', target: byAttr(host, 'data-folder', '/srv')[0] } as unknown as Event);
  await settle();
  eq(sent[1], { browse_roots: ['/opt'] });
  page.dispose();
});

test('a refused value stays in its field with the reason beside it', async () => {
  const { page, host } = await shown([setting({})]);
  refuse = 'must be 2 to 50';
  await change(page, byAttr(host, 'data-keep', 'max_attempts')[0], '99');
  ok(host.textContent.includes('must be 2 to 50'), 'the reason');
  eq(byAttr(host, 'data-keep', 'max_attempts')[0].getAttribute('value'), '99');
  page.dispose();
});

test('the search leaves the settings that hold the words, and hides empty groups', async () => {
  const { page, host } = await shown([setting({}), setting({ key: 'stall_minutes', group: 'Time', label: 'Minutes of silence', help: '' })]);
  const search = byAttr(host, 'data-keep', 'find-setting')[0];
  search.value = 'silence';
  page.handleEvent({ type: 'input', target: search } as unknown as Event);
  eq(hidden(host, 'max_attempts'), true);
  eq(hidden(host, 'stall_minutes'), false);
  page.dispose();
});

test('the service part is on the page, and the search finds it too', async () => {
  const { page, host } = await shown([setting({})]);
  const service = byAttr(host, 'data-role', 'service')[0] as unknown as FakeEl & { hidden: boolean };
  ok(service.textContent.includes('Hold everything'), 'it is drawn');
  eq(service.hidden, false);
  const search = byAttr(host, 'data-keep', 'find-setting')[0];
  search.value = 'opencode';
  page.handleEvent({ type: 'input', target: search } as unknown as Event);
  eq(service.hidden, false);
  eq(hidden(host, 'max_attempts'), true);
  page.dispose();
});

test('moving a project to another computer is checked first and confirmed as the same request', async () => {
  const requests: Array<{ request_id: string; effort?: number; preview: boolean }> = [];
  const calls = {
    peers: async () => ({ peers: [{ name: 'builder', base_url: 'https://fixture', host_header: '', protocol: 1, enabled: true }] }),
    moveWork: async (_peer: string, body: { request_id: string; effort?: number; preview: boolean }) => {
      requests.push(body);
      return body.preview ? { compatible: true } : [{ status: 'draining' }];
    },
  };
  const panel = new PeersPanel(calls as unknown as PeerCalls);
  const host = panel.host as unknown as FakeEl;
  await panel.load();
  byField(host, 'transfer_project').value = 'game';
  button(host, 'Check move').click();
  await settle();
  ok(host.textContent.includes('open and future efforts'), 'what would move is said before it is confirmed');
  button(host, 'Confirm move').click();
  await settle();
  eq(requests.map((r) => r.preview), [true, false]);
  eq(requests[0].request_id, requests[1].request_id);
});

test('the service part holds with a reason, restarts and takes a restart back, clears folders and asks opencode', async () => {
  const asked: string[] = [];
  let state = 'idle';
  const calls = {
    serviceHold: async () => ({ active: state === 'draining', open_stages: 0 }),
    holdService: async (reason: string) => { asked.push(`hold ${reason}`); },
    liftHold: async () => { asked.push('lift'); },
    restartStatus: async () => ({ state, open_stages: 2, pid: 1, started: 0, plan: state === 'draining' ? { held: true } : undefined }),
    restartService: async (stop: boolean) => { asked.push(`restart ${stop}`); state = 'draining'; },
    cancelRestart: async () => { asked.push('stay'); state = 'idle'; },
    pruneStageHomes: async () => { asked.push('clear'); return { pruned: 3 }; },
    opencodeVersion: async (again: boolean) => { asked.push(`opencode ${again}`); return { status: 'ok', version: '2.4.5' }; },
  };
  const panel = new ServicePanel(calls as unknown as ServiceCalls);
  const host = panel.host as unknown as FakeEl;
  await panel.load();
  ok(host.textContent.includes('version 2.4.5'), 'the opencode version');
  findAll(host, (el) => el.tagName === 'INPUT')[0].value = 'changing a cable';
  await panel.press('service-hold');
  await panel.press('service-restart');
  ok(host.textContent.includes('about to restart'), 'the restart that waits is shown');
  ok(!host.textContent.includes('Lift the hold'), 'once, and not as a hold too');
  await panel.press('service-stay');
  ok(!host.textContent.includes('about to restart'), 'and can be taken back');
  await panel.press('service-clear');
  await panel.press('service-opencode');
  eq(asked.filter((a) => a !== 'opencode false'), ['hold changing a cable', 'restart false', 'stay', 'clear', 'opencode true']);
  eq(await panel.press('default'), false, 'other buttons belong to the page');
});

test('a slider shows its limit and what is in use, and is saved when it is let go', async () => {
  computer.limits = [limit('processors_most', '%', 75, 100), limit('min_free_mem_gb', 'GB', 3, 24)];
  const { page, host } = await shown([setting({ key: 'processors_most', kind: 'slider', value: '75', default: '75' })]);
  const rows = findAll(host, (el) => el.className === 'setting' && el.textContent.includes('processors_most'));
  eq(rows.length, 1);
  ok(rows[0].textContent.includes('75 %'), 'the limit');
  ok(rows[0].textContent.includes('In use now: 23 %'), 'what is in use');
  await change(page, byAttr(host, 'data-keep', 'processors_most')[0], '40');
  eq(sent, [{ processors_most: '40' }]);
  page.dispose();
  computer.limits = [];
});

test('what is in use is said in its own words, also when it is not known', () => {
  eq(nowText('min_free_mem_gb', computer.in_use), 'Free now: 6.1 of 24 GB');
  eq(nowText('disk_busy_most', computer.in_use), 'Not measured yet');
  eq(nowText('disk_busy_most', { ...computer.in_use, disk: 2.6 }), 'Busy now: 3 %');
});

void run('agentflow-settingspage');
