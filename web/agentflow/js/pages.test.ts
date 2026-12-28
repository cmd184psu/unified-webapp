// The new pages drawn from made-up server answers: what they say and what a press sends.
import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, button, flush, modalStub } from './testkit';
import { BuildPage, headline, sharesOf } from './buildpage';
import { partState, partsOf } from './buildviews';
import { changesBody, nextOpen, settledCount } from './questioncard';
import { RequirementsPage, folderOfProjects, phaseCard, projectName, titleOf } from './requirementspage';
import type { ProjectView } from './api';
import { ProjectsPage } from './projectspage';
import { BackendsPage } from './backendspage';
import { SettingsPage } from './settingspage';
import { SeatsPage } from './homespage';
import { giveUpAndRemove, openWork, unfinishedText } from './removing';
import { marked } from './bits';
import { h } from './dom';
import type { BuildFile, BuildView, Need, Question, WorkBoard, WorkCard } from './workapi';

installFakeDom();
(globalThis as unknown as { localStorage: unknown }).localStorage = { getItem: () => null, setItem: () => {} };
(FakeEl.prototype as unknown as { querySelector: () => null }).querySelector = () => null;
const place = { hash: '' };
(globalThis as unknown as { window: unknown }).window = { location: place };

interface Sent { method: string; path: string; body: unknown }
const sent: Sent[] = [];
let answers: Record<string, unknown> = {};

function fakeFetch(path: string, init: { method?: string; body?: string }): Promise<unknown> {
  sent.push({ method: init.method ?? 'GET', path, body: init.body ? JSON.parse(init.body) : undefined });
  const found = path in answers;
  return Promise.resolve({ ok: found, status: found ? 200 : 404, statusText: 'not in the test', json: () => Promise.resolve(found ? answers[path] : {}) });
}
(globalThis as unknown as { fetch: unknown }).fetch = fakeFetch;

async function shown(page: { mount(host: HTMLElement): void; dispose(): void }): Promise<FakeEl> {
  const host = new FakeEl('DIV');
  page.mount(asEl(host));
  for (let n = 0; n < 8; n++) await flush();
  page.dispose();
  return host;
}

/** press delivers a click the way a page hears it: on its host, with the pressed element as target. */
async function press(page: { handleEvent(ev: Event): void }, el: FakeEl): Promise<void> {
  page.handleEvent({ type: 'click', target: el } as unknown as Event);
  for (let n = 0; n < 8; n++) await flush();
}

function file(over: Partial<BuildFile>): BuildFile {
  return { task: 'T001', name: 'store.go', title: 'Store', state: 'waiting', ...over };
}

function view(over: Partial<BuildView>): BuildView {
  return { project: 'shelf', effort: 7, title: 'Tool Shelf', phase: 'building', percent: 40, files: [], needs: [], minutes_left: 12, ...over };
}

function question(over: Partial<Question>): Question {
  return { id: 1, source: 'planner', kind: 'conflict', problem: '3.1 and 6.1 disagree.', state: 'open',
    lines: [{ requirement: '3.1', text: 'Seven days.' }, { requirement: '6.1', text: 'Fourteen days.' }], changes: [{ requirement: '6.1', text: 'From the day after it is due.' }], ...over };
}

function byTag(el: FakeEl, tag: string): string[] {
  const out: string[] = [];
  for (const child of el.childNodes) if (child instanceof FakeEl && child.tagName === tag) out.push(child.textContent);
  return out;
}

test('a name in backticks is shown as code, and an odd backtick stays a backtick', () => {
  const line = h('p', {}, ...marked('`tools.csv` sits next to `main.go`.')) as unknown as FakeEl;
  eq(line.textContent, 'tools.csv sits next to main.go.');
  eq(byTag(line, 'CODE'), ['tools.csv', 'main.go']);
  eq((h('p', {}, ...marked('one ` alone')) as unknown as FakeEl).textContent, 'one ` alone');
});

test('the build says how far it is and whether anything needs the owner', () => {
  eq(headline(view({})).head, '40% done. Nothing needs you.');
  eq(headline(view({ needs: [{ kind: 'build', message: 'T003 is held.' }] })).head, '40% done. One thing needs you.');
  eq(headline(view({ files: [file({ state: 'account' })] })).kind, 'waits', 'an account that is used up is no call for the owner');
  eq(headline(view({ phase: 'done' })).head, 'Finished. The program is built and merged.');
  eq(headline(view({ percent: 99, step: 'All checks run on the finished program.' })).head, 'Every file is finished. Nothing needs you.');
  eq(headline(view({ waiting: 'The computer is busy with other work.' })).kind, 'waits');
  eq(sharesOf(view({ files: [file({ state: 'done' }), file({ state: 'done' }), file({})] })).map((s) => s.count), [2, 0, 0, 0, 0, 1]);
});

