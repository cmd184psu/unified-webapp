// lentbuild.ts — a build that another node does (M3): sending it there, bringing it back, and how it reads.

import { confirmDialog, showToast } from '@shared';
import { counted, symbolButton } from './bits.js';
import { Dialog, dialogButtons } from './dialogs.js';
import { h, type Child } from './dom.js';
import { workApi, type BuildView, type WorkCard } from './workapi.js';

/** lentButton sends a build to another node or brings it back; null when there is no other node, or when every
 *  file is finished there and it comes home by itself. */
export function lentButton(view: BuildView): Child {
  if (view.node && view.step) return null;
  if (view.node) return symbolButton('retry', `Bring it back from ${view.node}`, 'bring-back', { word: 'Bring it back' });
  if (!view.nodes || view.nodes.length === 0) return null;
  return symbolButton('server', 'Build it on another computer', 'lend');
}

/** chooseNode offers the nodes that can do a build. */
export function chooseNode(view: BuildView, done: () => Promise<void>): void {
  const list = h('div', { class: 'choice-list' });
  for (const node of view.nodes ?? []) list.appendChild(symbolButton('next', `Build it on ${node}`, 'choose', { word: node, data: { node } }));
  const text = 'What runs now finishes here first. The finished program comes back, and is checked and merged here.';
  new Dialog('Build it on another computer', h('div', {}, h('p', { text }), list, dialogButtons()), send.bind(null, view, done));
}

async function send(view: BuildView, done: () => Promise<void>, _action: string, el: HTMLElement): Promise<void> {
  const node = el.getAttribute('data-node') ?? '';
  await workApi.buildOn(view.project, view.effort, node);
  showToast(`The build goes to ${node}.`);
  await done();
}

/** bringBack has a build go on here. One on a node that does not answer goes on from where it left. */
export async function bringBack(view: BuildView): Promise<boolean> {
  const text = view.silent
    ? `${view.node} does not answer. The build goes on here from where it left, and what ${view.node} did since is lost.`
    : `What runs on ${view.node} now finishes first. Then the build goes on here.`;
  if (!(await confirmDialog(text, { title: 'Bring the build back?', confirmLabel: 'Bring it back', cancelLabel: 'Leave it there' }))) return false;
  if (view.silent) await workApi.takeBack(view.project, view.effort);
  else await workApi.buildOn(view.project, view.effort, '');
  return true;
}

/** builtBy names the node that does a build, "" for this one. */
export function builtBy(view: BuildView): string {
  return view.node ? `${view.node} builds it. ` : '';
}

export interface LentLine {
  head: string;
  text: string;
}

/** lentLine is how a build on another node stands when there is something to say about that node, or else null. */
export function lentLine(view: BuildView): LentLine | null {
  if (!view.node) return null;
  if (view.silent) return { head: `${view.node} has this build and does not answer.`, text: 'It goes on by itself when that computer is back. You can also bring it back and go on here.' };
  if (view.waiting) return { head: `${view.percent}% done. Nothing needs you.`, text: view.waiting };
  return null;
}

/** lentState is that for a card on the Projects page. */
export function lentState(card: WorkCard): string {
  if (card.waiting) return card.waiting;
  if (card.step) return `built on ${card.node}, being checked`;
  return card.busy > 0 ? `${card.percent}%, ${card.node} builds ${counted(card.busy, 'file')} now` : `${card.percent}%, on ${card.node}`;
}
