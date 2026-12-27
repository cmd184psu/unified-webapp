// projectspage.ts — the Projects page: what needs the owner, and every set of requirements on its way from
// documents to merged code. Cards that build or wait to build are dragged to say who gets free seats first.

import { showToast } from '@shared';
import { DRAG_EVENTS, h, replace, type Child } from './dom.js';
import { icon } from './icons.js';
import { ago, bar, counted, durationText, pageHead, statusCard, symbolButton } from './bits.js';
import { lentState } from './lentbuild.js';
import { Page } from './page.js';
import { go, routeTo } from './route.js';
import { workApi, type MemoryLimitNotice, type Need, type Phase, type WorkBoard, type WorkCard, type WorkElsewhere } from './workapi.js';

type Column = 'needs' | 'planning' | 'building' | 'done' | 'idle';

const COLUMNS: Array<[Column, string]> = [['needs', 'Needs you'], ['planning', 'Being planned'], ['building', 'Building'], ['done', 'Finished']];
const BEFORE_BUILD: Phase[] = ['documents', 'reading', 'questions', 'planning', 'review'];

/** columnOf is the column a card stands in. */
export function columnOf(card: WorkCard): Column {
  if (!card.effort) return 'idle';
  if (card.needs.length > 0 || card.phase === 'documents' || card.phase === 'stopped') return 'needs';
  if (card.phase === 'done') return 'done';
  return isBeforeBuild(card) ? 'planning' : 'building';
}

/** isBeforeBuild says whether a card's requirements are still read or planned, or wait to be. */
function isBeforeBuild(card: WorkCard): boolean {
  return BEFORE_BUILD.includes(card.phase) || (card.phase === 'queued' && !!card.waiting);
}

/** cardState says in a few words where the work stands. */
export function cardState(card: WorkCard): string {
  const left = card.minutes_left > 0 ? `about ${durationText(card.minutes_left)} left` : '';
  switch (card.phase) {
    case 'documents': return 'needs its requirements';
    case 'reading': return left ? `reading, ${left}` : 'reading the requirements';
    case 'questions': return card.needs[0]?.message ?? 'questions for you';
    case 'planning': return card.waiting || (left ? `writing the plan, ${left}` : 'writing the plan');
    case 'review': return card.waiting || (left ? `plan review, ${left}` : 'plan review');
    case 'queued': return card.waiting ? 'requirements are clear, planned when its turn comes' : 'ready, waits for its turn';
    case 'paused': return `${card.percent}%, paused: press it to go on`;
    case 'stopped': return 'stopped';
    case 'done': return 'finished';
    case 'building': return buildingState(card, left);
  }
}

function buildingState(card: WorkCard, left: string): string {
  if (card.node) return lentState(card);
  if (card.step) return `every file is finished, being checked${left ? `, ${left}` : ''}`;
  if (card.waiting) return `${card.percent}%, waits: the computer is busy`;
  if (card.busy === 0) return `${card.percent}%, waits for a free seat`;
  return left ? `${card.percent}%, ${left}` : `${card.percent}%`;
}

/** What a need's button says and where it goes. */
const NEED_BUTTON = {
  questions: { icon: 'next', word: 'Answer', page: 'requirements' },
  build: { icon: 'view', word: 'Look', page: 'build' },
  release: { icon: 'view', word: 'Look', page: 'build' },
  seat: { icon: 'terminal', word: 'Seats', page: 'seats' },
  backend: { icon: 'server', word: 'Backends', page: 'backends' },
  node: { icon: 'server', word: 'Nodes', page: 'nodes' },
  service: { icon: 'gear', word: 'Settings', page: 'settings' },
} as const;

export class ProjectsPage extends Page {
  private board: WorkBoard = { needs: [], cards: [] };
  private dragged = 0;
  protected readonly hears = ['click', 'input', ...DRAG_EVENTS];

  protected async load(): Promise<unknown> {
    this.board = await workApi.work();
    return this.board;
  }

  handleEvent(ev: Event): void {
    if (ev.type.startsWith('drag') || ev.type === 'drop') this.drag(ev as DragEvent);
    else super.handleEvent(ev);
  }

  protected draw(host: HTMLElement): void {
    const { needs, cards, elsewhere = [] } = this.board;
    const add = symbolButton('add', 'Add a project', 'add');
    if (cards.length === 0 && elsewhere.length === 0) {
      replace(host, pageHead('Projects'), noProjects());
      return;
    }
    replace(host, pageHead('Projects', add), needs.length > 0 ? needsCard(needs, cards) : quietCard(cards, elsewhere), workColumns(cards), ...elsewhere.map(workOnNode), idleProjects(cards));
  }

