// buildviews.ts — the three views of a build (U12): a board of files, a checklist by part, and the seats.

import { h, type Child } from './dom.js';
import { ago, symbolButton, type Tone } from './bits.js';
import type { BuildFile, BuildView, FileState } from './workapi.js';

export type ViewName = 'board' | 'checklist' | 'seats';

export const VIEWS: Array<[ViewName, string]> = [['board', 'Board'], ['checklist', 'Checklist'], ['seats', 'Seats']];

export const STATE_WORD: Record<FileState, string> = {
  done: 'Done', writing: 'Being written', checking: 'Being checked', waiting: 'Waiting', held: 'Held for you', account: 'Waiting for an account',
};

export const STATE_TONE: Record<FileState, Tone> = {
  done: 'good', writing: 'busy', checking: 'warn', waiting: 'idle', held: 'bad', account: 'warn',
};

const BADGE: Record<FileState, string> = {
  done: 'success', writing: 'running', checking: 'suspended', waiting: '', held: 'failed', account: 'suspended',
};

/** A worker that has shown nothing for this long is called quiet. */
const QUIET_AFTER = 5 * 60_000;

/** pulse says when the worker last produced anything: that, not the clock, tells a slow worker from a stuck one. */
export function pulse(file: BuildFile, now = Date.now()): Child {
  if (!file.last_output) return null;
  if (now - file.last_output < QUIET_AFTER) return ago(file.last_output);
  return h('span', { class: 'quiet' }, 'quiet, last output ', ago(file.last_output));
}

/** whoText names the seat or key that works on a file. */
export function whoText(file: BuildFile): string {
  return file.backend ?? '';
}

/** fileNote is the small line under a file's name. */
function fileNote(file: BuildFile): Child[] {
  if (file.backend) return [whoText(file), ' · ', pulse(file)];
  if (file.reason && file.state !== 'done') return [file.reason];
  return [file.part || file.title];
}

function openAction(file: BuildFile): Record<string, string | number> {
  return { 'data-do': file.seat ? 'watch' : 'output', 'data-stage': file.stage ?? 0, 'data-seat': file.backend ?? '', 'data-peer': file.peer ?? '', 'data-task': file.task };
}

function tileEdge(file: BuildFile): string {
  if (file.state === 'held') return ' ui-tile-bad';
  return file.stage ? ' ui-tile-busy' : '';
}

/** workerButton opens the one who does the step a page talks about; null while nobody does. */
export function workerButton(view: BuildView): Child {
  const worker = view.worker;
  if (!worker) return null;
  return symbolButton('view', worker.seat ? 'Open its terminal' : 'Show its output', worker.seat ? 'watch' : 'output',
    { word: `Watch ${worker.backend}`, data: { stage: worker.stage, seat: worker.backend } });
}

/** fileTile is one file. Pressing it opens the worker's terminal or output, or the task when nobody works on it. */
export function fileTile(file: BuildFile): HTMLElement {
  const press = file.stage ? openAction(file) : { 'data-do': 'task', 'data-task': file.task };
  return h('button', { class: `ui-tile ui-tile-open${tileEdge(file)}`, attrs: { type: 'button', title: file.title, ...press } },
    file.name, h('small', { class: 'ui-tile-note' }, ...fileNote(file)));
}

const BOARD: Array<[string, FileState[]]> = [
  ['Waiting', ['waiting', 'held', 'account']], ['Being written', ['writing']], ['Being checked', ['checking']], ['Done', ['done']],
];

export function boardView(files: BuildFile[]): HTMLElement {
  const board = h('div', { class: 'ui-columns view' });
  for (const [title, states] of BOARD) {
    const own = files.filter(hasState, states);
    const column = h('div', {}, h('h3', { class: 'ui-column-title', text: `${title} (${own.length})` }));
    for (const file of own) column.appendChild(fileTile(file));
    board.appendChild(column);
  }
  return board;
}

function hasState(this: FileState[], file: BuildFile): boolean {
  return this.includes(file.state);
}

export function badge(state: FileState): HTMLElement {
  const kind = BADGE[state] ? ` ui-queue-badge-${BADGE[state]}` : '';
  return h('span', { class: `ui-queue-badge${kind}`, text: STATE_WORD[state] });
}

/** partsOf groups the files by the part of the program they belong to, in the plan's order. */
export function partsOf(files: BuildFile[]): Map<string, BuildFile[]> {
  const parts = new Map<string, BuildFile[]>();
  for (const file of files) {
    const part = file.part || 'Files';
    parts.set(part, [...(parts.get(part) ?? []), file]);
  }
  return parts;
}

const WORST_FIRST: FileState[] = ['held', 'account', 'checking', 'writing', 'waiting'];

/** partState is the state that says most about a part: what holds it up, else what goes on in it. */
export function partState(files: BuildFile[]): FileState {
  for (const state of WORST_FIRST) {
    if (state === 'waiting') continue;
    for (const file of files) if (file.state === state) return state;
  }
  return doneCount(files) === files.length ? 'done' : 'waiting';
}

export function doneCount(files: BuildFile[]): number {
  let n = 0;
  for (const file of files) if (file.state === 'done') n++;
  return n;
}

export function checklistView(files: BuildFile[]): HTMLElement {
  const list = h('div', { class: 'view' });
  for (const [part, own] of partsOf(files)) {
    const state = partState(own);
    const rows = h('ul', { class: 'ui-queue-list' });
    for (const file of own) rows.appendChild(checklistRow(file));
    list.appendChild(h('details', { class: 'ui-card part', attrs: { open: state !== 'done' } },
      h('summary', {}, h('b', { text: part }), h('span', { class: 'ui-queue-meta', text: `${doneCount(own)} of ${own.length}` }), badge(state)), rows));
  }
  return list;
}

function checklistRow(file: BuildFile): HTMLElement {
  const press = file.stage
    ? symbolButton(file.seat ? 'terminal' : 'log', file.seat ? 'Watch' : 'Show its output', file.seat ? 'watch' : 'output', { data: { stage: file.stage, seat: file.backend ?? '', task: file.task } })
    : symbolButton('view', 'Show this task', 'task', { data: { task: file.task } });
  return h('li', { class: 'ui-queue-row' }, h('span', { class: 'ui-queue-name', text: file.name }),
    h('span', { class: 'ui-queue-meta' }, ...(file.backend ? fileNote(file) : [file.state === 'done' ? '' : file.reason ?? ''])), press, badge(file.state));
}

/** seatsView shows everybody who works on this build, and the parts below them. */
export function seatsView(files: BuildFile[]): HTMLElement {
  const cards = h('div', { class: 'ui-cards' });
  let busy = 0;
  for (const file of files) {
    if (!file.stage) continue;
    busy++;
    cards.appendChild(h('div', { class: 'ui-card' }, h('h3', { class: 'ui-column-title', text: whoText(file) }), fileTile(file)));
  }
  const parts = h('ul', { class: 'ui-queue-list' });
  for (const [part, own] of partsOf(files)) {
    parts.appendChild(h('li', { class: 'ui-queue-row' }, h('span', { class: 'ui-queue-name', text: part }),
      h('span', { class: 'ui-queue-meta', text: `${doneCount(own)} of ${own.length}` }), badge(partState(own))));
  }
  return h('div', { class: 'view' }, busy > 0 ? cards : h('p', { class: 'ui-tile-note', text: 'Nobody is working on this build right now.' }), parts);
}
