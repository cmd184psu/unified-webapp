// buildpage.ts — the build screen of one set of requirements: how far it is, whether anything needs the
// owner, and three views of its files.

import { confirmDialog } from '@shared';
import { api } from './api.js';
import { h, replace, type Child } from './dom.js';
import { ago, bar, counted, durationText, legend, workHead, statusCard, symbolButton, type Share } from './bits.js';
import { VIEWS, STATE_TONE, STATE_WORD, boardView, checklistView, doneCount, seatsView, type ViewName } from './buildviews.js';
import { Dialog, logBody, projectBody, requirementsBody, taskBody } from './dialogs.js';
import type { AgentflowEvent } from './events.js';
import { bringBack, builtBy, chooseNode, lentButton, lentLine } from './lentbuild.js';
import { Page } from './page.js';
import { ProjectSettings } from './projectsettings.js';
import { go } from './route.js';
import { giveUpWork, removeProject } from './removing.js';
import { watchOutput, watchSeat } from './watch.js';
import { workApi, type BuildView, type FileState, type Need, type Phase } from './workapi.js';

const VIEW_KEY = 'agentflow:build-view';
const ORDER: FileState[] = ['done', 'writing', 'checking', 'held', 'account', 'waiting'];
const PLANNING: Phase[] = ['documents', 'reading', 'questions', 'planning', 'review'];

/** sharesOf counts the files in each state, for the bar and its legend. */
export function sharesOf(view: BuildView): Share[] {
  const out: Share[] = [];
  for (const state of ORDER) {
    let count = 0;
    for (const file of view.files) if (file.state === state) count++;
    out.push({ tone: STATE_TONE[state], count, label: STATE_WORD[state] });
  }
  return out;
}

export interface Headline {
  kind: 'fine' | 'needs' | 'waits';
  head: string;
  text: Child[];
}

function lastProgress(view: BuildView): Child[] {
  return view.last_progress ? [' Last progress ', ago(view.last_progress), '.'] : [];
}

function timeLeft(view: BuildView): string {
  return view.minutes_left > 0 ? `About ${durationText(view.minutes_left)} left.` : 'No estimate yet.';
}

const PLAN_HEADS: Partial<Record<Phase, string>> = {
  reading: 'Reading your requirements.',
  planning: 'Writing the plan.',
  review: 'The plan is being reviewed.',
};

/** planHeadline says how the planning stands, for as long as there is nothing to build. */
function planHeadline(view: BuildView): Headline {
  if (view.phase === 'documents') return { kind: 'needs', head: 'AF needs your requirements.', text: ['Open the requirements to add or agree to them.'] };
  if (view.needs.length > 0) return { kind: 'needs', head: needsHead(view.needs), text: [needsText(view.needs)] };
  const head = PLAN_HEADS[view.phase] ?? 'Planning.';
  if (view.waiting) return { kind: 'waits', head, text: [`${view.waiting} `, ...lastProgress(view)] };
  return { kind: 'fine', head, text: [timeLeft(view), ...lastProgress(view), h('br'), 'Building starts by itself when the plan has passed its review.'] };
}

/** headline says how the build stands and whether the owner is needed. */
export function headline(view: BuildView): Headline {
  if (PLANNING.includes(view.phase)) return planHeadline(view);
  const files = `${doneCount(view.files)} of ${counted(view.files.length, 'file')} finished.`;
  if (view.phase === 'done') return { kind: 'fine', head: 'Finished. The program is built and merged.', text: [finishedText(view)] };
  if (view.needs.length > 0) return { kind: 'needs', head: `${view.percent}% done. ${needsHead(view.needs)}`, text: [needsText(view.needs), ...lastProgress(view)] };
  const lent = lentLine(view);
  if (lent) return { kind: 'waits', head: lent.head, text: [lent.text, h('br'), files] };
  if (view.phase === 'paused') return { kind: 'waits', head: `Paused at ${view.percent}%.`, text: ["Press Resume when you're ready."] };
  if (view.phase === 'queued') return { kind: 'waits', head: 'Ready to build. It has not started.', text: [files] };
  if (view.phase === 'stopped') return { kind: 'needs', head: 'This work has stopped.', text: [files] };
  if (view.files.some(waitsForAccount)) {
    return { kind: 'waits', head: `${view.percent}% done. Some work waits for an account.`, text: ['AF asks it again by itself and carries on when it answers. ', timeLeft(view), ...lastProgress(view)] };
  }
  if (view.waiting) return { kind: 'waits', head: `${view.percent}% done. Nothing needs you.`, text: [view.waiting, h('br'), files] };
  if (view.step) return { kind: 'fine', head: 'Every file is finished. Nothing needs you.', text: [`${view.step} `, ...lastProgress(view), h('br'), 'What a check finds missing is built by itself. You can go to bed.'] };
  return { kind: 'fine', head: `${view.percent}% done. Nothing needs you.`, text: [builtBy(view), timeLeft(view), ...lastProgress(view), h('br'), `${files} You can go to bed.`] };
}

