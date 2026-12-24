import { test, run, eq, ok, installFakeDom, FakeEl, findAll, asEl, byAttr } from './testkit';
import { Overview, buttonsFor, progressText, type OverviewDeps } from './overview';
import { dispatch, subscribe, backoffMs, pollSettings } from './events';
import { dropAll, type DropAllDeps } from './unregister';
import { HealthBanner, healthMessage } from './health';
import type { Effort, Health, ProjectView, RunOp } from './api';

installFakeDom();
pollSettings.ms = 20;

const flush = (): Promise<void> => new Promise((r) => setTimeout(r, 0));

function proj(slug: string, over: Partial<ProjectView> = {}): ProjectView {
  return {
    slug, repo_path: '/r/' + slug, model_scope: 'local', feedback_cmds: [], limits: {}, created: 0, updated: 0,
    run_state: 'stopped', remembered_run_state: 'stopped',
    effort: { id: 1, project: slug, title: 'Effort ' + slug, status: 'running', run_state: 'stopped', integration_branch: '', base_commit: '', yolo: false, deliberate: false, created: 0, updated: 0 },
    progress: { total: 4, passed: 1, running: 1, ready: 2 },
    current: [{ task: 't1', attempt: 2, stage: 9, role: 'worker', backend: 'bk', model: 'm1', state: 'running' }],
    ...over,
  };
}

function harness(initial: ProjectView[]) {
  const host = new FakeEl('DIV');
  const calls: string[] = [];
  let rows = initial;
  let listCalls = 0;
  const efforts: Effort[] = [];
  const deps: OverviewDeps = {
    efforts: async () => efforts as never,
    gitCommands: async () => ({ commands: ['git merge --no-ff agentflow/effort-3'], branch: 'agentflow/effort-3', files: 2 }),
    copy: (t: string) => { calls.push('copy:' + t); },
    list: async () => { listCalls++; return rows.map((r) => ({ ...r })); },
    run: async (slug: string, op: RunOp) => {
      calls.push(`${slug}:${op}`);
      return proj(slug, { run_state: op === 'stop' ? 'stopped' : 'running' });
    },
    confirm: async (m: string) => { calls.push('confirm:' + m); return true; },
    open: (s: string) => { calls.push('open:' + s); },
    unregister: async (slug: string) => { calls.push('unregister:' + slug); return true; },
    dropAll: async (before: () => void) => { calls.push('dropAll'); before(); calls.push('text:' + host.textContent); return true; },
  };
  const ov = new Overview(asEl(host), deps);
  return { host, ov, calls, efforts, setRows: (r: ProjectView[]) => { rows = r; }, listCalls: () => listCalls };
}

test('overview shows every project with run state, effort, progress, stage and backend (PJ5)', async () => {
  const t = harness([proj('alpha'), proj('beta', { run_state: 'paused', current: [], progress: {} })]);
  const stop = t.ov.mount();
  await flush();
  const text = t.host.textContent;
  ok(text.includes('alpha') && text.includes('beta'), 'both projects');
  ok(text.includes('Effort alpha · running'), 'active effort');
  ok(text.includes('25% — passed 1/4'), 'progress: ' + text);
  ok(text.includes('worker · t1 (attempt 2) · bk/m1 · running'), 'current stage and backend');
  ok(text.includes('no queue yet'), 'project with no queue');
  eq(findAll(t.host, (e) => e.className.startsWith('status-chip')).map((e) => e.textContent), ['stopped', 'paused']);
  stop();
});

test('OV1: while an effort is only being drafted or planned, the row shows no "stopped" chip and no Start', async () => {
  const planning = proj('alpha', { effort: { ...proj('x').effort as NonNullable<ProjectView['effort']>, status: 'planning' }, current: [], progress: {} });
  const ready = proj('beta', { effort: { ...proj('x').effort as NonNullable<ProjectView['effort']>, status: 'queue_approved' }, current: [], progress: {} });
  const t = harness([planning, ready]);
  const stop = t.ov.mount();
  await flush();
  const chips = (slug: string): string[] => findAll(byAttr(t.host, 'data-project', slug)[0], (e) => e.className.startsWith('status-chip')).map((e) => e.textContent);
  eq(chips('alpha'), []);
  eq(chips('beta'), ['stopped']);
  eq(findAll(byAttr(t.host, 'data-project', 'alpha')[0], (e) => e.getAttribute('data-op') === 'start').length, 0);
  eq(findAll(byAttr(t.host, 'data-project', 'beta')[0], (e) => e.getAttribute('data-op') === 'start').length, 1);
  stop();
});

