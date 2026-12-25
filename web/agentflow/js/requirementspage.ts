// requirementspage.ts — from requirements documents to an agreed set: add them, answer what AF asks about
// them one at a time, and wait for the plan and its review. Building then starts by itself (P1).

import { confirmDialog, showToast } from '@shared';
import { api, ApiError, type ProjectView } from './api.js';
import { h, replace, type Child } from './dom.js';
import { ago, bar, counted, durationText, workHead, statusCard, symbolButton } from './bits.js';
import { Dialog, dialogButtons } from './dialogs.js';
import { pickDirectory } from './dirpicker.js';
import type { AgentflowEvent } from './events.js';
import { Page } from './page.js';
import { changesBody, documentPane, nextOpen, openQuestions, ownWordsKey, questionCard, questionList, settledCount } from './questioncard.js';
import { workerButton } from './buildviews.js';
import { giveUpWork } from './removing.js';
import { go } from './route.js';
import { openWorker } from './watch.js';
import { workApi, type Answer, type BuildView, type FrdDocument, type Phase, type Question } from './workapi.js';

const STEPS = ['Documents', 'Questions', 'Plan', 'Plan review', 'Build'];
const STEP_OF: Record<Phase, number> = { documents: 0, reading: 1, questions: 1, planning: 2, review: 3, queued: 4, building: 4, paused: 4, stopped: 4, done: 4 };

interface AddedDocument {
  name: string;
  text: string;
}

/** projectName makes a project's name from its folder's name. */
export function projectName(folder: string): string {
  const name = folder.replace(/\/+$/, '').split('/').pop() ?? '';
  return name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
}

/** titleOf is the first heading of a document, or its file name. */
export function titleOf(doc: AddedDocument): string {
  const heading = /^#\s+(.+)$/m.exec(doc.text);
  return heading ? heading[1].trim() : doc.name.replace(/\.[^.]+$/, '');
}

export class RequirementsPage extends Page {
  private documents: AddedDocument[] = [];
  private folder = '';
  private view: BuildView | null = null;
  private questions: Question[] = [];
  private frd: FrdDocument = {};
  private current = 0;
  private beside = false;
  private sending = false;
  protected readonly hears = ['click', 'input', 'change'];

  constructor(private project: string, private effort: number) {
    super();
  }

  handleEvent(ev: Event): void {
    if (ev.type === 'change') void this.addFiles(ev.target as HTMLInputElement);
    else super.handleEvent(ev);
  }

  protected concerns(ev: AgentflowEvent): boolean {
    return !('project' in ev) || ev.project === this.project;
  }

  protected async load(): Promise<unknown> {
    if (this.project && !this.folder) this.folder = (await api.project(this.project)).repo_path;
    if (!this.effort) return ['new', this.folder];
    this.view = await workApi.build(this.project, this.effort);
    if (this.view.phase === 'documents') return this.view;
    [this.questions, this.frd] = await Promise.all([workApi.questions(this.project, this.effort), this.loadRequirements()]);
    this.pickQuestion();
    return [this.view, this.questions, this.frd];
  }

  private async loadRequirements(): Promise<FrdDocument> {
    return (await workApi.requirements(this.project, this.effort)).json;
  }

  /** pickQuestion moves to the next open question once the one on show needs nothing more. */
  private pickQuestion(): void {
    const shown = this.shownQuestion();
    if (!shown || shown.state !== 'open') this.current = nextOpen(this.questions, this.current) || this.current || (this.questions[0]?.id ?? 0);
  }

  private shownQuestion(): Question | undefined {
    for (const question of this.questions) if (question.id === this.current) return question;
    return undefined;
  }

  protected draw(host: HTMLElement): void {
    const asking = this.view?.phase === 'questions';
    host.classList?.toggle('wide-page', asking && this.beside);
    const show = asking ? symbolButton('doc', this.beside ? 'Hide the document' : 'Show the document', 'beside', { pressed: this.beside }) : null;
    const drop = this.effort ? symbolButton('trash', 'Give up these requirements', 'give-up') : null;
    replace(host, workHead(this.project || 'New project', this.view?.title ?? '', show, drop), this.steps(), ...this.body());
  }

  private steps(): HTMLElement {
    const at = stepOf(this.view);
    const el = h('div', { class: 'ui-steps' });
    for (let n = 0; n < STEPS.length; n++) {
      const state = n < at ? ' ui-step-done' : n === at ? ' ui-step-now' : '';
      el.appendChild(h('span', { class: `ui-step${state}`, text: STEPS[n] }));
    }
    return el;
  }

  private body(): HTMLElement[] {
    const view = this.view;
    if (!view || view.phase === 'documents') return [this.documentsCard()];
    if (view.phase === 'questions') return this.questionBody();
    return [phaseCard(view, this.questions)];
  }