test('the build screen does not talk of building while there is no plan', () => {
  const planning = headline(view({ phase: 'planning', percent: 0, minutes_left: 8 }));
  eq(planning.head, 'Writing the plan.');
  ok(!planning.text.includes('You can go to bed.'), 'a plan review can still turn up a question');
  eq(headline(view({ phase: 'review', percent: 0 })).head, 'The plan is being reviewed.');
  eq(headline(view({ phase: 'reading', percent: 0 })).head, 'Reading your requirements.');
  eq(headline(view({ phase: 'documents', percent: 0 })).kind, 'needs', 'AF waits for the requirements');
  eq(headline(view({ phase: 'questions', percent: 0, needs: [{ kind: 'questions', message: '2 questions.' }] })).kind, 'needs');
  eq(headline(view({ phase: 'planning', percent: 0, waiting: 'Claude is used up until 05:00.' })).kind, 'waits');
});

function seatOf(el: FakeEl): string | null {
  return el.getAttribute('data-seat');
}

test('the line about the plan opens the one who works on it, and nobody else', async () => {
  const seat = { stage: 31, role: 'planner', backend: 'fb-1a', seat: true };
  const build = '/api/projects/shelf/efforts/7/build';
  answers = { [build]: view({ phase: 'planning', percent: 0, files: [], worker: seat }) };
  const page = await shown(new BuildPage('shelf', 7));
  eq(byAttr(page, 'data-do', 'watch').map(seatOf), ['fb-1a']);
  ok(page.textContent.includes('Watch fb-1a'), page.textContent);
  const card = phaseCard(view({ phase: 'review', worker: { stage: 32, role: 'plan_reviewer', backend: 'claude' } }), []) as unknown as FakeEl;
  eq(byAttr(card, 'data-do', 'output')[0].getAttribute('data-stage'), '32', 'one without a terminal shows its output');
  eq(byAttr(phaseCard(view({ phase: 'planning' }), []) as unknown as FakeEl, 'data-do', 'watch').length, 0, 'nobody works on it');
});

test('a part shows what holds it up first', () => {
  const files = [file({ part: 'Store', state: 'done' }), file({ part: 'Store', state: 'writing' }), file({ part: 'Pages', state: 'held' })];
  eq([...partsOf(files).keys()], ['Store', 'Pages']);
  eq(partState(files.slice(0, 2)), 'writing');
  eq(partState(files), 'held');
  eq(partState(files.slice(0, 1)), 'done');
});

test('the heading says which requirements a page is about, unless that is the name of the project', async () => {
  answers = { '/api/projects/laps/efforts/8/build': view({ project: 'laps', effort: 8, title: 'One runner only' }), '/api/projects/tool-shelf/efforts/7/build': view({}) };
  const several = await shown(new BuildPage('laps', 8));
  eq(byTag(several.childNodes[0] as FakeEl, 'H1'), ['laps One runner only']);
  const same = await shown(new BuildPage('tool-shelf', 7));
  eq(byTag(same.childNodes[0] as FakeEl, 'H1'), ['tool-shelf']);
});

test('the build screen shows each file and opens its worker', async () => {
  answers = { '/api/projects/shelf/efforts/7/build': view({ files: [file({ state: 'writing', stage: 12, backend: 'fb-2b', seat: true, last_output: Date.now() }), file({ name: 'main.go', state: 'done' })] }) };
  const page = new BuildPage('shelf', 7);
  const host = await shown(page);
  ok(host.textContent.includes('40% done. Nothing needs you.'), host.textContent);
  ok(host.textContent.includes('Being written (1)') && host.textContent.includes('Done (1)'), host.textContent);
  eq(byAttr(host, 'data-do', 'watch')[0].getAttribute('data-seat'), 'fb-2b');
  ok(button(host, 'Pause') !== null, 'a running build can be paused');
});

