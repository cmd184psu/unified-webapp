// queue.ts — the Queue part of "Tasks and history": every task made from the plan, with its prompt, files,
// acceptance and dependencies. AF approves the queue by itself when the plan has passed its review. A queue
// that is still a draft can be approved here: that sends the hash of the queue on screen, and the server
// answers 409 when it has changed since.

import { confirmDialog, showToast } from '@shared';
import { api, ApiError, type EffortView, type QueueView } from './api.js';
import { chooseEffort, effortBar } from './current.js';
import { chip, h, replace } from './dom.js';
import { isTransient, startPoll, subscribe, type AgentflowEvent } from './events.js';
import { FormErrors, badge, button, section } from './forms.js';

export type QueueDeps = Pick<typeof api, 'efforts' | 'queue' | 'approveQueue'> & {
  confirm(message: string, confirmLabel?: string): Promise<boolean>;
  notify(message: string): void;
};

export const defaultQueueDeps = (): QueueDeps => ({
  efforts: api.efforts,
  queue: api.queue,
  approveQueue: api.approveQueue,
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
  notify: (m) => void showToast(m, 'success'),
});

const list = (title: string, items: string[] | null | undefined): HTMLElement =>
  h('div', { class: 'detail-section' }, h('h4', { text: title }),
    items?.length ? h('ul', { class: 'plan-review-notes' }, ...items.map((i) => h('li', { text: i }))) : h('p', { class: 'field-hint', text: 'none' }));

export class QueueApproval {
  efforts: EffortView[] = [];
  current: EffortView | undefined;
  queue: QueueView | null = null;
  private loaded = false;
  private errors = new FormErrors();
  private off: (() => void) | null = null;
  private stopPoll: (() => void) | null = null;

  constructor(private host: HTMLElement, private slug: string, private deps: QueueDeps) {}

  mount(): () => void {
    this.off = subscribe((ev: AgentflowEvent) => {
      const mine = 'project' in ev && ev.project === this.slug;
      if (ev.type === 'state.changed' || (mine && (ev.type === 'effort.update' || ev.type === 'task.update' || ev.type === 'project.update'))) void this.refresh();
    });
    this.stopPoll = startPoll(() => isTransient(this.current?.status), () => this.refresh());
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
    };
  }

  async load(): Promise<void> {
    try {
      this.efforts = await this.deps.efforts(this.slug);
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    await this.loadQueue();
  }

  private async refresh(): Promise<void> {
    try {
      this.efforts = await this.deps.efforts(this.slug);
      this.current = this.efforts.find((e) => e.id === this.current?.id) ?? chooseEffort(this.slug, this.efforts);
    } catch {
      return;
    }
    await this.loadQueue();
  }

  private async loadQueue(): Promise<void> {
    const ef = this.current;
    this.queue = null;
    if (ef) {
      try {
        this.queue = await this.deps.queue(this.slug, ef.id, { quiet: true });
      } catch (err) {
        if (!(err instanceof ApiError && (err.status === 404 || err.status === 409))) this.errors.show(err);
      }
    }
    this.render();
  }

  /** approve sends the hash of the queue on screen; a 409 means it changed, so it reloads for another review. */
  async approve(): Promise<void> {
    const ef = this.current;
    const q = this.queue;
    if (!ef || !q) return;
    if (!(await this.deps.confirm(`Approve all ${q.tasks.length} task${q.tasks.length === 1 ? '' : 's'} of revision ${q.revision}? Once approved the queue can run.`, 'Approve queue'))) return;
    this.errors.clear();
    try {
      await this.deps.approveQueue(this.slug, ef.id, q.hash, { quiet: true });
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        this.deps.notify('The queue changed since you opened it; review it again');
        await this.refresh();
        this.errors.show(new Error(`The queue changed while you were reviewing it, so nothing was approved. (${err.message})`));
        return;
      }
      this.errors.show(err);
      return;
    }
    this.deps.notify('Queue approved; start the run from the Board tab');
    await this.refresh();
  }

  private taskCard(t: QueueView['tasks'][number]): HTMLElement {
    return h('div', { class: 'profile-card', attrs: { 'data-task': t.key } },
      h('div', { class: 'profile-header' }, h('strong', { text: `${t.key} · ${t.title}` }), t.phase ? badge(t.phase, 'muted') : null),
      t.waiting_reason ? h('p', { class: 'field-hint', text: t.waiting_reason }) : null,
      h('div', { class: 'detail-section' }, h('h4', { text: 'Prompt' }), h('pre', { class: 'detail-mono', text: t.prompt })),
      list('Acceptance criteria', t.acceptance),
      list('Files touched', t.files_touched),
      list('Depends on', t.depends_on));
  }

  private lastView = '';
  render(): void {
    const next = JSON.stringify([this.loaded, this.efforts, this.current?.id, this.queue]);
    if (next === this.lastView) return;
    this.lastView = next;
    if (!this.loaded) {
      replace(this.host, h('p', { class: 'field-hint', text: 'Loading efforts…' }));
      return;
    }
    const ef = this.current;
    if (!ef) {
      replace(this.host, h('div', { class: 'plan-empty' }, h('h3', { text: 'No effort yet' }), h('p', { text: 'Create an effort on the FRD tab first.' })));
      return;
    }
    const q = this.queue;
    const draft = !!q && q.status === 'draft';
    replace(this.host,
      h('div', { class: 'settings-host' },
        effortBar(this.slug, this.efforts, ef, (id) => { this.current = this.efforts.find((e) => e.id === id); void this.loadQueue(); }),
        q ? h('div', { class: 'plan-header', attrs: { 'data-role': 'queue-header' } },
          h('div', { class: 'plan-meta' },
            chip(q.status),
            h('span', { class: 'plan-frd-id', text: `revision ${q.revision} · ${q.tasks.length} task${q.tasks.length === 1 ? '' : 's'}` }),
            h('code', { class: 'plan-frd-id', text: `hash ${q.hash.slice(0, 12)}`, attrs: { 'data-role': 'queue-hash' } }),
            q.approved_by ? badge(`approved by ${q.approved_by}`, 'ok') : null),
          h('div', { class: 'plan-actions' },
            draft ? button('Approve whole queue', () => void this.approve(), { primary: true, field: 'approve-queue', icon: 'approve' }) : null))
          : h('div', { class: 'plan-empty' },
            h('h3', { text: 'No queue yet' }),
            h('p', { attrs: { 'data-role': 'queue-note' }, text: 'The tasks are made from the plan as soon as it has passed its review.' })),
        this.errors.general,
        q ? section('Tasks', h('div', { class: 'profile-list' }, ...q.tasks.map((t) => this.taskCard(t)))) : null));
  }
}

/** mountQueue is the Queue sub-tab's mount. */
export function mountQueue(host: HTMLElement, slug: string): () => void {
  return new QueueApproval(host, slug, defaultQueueDeps()).mount();
}