  protected press(action: string, el: HTMLElement): void {
    const project = el.getAttribute('data-project') ?? '';
    const effort = Number(el.getAttribute('data-effort'));
    if (action === 'add') go('requirements');
    else if (action === 'requirements') go('requirements', project, effort);
    else if (action === 'build') go('build', project, effort);
    else if (action === 'seats' || action === 'backends' || action === 'settings') go(action);
  }

  private drag(ev: DragEvent): void {
    const effort = draggedCard(ev.target as HTMLElement);
    if (ev.type === 'dragstart' && effort) {
      this.dragged = effort;
      ev.dataTransfer?.setData('text/plain', String(effort));
      return;
    }
    if (!this.dragged || !effort) return;
    ev.preventDefault();
    if (ev.type !== 'drop') return;
    void this.move(this.dragged, effort);
    this.dragged = 0;
  }

  /** move puts one card in another's place and saves the order. */
  async move(from: number, to: number): Promise<void> {
    const order = movedOrder(this.board.cards.filter(waitsForSeats).map(effortOf), from, to);
    this.board = await workApi.setOrder(order);
    this.redraw();
    showToast('Free seats now go out in this order.');
  }
}

function waitsForSeats(card: WorkCard): boolean {
  return !!card.effort && card.phase !== 'done';
}

function effortOf(card: WorkCard): number {
  return card.effort ?? 0;
}

/** movedOrder is the list with one item put where another one is. */
export function movedOrder<T>(list: T[], from: T, to: T): T[] {
  const at = list.indexOf(to);
  const rest = [...list];
  rest.splice(list.indexOf(from), 1);
  rest.splice(at, 0, from);
  return rest;
}

/** draggedCard is the effort of the card around an element, 0 when there is none to drag. */
function draggedCard(el: HTMLElement | null): number {
  return Number(el?.closest?.('[draggable="true"]')?.getAttribute('data-effort') ?? 0);
}

function noProjects(): HTMLElement {
  return statusCard('fine', 'No projects yet.', ['Add your requirements and say where the code goes.'],
    symbolButton('add', 'Add a project', 'add', { word: 'Add a project', primary: true }));
}

function needsCard(needs: Need[], cards: WorkCard[]): HTMLElement {
  const list = h('ul', { class: 'need-list' });
  for (const need of needs) list.appendChild(needRow(need, needOwner(need, cards)));
  return statusCard('needs', needs.length === 1 ? 'One thing needs you.' : `${needs.length} things need you.`, [], list);
}

/** needOwner names what a need belongs to: the project, and which of its requirements when it has several open. */
export function needOwner(need: Need, cards: WorkCard[]): string {
  let title = '';
  let open = 0;
  for (const card of cards) {
    if (card.project !== need.project || !card.effort || card.phase === 'done') continue;
    open++;
    if (card.effort === need.effort) title = card.title;
  }
  return open > 1 && title !== '' ? `${need.project}, ${title}` : need.project ?? '';
}

function needRow(need: Need, owner: string): HTMLElement {
  const button = NEED_BUTTON[need.kind];
  const whose = owner ? h('b', { text: `${owner} ` }) : null;
  return h('li', {}, h('span', {}, whose, need.message),
    symbolButton(button.icon, button.word, button.page, { word: button.word, primary: true, data: { project: need.project ?? '', effort: need.effort ?? 0 } }));
}

function quietCard(cards: WorkCard[], elsewhere: WorkElsewhere[]): HTMLElement {
  let building = 0;
  let planning = 0;
  for (const card of cards) {
    if (card.phase === 'building') building++;
    if (columnOf(card) === 'planning') planning++;
  }
  const here = building + planning === 0 ? 'Nothing is being built' : `${building} building, ${planning} being planned`;
  const text = elsewhere.length > 0 ? `${here} here. ${elsewhere.map(countOnNode).join(' ')}` : `${here}.`;
  return statusCard('fine', 'Nothing needs you.', [text]);
}

function countOnNode(there: WorkElsewhere): string {
  return `${there.cards.length} under way on ${there.node}.`;
}

/** workOnNode shows what another node works on. Its tiles open that node's own pages. */
function workOnNode(there: WorkElsewhere): HTMLElement {
  const list = h('div', { class: 'ui-columns' });
  for (const card of there.cards) list.appendChild(tileOnNode(there, card));
  return h('div', { class: 'work-elsewhere' }, h('h3', { class: 'ui-column-title', text: `On ${there.node} (${there.cards.length})` }), list);
}

function tileOnNode(there: WorkElsewhere, card: WorkCard): HTMLElement {
  const busy = card.phase === 'building' ? ' ui-tile-busy' : '';
  return h('a', { class: `ui-tile ui-tile-open${busy}`, attrs: { href: there.url + routeTo('build', card.project, card.effort), title: `Open it on ${there.node}` } }, ...tileText(card, [cardState(card)]));
}