  private documentsCard(): HTMLElement {
    const list = h('ul', { class: 'ui-queue-list' });
    this.documents.forEach(addDocumentRow, list);
    const folder = this.project ? null : symbolButton('folder', 'Choose a folder', 'folder');
    const files = h('input', { attrs: { type: 'file', multiple: true, accept: '.md,.markdown,.txt,text/markdown,text/plain', hidden: true } });
    const add = h('label', { class: 'ui-modal-btn', attrs: { title: 'Add files' } }, 'Add files', files);
    const ready = this.documents.length > 0 && this.folder !== '' && !this.sending;
    return statusCard('fine', 'Add your requirements.',
      ['Your FRD, and any other document that goes with it, in Markdown or plain text. AF reads them and asks you about anything it cannot build from. Nothing is built before you have agreed.'],
      list,
      h('p', { class: 'button-row' }, 'Code goes in ', this.folder ? h('code', { text: this.folder }) : h('span', { class: 'ui-tile-note', text: 'no folder chosen yet' }), folder),
      this.project ? null : h('p', { class: 'ui-tile-note', text: 'The models that build it do not run on this computer, so they see this folder.' }),
      h('div', { class: 'button-row' }, add, symbolButton('start', 'Read them', 'read', { word: this.sending ? 'Reading…' : 'Read them', primary: true, disabled: !ready })));
  }

  private questionBody(): HTMLElement[] {
    const total = this.questions.length;
    const settled = settledCount(this.questions);
    const open = openQuestions(this.questions).length;
    const headline = open > 0 ? `${counted(open, 'thing')} to clear up before anything is built.` : `Writing ${counted(total - settled, 'answer')} into your requirements.`;
    const card = statusCard(open > 0 ? 'needs' : 'fine', headline,
      [open > 0 ? 'Your answers are saved as you go, so you can stop and come back.' : 'You can leave: the Projects page says when there is something to read again.'],
      bar([{ tone: 'good', count: settled, label: 'Settled' }, { tone: 'idle', count: total - settled, label: 'Open' }], true));
    const shown = this.shownQuestion();
    const side = h('div', { class: 'question-side' },
      shown ? questionCard(shown, this.questions, this.typedIn(ownWordsKey(shown.id))) : null, questionList(this.questions, this.current));
    return [card, h('div', { class: 'question-cols' }, this.beside ? documentPane(this.frd, this.questions, shown) : null, side)];
  }

  protected async press(action: string, el: HTMLElement): Promise<void> {
    switch (action) {
      case 'folder': await this.chooseFolder(); break;
      case 'remove-file': this.documents.splice(Number(el.getAttribute('data-n')), 1); this.redraw(); break;
      case 'read': await this.read(); break;
      case 'beside': this.beside = !this.beside; this.redraw(); break;
      case 'question': this.current = Number(el.getAttribute('data-id')); this.redraw(); break;
      case 'later': this.current = nextOpen(this.questions, this.current); this.redraw(); break;
      case 'accept': await this.answer({ accept: true }); break;
      case 'keep': await this.answer({ keep: true }); break;
      case 'own-words': await this.sendOwnWords(); break;
      case 'changes': new Dialog('What changed', h('div', {}, changesBody(this.questions), dialogButtons())); break;
      case 'plan-again': await api.generatePlan(this.project, this.effort); await this.refresh(); break;
      case 'give-up': if (await giveUpWork(this.project, this.effort, this.view?.title ?? '')) go('projects'); break;
      case 'watch':
      case 'output': openWorker(el); break;
      case 'watch-build': go('build', this.project, this.effort); break;
    }
  }

  private async answer(answer: Answer): Promise<void> {
    const question = this.current;
    this.questions = await workApi.answer(this.project, this.effort, question, answer);
    this.forget(ownWordsKey(question));
    this.pickQuestion();
    this.redraw();
    void this.refresh();
  }

  private async sendOwnWords(): Promise<void> {
    const text = this.typedIn(ownWordsKey(this.current)).trim();
    if (text) await this.answer({ text });
    else showToast('Type your answer first.');
  }

  private async addFiles(input: HTMLInputElement): Promise<void> {
    for (const file of input.files ?? []) this.documents.push({ name: file.name, text: await file.text() });
    this.redraw();
  }

  private async chooseFolder(): Promise<void> {
    const folder = await pickDirectory(this.folder || folderOfProjects(await api.projects()));
    if (folder) this.folder = folder;
    this.redraw();
  }

  /** read hands the documents over: it makes the project if there is none, and AF starts reading. */
  private async read(): Promise<void> {
    this.sending = true;
    this.redraw();
    try {
      if (!this.project && !(await this.makeProject())) return;
      if (!this.effort) this.effort = (await api.createEffort(this.project, titleOf(this.documents[0]), false)).id;
      await workApi.putRequirements(this.project, this.effort, this.documents.map(textOf).join('\n\n'));
      await workApi.agree(this.project, this.effort);
      go('requirements', this.project, this.effort);
    } catch {
      // The request has shown what is wrong; the documents stay so that they can be sent again.
    } finally {
      this.sending = false;
      this.redraw();
    }
  }

