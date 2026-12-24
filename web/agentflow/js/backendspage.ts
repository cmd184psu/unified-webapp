// backendspage.ts — the Backends page: which models do which job, first choice first, and whether they can
// work now (R2, U1, U7). A job is given to models and to the seat pool, never to a single seat or key.

import { showToast } from '@shared';
import { mountBackends } from './backends.js';
import { pageHead, statusCard, symbolButton, type StatusKind } from './bits.js';
import { Dialog, dialogButtons } from './dialogs.js';
import { h, replace } from './dom.js';
import { icon } from './icons.js';
import { Page } from './page.js';
import { movedOrder } from './projectspage.js';
import { workApi, type RoleSource, type RolesView, type RoleView } from './workapi.js';

interface Job {
  name: string;
  help: string;
  /** What nobody can do when the job has no model: "Nobody can …". */
  verb: string;
}

const JOBS: Record<string, Job> = {
  planner: { name: 'Plans', help: 'Turns agreed requirements into a plan', verb: 'make plans' },
  plan_reviewer: { name: 'Reviews plans', help: 'A different model from the one that plans', verb: 'review plans' },
  worker: { name: 'Writes code', help: 'One file for each seat', verb: 'write code' },
  reviewer: { name: 'Reviews work', help: 'Never the model that wrote it', verb: 'review work' },
  merger: { name: 'Settles merge clashes', help: 'Only when code cannot settle one', verb: 'settle merge clashes' },
};

export class BackendsPage extends Page {
  private view: RolesView = { roles: [], models: [] };
  private readonly top = h('div', {});
  private readonly providers = h('div', {});
  private readonly settings = h('details', { class: 'all-providers' }, h('summary', { text: 'All providers and their settings' }), this.providers);
  private closeProviders: (() => void) | null = null;
  private dragged: { role: string; source: string } | null = null;

  mount(host: HTMLElement): void {
    super.mount(host);
    this.settings.addEventListener('toggle', this);
    for (const type of ['dragstart', 'dragover', 'drop']) host.addEventListener(type, this);
  }

  dispose(): void {
    this.closeProviders?.();
    super.dispose();
  }

  handleEvent(ev: Event): void {
    if (ev.type === 'toggle') this.showProviders();
    else if (ev.type.startsWith('drag') || ev.type === 'drop') this.drag(ev as DragEvent);
    else super.handleEvent(ev);
  }

  /** showProviders loads the provider settings the first time they are opened. */
  private showProviders(): void {
    if (!this.closeProviders) this.closeProviders = mountBackends(this.providers);
  }

  protected async load(): Promise<unknown> {
    this.view = await workApi.roles();
    return this.view;
  }

  protected draw(host: HTMLElement): void {
    const { kind, head, text } = rolesHeadline(this.view);
    const jobs = h('div', {});
    for (const role of this.view.roles) jobs.appendChild(jobRow(role));
    const models = h('ul', { class: 'ui-queue-list' });
    for (const source of this.view.models) models.appendChild(modelRow(source));
    replace(this.top, pageHead('Backends'), statusCard(kind, head, [text]),
      h('h2', { class: 'section-title' }, 'Who does what ', h('small', { text: '(first choice first)' })), jobs,
      h('h2', { class: 'section-title', text: 'Where the models come from' }), models);
    if (this.settings.parentNode !== host) replace(host, this.top, this.settings);
  }

  protected press(action: string, el: HTMLElement): void | Promise<void> {
    const role = el.getAttribute('data-role-name') ?? '';
    const source = el.getAttribute('data-source') ?? '';
    if (action === 'add') this.offer(role);
    else if (action === 'take-off') return this.save(role, without(this.sourcesOf(role), source));
  }

  private sourcesOf(role: string): string[] {
    const names: string[] = [];
    for (const view of this.view.roles) if (view.role === role) for (const source of view.sources) names.push(source.name);
    return names;
  }

  /** offer shows the models a job can be given to. What it may not have says why. */
  private offer(role: string): void {
    const list = h('div', { class: 'choice-list' });
    for (const source of choices(this.view, role)) {
      const why = source.barred?.[role];
      list.appendChild(symbolButton(source.pool ? 'terminal' : 'add', source.name, 'choose', { word: why ? `${sourceName(source)}: ${why}` : sourceName(source), disabled: !!why, data: { source: source.name } }));
    }
    if (list.childNodes.length === 0) list.appendChild(h('p', { class: 'ui-tile-note', text: 'It has every model there is. Add a provider below for more.' }));
    new Dialog(`Add a model: ${JOBS[role].name}`, h('div', {}, list, dialogButtons()), this.choose.bind(this, role));
  }

  private choose(role: string, _action: string, el: HTMLElement): void {
    void this.save(role, [...this.sourcesOf(role), el.getAttribute('data-source') ?? '']);
  }