test('finished work that a check holds back can be checked again', async () => {
  const build = '/api/projects/shelf/efforts/7/build';
  const again = '/api/projects/shelf/efforts/7/release/check-again';
  answers = { [build]: view({ needs: [{ kind: 'release', message: 'A check fails.' }] }), [again]: {} };
  const page = new BuildPage('shelf', 7);
  const host = await shown(page);
  ok(host.textContent.includes('One thing needs you.') && host.textContent.includes('A check fails.'), host.textContent);
  sent.length = 0;
  await press(page, button(host, 'Check again'));
  eq(sent[0].path, again);
  answers = { [build]: view({}) };
  ok(!(await shown(new BuildPage('shelf', 7))).textContent.includes('Check again'), 'only when a check holds the work back');
});

test('questions are asked one at a time and an answer is sent', async () => {
  const questions = [question({}), question({ id: 2, problem: 'What is quick?', kind: 'unclear', changes: [{ requirement: '9.1', text: 'Within a second.' }] })];
  answers = {
    '/api/projects/shelf': { slug: 'shelf', repo_path: '/work/shelf' },
    '/api/projects/shelf/efforts/7/build': view({ phase: 'questions', percent: 0 }),
    '/api/projects/shelf/efforts/7/questions': questions,
    '/api/projects/shelf/efforts/7/frd': { json: { groups: [], requirements: [] } },
    '/api/projects/shelf/efforts/7/questions/1/answer': [question({ state: 'agreed' }), questions[1]],
  };
  const page = new RequirementsPage('shelf', 7);
  const host = await shown(page);
  ok(host.textContent.includes('2 things to clear up before anything is built.'), host.textContent);
  ok(host.textContent.includes('Question 1 of 2 · Two lines disagree'), host.textContent);
  ok(host.textContent.includes('Fourteen days.') && host.textContent.includes('From the day after it is due.'), 'the old and the new wording');
  ok(host.textContent.includes('3.1 Seven days.'), 'the other half of the contradiction');
  sent.length = 0;
  await press(page, button(host, 'Yes'));
  eq(sent[0], { method: 'POST', path: '/api/projects/shelf/efforts/7/questions/1/answer', body: { accept: true } });
});

test('an answered question that is still being written in is not called open', async () => {
  const questions = [question({ state: 'agreed' }), question({ id: 2, state: 'rewording', problem: 'What does `lap` hold?' })];
  answers = {
    '/api/projects/shelf': { slug: 'shelf', repo_path: '/work/shelf' },
    '/api/projects/shelf/efforts/7/build': view({ phase: 'questions', percent: 0 }),
    '/api/projects/shelf/efforts/7/questions': questions,
    '/api/projects/shelf/efforts/7/frd': { json: { groups: [], requirements: [] } },
  };
  const host = await shown(new RequirementsPage('shelf', 7));
  ok(!host.textContent.includes('to clear up'), host.textContent);
  ok(host.textContent.includes('Writing 1 answer into your requirements.'), host.textContent);
  ok(!host.textContent.includes('`'), 'names in a question are shown as code, not in backticks');
});

test('the next open question follows, going round', () => {
  const list = [question({ id: 1 }), question({ id: 2, state: 'agreed' }), question({ id: 3 })];
  eq(nextOpen(list, 1), 3);
  eq(nextOpen(list, 3), 1);
  eq(nextOpen([question({ id: 1, state: 'left' })], 1), 0);
  eq(settledCount(list), 1);
  ok(changesBody(list as Question[]).textContent!.includes('From the day after it is due.'), 'what changed');
});

test('a project is named after its folder and an effort after its document', () => {
  eq(projectName('/work/Tool Shelf_2/'), 'tool-shelf-2');
  eq(titleOf({ name: 'frd.md', text: 'x\n# Tool Shelf\n\n## 1. Purpose' }), 'Tool Shelf');
  eq(titleOf({ name: 'my frd.md', text: 'no heading' }), 'my frd');
  eq(folderOfProjects([{ repo_path: '/work/shelf/' } as ProjectView]), '/work', 'the folder chooser starts where the projects are');
  eq(folderOfProjects([]), '');
});

test('reading waits for a document and a folder', async () => {
  const host = await shown(new RequirementsPage('', 0));
  ok(host.textContent.includes('no folder chosen yet'), host.textContent);
  ok(button(host, 'Read them').hasAttribute('disabled'), 'nothing to read yet');
});

