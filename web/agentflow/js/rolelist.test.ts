// Who does which job: what the control shows and what a press sends.
import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, flush, modalStub } from './testkit';
import { RoleList } from './rolelist';
import type { RoleSource, RolesView } from './workapi';

installFakeDom();

interface Sent { method: string; path: string; body: unknown }
let sent: Sent[] = [];
let answer: RolesView;

function fakeFetch(path: string, init: { method?: string; body?: string }): Promise<unknown> {
  sent.push({ method: init.method ?? 'GET', path, body: init.body ? JSON.parse(init.body) : undefined });
  return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(answer) });
}
(globalThis as unknown as { fetch: unknown }).fetch = fakeFetch;

function source(name: string, over: Partial<RoleSource> = {}): RoleSource {
  return { name, family: name, backends: ['k1'], serving: 1, ...over };
}

const pool = source('seat pool', { pool: true, backends: ['a', 'b'], serving: 2 });

async function list(view: RolesView, project = ''): Promise<{ jobs: RoleList; host: FakeEl }> {
  sent = [];
  answer = view;
  const jobs = new RoleList(project);
  await jobs.load();
  return { jobs, host: jobs.host as unknown as FakeEl };
}

async function press(jobs: RoleList, el: FakeEl): Promise<void> {
  jobs.handleEvent({ type: 'click', target: asEl(el) } as unknown as Event);
  for (let n = 0; n < 6; n++) await flush();
}

test('the grip moves a model forward without a mouse, and the first one stays', async () => {
  const { jobs, host } = await list({ roles: [{ role: 'worker', sources: [pool, source('beam')] }], models: [] });
  const grips = byAttr(host, 'data-do', 'forward');
  await press(jobs, grips[0]);
  eq(sent.length, 1, 'the first one has nowhere to go');
  await press(jobs, grips[1]);
  eq(sent[1], { method: 'PUT', path: '/api/roles/worker', body: { sources: ['beam', 'seat pool'] } });
});

test('a project shows whose choice it is and can go back to the general one', async () => {
  const { jobs, host } = await list({ roles: [{ role: 'planner', sources: [pool] }, { role: 'worker', sources: [source('beam')], own: true }], models: [] }, 'tool shelf');
  eq(sent[0].path, '/api/projects/tool%20shelf/roles');
  ok(host.textContent.includes('As everywhere') && host.textContent.includes("This project's own choice"), host.textContent);
  const back = byAttr(host, 'data-do', 'general');
  eq(back.length, 1, 'only for what it chose itself');
  await press(jobs, back[0]);
  eq([sent[1].method, sent[1].path], ['DELETE', '/api/projects/tool%20shelf/roles/worker']);
});

test('a model that costs money is asked about first', async () => {
  const stub = modalStub();
  const { jobs, host } = await list({ roles: [{ role: 'worker', sources: [pool] }], models: [pool, source('big (paid)', { paid: true })] });
  await press(jobs, byAttr(host, 'data-do', 'add')[0]);
  const offered = byAttr(stub.body, 'data-do', 'choose');
  eq(offered.map((el) => el.getAttribute('data-source')), ['big (paid)']);
  void (jobs as unknown as { choose(role: string, action: string, el: FakeEl): Promise<void> }).choose('worker', 'choose', offered[0]);
  for (let n = 0; n < 6; n++) await flush();
  ok(stub.body.textContent.includes('costs money'), 'it asks: ' + stub.body.textContent);
  eq(sent.length, 1, 'nothing is saved before the answer');
  stub.restore();
});

void run('rolelist');
