// plan-view.ts — the Plan part of "Tasks and history": the newest plan with its tasks and the tests that prove
// them, what the plan reviews said, and every earlier plan. Nothing is decided here: a plan that passes its
// review is built at once.

import { api, type DocView, type EffortView, type OldPlan } from './api.js';
import { counted, marked, statusCard, symbolButton } from './bits.js';
import { chooseEffort, effortBar } from './current.js';
import { h, replace } from './dom.js';
import type { AgentflowEvent } from './events.js';
import { Page } from './page.js';
import { workApi, type Plan, type PlanFault, type PlannedTask, type PlannedTest, type PlanReview, type PlanView } from './workapi.js';

/** titledList is a heading with its lines, or nothing when there are none. */
function titledList(title: string, items: string[] | undefined): HTMLElement | null {
  if (!items || items.length === 0) return null;
  const list = h('ul', {});
  for (const item of items) list.appendChild(h('li', {}, ...marked(item)));
  return h('div', { class: 'plan-section' }, h('h4', { text: title }), list);
}

/** testLine says which test shows a requirement is met, or why none can. */
function testLine(test: PlannedTest): string {
  if (test.cannot_test) return `${test.requirement}: no test, ${test.cannot_test}`;
  return `${test.requirement}: ${test.name ?? 'a test'} shows ${test.shows ?? 'it is met'}`;
}

function testsOf(plan: Plan, task: string): string[] {
  const out: string[] = [];
  for (const test of plan.tests ?? []) if (test.task === task) out.push(testLine(test));
  return out;
}

function taskCard(plan: Plan, task: PlannedTask): HTMLElement {
  const after = task.depends_on?.length ? ` · after ${task.depends_on.join(', ')}` : '';
  return h('div', { class: 'ui-card' },
    h('strong', { text: `${task.id} ${task.title}` }),
    h('p', { class: 'ui-tile-note', text: `${(task.files_touched ?? []).join(', ')}${after}` }),
    titledList('Tests', testsOf(plan, task.id)),
    titledList('Also', task.acceptance),
    h('details', {}, h('summary', { text: 'The whole task' }), h('pre', { class: 'wrap-text', text: task.prompt })));
}

/** planBody shows a plan, in the form of today or the form of before. */
export function planBody(plan: Plan | OldPlan): HTMLElement {
  const body = h('div', { class: 'plan-content', attrs: { 'data-role': 'plan-doc' } });
  if ('phases' in plan || 'principles' in plan) return fillOldPlan(body, plan as OldPlan);
  const now = plan as Plan;
  if (now.approach) body.appendChild(h('p', {}, ...marked(now.approach)));
  for (const task of now.tasks ?? []) body.appendChild(taskCard(now, task));
  const risks = titledList('What could go wrong', now.premortem);
  if (risks) body.appendChild(risks);
  return body;
}

function fillOldPlan(body: HTMLElement, plan: OldPlan): HTMLElement {
  const parts = [titledList('Principles', plan.principles), titledList('What decides', plan.drivers)];
  for (const option of plan.options ?? []) {
    parts.push(h('div', { class: 'plan-section' }, h('h4', { text: `Option: ${option.name}` }), h('p', { text: option.description }),
      titledList('For', option.pros), titledList('Against', option.cons)));
  }
  for (const phase of plan.phases ?? []) {
    parts.push(h('div', { class: 'ui-card' }, h('strong', { text: `${phase.id} ${phase.name}` }), h('p', { text: phase.tasks_description })));
  }
  if (plan.adr) parts.push(h('div', { class: 'plan-section' }, h('h4', { text: 'Decision' }), h('p', { text: plan.adr.decision }), h('p', { text: plan.adr.why })));
  parts.push(titledList('What could go wrong', plan.premortem), titledList('Tests', plan.test_plan));
  for (const part of parts) if (part) body.appendChild(part);
  return body;
}

function faultLine(fault: PlanFault): HTMLElement {
  return h('li', {}, fault.requirement ? h('b', { text: `${fault.requirement} ` }) : null, ...marked(fault.problem ?? ''),
    fault.fix ? h('p', { class: 'ui-tile-note' }, ...marked(fault.fix)) : null);
}