test('requirements that wait behind another build say so and let the owner go', () => {
  const card = phaseCard(view({ phase: 'queued', percent: 0, waiting: 'The plan is made when “Tool Shelf” is finished.' }), []) as unknown as FakeEl;
  ok(card.textContent.includes('Your requirements are clear. You can go.') && card.textContent.includes('when “Tool Shelf” is finished'), card.textContent);
  ok(!card.textContent.includes('Watch the build'), 'there is no build yet');
});

test('requirements for a folder that has a project go to that project', async () => {
  answers = {
    '/api/projects': [{ slug: 'shelf', repo_path: '/work/shelf' }],
    '/api/projects/shelf/efforts': { id: 9 },
    '/api/projects/shelf/efforts/9/frd/text': {},
    '/api/projects/shelf/efforts/9/frd/approve': {},
  };
  sent.length = 0;
  const page = new RequirementsPage('', 0);
  await page.readInto('/work/shelf/', [{ name: 'frd.md', text: '# More tools' }]);
  eq(sent.filter(isChange).map(pathOf), ['/api/projects/shelf/efforts', '/api/projects/shelf/efforts/9/frd/text', '/api/projects/shelf/efforts/9/frd/approve']);
  eq(place.hash, '#requirements/shelf/9');
});

function isChange(call: Sent): boolean {
  return call.method !== 'GET';
}

function pathOf(call: Sent): string {
  return call.path;
}

test('the build opens in the view of the settings until another one is picked', async () => {
  answers = {
    '/api/settings': { build_view: 'seats' },
    '/api/projects/shelf/efforts/9/build': view({ percent: 10 }),
  };
  const host = await shown(new BuildPage('shelf', 9));
  eq(byAttr(host, 'aria-selected', 'true')[0].textContent, 'Seats');
});

test('several needs of a build read as sentences', () => {
  const needs: Need[] = [{ kind: 'build', message: 'T002 is held' }, { kind: 'questions', message: '8 questions wait for you' }];
  eq(headline(view({ needs })).text[0], 'T002 is held. 8 questions wait for you.');
});

test('removing a project gives up its open work first, the waiting work before the build', async () => {
  answers = {
    '/api/projects/shelf/efforts': [{ id: 7, title: 'Tool Shelf', status: 'running' }, { id: 5, title: 'Old', status: 'complete' }, { id: 9, title: 'More tools', status: 'ready' }],
    '/api/projects/shelf/efforts/7/abandon': {},
    '/api/projects/shelf/efforts/9/abandon': {},
    '/api/projects/shelf': { deleted: 'shelf' },
  };
  const open = await openWork('shelf');
  eq(unfinishedText(open), '“More tools” and “Tool Shelf” are not finished and will be given up. ');
  eq(unfinishedText([]), '');
  sent.length = 0;
  await giveUpAndRemove('shelf', open);
  eq(sent.map(pathOf), ['/api/projects/shelf/efforts/9/abandon', '/api/projects/shelf/efforts/7/abandon', '/api/projects/shelf']);
});

test('the projects page shows what another node builds', async () => {
  const card: WorkCard = { project: 'laps', effort: 7, title: 'One runner', phase: 'building', percent: 40, minutes_left: 0, busy: 1, needs: [] };
  answers = { '/api/work': { needs: [], cards: [{ ...card, project: 'shelf', phase: 'done' }], elsewhere: [{ node: 'laptop', url: 'https://laptop.test', cards: [card] }] } };
  const host = await shown(new ProjectsPage());
  ok(host.textContent.includes('Nothing is being built here. 1 under way on laptop.'), host.textContent);
  ok(host.textContent.includes('On laptop (1)') && host.textContent.includes('One runner'), host.textContent);
  eq(byAttr(host, 'href', 'https://laptop.test#build/laps/7').length, 1, 'tiles that open the build on its own node');
});

test('a page that cannot be loaded says so', async () => {
  answers = {};
  const host = await shown(new ProjectsPage());
  ok(host.textContent.includes('This page could not be loaded: not in the test.'), host.textContent);
});

test('the projects page puts what needs the owner on top', async () => {
  const board: WorkBoard = {
    needs: [{ kind: 'questions', project: 'shelf', effort: 7, message: '3 questions about the requirements' }],
    cards: [{ project: 'shelf', effort: 7, title: 'Tool Shelf', phase: 'questions', percent: 0, minutes_left: 0, busy: 0, needs: [{ kind: 'questions', message: '3 questions about the requirements' }] }],
  };
  answers = { '/api/work': board };
  const page = new ProjectsPage();
  const host = await shown(page);
  ok(host.textContent.includes('One thing needs you.'), host.textContent);
  ok(host.textContent.includes('Needs you (1)'), host.textContent);
  await press(page, button(host, 'Answer'));
  eq(place.hash, '#requirements/shelf/7');
});