function workColumns(cards: WorkCard[]): HTMLElement {
  const board = h('div', { class: 'ui-columns' });
  for (const [column, title] of COLUMNS) {
    const el = h('div', {});
    let count = 0;
    for (const card of cards) {
      if (columnOf(card) !== column) continue;
      count++;
      el.appendChild(workTile(card));
    }
    board.appendChild(h('div', { attrs: { 'data-column': column } },
      h('h3', { class: 'ui-column-title', text: `${title} (${count})` }), count > 0 ? el : h('p', { class: 'ui-tile-note', text: 'Nothing' })));
  }
  return board;
}

/** quietProjects are the projects without open work: those that never had any, and those whose work is finished. */
export function quietProjects(cards: WorkCard[]): string[] {
  const busy = new Set<string>();
  const all = new Set<string>();
  for (const card of cards) {
    all.add(card.project);
    if (card.effort && card.phase !== 'done') busy.add(card.project);
  }
  const quiet: string[] = [];
  for (const project of all) if (!busy.has(project)) quiet.push(project);
  return quiet.sort();
}

/** idleProjects offers to add requirements to a project with nothing going on. */
function idleProjects(cards: WorkCard[]): HTMLElement | null {
  const row = h('div', { class: 'button-row' });
  for (const project of quietProjects(cards)) {
    row.appendChild(symbolButton('add', `Add requirements to ${project}`, 'requirements', { word: project, data: { project } }));
  }
  if (row.childNodes.length === 0) return null;
  return h('div', { class: 'idle-projects' }, h('h3', { class: 'ui-column-title', text: 'Nothing going on' }), row);
}

function workTile(card: WorkCard): HTMLElement {
  const column = columnOf(card);
  const page = isBeforeBuild(card) || (card.phase === 'stopped' && card.percent === 0) ? 'requirements' : 'build';
  const edge = column === 'needs' ? ' ui-tile-bad' : card.phase === 'building' ? ' ui-tile-busy' : '';
  const note: Child[] = column === 'needs' && card.needs.length > 0 ? [needsText(card.needs)] : [cardState(card)];
  if (card.last_progress) note.push(' · ', ago(card.last_progress));
  const tile = h('button', { class: `ui-tile ui-tile-open${edge}`, attrs: { type: 'button', 'data-do': page, 'data-project': card.project, 'data-effort': card.effort ?? 0 } },
    ...tileText(card, note));
  const cardEl = column !== 'building' ? tile : h('div', { class: 'drag-row', attrs: { draggable: 'true', 'data-effort': card.effort ?? 0 } },
    h('span', { class: 'drag-grip', attrs: { title: 'Drag to change who gets free seats first' } }, icon('grip')), tile);
  const notice = card.memory_notice;
  if (!notice) return cardEl;
  return h('div', { class: 'work-card' }, cardEl, memoryNotice(card, notice));
}

/** memoryNotice is the report on a project's card of a command AF stopped because it used too much memory. */
function memoryNotice(card: WorkCard, notice: MemoryLimitNotice): HTMLElement {
  const details = symbolButton('view', `Open the build of ${card.project}`, 'build', { word: 'Details', data: { project: card.project, effort: card.effort ?? 0 } });
  return h('div', { class: 'warn-box memory-notice', attrs: { 'data-role': 'memory-notice' } },
    h('p', { class: 'memory-notice-head' }, icon('warn'), ' ',
      h('span', { text: `Stopped a command that reached ${noticeGb(notice.amount)} (limit ${noticeGb(notice.limit)})` }), ' ',
      h('time', { text: noticeTime(notice.time), attrs: { datetime: new Date(notice.time).toISOString() } })),
    h('p', { class: 'ui-tile-note', text: `${notice.build} · task ${notice.task} · ${notice.role}` }),
    h('code', { text: notice.command }),
    h('p', { class: 'memory-notice-next' }, `The ${notice.role} was told and is carrying on. `, details));
}

/** noticeGb is a memory amount in bytes as a GB figure, without a needless decimal. */
function noticeGb(bytes: number): string {
  return `${(bytes / 2 ** 30).toFixed(1).replace(/\.0$/, '')} GB`;
}

/** noticeTime is the time of day of a notice as HH:MM. */
function noticeTime(time: number): string {
  const d = new Date(time);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/** tileText is what a tile says of a card: whose work it is, how it stands and how far it is. */
function tileText(card: WorkCard, note: Child[]): Child[] {
  return [h('b', { text: card.project }), h('small', { class: 'ui-tile-note', text: card.title }), h('small', { class: 'ui-tile-note' }, ...note),
    card.phase === 'building' ? progress(card.percent) : null];
}

function needsText(needs: Need[]): string {
  return needs.length === 1 ? needs[0].message : `${counted(needs.length, 'thing')} for you`;
}

function progress(percent: number): HTMLElement {
  return bar([{ tone: 'good', count: percent, label: 'Done' }, { tone: 'idle', count: 100 - percent, label: 'Left' }], true);
}
