// rolelist.ts — who does which job, first choice first (R2, R18, U7). The Backends page shows it for everything,
// and a project's settings for that project. A job is given to models and to the seat pool, never to a single
// seat or key.

import { confirmDialog, showToast } from '@shared';
import { symbolButton, type StatusKind } from './bits.js';
import { Dialog, dialogButtons } from './dialogs.js';
import { DRAG_EVENTS, h, replace } from './dom.js';
import { icon } from './icons.js';
import { actionElement } from './page.js';
import { movedOrder } from './projectspage.js';
import { workApi, type RoleSource, type RolesView, type RoleView } from './workapi.js';

interface Job {
  name: string;
  help: string;
  /** What nobody can do when the job has no model: "Nobody can …". */
  verb: string;
}

export const JOBS: Record<string, Job> = {
  planner: { name: 'Plans', help: 'Turns agreed requirements into a plan', verb: 'make plans' },
  plan_reviewer: { name: 'Reviews plans', help: 'A different model from the one that plans', verb: 'review plans' },
  worker: { name: 'Writes code', help: 'One file for each seat', verb: 'write code' },
  reviewer: { name: 'Reviews work', help: 'Never the model that wrote it', verb: 'review work' },
  merger: { name: 'Settles merge clashes', help: 'Only when code cannot settle one', verb: 'settle merge clashes' },
  coordinator: { name: 'Coordinates', help: 'The built-in coordinator, while it is on', verb: 'coordinate' },
};

/** RoleList draws the jobs and saves every change at once. */
export class RoleList {
  readonly host = h('div', {});
  private view: RolesView = { roles: [], models: [] };
  private dragged: { role: string; source: string } | null = null;

  /** Without a project it is about everything. changed hears about every saved change. */
  constructor(private readonly project = '', private readonly changed?: (view: RolesView) => void) {
    for (const type of ['click', ...DRAG_EVENTS]) this.host.addEventListener(type, this);
  }

  async load(): Promise<void> {
    this.show(await workApi.roles(this.project));
  }

  show(view: RolesView): void {
    this.view = view;
    const rows: HTMLElement[] = [];
    for (const role of view.roles) rows.push(jobRow(role, this.project !== ''));
    replace(this.host, ...rows);
  }

  handleEvent(ev: Event): void {
    if (ev.type !== 'click') {
      this.drag(ev as DragEvent);
      return;
    }
    const el = actionElement(ev.target as HTMLElement);
    if (el && !el.hasAttribute('disabled')) void this.press(el.getAttribute('data-do') ?? '', el);
  }

  private async press(action: string, el: HTMLElement): Promise<void> {
    const role = el.getAttribute('data-role-name') ?? '';
    const source = el.getAttribute('data-source') ?? '';
    const now = this.sourcesOf(role);
    if (action === 'add') this.offer(role);
    else if (action === 'forward' && now[0] !== source) await this.save(role, movedOrder(now, source, now[now.indexOf(source) - 1]));
    else if (action === 'take-off') await this.save(role, without(now, source));
    else if (action === 'general') this.saved(await workApi.clearRole(this.project, role));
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
      list.appendChild(symbolButton(source.pool ? 'terminal' : 'add', source.name, 'choose', { word: why ? `${sourceName(source)}: ${why}` : sourceName(source), disabled: !!why, data: { source: source.name, paid: String(!!source.paid) } }));
    }
    if (list.childNodes.length === 0) list.appendChild(h('p', { class: 'ui-tile-note', text: 'It has every model there is. Add a provider on the Backends page for more.' }));
    new Dialog(`Add a model: ${JOBS[role].name}`, h('div', {}, list, dialogButtons()), this.choose.bind(this, role));
  }

  private async choose(role: string, _action: string, el: HTMLElement): Promise<void> {
    const source = el.getAttribute('data-source') ?? '';
    if (el.getAttribute('data-paid') === 'true' && !await confirmDialog(`${source} costs money every time it is used for this job. Use it?`, { confirmLabel: 'Use it' })) return;
    await this.save(role, [...this.sourcesOf(role), source]);
  }

  private async save(role: string, sources: string[]): Promise<void> {
    if (sources.length === 0) {
      showToast('A job keeps at least one model. Add another one first.');
      return;
    }
    this.saved(await workApi.setRole(role, sources, this.project));
  }

  private saved(view: RolesView): void {
    this.show(view);
    this.changed?.(view);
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

export function canWork(source: RoleSource): boolean {
  return source.serving > 0;
}

export function sourceName(source: RoleSource): string {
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

/** jobRow is one job with its models. In a project it says whether the project chose them itself. */
function jobRow({ role, sources, own }: RoleView, inProject: boolean): HTMLElement {
  const job = JOBS[role];
  const whose = own ? 'This project\'s own choice' : 'As everywhere';
  const chips = h('div', { class: 'chips' });
  for (const source of sources) chips.appendChild(chip(role, source, sources.length > 1));
  return h('section', { class: 'ui-card job-row' },
    h('div', { class: 'job-name' }, h('b', { text: job.name }), h('small', { text: inProject ? whose : job.help })), chips,
    h('div', { class: 'job-buttons' },
      own ? symbolButton('retry', `${job.name}: do as everywhere`, 'general', { data: { 'role-name': role } }) : null,
      symbolButton('add', `Add a model to ${job.name}`, 'add', { data: { 'role-name': role } })));
}

function chip(role: string, source: RoleSource, movable: boolean): HTMLElement {
  return h('div', { class: `ui-tile chip${canWork(source) ? '' : ' chip-waits'}`, attrs: { draggable: movable ? 'true' : undefined, 'data-chip': source.name, 'data-role-name': role } },
    movable ? symbolButton('grip', `${sourceName(source)}: drag to change the order, or press to move it forward`, 'forward', { data: { 'role-name': role, source: source.name } }) : null,
    source.pool ? icon('terminal') : null,
    h('span', {}, h('b', { text: sourceName(source) }), h('small', { text: sourceNote(source) })),
    movable ? symbolButton('remove', `Take ${sourceName(source)} off this job`, 'take-off', { data: { 'role-name': role, source: source.name } }) : null);
}

