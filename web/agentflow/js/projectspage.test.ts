import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll, flush } from './testkit';
import { ProjectsPage, cardState, columnOf, movedOrder, needOwner, quietProjects } from './projectspage';
import { agoText, durationText } from './bits';
import { parseRoute, routeTo } from './route';
import type { MemoryLimitNotice, Need, WorkBoard, WorkCard } from './workapi';

function card(over: Partial<WorkCard>): WorkCard {
  return { project: 'p', effort: 1, title: 't', phase: 'building', percent: 0, minutes_left: 0, busy: 1, needs: [], ...over };
}

test('a card stands in the column that says what happens to it', () => {
  eq(columnOf(card({ phase: 'building' })), 'building');
  eq(columnOf(card({ phase: 'queued' })), 'building');
  eq(columnOf(card({ phase: 'queued', waiting: 'The plan is made when “x” is finished.' })), 'planning', 'before its plan is made');
  eq(columnOf(card({ phase: 'review' })), 'planning');
  eq(columnOf(card({ phase: 'done' })), 'done');
  eq(columnOf(card({ phase: 'documents' })), 'needs', 'without requirements');
  eq(columnOf(card({ phase: 'documents', effort: undefined })), 'idle', 'a project with nothing going on needs nobody');
  eq(columnOf(card({ phase: 'building', needs: [{ kind: 'build', message: 'held' }] })), 'needs', 'with a held task');
});

test('a project without open work can take new requirements', () => {
  const cards = [card({ project: 'laps', phase: 'done' }), card({ project: 'shelf' }), card({ project: 'shelf', phase: 'done' }), card({ project: 'new', phase: 'documents', effort: undefined })];
  eq(quietProjects(cards), ['laps', 'new']);
});

test('a need names the requirements when its project has several open', () => {
  const need: Need = { kind: 'questions', project: 'laps', effort: 2, message: '7 questions' };
  const old = card({ project: 'laps', effort: 1, title: 'Laps', phase: 'done' });
  const one = card({ project: 'laps', effort: 2, title: 'One runner only', phase: 'questions' });
  eq(needOwner(need, [old, one]), 'laps');
  eq(needOwner(need, [old, one, card({ project: 'laps', effort: 3, title: 'Best lap', phase: 'questions' })]), 'laps, One runner only');
  eq(needOwner({ kind: 'seat', message: 'signed out' }, [one]), '');
});

test('a card says how far it is and what it waits for', () => {
  eq(cardState(card({ percent: 31, minutes_left: 35 })), '31%, about 35 minutes left');
  eq(cardState(card({ percent: 31, busy: 0 })), '31%, waits for a free seat');
  eq(cardState(card({ phase: 'review', waiting: 'Claude is used up' })), 'Claude is used up');
  eq(cardState(card({ percent: 99, busy: 0, step: 'All checks run on the finished program.' })), 'every file is finished, being checked');
  eq(cardState(card({ percent: 40, busy: 0, waiting: 'The computer is busy with other work.' })), '40%, waits: the computer is busy');
  eq(cardState(card({ phase: 'queued' })), 'ready, waits for its turn');
  eq(cardState(card({ phase: 'queued', waiting: 'x' })), 'requirements are clear, planned when its turn comes');
});

test('dragging puts a project where it is dropped', () => {
  eq(movedOrder([1, 2, 3], 3, 1), [3, 1, 2], 'up');
  eq(movedOrder([1, 2, 3], 1, 3), [2, 3, 1], 'down');
});

test('times are told in plain words', () => {
  eq(agoText(1000, 5000), '4s ago');
  eq(agoText(0, 125_000), '2 min ago');
  eq(durationText(1), '1 minute');
  eq(durationText(100), '1 hour 40 minutes');
});

test('the address names the page, the project and the effort', () => {
  eq(parseRoute(routeTo('build', 'tool shelf', 150)), { page: 'build', project: 'tool shelf', effort: 150 });
  eq(parseRoute('#nonsense/x'), { page: 'projects', project: '', effort: 0 });
  eq(parseRoute(''), { page: 'projects', project: '', effort: 0 });
});

installFakeDom();

let board: WorkBoard = { needs: [], cards: [] };
(globalThis as unknown as { fetch: unknown }).fetch = (path: string) => {
  if (path === '/api/work') return Promise.resolve({ ok: true, status: 200, statusText: 'OK', json: () => Promise.resolve(board) });
  return Promise.reject(new Error(`unexpected fetch: ${path}`));
};

async function showBoard(work: WorkBoard): Promise<{ page: ProjectsPage; host: FakeEl }> {
  board = work;
  const host = new FakeEl('DIV');
  const page = new ProjectsPage();
  page.mount(asEl(host));
  for (let n = 0; n < 8; n++) await flush();
  return { page, host };
}

const memoryNotice: MemoryLimitNotice = {
  time: new Date(2026, 0, 1, 21, 31).getTime(),
  amount: 6 * 2 ** 30,
  limit: 6 * 2 ** 30,
  project: 'unified-webapp',
  build: 'Burn down: days, names and layout',
  task: 'T5',
  role: 'worker',
  command: 'node --test web/issuetracker/.runner.cjs',
};

function noticeIn(host: FakeEl): FakeEl | null {
  const matches = findAll(host, (e) => e.textContent.includes('Stopped a command that reached') && e.textContent.includes(memoryNotice.command) && e.textContent.includes('Details'));
  if (matches.length === 0) return null;
  return matches[matches.length - 1];
}

function isDetailsControl(e: FakeEl): boolean {
  return (e.tagName === 'SUMMARY' || e.tagName === 'BUTTON') && e.textContent.trim() === 'Details';
}

function isNoticeControl(e: FakeEl): boolean {
  return e.tagName === 'BUTTON' || e.tagName === 'A' || e.tagName === 'SUMMARY' || e.tagName === 'INPUT' || e.tagName === 'SELECT' || e.tagName === 'TEXTAREA';
}

test('testMemoryNoticeDetails', async () => {
  const { page, host } = await showBoard({ needs: [], cards: [card({ project: 'unified-webapp', title: memoryNotice.build, phase: 'building', percent: 50, memory_notice: memoryNotice })] });
  try {
    const el = noticeIn(host);
    if (el === null) throw new Error('the project card shows the memory notice');
    const details = findAll(el, isDetailsControl);
    eq(details.length, 1, 'one Details control');
    const controls = findAll(el, isNoticeControl);
    eq(controls.length, 1, 'the notice asks nothing of the owner except Details');
  } finally {
    page.dispose();
  }
});

test('testMemoryNoticeMockup', async () => {
  const { page, host } = await showBoard({ needs: [], cards: [card({ project: 'unified-webapp', title: memoryNotice.build, phase: 'building', percent: 50, memory_notice: memoryNotice })] });
  try {
    const el = noticeIn(host);
    if (el === null) throw new Error('the project card shows the memory notice');
    const text = el.textContent;
    ok(text.includes('Stopped a command that reached 6 GB (limit 6 GB)'), 'the warning with the amount and the limit');
    ok(text.includes('21:31'), 'the time of the stop');
    ok(text.includes('Burn down: days, names and layout · task T5 · worker'), 'the build, the task and the role');
    ok(text.includes('node --test web/issuetracker/.runner.cjs'), 'the command');
    ok(text.includes('The worker was told and is carrying on.'), 'what happens next');
    ok(text.includes('Details'), 'the Details control');
  } finally {
    page.dispose();
  }
});

void run('projectspage');
