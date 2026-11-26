// attention.ts — the banner for work that has stopped on its own (GET
// /api/attention): a failed draft, a halted plan or compile, an exhausted task,
// a task no model can take. Hidden while nothing waits. The tab title carries the
// action count. New actionable items share one popup and desktop notification.
// Guidance and automatic starts remain available in a collapsed advisory list.

import { showToast } from '@shared';
import { api, type AttentionItem } from './api.js';
import { h, replace } from './dom.js';
import { startPoll, subscribe } from './events.js';

/** toast is showToast that never throws: a toast is a courtesy. */
function toast(text: string, kind: 'success' | 'error' | 'notice'): ReturnType<typeof showToast> | undefined {
  try {
    return showToast(text, kind);
  } catch { return undefined; }
}

export type AttentionDeps = Pick<typeof api, 'attention'> & Partial<Pick<typeof api, 'allowTaskFiles'>>;

/** itemKey identifies an item across loads, so only a new one raises a toast. */
export function itemKey(i: AttentionItem): string {
  const since = isAdvisory(i) ? 0 : i.since;
  return `${i.backend ?? i.project}/${i.effort}/${i.task ?? ''}/${i.stage ?? ''}/${i.kind}/${since}`;
}

function isAdvisory(i: AttentionItem): boolean {
  return i.kind === 'conflicting_guidance' || i.kind === 'conflicting_guidance_summary' || i.kind === 'started_from_backlog';
}

function itemScope(i: AttentionItem): string {
  if (i.backend) return `backend ${i.backend}`;
  if (!i.project) return '';
  return i.effort > 0 ? `${i.project}, effort ${i.effort}` : i.project;
}

/** titleWith puts the count in front of the page title, replacing an earlier count. */
export function titleWith(base: string, count: number): string {
  const bare = base.replace(/^\(\d+\) /, '');
  return count > 0 ? `(${count}) ${bare}` : bare;
}

export class AttentionBanner {
  private items: AttentionItem[] = [];
  private seen: Set<string> | null = null; // null until the first load: what was already there is not news
  private requested = 0;
  private applied = 0;
  private announcement?: ReturnType<typeof showToast>;
  private off: (() => void) | null = null;
  private stopPoll: (() => void) | null = null;

  constructor(private host: HTMLElement, private deps: AttentionDeps, private open: (slug: string) => void = () => {}) {}

  mount(): () => void {
    this.off = subscribe((ev) => { if (ev.type === 'state.changed' || ev.type === 'project.run_state') void this.load(); });
    this.stopPoll = startPoll(() => true, () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
      this.announcement?.dismiss();
    };
  }

  async load(): Promise<void> {
    const request = ++this.requested;
    try {
      const items = await this.deps.attention({ quiet: true });
      if (request < this.applied) return;
      this.applied = request;
      const next = [...new Map(items.map((item) => [itemKey(item), item])).values()];
      if (this.seen && JSON.stringify(next) === JSON.stringify(this.items)) return;
      this.items = next;
    } catch {
      return;
    }
    this.announce();
    this.render();
  }

  private announce(): void {
    const action = this.items.filter((item) => !isAdvisory(item));
    const seen = this.seen;
    this.seen = new Set(action.map(itemKey));
    if (!seen) return;
    const added = action.filter((item) => !seen.has(itemKey(item)));
    if (!action.length) this.announcement?.dismiss();
    if (!added.length) return;
    const scope = itemScope(added[0]);
    const text = added.length > 1 ? `${added.length} new items need attention` : [scope, added[0].message].filter(Boolean).join(': ');
    this.announcement?.dismiss();
    this.announcement = toast(text, 'notice');
    try {
      if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        new Notification('AgentFlow needs you', { body: text, tag: 'agentflow-attention' });
      }
    } catch { /* a notification is a courtesy */ }
  }

  render(): void {
    const action = this.items.filter((item) => !isAdvisory(item));
    const advisories = this.items.filter(isAdvisory);
    if (typeof document.title === 'string') document.title = titleWith(document.title, action.length);
    if (this.items.length === 0) {
      replace(this.host);
      this.host.setAttribute('hidden', '');
      return;
    }
    const detailsOpen = this.host.querySelector?.('details')?.hasAttribute('open');
    const banner = h('div', { class: 'warn-box attention-banner', attrs: { 'data-role': 'attention-banner' } });
    if (action.length) banner.append(
      h('p', { text: action.length === 1 ? 'One item needs attention' : `${action.length} items need attention` }),
      h('ul', {}, ...action.map((item) => this.row(item))),
    );
    if (advisories.length) banner.append(h('details', { attrs: detailsOpen ? { open: '' } : {} },
      h('summary', { text: `Advisories (${advisories.length})` }),
      h('ul', {}, ...advisories.map((item) => this.row(item))),
    ));
    replace(this.host, banner);
    this.host.removeAttribute('hidden');
  }

  private row(i: AttentionItem): HTMLElement {
    const row = h('li', {});
    const scope = itemScope(i);
    if (i.backend) row.append(h('strong', { text: scope }));
    else if (i.project) row.append(h('a', { text: scope, attrs: { href: '#', 'data-project': i.project }, on: { click: (e: Event) => { e.preventDefault(); this.open(i.project); } } }));
    row.append(h('span', { text: scope ? ` — ${i.message}` : i.message }), ...this.needsFiles(i));
    return row;
  }

  /** needsFiles is a task_needs_files item's file list and its Allow button (AF-13). */
  private needsFiles(i: AttentionItem): HTMLElement[] {
    const allow = this.deps.allowTaskFiles;
    if (i.kind !== 'task_needs_files' || !i.task || !i.needs_files?.length || !allow) return [];
    const task = i.task;
    return [
      h('ul', { class: 'needs-files' }, ...i.needs_files.map((f) => h('li', {}, h('code', { text: f.path }), h('span', { text: ` — ${f.reason}` })))),
      h('button', {
        text: i.needs_files.length === 1 ? 'Allow this file and retry' : `Allow these ${i.needs_files.length} files and retry`,
        attrs: { type: 'button', 'data-role': 'allow-files' },
        on: { click: async (e: Event) => {
          const btn = (e.currentTarget ?? e.target) as HTMLButtonElement | null;
          if (btn) btn.disabled = true;
          try {
            await allow(i.project, i.effort, task);
            toast(`${task}: files allowed; it continues in the same worktree`, 'success');
          } catch (err) {
            toast(`${task}: ${err instanceof Error ? err.message : String(err)}`, 'error');
            if (btn) btn.disabled = false;
          }
          void this.load();
        } },
      }),
    ];
  }
}
