import { test, run, eq, ok, installFakeDom, FakeEl, findAll, flush } from './testkit';
import { LimitsPanel } from './limitspanel';
import type { ComputerView } from './workapi';

installFakeDom();

function answer(status: number, body: unknown): Promise<unknown> {
  return Promise.resolve({ ok: status === 200, status, statusText: status === 200 ? 'OK' : 'Bad Request', json: () => Promise.resolve(body) });
}

function baseView(): ComputerView {
  return {
    in_use: { processors: 23.4, disk: 60, memory_free: 14.2 * 2 ** 30, memory_total: 24 * 2 ** 30 },
    limits: [
      { key: 'processors_most', label: 'Processors', help: '', unit: '%', min: 5, max: 100, default: 75, value: 75 },
      { key: 'min_free_mem_gb', label: 'Memory that stays free', help: '', unit: 'GB', min: 1, max: 24, default: 3, value: 3 },
      { key: 'disk_busy_most', label: 'Disk activity', help: '', unit: '%', min: 5, max: 100, default: 60, value: 60 },
    ],
    busy: '',
    biggest_command: { memory: 1.1 * 2 ** 30, kind: 'worker', project: 'unified-webapp', task: 'T5', role: 'worker', command: 'node --test web/issuetracker/.runner.cjs' },
    memory_per_command_gb: 6,
  };
}

let view: ComputerView = baseView();
let refuse = '';
const sent: Array<{ path: string; method: string; body: unknown }> = [];

(globalThis as unknown as { fetch: unknown }).fetch = (path: string, init: { method?: string; body?: string } = {}) => {
  const method = init.method ?? 'GET';
  const body = init.body ? JSON.parse(init.body) : undefined;
  if (method === 'GET' && path === '/api/computer') return answer(200, view);
  if (method === 'PUT' && path === '/api/computer') {
    sent.push({ path, method, body });
    if (refuse) return answer(400, { error: refuse });
    return answer(200, {});
  }
  return Promise.reject(new Error(`unexpected request ${method} ${path}`));
};

function settingRows(host: FakeEl): FakeEl[] {
  return findAll(host, (e) => e.className === 'setting');
}

function rowContaining(host: FakeEl, text: string): FakeEl | null {
  for (const row of settingRows(host)) if (row.textContent.includes(text)) return row;
  return null;
}

test('testSliderPresent', async () => {
  view = baseView();
  refuse = '';
  sent.length = 0;
  const panel = new LimitsPanel();
  await panel.load();
  const host = panel.host as unknown as FakeEl;
  const rows = settingRows(host);
  const memoryAt = rows.findIndex((r) => r.textContent.includes('Memory that stays free'));
  const commandAt = rows.findIndex((r) => r.textContent.includes('Most one command may use'));
  ok(memoryAt >= 0, 'the Memory that stays free slider is shown');
  ok(commandAt >= 0, 'the Most one command may use slider is shown');
  eq(commandAt, memoryAt + 1, 'the new slider sits under Memory that stays free');
  const row = rows[commandAt];
  const input = findAll(row, (e) => e.tagName === 'INPUT')[0];
  ok(input !== undefined, 'the slider has an input');
  eq(input.getAttribute('min'), '1', 'the smallest value is 1 GB');
  eq(input.getAttribute('max'), String(24), 'the largest value is the computer memory');
  ok(input.getAttribute('value') === '6' || input.value === '6', 'the slider shows the current limit');
  ok(row.textContent.includes('6 GB'), 'the limit is 6 GB');
  ok(row.textContent.includes('biggest now: 1.1 GB'), 'the biggest command running now is shown');
});

test('testSaveFailureShowsReason', async () => {
  view = baseView();
  refuse = 'Must be 1 to 24 GB.';
  sent.length = 0;
  const panel = new LimitsPanel();
  await panel.load();
  const host = panel.host as unknown as FakeEl;
  const before = rowContaining(host, 'Most one command may use');
  if (before === null) throw new Error('the Most one command may use slider is shown');
  const input = findAll(before, (e) => e.tagName === 'INPUT')[0];
  if (input === undefined) throw new Error('the slider has an input');
  input.value = '8';
  input.fire('input');
  input.fire('change');
  for (let n = 0; n < 8; n++) await flush();
  eq(sent, [{ path: '/api/computer', method: 'PUT', body: { memory_per_command_gb: 8 } }], 'the limit is sent to the computer');
  const row = rowContaining(host, 'Most one command may use');
  if (row === null) throw new Error('the slider is still shown');
  ok(row.textContent.includes('Must be 1 to 24 GB.'), 'the reason appears next to the slider');
});

test('testUnreadableConfigShownWithSlider', async () => {
  view = { ...baseView(), memory_per_command_error: 'open /etc/unified-webapp.json: permission denied' };
  refuse = '';
  sent.length = 0;
  const panel = new LimitsPanel();
  await panel.load();
  const host = panel.host as unknown as FakeEl;
  const row = rowContaining(host, 'Most one command may use');
  if (row === null) throw new Error('the Most one command may use slider is shown');
  ok(row.textContent.includes('open /etc/unified-webapp.json: permission denied'), 'the config read reason appears next to the slider');
});

void run('limitspanel');