function waitsForAccount(file: { state: FileState }): boolean {
  return file.state === 'account';
}

function needsHead(needs: Need[]): string {
  return needs.length === 1 ? 'One thing needs you.' : `${needs.length} things need you.`;
}

function needsText(needs: Need[]): string {
  const texts: string[] = [];
  for (const need of needs) texts.push(asSentence(need.message));
  return texts.join(' ');
}

function asSentence(text: string): string {
  return /[.!?]$/.test(text) ? text : `${text}.`;
}

function finishedText(view: BuildView): string {
  const all = `All ${counted(view.files.length, 'file')} done.`;
  if (!view.finished || !view.started) return all;
  return `${all} Finished at ${new Date(view.finished).toLocaleString()}, after ${durationText(Math.round((view.finished - view.started) / 60_000))}.`;
}

/** viewNamed is the view of a name, the board when there is none of it. */
function viewNamed(name: unknown): ViewName {
  return name === 'checklist' || name === 'seats' ? name : 'board';
}

/** firstView is the view this browser showed last, or else the one of the settings. */
async function firstView(): Promise<ViewName> {
  const last = localStorage.getItem(VIEW_KEY);
  if (last) return viewNamed(last);
  try {
    return viewNamed(await workApi.firstView());
  } catch {
    return 'board'; // the build is shown even when the settings cannot be read
  }
}

export class BuildPage extends Page {
  private view: BuildView | null = null;
  private shown: ViewName | null = null;

  constructor(private readonly project: string, private effort: number) {
    super();
  }

  protected concerns(ev: AgentflowEvent): boolean {
    return !('project' in ev) || ev.project === this.project;
  }

  protected async load(): Promise<unknown> {
    if (!this.effort) this.effort = await newestEffort(this.project);
    if (!this.shown) this.shown = await firstView();
    this.view = await workApi.build(this.project, this.effort);
    return this.view;
  }

  protected draw(host: HTMLElement): void {
    const view = this.view;
    if (!view) return;
    const line = headline(view);
    const head = workHead(this.project, view.title, symbolButton('doc', 'Requirements and plan', 'documents'), symbolButton('gear', 'This project', 'project'),
      symbolButton('log', 'Build log', 'log'), lentButton(view), this.runButton(view));
    if (PLANNING.includes(view.phase)) {
      replace(host, head, statusCard(line.kind, line.head, line.text, this.wizardButton(view)));
      return;
    }
    const shares = sharesOf(view);
    replace(host, head, statusCard(line.kind, line.head, line.text, bar(shares), legend(shares), this.wizardButton(view), checkButton(view)), this.tabs(), this.body(view));
  }

  private runButton(view: BuildView): Child {
    if (view.node) return null; // the other node runs it
    if (view.phase === 'building') return symbolButton('pause', 'Pause', 'pause');
    if (view.phase === 'paused' || view.phase === 'queued') return symbolButton('start', view.phase === 'paused' ? 'Resume' : 'Start', 'start', { primary: true });
    return null;
  }

  private wizardButton(view: BuildView): Child {
    if (!PLANNING.includes(view.phase) && !view.needs.some(needsAnswers)) return null;
    return h('p', {}, symbolButton('next', 'Open the requirements', 'requirements', { word: 'Open the requirements', primary: true }));
  }