  /** readInto hands over documents for a folder without the page being filled in by hand. */
  async readInto(folder: string, documents: AddedDocument[]): Promise<void> {
    this.folder = folder;
    this.documents = documents;
    await this.read();
  }

  /** makeProject finds the project of the chosen folder, or makes one. */
  private async makeProject(): Promise<boolean> {
    const known = projectIn(await api.projects(), this.folder);
    if (known !== '') {
      this.project = known;
      return true;
    }
    const input = { slug: projectName(this.folder), repo_path: this.folder, model_scope: 'any', set_up: true };
    try {
      await api.createProject(input, { quiet: true });
    } catch (err) {
      if (!isNoRepository(err)) {
        showToast(err instanceof Error ? err.message : String(err), 'error');
        return false;
      }
      if (!(await confirmDialog(`${this.folder} has no git history yet. AF needs one to keep its work apart from yours.`, { title: 'Start one?', confirmLabel: 'Start one' }))) return false;
      await api.gitInit(this.folder);
      await api.createProject(input);
    }
    this.project = input.slug;
    return true;
  }
}

/** folderOfProjects is the folder that holds the first project, a likely place for the next one. */
export function folderOfProjects(projects: ProjectView[]): string {
  if (projects.length === 0) return '';
  const path = withoutSlash(projects[0].repo_path);
  return path.slice(0, path.lastIndexOf('/')) || '/';
}

/** projectIn is the name of the project whose code lives in a folder, '' when there is none. */
function projectIn(projects: ProjectView[], folder: string): string {
  for (const project of projects) if (withoutSlash(project.repo_path) === withoutSlash(folder)) return project.slug;
  return '';
}

function withoutSlash(path: string): string {
  return path.length > 1 && path.endsWith('/') ? path.slice(0, -1) : path;
}

function isNoRepository(err: unknown): boolean {
  return err instanceof ApiError && err.field === 'repo_path' && /git repository/i.test(err.message);
}

function textOf(doc: AddedDocument): string {
  return doc.text;
}

function addDocumentRow(this: HTMLElement, doc: AddedDocument, n: number): void {
  this.appendChild(h('li', { class: 'ui-queue-row' }, h('span', { class: 'ui-queue-name', text: doc.name }), symbolButton('trash', 'Remove', 'remove-file', { data: { n } })));
}

function lastProgress(view: BuildView): Child[] {
  const left = view.minutes_left > 0 ? `About ${durationText(view.minutes_left)} left. ` : '';
  return view.last_progress ? [left, 'Last progress ', ago(view.last_progress), '.'] : [left];
}

/** stepOf is the step the page stands at. Requirements that wait behind another build have no plan yet. */
function stepOf(view: BuildView | null): number {
  if (view?.phase === 'queued' && view.waiting) return STEP_OF.planning;
  return STEP_OF[view?.phase ?? 'documents'];
}

/** phaseCard says what AF is doing while the owner has nothing to answer. */
export function phaseCard(view: BuildView, questions: Question[]): HTMLElement {
  const changes = questions.length > 0 ? symbolButton('log', 'Show what changed', 'changes', { word: 'What changed' }) : null;
  const buttons = h('div', { class: 'button-row' }, workerButton(view), changes);
  if (view.phase === 'reading') {
    if (settledCount(questions) < questions.length) return statusCard('fine', 'Writing it the way you said.', lastProgress(view), buttons);
    return statusCard('fine', 'Reading your requirements.', [...lastProgress(view), h('br'), 'You can leave: the Projects page says when there are questions.'], buttons);
  }
  if (view.phase === 'planning') return statusCard('waits', "Your requirements are agreed. Don't go yet.", [view.waiting ?? 'Writing the plan. ', ...lastProgress(view), h('br'), 'The plan is reviewed next, and that can turn up something only you can settle.'], buttons);
  if (view.phase === 'review') return statusCard('waits', view.waiting ? 'The plan review is waiting.' : "Don't go yet: the plan is being reviewed.", [view.waiting ? `${view.waiting} ` : '', ...lastProgress(view)], buttons);
  if (view.phase === 'stopped') return statusCard('needs', 'Planning has stopped.', [view.needs[0]?.message ?? view.waiting ?? ''], h('div', { class: 'button-row' }, symbolButton('retry', 'Plan again', 'plan-again', { word: 'Plan again', primary: true }), changes));
  if (view.phase === 'queued' && view.waiting) return statusCard('fine', 'Your requirements are clear. You can go.', [view.waiting], buttons);
  buttons.prepend(symbolButton('view', 'Watch the build', 'watch-build', { word: 'Watch the build', primary: true }));
  return statusCard('fine', 'The plan passed its review. Building starts by itself.', ['You can go to bed.'], buttons);
}