test('a page that was left hears nothing more', async () => {
  answers = { '/api/work': { needs: [], cards: [] }, '/api/roles': { roles: [], models: [] } };
  for (const page of [new ProjectsPage(), new BackendsPage(), new RequirementsPage('', 0), new SettingsPage()]) {
    const host = await shown(page);
    const left: string[] = [];
    for (const [type, fns] of host.listeners) if (fns.length > 0) left.push(type);
    eq(left, [] as string[], 'listeners on the place all pages share');
  }
});

/** dragEvent is a drag over el, as the browser tells it. */
function dragEvent(type: string, el: FakeEl): Event {
  const ev = { type, target: { closest: () => el }, defaultPrevented: false, preventDefault(): void { this.defaultPrevented = true; } };
  return ev as unknown as Event;
}

test('a quick drop counts: the page answers a drag that enters as well as one that moves', async () => {
  const wait = (effort: number): object => ({ project: 'p', effort, title: 't', phase: 'queued', percent: 0, minutes_left: 0, busy: 0, needs: [] });
  answers = { '/api/work': { needs: [], cards: [wait(1), wait(2)] } };
  const page = new ProjectsPage();
  const host = await shown(page);
  const heard = new Set(host.listeners.keys());
  ok(heard.has('dragenter'), 'the page listens for a drag that enters');
  const cards = byAttr(host, 'draggable', 'true');
  ok(cards.length === 2, 'both cards can be dragged');
  page.handleEvent(dragEvent('dragstart', cards[0]));
  const enters = dragEvent('dragenter', cards[1]);
  page.handleEvent(enters);
  ok(enters.defaultPrevented, 'the card it enters takes it');
});

test('a home shows Efficient and Fast, marks the one it uses, and a press on the other changes it', async () => {
  const home = { name: 'home-1', title: 'Home 1', account: 'a@example.com', signed_in: 'a@example.com', state: 'ready', seats: [], fast: true };
  answers = { '/api/homes': { homes: [home], terminals: [], checks: [] }, '/api/homes/home-1': { homes: [{ ...home, fast: false }], terminals: [], checks: [] } };
  const { restore } = modalStub();
  const page = new SeatsPage();
  const host = await shown(page);
  const words = byAttr(host, 'data-do', 'pace');
  eq(words.map((b) => `${b.textContent} ${b.getAttribute('aria-pressed')}`), ['Efficient false', 'Fast true']);
  sent.length = 0;
  await press(page, words[1]);
  eq(sent.length, 0);
  await press(page, words[0]);
  eq(sent[0], { method: 'PUT', path: '/api/homes/home-1', body: { fast: false } });
  restore();
});

test('a provider without terminals has a card with its jobs and its free seats', async () => {
  const job = { stage: 41, project: 'game', effort: 7, task: 'T3', name: 'src/a.go', role: 'worker', last_output: Date.now() };
  const providers = [{ name: 'opencode', models: ['deepseek'], seats: 2, jobs: [job] }, { name: 'beam', models: ['beam'], seats: 1, until: Date.now(), jobs: [], beam: true },
    { name: 'other', models: [], seats: 1, jobs: [] }];
  answers = { '/api/homes': { homes: [], terminals: [], checks: [], providers } };
  const page = new SeatsPage();
  const host = new FakeEl('DIV');
  page.mount(asEl(host));
  for (let n = 0; n < 8; n++) await flush();
  const words = (name: string): string => byAttr(host, 'data-provider-card', name)[0].textContent;
  await press(page, byAttr(host, 'data-tab', 'beam')[0]);
  ok(words('beam').includes('Used up. AF asks again at '), words('beam'));
  await press(page, byAttr(host, 'data-tab', 'others')[0]);
  page.dispose();
  const output = byAttr(host, 'data-do', 'output')[0];
  eq([output.getAttribute('data-stage'), output.getAttribute('data-task')], ['41', 'T3']);
  ok(words('opencode').includes('Writing src/a.go') && words('opencode').includes('Free'), words('opencode'));
  ok(words('other').includes('No role is given to it') && !words('other').includes('Free'), words('other'));
});

void run('agentflow-pages');
