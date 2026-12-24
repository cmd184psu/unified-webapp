// dialogs.ts — the windows the build screen opens: a task, the build log, the plan, and the project itself.

import { openModal, type ModalHandle } from '@shared';
import type { ProjectView, TaskDetail } from './api.js';
import { h, type Child } from './dom.js';
import { marked, symbolButton } from './bits.js';
import { actionElement } from './page.js';
import type { FrdDocument, LogLine, PlanView } from './workapi.js';

/** Dialog is a window whose buttons carry data-do. "close" shuts it; the rest go to the page that opened it. */
export class Dialog {
  private readonly modal: ModalHandle;

  constructor(title: string, body: HTMLElement, private readonly onPress?: (action: string, el: HTMLElement) => void) {
    this.modal = openModal(body, { title, panelClass: 'af-dialog' });
    body.addEventListener('click', this);
  }

  handleEvent(ev: Event): void {
    const el = actionElement(ev.target as HTMLElement);
    if (!el) return;
    const action = el.getAttribute('data-do') ?? '';
    this.close();
    if (action !== 'close') this.onPress?.(action, el);
  }

  close(): void {
    this.modal.close();
  }
}

export function dialogButtons(...buttons: Child[]): HTMLElement {
  return h('div', { class: 'ui-modal-actions' }, ...buttons, symbolButton('remove', 'Close', 'close'));
}

function bulletList(items: string[]): HTMLElement {
  const list = h('ul', { class: 'plain-list' });
  for (const item of items) list.appendChild(h('li', {}, ...marked(item)));
  return list;
}

/** taskBody shows one task: what it must do, why it waits, and what every try came to. */
export function taskBody(task: TaskDetail, held: boolean): HTMLElement {
  const tries = h('ul', { class: 'plain-list' });
  for (const attempt of task.attempt_list ?? []) {
    tries.appendChild(h('li', { text: `Try ${attempt.n}, ${attempt.worker_model}: ${attempt.outcome || 'going on'}` }));
  }
  const waits = task.waiting_reason ? h('p', { class: 'needs-text', text: task.waiting_reason }) : null;
  const again = held ? symbolButton('retry', 'Try again', 'retry', { word: 'Try again', primary: true, data: { task: task.key } }) : null;
  return h('div', {}, h('p', { class: 'ui-tile-note', text: `${task.key}: ${task.files_touched.join(', ')}` }), waits,
    h('h3', { text: 'It is done when' }), bulletList(task.acceptance),
    task.attempt_list?.length ? h('h3', { text: 'Tries' }) : null, tries,
    h('details', {}, h('summary', { text: 'The whole task' }), h('pre', { class: 'wrap-text', text: task.prompt })),
    dialogButtons(again));
}

export function logBody(lines: LogLine[]): HTMLElement {
  const list = h('div', { class: 'log-lines' });
  for (const line of lines) {
    list.appendChild(h('div', { class: 'log-line' },
      h('time', { text: new Date(line.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) }), h('span', { class: 'wrap-text', text: line.text })));
  }
  return h('div', {}, lines.length > 0 ? list : h('p', { text: 'Nothing has happened yet.' }), dialogButtons());
}

export function requirementsBody(frd: FrdDocument, plan: PlanView): HTMLElement {
  const requirements = h('div', {});
  for (const line of frd.requirements ?? []) requirements.appendChild(h('p', {}, h('b', { text: `${line.id} ` }), ...marked(line.description)));
  const tasks = h('ul', { class: 'plain-list' });
  for (const task of plan.plan?.tasks ?? []) tasks.appendChild(h('li', { text: `${task.id} ${task.title}: ${(task.files_touched ?? []).join(', ')}` }));
  return h('div', {},
    h('details', { attrs: { open: true } }, h('summary', { text: 'Requirements' }), requirements),
    h('details', {}, h('summary', { text: 'Plan' }), h('p', { text: plan.plan?.approach ?? 'There is no plan yet.' }), tasks),
    plan.warnings?.length ? h('details', {}, h('summary', { text: `Notes on the plan (${plan.warnings.length})` }), bulletList(plan.warnings)) : null,
    dialogButtons());
}

export function projectBody(project: ProjectView, open: boolean): HTMLElement {
  return h('div', {},
    h('p', {}, 'Code goes in ', h('code', { text: project.repo_path })),
    h('p', {}, 'Finished work is merged into ', h('code', { text: project.release_branch || project.base_branch || 'the current branch' })),
    h('p', {}, 'Checks: ', h('code', { text: project.feedback_cmds.join('; ') || 'none' })),
    dialogButtons(symbolButton('edit', 'Change these settings', 'edit-project'),
      open ? symbolButton('trash', 'Give up this build and keep the project', 'give-up', { word: 'Give up this build' }) : null,
      symbolButton('trash', 'Remove this project', 'remove-project', { word: 'Remove project' })));
}