  private tabs(): HTMLElement {
    const bar = h('div', { class: 'ui-tabs', attrs: { role: 'tablist' } });
    for (const [name, label] of VIEWS) {
      bar.appendChild(h('button', { class: 'ui-tab', text: label, attrs: { type: 'button', role: 'tab', 'aria-selected': String(name === this.shown), 'data-do': 'view', 'data-view': name } }));
    }
    return bar;
  }

  private body(view: BuildView): HTMLElement {
    if (this.shown === 'checklist') return checklistView(view.files);
    if (this.shown === 'seats') return seatsView(view.files);
    return boardView(view.files);
  }

  protected async press(action: string, el: HTMLElement): Promise<void> {
    switch (action) {
      case 'view': this.pick(el.getAttribute('data-view') as ViewName); break;
      case 'watch': watchSeat(el.getAttribute('data-seat') ?? ''); break;
      case 'output': watchOutput(Number(el.getAttribute('data-stage')), `${el.getAttribute('data-task')}: ${el.getAttribute('data-seat')}`); break;
      case 'task': await this.showTask(el.getAttribute('data-task') ?? ''); break;
      case 'documents': await this.showDocuments(); break;
      case 'project': await this.showProject(); break;
      case 'log': new Dialog('Build log', logBody(await workApi.log(this.project, this.effort))); break;
      case 'requirements': go('requirements', this.project, this.effort); break;
      case 'pause': await this.pause(); break;
      case 'check-again': await workApi.checkAgain(this.project, this.effort); await this.refresh(); break;
      case 'lend': if (this.view) chooseNode(this.view, this.refresh.bind(this)); break;
      case 'bring-back': if (this.view && await bringBack(this.view)) await this.refresh(); break;
      case 'start': await api.run(this.project, 'start'); await this.refresh(); break;
      case 'retry': await api.retryTask(this.project, this.effort, el.getAttribute('data-task') ?? '', false); await this.refresh(); break;
      case 'edit-project': void new ProjectSettings(await api.project(this.project)); break;
      case 'give-up': if (await giveUpWork(this.project, this.effort, this.view?.title ?? '')) go('projects'); break;
      case 'remove-project': if (await removeProject(this.project)) go('projects'); break;
    }
  }

  private pick(view: ViewName): void {
    this.shown = view;
    localStorage.setItem(VIEW_KEY, view);
    this.redraw();
  }

  private async pause(): Promise<void> {
    const yes = await confirmDialog('Work that is running finishes. Nothing new starts until you press Resume.', { title: 'Pause this build?', confirmLabel: 'Pause', cancelLabel: 'Keep building' });
    if (!yes) return;
    await api.run(this.project, 'pause');
    await this.refresh();
  }

  private async showTask(key: string): Promise<void> {
    const task = await api.task(this.project, this.effort, key);
    const held = this.view?.files.some(isHeld, key) ?? false;
    new Dialog(task.title, taskBody(task, held), this.press.bind(this));
  }

  private async showDocuments(): Promise<void> {
    const [frd, plan] = await Promise.all([workApi.requirements(this.project, this.effort), workApi.plan(this.project, this.effort)]);
    new Dialog('Requirements and plan', requirementsBody(frd.json, plan));
  }

  private async showProject(): Promise<void> {
    new Dialog(this.project, projectBody(await api.project(this.project), this.view?.phase !== 'done'), this.press.bind(this));
  }
}

/** checkButton runs the last checks again on finished work that one of them held back. */
function checkButton(view: BuildView): Child {
  if (!view.needs.some(heldBack)) return null;
  return h('p', {}, symbolButton('retry', 'Run the last checks again', 'check-again', { word: 'Check again', primary: true }));
}

function heldBack(need: Need): boolean {
  return need.kind === 'release';
}

function needsAnswers(need: Need): boolean {
  return need.kind === 'questions';
}

function isHeld(this: string, file: { task: string; state: FileState }): boolean {
  return file.task === this && file.state === 'held';
}

/** newestEffort is the effort a project's page opens when none is named. */
async function newestEffort(project: string): Promise<number> {
  const efforts = await api.efforts(project);
  return efforts.length > 0 ? efforts[0].id : 0;
}