test('RC5: a project.run_state event re-renders the chip at once and refetches', async () => {
  const t = harness([proj('alpha')]);
  const stop = t.ov.mount();
  await flush();
  const before = t.listCalls();
  t.setRows([proj('alpha', { run_state: 'running', progress: { total: 4, passed: 2, ready: 2 }, current: [] })]);
  dispatch(JSON.stringify({ type: 'project.run_state', project: 'alpha', effort: 1, state: 'running', action: 'start', actor: 'u' }));
  ok(findAll(t.host, (e) => e.className.startsWith('status-chip'))[0].className.includes('in-progress'), 'chip changed synchronously');
  await flush();
  ok(t.listCalls() > before, 'refetched');
  ok(t.host.textContent.includes('50% — passed 2/4'), 'new progress shown');
  ok(t.host.textContent.includes('no stage running'), 'stage cleared');
  stop();
});

test('state.changed refetches and a new project appears; project.delete removes it', async () => {
  const t = harness([proj('alpha')]);
  const stop = t.ov.mount();
  await flush();
  t.setRows([proj('alpha'), proj('gamma')]);
  dispatch(JSON.stringify({ type: 'state.changed' }));
  await flush();
  ok(t.host.textContent.includes('gamma'), 'gamma appeared');
  t.setRows([proj('gamma')]);
  dispatch(JSON.stringify({ type: 'project.delete', project: 'alpha' }));
  await flush();
  ok(!t.host.textContent.includes('alpha'), 'alpha gone');
  stop();
});

test('a snapshot with an unknown project refetches; one with a known project updates state', async () => {
  const t = harness([proj('alpha')]);
  const stop = t.ov.mount();
  await flush();
  dispatch(JSON.stringify({ type: 'snapshot', projects: [{ project: 'alpha', state: 'paused', effort: 1, remembered: '' }] }));
  eq(findAll(t.host, (e) => e.className.startsWith('status-chip'))[0].textContent, 'paused');
  const before = t.listCalls();
  dispatch(JSON.stringify({ type: 'snapshot', projects: [{ project: 'alpha', state: 'paused', effort: 1, remembered: '' }, { project: 'zed', state: 'stopped', effort: 0, remembered: '' }] }));
  await flush();
  ok(t.listCalls() > before, 'unknown project triggers refetch');
  stop();
});

test('after dispose the overview ignores events', async () => {
  const t = harness([proj('alpha')]);
  const stop = t.ov.mount();
  await flush();
  stop();
  const before = t.listCalls();
  dispatch(JSON.stringify({ type: 'state.changed' }));
  await flush();
  eq(t.listCalls(), before);
});

test('buttons follow the run state; stop asks for confirmation; start does not', async () => {
  eq(buttonsFor('stopped').map((b) => b.op), ['start', 'run-one']);
  eq(buttonsFor('running').map((b) => b.op), ['pause', 'stop']);
  eq(buttonsFor('pausing').map((b) => b.op), ['start', 'stop']);
  eq(buttonsFor('paused').map((b) => b.op), ['start', 'run-one', 'stop']);
  const t = harness([proj('alpha', { run_state: 'running' })]);
  const stop = t.ov.mount();
  await flush();
  const btn = (op: string): FakeEl => findAll(t.host, (e) => e.getAttribute('data-op') === op)[0];
  btn('stop').click();
  await flush();
  ok(t.calls[0].startsWith('confirm:') && t.calls[1] === 'alpha:stop', 'stop confirmed then sent: ' + t.calls.join('|'));
  ok(btn('start') !== undefined, 'row re-rendered from the response (stopped)');
  btn('start').click();
  await flush();
  eq(t.calls.slice(2), ['alpha:start']);
  findAll(t.host, (e) => e.getAttribute('data-open') === 'alpha')[0].click();
  eq(t.calls[t.calls.length - 1], 'open:alpha');
  stop();
});

