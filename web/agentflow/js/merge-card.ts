// Shared Board and Overview card for completed efforts.

import type { Effort, GitCommands } from './api.js';
import { h } from './dom.js';
import { icon } from './icons.js';

type Merged = Pick<Effort, 'id' | 'title' | 'integration_branch' | 'release'>;

/** mergeBranch is the branch the effort's work is on: the server's name, else the effort's own. */
export function mergeBranch(ef: Merged, git: GitCommands | null): string {
  return git?.branch || ef.integration_branch || `agentflow/effort-${ef.id}`;
}

/** mergeCard builds the card; git is null when the commands could not be fetched. */
export function mergeCard(ef: Merged, git: GitCommands | null, copy: (text: string) => void): HTMLElement {
  const release = ef.release ?? git?.release;
  if (release) {
    const { state, branch, candidate, reason } = release;
    const heading = { merged: 'Merged locally', prepared: 'Local merge prepared', blocked: 'Local merge blocked', verifying: 'Local merge verifying', reviewing: 'Local merge reviewing' }[state];
    return h('div', { class: 'merge-card', attrs: { 'data-role': 'git-commands' } },
      h('h4', { text: heading }),
      h('p', { text: ef.title }),
      h('p', { text: `Release branch: ${branch}` }),
      candidate ? h('code', { text: candidate.commit }) : null,
      reason ? h('p', { text: reason }) : null);
  }
  const branch = mergeBranch(ef, git);
  const files = git?.files;
  return h('div', { class: 'merge-card', attrs: { 'data-role': 'git-commands' } },
    h('h4', { text: `Ready to merge: ${ef.title}` }),
    h('p', { text: `Nothing was merged into main. The finished work is on the branch ${branch}; main is unchanged until you merge it yourself. agentflow never merges into main and never pushes.` }),
    git?.commits?.length
      ? h('ul', { class: 'plan-review-notes', attrs: { 'data-role': 'merge-commits' } }, ...git.commits.map((c) => h('li', { text: `${c.sha.slice(0, 7)} ${c.subject}` })))
      : null,
    files !== undefined || git?.diffstat
      ? h('div', { attrs: { 'data-role': 'merge-diffstat' } },
        files !== undefined ? h('p', { class: 'field-hint', text: `${files} file${files === 1 ? '' : 's'} changed` }) : null,
        git?.diffstat ? h('pre', { class: 'detail-mono', text: git.diffstat }) : null)
      : null,
    git?.commands.length
      ? h('div', {},
        h('p', { text: 'To merge it, run:' }),
        ...git.commands.map((c) => h('div', { class: 'merge-command' },
          h('pre', { class: 'detail-mono', text: c }),
          h('button', { class: 'icon-btn', attrs: { type: 'button', title: 'Copy this command', 'aria-label': 'Copy this command', 'data-action': 'copy-command' }, on: { click: () => copy(c) } }, icon('copy')))))
      : h('p', { class: 'field-hint', text: `The commands could not be loaded. To merge, run: git merge --no-ff ${branch}` }));
}
