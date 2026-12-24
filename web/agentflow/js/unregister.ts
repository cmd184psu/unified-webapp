// unregister.ts — the Unregister flow shared by Edit project and the Overview
// rows: a project with no active effort and a stopped run can be unregistered.
// Its AgentFlow history and working files are removed; the repository and its
// branches are not touched, so the response's delete commands are shown with
// copy buttons for the person to run. All text is placed with h().

import { confirmDialog, copyText, openModal, showToast } from '@shared';
import { api, type Dropped, type ProjectView, type Unregistered } from './api.js';
import { h } from './dom.js';
import { icon } from './icons.js';

export interface UnregisterDeps {
  deleteProject(slug: string): Promise<Unregistered>;
  confirm(message: string, confirmLabel?: string): Promise<boolean>;
  notify(message: string): void;
  /** Shows the leftover-branch commands. */
  showCommands(slug: string, commands: string[]): void;
}

export const defaultUnregisterDeps = (): UnregisterDeps => ({
  deleteProject: api.deleteProject,
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
  notify: (m) => void showToast(m, 'success'),
  showCommands: showBranchCommands,
});

/** unregisterBlock is why the project cannot be unregistered now, or '' when it can. */
export function unregisterBlock(p: Pick<ProjectView, 'run_state' | 'effort'>): string {
  if (p.run_state !== 'stopped') return 'Stop the run first';
  if (p.effort) return 'Finish or abandon the active effort first';
  return '';
}

/** unregister asks, deletes and shows the branch commands; true when the project is gone. */
export async function unregister(deps: UnregisterDeps, slug: string): Promise<boolean> {
  if (!(await deps.confirm(`Unregister ${slug}? Its history is removed; the repository is not touched.`, 'Unregister'))) return false;
  let res: Unregistered;
  try {
    res = await deps.deleteProject(slug);
  } catch {
    return false;
  }
  deps.notify(`Unregistered ${slug}`);
  if (res.commands?.length) deps.showCommands(slug, res.commands);
  return true;
}

/** branchCommands is the body of the modal: one copyable command per leftover branch. */
export function branchCommands(slug: string, commands: string[], copy: (text: string) => void): HTMLElement {
  return h('div', { attrs: { 'data-role': 'branch-commands' } },
    h('p', { text: `${slug} is unregistered. Its branches are still in the repository; to delete them, run:` }),
    ...commands.map((c) => h('div', { class: 'merge-command' },
      h('pre', { class: 'detail-mono', text: c }),
      h('button', { class: 'icon-btn', attrs: { type: 'button', title: 'Copy this command', 'aria-label': 'Copy this command', 'data-action': 'copy-command' }, on: { click: () => copy(c) } }, icon('copy')))));
}

/** showBranchCommands shows how to delete the branches a removed project leaves behind. */
export function showBranchCommands(slug: string, commands: string[]): void {
  openModal(branchCommands(slug, commands, copyCommand), { title: 'Branches left behind' });
}

function copyCommand(text: string): void {
  void copyText(text);
}

export interface DropAllDeps {
  dropAll(): Promise<Dropped>;
  confirm(message: string, confirmLabel?: string): Promise<boolean>;
  notify(message: string): void;
}

export const defaultDropAllDeps = (): DropAllDeps => ({
  dropAll: api.dropAllProjects,
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
  notify: (m) => void showToast(m, 'success'),
});

/**
 * dropAll asks, then removes every project and effort; true when it did. A copy
 * of the database is kept first. beforeDrop runs after the person confirms and
 * before the request, so the screen can let go of what is about to disappear
 * instead of fetching it while it vanishes.
 */
export async function dropAll(deps: DropAllDeps, beforeDrop: () => void = () => {}): Promise<boolean> {
  const warning = 'Drop every project and effort? All their history, statistics and strikes are removed from AgentFlow, and any run in progress is stopped. ' +
    'Your backends, models, tiers, keys, candidate lists and settings stay, and so do your repositories and their branches. ' +
    'A copy of the database is saved first. This cannot be undone from here.';
  if (!(await deps.confirm(warning, 'Drop all'))) return false;
  let res: Dropped;
  beforeDrop();
  try {
    res = await deps.dropAll();
  } catch {
    return false;
  }
  deps.notify(`Dropped ${res.dropped.length} project${res.dropped.length === 1 ? '' : 's'}; database copy saved at ${res.archive}`);
  return true;
}