test('a hostile project slug and effort title render as literal text', async () => {
  const evil = '<img src=x onerror=alert(1)>';
  const t = harness([proj(evil, { effort: { ...proj('x').effort!, title: '<script>' } })]);
  const stop = t.ov.mount();
  await flush();
  ok(t.host.textContent.includes(evil) && t.host.textContent.includes('<script>'), 'literal');
  ok(findAll(t.host, (e) => e.tagName === 'IMG' || e.tagName === 'SCRIPT').length === 0, 'no injected elements');
  stop();
});

test('progressText and backoff', () => {
  eq(progressText({ total: 0 }).text, 'no queue yet');
  eq(progressText({ total: 3, passed: 1, overridden: 1, needs_input: 1 }), { pct: 67, text: '67% — passed 1/3 · needs input 1 · overridden 1' });
  eq([0, 1, 2, 5, 9].map(backoffMs), [1000, 2000, 4000, 30000, 30000]);
  const off = subscribe(() => {});
  off();
});

test('F1: the overview polls while a project effort is running and stops once nothing is transient', async () => {
  const t = harness([proj('alpha')]);
  const stop = t.ov.mount();
  await flush();
  const first = t.listCalls();
  await new Promise((r) => setTimeout(r, 120));
  ok(t.listCalls() > first + 1, 'polled without any event');
  t.setRows([proj('alpha', { effort: { ...proj('x').effort!, status: 'queue_draft' } })]);
  await new Promise((r) => setTimeout(r, 80));
  const settled = t.listCalls();
  await new Promise((r) => setTimeout(r, 120));
  eq(t.listCalls(), settled);
  stop();
});

test('an active release blockage is visible from the overview', async () => {
  const active = proj('alpha').effort!;
  const t = harness([proj('alpha', { effort: { ...active, release: { state: 'blocked', branch: 'release/test', reason: 'Branch moved' } } })]);
  const stop = t.ov.mount();
  await flush();
  const card = findAll(t.host, (e) => e.getAttribute('data-role') === 'git-commands')[0];
  ok(card.textContent.includes('Branch moved') && card.textContent.includes('release/test'), card.textContent);
  eq(findAll(card, (e) => e.getAttribute('data-action') === 'copy-command').length, 0);
  stop();
});

test('F3: a project whose newest effort is complete shows the Ready to merge card with copyable commands', async () => {
  const t = harness([proj('alpha', { effort: null, current: [], progress: {} })]);
  t.efforts.push({ ...proj('x').effort!, id: 3, title: 'Done thing', status: 'complete', integration_branch: 'agentflow/effort-3' });
  const stop = t.ov.mount();
  await flush();
  const card = findAll(t.host, (e) => e.getAttribute('data-role') === 'git-commands')[0];
  ok(card.textContent.includes('Done thing') && card.textContent.includes('agentflow/effort-3') && card.textContent.includes('Nothing was merged into main'), card.textContent);
  ok(card.textContent.includes('2 files changed'), 'optional file count');
  findAll(card, (e) => e.getAttribute('data-action') === 'copy-command')[0].click();
  eq(t.calls.filter((c) => c.startsWith('copy:')), ['copy:git merge --no-ff agentflow/effort-3']);
  stop();
});

test('F4: the health banner is hidden when ok and shows the server message when degraded, then clears on recovery', async () => {
  let hl: Health = { status: 'degraded', opencode: { status: 'unavailable', error: 'opencode not found in PATH' } };
  const host = new FakeEl('DIV');
  const b = new HealthBanner(asEl(host), { health: async () => hl });
  const stop = b.mount();
  await flush();
  ok(host.textContent.includes('opencode not found in PATH') && !host.hasAttribute('hidden'), 'banner shown: ' + host.textContent);
  hl = { status: 'ok', opencode: { status: 'ok', version: '1.0' } };
  await new Promise((r) => setTimeout(r, 80));
  eq(host.textContent, '');
  ok(host.hasAttribute('hidden'), 'hidden when ok');
  eq(healthMessage(hl), '');
  stop();
});