function reviewCard(review: PlanReview): HTMLElement {
  const faults = h('ul', { class: 'plain-list' });
  for (const fault of review.issues ?? []) faults.appendChild(faultLine(fault));
  const found = review.issues?.length ? counted(review.issues.length, 'fault') : 'no fault';
  return h('details', { class: 'ui-card' }, h('summary', { text: `Review of plan ${review.plan_revision ?? '?'}: ${found}` }),
    review.summary ? h('p', {}, ...marked(review.summary)) : null, faults);
}

/** lastReview is the newest review of the plan shown. */
function lastReview(view: PlanView): PlanReview | undefined {
  let last: PlanReview | undefined;
  for (const review of view.reviews ?? []) if (review.plan_revision === view.revision) last = review;
  return last;
}

/** planHeadline says how the newest plan stands. */
export function planHeadline(view: PlanView): string {
  if (!view.plan || !view.revision) return 'There is no plan yet.';
  const review = lastReview(view);
  if (!review) return `Plan ${view.revision} has not been reviewed.`;
  const faults = review.issues?.length ?? 0;
  if (faults === 0) return `Plan ${view.revision} passed its review.`;
  if (view.status === 'planning') return `Plan ${view.revision} went back with ${counted(faults, 'fault')}.`;
  return `Plan ${view.revision} is built, although its last review found ${counted(faults, 'fault')}.`;
}

export class PlanTab extends Page {
  private efforts: EffortView[] = [];
  private effort: EffortView | undefined;
  private view: PlanView | null = null;
  private revisions: DocView[] = [];
  /** The earlier plan that is open. */
  private opened: DocView<Plan | OldPlan> | null = null;

  constructor(private readonly project: string) {
    super();
  }

  protected concerns(ev: AgentflowEvent): boolean {
    return !('project' in ev) || ev.project === this.project;
  }

  protected async load(): Promise<unknown> {
    this.efforts = await api.efforts(this.project);
    this.effort = chooseEffort(this.project, this.efforts);
    if (this.effort) {
      this.view = await workApi.plan(this.project, this.effort.id);
      this.revisions = await api.planRevisions(this.project, this.effort.id);
    }
    return [this.efforts, this.effort, this.view, this.revisions];
  }

  /** pick is called when another effort is chosen; the choice itself is remembered by the picker. */
  private pick(): void {
    this.opened = null;
    void this.refresh();
  }

  protected draw(host: HTMLElement): void {
    if (!this.effort || !this.view) {
      replace(host, h('p', { class: 'ui-tile-note', text: 'There is nothing to plan yet.' }));
      return;
    }
    const passed = (lastReview(this.view)?.issues?.length ?? 1) === 0;
    const reviews = h('div', {});
    for (const review of this.view.reviews ?? []) reviews.appendChild(reviewCard(review));
    replace(host, effortBar(this.project, this.efforts, this.effort, this.pick.bind(this)),
      statusCard(passed ? 'fine' : 'waits', planHeadline(this.view), [this.view.waiting ?? '']),
      titledList('Notes', this.view.warnings), this.view.plan ? planBody(this.view.plan) : null,
      this.view.reviews?.length ? h('h3', { text: 'Reviews' }) : null, reviews, this.earlier());
  }

  /** earlier lists every plan there was; the one that is open is shown under the list. */
  private earlier(): HTMLElement | null {
    if (this.revisions.length < 2) return null;
    const row = h('div', { class: 'button-row' });
    for (const plan of this.revisions) row.appendChild(symbolButton('view', `Plan ${plan.revision}`, 'open-plan', { word: String(plan.revision), data: { revision: plan.revision } }));
    const open = this.opened?.json ? h('div', { class: 'ui-card' }, h('strong', { text: `Plan ${this.opened.revision}` }), planBody(this.opened.json),
      symbolButton('cancel', 'Close', 'close-plan', { word: 'Close' })) : null;
    return h('div', {}, h('h3', { text: 'Every plan there was' }), row, open);
  }

  protected async press(action: string, el: HTMLElement): Promise<void> {
    if (action === 'close-plan') this.opened = null;
    if (action === 'open-plan' && this.effort) {
      this.opened = await api.planRevision(this.project, this.effort.id, Number(el.getAttribute('data-revision')));
    }
    this.redraw();
  }
}

/** mountPlan is the Plan sub-tab's mount. */
export function mountPlan(host: HTMLElement, slug: string): () => void {
  const tab = new PlanTab(slug);
  tab.mount(host);
  return tab.dispose.bind(tab);
}
