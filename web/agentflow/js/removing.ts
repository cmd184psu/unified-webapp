// removing.ts — giving up a set of requirements, and removing a project with everything AF keeps about it.

import { confirmDialog, showToast } from '@shared';
import { api, type EffortView, type Unregistered } from './api.js';
import { isFinished } from './current.js';
import { showBranchCommands } from './unregister.js';

/** giveUpWork asks, and then drops one set of requirements with its plan and its unfinished code. */
export async function giveUpWork(project: string, effort: number, title: string): Promise<boolean> {
  const yes = await confirmDialog('Its plan, its unfinished code and what AF noted about it are deleted. Finished work that is already merged stays.',
    { title: `Give up “${title}”?`, confirmLabel: 'Give up', cancelLabel: 'Keep it' });
  if (!yes) return false;
  await api.abandonEffort(project, effort);
  showToast(`“${title}” was given up.`);
  return true;
}

/** removeProject asks once, gives up what is not finished and removes the project. */
export async function removeProject(project: string): Promise<boolean> {
  const open = await openWork(project);
  const yes = await confirmDialog(`${unfinishedText(open)}What AF noted about the project is deleted. Your folder and what is merged in it stay.`,
    { title: `Remove ${project}?`, confirmLabel: 'Remove', cancelLabel: 'Keep it' });
  if (!yes) return false;
  const left = await giveUpAndRemove(project, open);
  showToast(`${project} was removed.`);
  if (left.commands?.length) showBranchCommands(project, left.commands);
  return true;
}

/** giveUpAndRemove ends the open work, in the order given, and then removes the project. */
export async function giveUpAndRemove(project: string, open: EffortView[]): Promise<Unregistered> {
  if (open.length === 0) await api.run(project, 'stop');
  for (const effort of open) await api.abandonEffort(project, effort.id);
  return api.deleteProject(project);
}

/** openWork is what is not finished, newest first: work that waits goes before the build it waits for. */
export async function openWork(project: string): Promise<EffortView[]> {
  const open: EffortView[] = [];
  for (const effort of await api.efforts(project)) if (!isFinished(effort)) open.push(effort);
  return open.sort(newestFirst);
}

function newestFirst(a: EffortView, b: EffortView): number {
  return b.id - a.id;
}

export function unfinishedText(open: EffortView[]): string {
  if (open.length === 0) return '';
  const names: string[] = [];
  for (const effort of open) names.push(`“${effort.title}”`);
  return `${names.join(' and ')} ${open.length === 1 ? 'is' : 'are'} not finished and will be given up. `;
}