test('the health banner warns while a project allows same-family review', () => {
  const hl: Health = { status: 'ok', opencode: { status: 'ok' }, same_family_review: ['smoke-hello'] };
  ok(healthMessage(hl).includes('same-family review is allowed for smoke-hello'), healthMessage(hl));
  eq(healthMessage({ status: 'ok', opencode: { status: 'ok' }, same_family_review: [] }), '');
  ok(healthMessage({ ...hl, status: 'degraded' }).includes('degraded') && healthMessage({ ...hl, status: 'degraded' }).includes('same-family'), 'both messages');
});


test('a row offers Unregister only when its run is stopped with no active effort', async () => {
  const t = harness([proj('busy'), proj('idle', { effort: null, current: [] })]);
  const stop = t.ov.mount();
  await flush();
  const trash = findAll(t.host, (e) => e.getAttribute('data-action') === 'unregister-project') as unknown as Array<{ disabled: boolean; getAttribute(k: string): string | null; click(): void }>;
  eq(trash.length, 2);
  eq(trash[0].disabled, true);
  ok((trash[0].getAttribute('aria-label') ?? '').includes('Finish or abandon the active effort first'), 'reason on the disabled one');
  eq(trash[1].disabled, false);
  t.setRows([proj('busy')]);
  trash[1].click();
  await flush();
  await flush();
  eq(t.calls.filter((c) => c.startsWith('unregister:')), ['unregister:idle']);
  ok(!t.host.textContent.includes('idle'), 'row gone after a refresh');
  stop();
});

test('Drop all projects asks first, then the list is refetched; the button is absent with no projects', async () => {
  const t = harness([proj('alpha'), proj('beta')]);
  const stop = t.ov.mount();
  await flush();
  const btn = findAll(t.host, (e) => e.getAttribute('data-op') === 'drop-all') as unknown as Array<{ click(): void }>;
  eq(btn.length, 1);
  const before = t.listCalls();
  t.setRows([]);
  btn[0].click();
  await flush();
  eq(t.calls.filter((c) => c === 'dropAll'), ['dropAll']);
  ok(t.listCalls() > before, 'refetched after the drop');
  eq(findAll(t.host, (e) => e.getAttribute('data-op') === 'drop-all').length, 0);
  stop();
});

test('dropAll: nothing is sent unless the person confirms; the warning says what goes and what stays', async () => {
  const log: string[] = [];
  let answer = false;
  const deps: DropAllDeps = {
    dropAll: async () => { log.push('drop'); return { dropped: ['a', 'b'], archive: '/d/archive/x.db', branches: [], commands: [] }; },
    confirm: async (m) => { log.push('confirm:' + m); return answer; },
    notify: (m) => { log.push('notify:' + m); },
  };
  eq(await dropAll(deps), false);
  ok(!log.includes('drop'), 'declined: no call');
  ok(log[0].includes('every project') && log[0].includes('backends') && log[0].includes('repositories'), 'warning text: ' + log[0]);
  answer = true;
  eq(await dropAll(deps), true);
  ok(log.includes('drop') && log.some((l) => l.startsWith('notify:Dropped 2 project')), 'dropped and told: ' + log.join('|'));
});

test('while everything is being dropped the screen lets go first: rows gone, no fetch, stream ignored; then the list is read again', async () => {
  const t = harness([proj('alpha'), proj('beta')]);
  let release: () => void = () => {};
  const gate = new Promise<void>((r) => { release = r; });
  const inner = t.ov['deps'].dropAll as (b: () => void) => Promise<boolean>;
  t.ov['deps'].dropAll = async (before) => { const ok = await inner(before); await gate; return ok; };
  const stop = t.ov.mount();
  await flush();
  const btn = findAll(t.host, (e) => e.getAttribute('data-op') === 'drop-all') as unknown as Array<{ click(): void }>;
  btn[0].click();
  await flush();
  ok(t.calls.includes('text:Dropping every project…'), 'shows the dropping state: ' + t.calls.join('|'));
  const during = t.listCalls();
  dispatch(JSON.stringify({ type: 'project.delete', project: 'alpha' }));
  dispatch(JSON.stringify({ type: 'state.changed' }));
  await flush();
  eq(t.listCalls(), during);
  t.setRows([]);
  release();
  await flush();
  await flush();
  ok(t.listCalls() > during, 'read again afterwards');
  ok(t.host.textContent.includes('No projects yet'), 'empty state: ' + t.host.textContent);
  stop();
});