  private async save(role: string, sources: string[]): Promise<void> {
    if (sources.length === 0) {
      showToast('A job keeps at least one model. Add another one first.');
      return;
    }
    this.view = await workApi.setRole(role, sources);
    this.redraw();
  }

  private drag(ev: DragEvent): void {
    const chip = (ev.target as HTMLElement).closest('[data-chip]');
    const at = { role: chip?.getAttribute('data-role-name') ?? '', source: chip?.getAttribute('data-chip') ?? '' };
    if (ev.type === 'dragstart' && chip) {
      this.dragged = at;
      ev.dataTransfer?.setData('text/plain', at.source);
      return;
    }
    if (!this.dragged || at.role !== this.dragged.role) return;
    ev.preventDefault();
    if (ev.type !== 'drop') return;
    void this.save(at.role, movedOrder(this.sourcesOf(at.role), this.dragged.source, at.source));
    this.dragged = null;
  }
}

function without(list: string[], item: string): string[] {
  const rest = [...list];
  rest.splice(list.indexOf(item), 1);
  return rest;
}

/** choices are the models a job could still be given to. */
export function choices(view: RolesView, role: string): RoleSource[] {
  const has = new Set<string>();
  for (const r of view.roles) if (r.role === role) for (const source of r.sources) has.add(source.name);
  const out: RoleSource[] = [];
  for (const model of view.models) if (!has.has(model.name)) out.push(model);
  return out;
}

/** rolesHeadline says whether every job has a model, and what waits for one. */
export function rolesHeadline(view: RolesView): { kind: StatusKind; head: string; text: string } {
  for (const { role, sources } of view.roles) {
    if (sources.length === 0) return { kind: 'needs', head: `Nobody can ${JOBS[role].verb}.`, text: 'Builds stop there until the job has a model.' };
  }
  for (const { role, sources } of view.roles) {
    if (sources.some(canWork)) continue;
    const first = sources[0];
    const until = first.waits_until ? ` Expected back around ${new Date(first.waits_until).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}.` : '';
    return { kind: 'waits', head: `Nobody can ${JOBS[role].verb} at the moment.`, text: `${sourceName(first)}: ${first.waits ?? 'not available'}.${until} Work goes on by itself after that.` };
  }
  return { kind: 'fine', head: 'Every job has a model ready.', text: 'Nothing needs you.' };
}

function canWork(source: RoleSource): boolean {
  return source.serving > 0;
}

function sourceName(source: RoleSource): string {
  return source.pool ? 'Seat pool' : source.name;
}

/** sourceNote says where a model comes from and how much of it can work now. */
export function sourceNote(source: RoleSource): string {
  const all = source.backends.length;
  if (source.serving === 0) return `${source.waits ?? 'nothing is on'}, waits`;
  if (source.pool) return `${source.serving} ${source.serving === 1 ? 'seat' : 'seats'} now`;
  if (all === 1) return source.backends[0];
  return source.serving === all ? `${all} keys` : `${source.serving} of ${all} keys can work`;
}

function jobRow({ role, sources }: RoleView): HTMLElement {
  const job = JOBS[role];
  const chips = h('div', { class: 'chips' });
  for (const source of sources) chips.appendChild(chip(role, source, sources.length > 1));
  return h('section', { class: 'ui-card job-row' },
    h('div', { class: 'job-name' }, h('b', { text: job.name }), h('small', { text: job.help })), chips,
    symbolButton('add', `Add a model to ${job.name}`, 'add', { data: { 'role-name': role } }));
}

function chip(role: string, source: RoleSource, movable: boolean): HTMLElement {
  return h('div', { class: `ui-tile chip${canWork(source) ? '' : ' chip-waits'}`, attrs: { draggable: movable ? 'true' : undefined, 'data-chip': source.name, 'data-role-name': role } },
    movable ? h('span', { class: 'drag-grip', attrs: { title: 'Drag to change the order' } }, icon('grip')) : null,
    source.pool ? icon('terminal') : null,
    h('span', {}, h('b', { text: sourceName(source) }), h('small', { text: sourceNote(source) })),
    movable ? symbolButton('remove', `Take ${sourceName(source)} off this job`, 'take-off', { data: { 'role-name': role, source: source.name } }) : null);
}

function modelRow(source: RoleSource): HTMLElement {
  const state = canWork(source) ? ['success', 'Ready'] : ['suspended', 'Waits'];
  return h('li', { class: 'ui-queue-row model-row' },
    h('span', { class: 'ui-queue-name' }, h('b', { text: sourceName(source) }), h('small', { text: source.pool ? sourceNote(source) : source.backends.join(', ') })),
    h('span', { class: `ui-queue-badge ui-queue-badge-${state[0]}`, text: state[1] }));
}