test('a declined or failed drop re-reads the list and keeps the projects', async () => {
  const t = harness([proj('alpha')]);
  t.ov['deps'].dropAll = async () => false;
  const stop = t.ov.mount();
  await flush();
  const before = t.listCalls();
  (findAll(t.host, (e) => e.getAttribute('data-op') === 'drop-all') as unknown as Array<{ click(): void }>)[0].click();
  await flush();
  await flush();
  ok(t.listCalls() > before, 'refetched');
  ok(t.host.textContent.includes('alpha'), 'still listed');
  stop();
});

test('AC6: a running stage renders role, backend, model, elapsed time and indicator; a finished stage does not', async () => {
  const running = proj('alpha', { current: [{ task: 't1', attempt: 1, stage: 1, role: 'worker', backend: 'bk', model: 'm1', state: 'running', started: Date.now() - 5000 } as any] });
  const t = harness([running]);
  const stop = t.ov.mount();
  await flush();
  const stage = findAll(t.host, (e) => e.getAttribute('data-role') === 'stage-status')[0];
  ok(stage.textContent.includes('worker'), 'role');
  ok(stage.textContent.includes('bk'), 'backend');
  ok(stage.textContent.includes('m1'), 'model');
  ok(findAll(stage, (e) => e.getAttribute('data-role') === 'working-indicator').length === 1, 'indicator');
  ok(findAll(stage, (e) => e.getAttribute('data-role') === 'elapsed').length === 1, 'elapsed');
  stop();
});

test('AC6: an unchanged stage past stall_minutes renders the stalled style', async () => {
  const old = Date.now() - 20 * 60 * 1000;
  const p = proj('alpha', { current: [{ task: 't1', attempt: 1, stage: 1, role: 'worker', backend: 'bk', model: 'm1', state: 'running', started: old } as any], stall_minutes: 10 } as any);
  const t = harness([p]);
  const stop = t.ov.mount();
  await flush();
  const stage = findAll(t.host, (e) => e.getAttribute('data-role') === 'stage-status')[0];
  ok(stage.className.includes('stalled'), 'stalled style: ' + stage.className);
  stop();
});

// UNIFIED-180: an effort whose task is halted still has status "running"; the row now says that
// something needs the owner, and what.
test('a project whose effort needs the owner says so next to its status, with the reason on hover', async () => {
  const base = proj('alpha').effort!;
  const stuck = proj('alpha', { effort: { ...base, needs_attention: true, attention: [{ project: 'alpha', effort: 1, task: 'T001', kind: 'task_halted', message: 'T001 "Add tooltip" is stuck', since: 0 }] } as never });
  const t = harness([stuck, proj('beta')]);
  const stop = t.ov.mount();
  await flush();
  const badges = findAll(t.host, (e) => e.getAttribute('data-role') === 'needs-attention');
  eq(badges.length, 1, 'only the project with a halted task has the badge');
  ok(badges[0].textContent.includes('needs attention'), badges[0].textContent);
  ok((badges[0].getAttribute('title') ?? '').includes('T001 "Add tooltip" is stuck'), 'reason: ' + badges[0].getAttribute('title'));
  ok(t.host.textContent.includes('Effort alpha · running'), 'the status text is still there');
  stop();
});

test('an effort with nothing wrong has no needs-attention badge', async () => {
  const base = proj('alpha').effort!;
  const t = harness([proj('alpha', { effort: { ...base, needs_attention: false } as never })]);
  const stop = t.ov.mount();
  await flush();
  eq(findAll(t.host, (e) => e.getAttribute('data-role') === 'needs-attention').length, 0);
  stop();
});

void run('agentflow-overview');
