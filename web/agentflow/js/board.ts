// board.ts — the Board sub-tab (AT9, GIT4, UI3): the task board in the
// existing console layout. A progress header with the run controls, the task
// list with status chips, a detail pane with the attempts (VerifyReport,
// reviewer issues, waiting reason, backend and model), the slide-in
// #stream-panel for live stage output, the halted-task actions (retry, edit,
// override, abandon, each behind a confirmation) and, once the effort is
// complete, the git commands for the human to run. Everything from the server
// or the models is placed with h(), so it is text.

import { withPeerVisibility } from './peer-visibility.js';
import { autosave } from './autosave.js';
import { confirmDialog, copyText, showToast } from '@shared';
import { api, ApiError, type Attempt, type EffortView, type GitCommands, type Stage, type TaskDef, type TaskDetail, type TaskView } from './api.js';
import { chooseEffort, effortBar } from './current.js';
import { budgetBar } from './effort-settings.js';
import { effortCleanup } from './effort-cleanup.js';
import { chip, h, replace, statusKey, type Child } from './dom.js';
import { isTransient, startPoll, subscribe, type AgentflowEvent } from './events.js';
import { FormErrors, badge, button, checkbox, type ToggleEl, fieldRow, selectInput, textArea, textInput } from './forms.js';
import { mergeCard } from './merge-card.js';
import { buttonsFor, progressText } from './overview.js';
import { defaultYoloDeps, type YoloDeps } from './yolo.js';
import { StreamPanel, defaultStreamDeps, type StreamDeps } from './stream.js';

export type BoardDeps = Pick<
  typeof api,
  'project' | 'efforts' | 'tasks' | 'task' | 'run' | 'retryTask' | 'editTask' | 'overrideTask' | 'abandonEffort' | 'gitCommands' |
    'reviewDrySpell' | 'reviewDrySpellEffort' | 'drySpell'
> & Partial<Pick<typeof api, 'applyResolution'>> & {
  confirm(message: string, confirmLabel?: string): Promise<boolean>;
  copy(text: string): void;
  notify(message: string): void;
};

export const defaultBoardDeps = (): BoardDeps => ({
  project: api.project,
  efforts: api.efforts,
  tasks: api.tasks,
  task: api.task,
  run: api.run,
  retryTask: api.retryTask,
  applyResolution: api.applyResolution,
  editTask: api.editTask,
  overrideTask: api.overrideTask,
  abandonEffort: api.abandonEffort,
  reviewDrySpell: api.reviewDrySpell,
  reviewDrySpellEffort: api.reviewDrySpellEffort,
  drySpell: api.drySpell,
  gitCommands: api.gitCommands,
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
  copy: (t) => void copyText(t),
  notify: (m) => void showToast(m, 'success'),
});

type Rec = Record<string, unknown>;
const rec = (v: unknown): Rec => (v && typeof v === 'object' ? (v as Rec) : {});
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.map((x) => String(x)) : []);

/** counts is the progress map (total plus a count per status) for a task list. */
export function counts(tasks: TaskView[]): Record<string, number> {
  const out: Record<string, number> = { total: tasks.length };
  for (const t of tasks) out[t.status] = (out[t.status] ?? 0) + 1;
  return out;
}

/** The stage of an attempt that carries a given role's parsed output. */
const stageOf = (a: Attempt, role: string): Stage | undefined => a.stages.filter((s) => s.role === role).pop();

function block(title: string, ...children: Child[]): HTMLElement {
  return h('div', { class: 'detail-section' }, h('h4', { text: title }), ...children);
}

const mono = (text: string): HTMLElement => h('pre', { class: 'detail-mono', text });
const bullets = (items: string[]): HTMLElement => h('ul', { class: 'plan-review-notes' }, ...items.map((i) => h('li', { text: i })));

/** renderVerify shows a VerifyReport. */
export function renderVerify(parsed: unknown): HTMLElement {
  const r = rec(parsed);
  const checks = Array.isArray(r.checks) ? (r.checks as Rec[]) : [];
  return h('div', { attrs: { 'data-role': 'verify-report' } },
    h('div', { class: 'row-actions' }, chip(r.pass === false ? 'failed' : 'passed'), h('span', { class: 'field-hint', text: `${checks.length} check${checks.length === 1 ? '' : 's'}` })),
    checks.length ? h('ul', { class: 'plan-review-notes' }, ...checks.map((c) =>
      h('li', {}, h('strong', { text: String(c.name ?? '') }), ` ${c.pass ? 'passed' : 'failed'}`, c.detail ? ` — ${String(c.detail)}` : null))) : null,
    strs(r.new_failures).length ? block('New failures', bullets(strs(r.new_failures))) : null,
    strs(r.baseline_failures).length ? block('Baseline failures', bullets(strs(r.baseline_failures))) : null,
    strs(r.warnings).length ? block('Warnings', bullets(strs(r.warnings))) : null);
}

/** renderReviewOut shows a task reviewer's verdict, summary and issues. */
export function renderReviewOut(parsed: unknown): HTMLElement {
  const r = rec(parsed);
  const issues = Array.isArray(r.issues) ? (r.issues as Rec[]) : [];
  return h('div', { attrs: { 'data-role': 'reviewer-report' } },
    h('div', { class: 'row-actions' }, r.verdict ? chip(String(r.verdict)) : null),
    r.summary ? h('p', { text: String(r.summary) }) : null,
    issues.length ? h('ul', { class: 'plan-review-notes' }, ...issues.map((i) =>
      h('li', {}, h('strong', { text: String(i.severity ?? '') }), ` ${String(i.description ?? '')}`, i.file ? ` (${String(i.file)}${i.line ? ':' + String(i.line) : ''})` : null))) : null,
    r.repair_prompt ? block('Repair prompt', mono(String(r.repair_prompt))) : null,
    r.blocked ? h('p', { text: `Blocked: ${String(r.blocked)}` }) : null);
}

export class Board {
  efforts: EffortView[] = [];
  current: EffortView | undefined;
  tasks: TaskView[] = [];
  selected = '';
  detail: TaskDetail | null = null;
  /** runState is the LIVE state (project.run_state); the effort's persisted run_state is only a hint. */
  runState = 'stopped';
  /** stopReason is why the system stopped the run ("budget"), else empty. */
  stopReason = '';
  git: GitCommands | null = null;
  private editing = false;
  private readonly header = h('div');
  private readonly left = h('div', { class: 'console-left' });
  private readonly detailHost = h('div', { class: 'board-detail-slot' });
  private readonly body = h('div', { class: 'console-body' }, this.left, this.detailHost);
  private headerKey = '';
  private taskKey = '';
  private detailKey = '';
  private detailEl: HTMLElement | null = null;
  private reasonEl: HTMLTextAreaElement | null = null;
  private cleanEl: ToggleEl | null = null;
  private actionEls: HTMLSelectElement[] = [];
  private fresh = true; // rebuild the detail pane on the next render
  private stateSeq = 0; // bumped by run-state events so a slower fetch cannot overwrite them
  private gitFailed: number | null = null; // effort id whose git commands failed
  private loaded = false;
  private stream: StreamPanel;
  private off: (() => void) | null = null;
  private stopPoll: (() => void) | null = null;
  private errors = new FormErrors();

  constructor(private host: HTMLElement, private panel: HTMLElement, private slug: string, private deps: BoardDeps, streamDeps: StreamDeps, private yolo: YoloDeps = defaultYoloDeps()) {
    this.stream = new StreamPanel(panel, streamDeps);
  }

  mount(): () => void {
    this.off = subscribe((ev: AgentflowEvent) => this.handle(ev));
    this.stopPoll = startPoll(() => isTransient(this.current?.status) ||
      (this.runState === 'running' && this.current?.run_state === 'running'), () => this.refresh());
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
      this.stream.close();
    };
  }

  /** handle applies one stream event: a run-state change shows at once, the rest refetch. */
  handle(ev: AgentflowEvent): void {
    if (ev.type === 'state.changed') {
      void this.refresh();
    } else if (ev.type === 'project.run_state' && ev.project === this.slug) {
      this.stateSeq++;
      this.runState = ev.state;
      if (ev.state !== 'stopped') this.stopReason = '';
      this.render();
      void this.refresh();
    } else if ((ev.type === 'effort.update' || ev.type === 'task.update' || ev.type === 'project.update') && ev.project === this.slug) {
      void this.refresh();
    }
  }

  async load(): Promise<void> {
    try {
      this.efforts = await this.deps.efforts(this.slug);
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    this.selected = '';
    this.detail = null;
    this.git = null;
    this.fresh = true;
    this.stream.close();
    await this.refresh();
  }

  /** refresh refetches the efforts, the task list and the open task. */
  async refresh(): Promise<void> {
    const seq = this.stateSeq;
    try {
      const live = await this.deps.project(this.slug);
      if (seq === this.stateSeq) {
        this.runState = live.run_state;
        this.stopReason = live.stop_reason ?? '';
      }
    } catch {
      // keep the last known live state
    }
    try {
      this.efforts = await this.deps.efforts(this.slug);
      this.current = this.efforts.find((e) => e.id === this.current?.id) ?? chooseEffort(this.slug, this.efforts);
      this.loaded = true;
      const ef = this.current;
      this.tasks = ef ? await this.deps.tasks(this.slug, ef.id) : [];
      const key = this.selected;
      if (ef && key && this.tasks.some((t) => t.key === key)) {
        const detail = await this.deps.task(this.slug, ef.id, key);
        if (this.selected === key && this.current?.id === ef.id) this.detail = detail;
      }
      if (ef?.status === 'complete' && !ef.release && !this.git && this.gitFailed !== ef.id) {
        try {
          this.git = await this.deps.gitCommands(this.slug, ef.id, { quiet: true });
        } catch {
          this.gitFailed = ef.id;
        }
      }
    } catch {
      // apiFetch already told the user; keep what is shown.
    }
    this.render();
  }

  async select(key: string): Promise<void> {
    const ef = this.current;
    if (!ef) return;
    this.selected = key;
    this.editing = false;
    this.fresh = true;
    try {
      const detail = await this.deps.task(this.slug, ef.id, key);
      if (this.selected !== key || this.current?.id !== ef.id) return;
      this.detail = detail;
    } catch {
      return;
    }
    this.render();
  }

  private async control(op: Parameters<typeof api.run>[1]): Promise<void> {
    if (op === 'stop' && !(await this.deps.confirm(`Stop ${this.slug}? Running stages are cancelled.`, 'Stop'))) return;
    try {
      await this.deps.run(this.slug, op);
    } catch {
      return;
    }
    await this.refresh();
  }

  // ─── Halted-task actions (AT9) ───────────────────────────────────────────

  private async retry(key: string, clean: boolean): Promise<void> {
    const ef = this.current;
    if (!ef || !(await this.deps.confirm(`Retry ${key}? Its attempt counters are reset${clean ? ' and its worktree is recreated clean' : ''}.`, 'Retry'))) return;
    try {
      await this.deps.retryTask(this.slug, ef.id, key, clean);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(`Retrying ${key}`);
    await this.refresh();
  }

  private async applyAdvice(key: string): Promise<void> {
    const ef = this.current;
    const apply = this.deps.applyResolution;
    if (!ef || !apply || !(await this.deps.confirm(`Apply the resolver's advice to ${key} and retry it in the same worktree?`, 'Apply'))) return;
    try {
      await apply(this.slug, ef.id, key);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(`Applied the resolver's advice to ${key}`);
    await this.refresh();
  }

  private async override(key: string, reason: string, action?: string): Promise<void> {
    const ef = this.current;
    if (!ef) return;
    if (reason.trim() === '') {
      this.errors.show(new ApiError(400, 'A reason is required', 'reason'));
      return;
    }
    const fromEls = this.actionEls.map((el) => el.value).find((v) => v.trim() !== '') ?? '';
    const chosen = (action && action.trim() !== '' ? action : fromEls).trim();
    const confirmMsg = chosen === 'cancel'
      ? `Cancel the override for ${key}? No task state changes.`
      : chosen === 'deliver'
        ? `Submit ${key}'s verified work for merge?`
        : `Mark ${key} as passed without a passing attempt? The reason is recorded.`;
    if (!(await this.deps.confirm(confirmMsg, 'Override'))) return;
    try {
      await this.deps.overrideTask(this.slug, ef.id, key, reason.trim(), chosen);
    } catch {
      return;
    }
    this.fresh = true;
    if (chosen === 'deliver') {
      this.deps.notify(`The merge was queued for ${key}.`);
    } else if (chosen !== 'cancel') {
      this.deps.notify(`Overrode ${key}`);
    }
    await this.refresh();
  }

  private async abandon(): Promise<void> {
    const ef = this.current;
    if (!ef || !(await this.deps.confirm(`Abandon effort #${ef.id}? It ends the effort; its tasks and history stay for reference.`, 'Abandon'))) return;
    try {
      await this.deps.abandonEffort(this.slug, ef.id);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify('Effort abandoned');
    await this.refresh();
  }

  private async reviewDrySpell(action: 'continue' | 'hold'): Promise<void> {
    const ef = this.current;
    const call = this.deps.reviewDrySpell ?? this.deps.reviewDrySpellEffort ?? this.deps.drySpell;
    if (!ef || !call) return;
    try {
      await call(this.slug, ef.id, action);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(action === 'continue' ? 'Continuing with a weaker review' : 'Holding for another family');
    await this.refresh();
  }

  /** saveEdit stores an edited task. An approved queue stays approved and a run goes on, so the edit needs no second approval. The form stays as it is. */
  private async saveEdit(def: TaskDef): Promise<boolean> {
    const ef = this.current;
    if (!ef) return false;
    this.errors.clear();
    try {
      await this.deps.editTask(this.slug, ef.id, def.key, def, { quiet: true });
    } catch (err) {
      this.errors.show(err);
      return false;
    }
    this.deps.notify(`Saved ${def.key}`);
    return true;
  }

  private editForm(d: TaskDetail): HTMLElement {
    this.errors = new FormErrors();
    const title = textInput('title', d.title);
    const phase = textInput('phase', d.phase);
    const prompt = textArea('prompt', d.prompt, 6);
    const acceptance = textArea('acceptance', (d.acceptance ?? []).join('\n'), 3);
    const files = textArea('files_touched', (d.files_touched ?? []).join('\n'), 3);
    const deps = textInput('depends_on', (d.depends_on ?? []).join(', '));
    const split = (s: string): string[] => s.split('\n').map((l) => l.trim()).filter((l) => l !== '');
    const e = this.errors;
    const read = (): TaskDef => ({
      key: d.key, title: title.value.trim(), phase: phase.value.trim(), prompt: prompt.value,
      acceptance: split(acceptance.value), files_touched: split(files.value),
      depends_on: deps.value.split(',').map((s) => s.trim()).filter((s) => s !== ''),
    });
    const auto = autosave({ snapshot: () => JSON.stringify(read()), save: () => this.saveEdit(read()) });
    const form = h('div', { attrs: { 'data-role': 'edit-task' } },
      h('p', { class: 'field-hint', text: 'A saved change to an approved queue is approved with it, and a run carries on. Stages built on the old task are discarded.' }),
      e.add('title', fieldRow('Title', title)).el,
      e.add('phase', fieldRow('Phase', phase)).el,
      e.add('prompt', fieldRow('Prompt', prompt)).el,
      e.add('acceptance', fieldRow('Acceptance criteria', acceptance, 'One per line')).el,
      e.add('files_touched', fieldRow('Files touched', files, 'One path per line')).el,
      e.add('depends_on', fieldRow('Depends on', deps, 'Task keys, comma separated')).el,
      e.general,
      h('div', { class: 'row-actions' },
        auto.status,
        button('Done', () => void auto.flush().then(() => { this.editing = false; this.fresh = true; return this.refresh(); }), { primary: true, field: 'close-edit', icon: 'approve' })));
    auto.watch(form);
    return form;
  }

  private actions(d: TaskDetail): HTMLElement {
    const clean = checkbox('clean_worktree', false);
    const reason = textArea('override_reason', '', 2);
    this.errors = new FormErrors();
    this.reasonEl = reason;
    this.cleanEl = clean;
    this.actionEls = [];
    // A deliver/skip/cancel choice is needed when the task has undelivered
    // work with dependents; an empty value keeps the plain override.
    const opts: Array<[string, string]> = [['', 'No action'], ['deliver', 'Deliver'], ['skip', 'Skip'], ['cancel', 'Cancel']];
    const makeSelect = (name: string): HTMLSelectElement => {
      const el = selectInput(name, opts, '');
      this.actionEls.push(el);
      // keep sibling selects in sync when one changes
      el.addEventListener('change', () => { for (const other of this.actionEls) if (other !== el) other.value = el.value; });
      return el;
    };
    const primaryAction = makeSelect('override_action');
    // Also expose under the plain "action" name so callers using either field name work.
    const aliasAction = makeSelect('action');
    aliasAction.setAttribute('hidden', '');
    const reasonRow = this.errors.add('reason', fieldRow('Override reason', reason, 'Recorded when you mark the task passed'));
    const actionRow = fieldRow('Override action', primaryAction, 'Deliver, skip or cancel undelivered work with dependents');
    return h('div', { class: 'detail-section', attrs: { 'data-panid': 'actions' } },
      h('h4', { text: 'Halted' }),
      h('span', { class: 'inline-check' }, clean, 'Clean worktree on retry'),
      button('Retry', () => void this.retry(d.key, clean.checked), { field: 'retry', icon: 'retry' }),
      button('Edit task', () => { this.editing = true; this.fresh = true; this.render(); }, { field: 'edit', icon: 'edit' }),
      reasonRow.el,
      actionRow.el,
      aliasAction,
      button('Override as passed', () => void this.override(d.key, reason.value, primaryAction.value), { field: 'override', icon: 'approve', word: true }),
      button('Abandon effort', () => void this.abandon(), { field: 'abandon', icon: 'trash', word: true }),
      this.errors.general);
  }

  // ─── Detail pane ─────────────────────────────────────────────────────────

  private attempt(a: Attempt): HTMLElement {
    const verify = stageOf(a, 'verify');
    const review = stageOf(a, 'reviewer');
    const worker = stageOf(a, 'worker');
    return h('div', { class: 'profile-card', attrs: { 'data-attempt': a.n } },
      h('div', { class: 'row-actions' },
        h('strong', { text: `Attempt ${a.n}` }), a.kind === 'repair' ? badge('repair', 'warn') : null,
        chip(a.outcome || 'running'),
        h('span', { class: 'field-hint', text: `worker ${a.worker_model || '-'} · reviewer ${a.reviewer_model || '-'}` }),
        a.review_independence === 'same_family' ? badge('reviewer is the worker\'s model family', 'warn') : null,
        a.review_independence === 'same_model' ? badge('reviewer is the worker\'s model', 'warn') : null),
      h('div', { class: 'wizard-list' }, ...a.stages.map((s) =>
        h('div', { class: 'inline-row', attrs: { 'data-stage': s.id } },
          h('span', { text: `${s.role} · ${s.backend ? `${s.backend}/${s.model}` : 'engine'} · ${s.outcome || s.state}` }),
          s.relaxations?.length ? badge(`relaxed: ${s.relaxations.join(', ')}`, 'warn') : null,
          button('Output', () => this.stream.open(s), { field: 'open-stream', icon: 'view' })))),
      worker?.parsed ? block('Worker summary', h('p', { text: String(rec(worker.parsed).summary ?? '') })) : null,
      verify?.parsed ? block('VerifyReport', renderVerify(verify.parsed)) : null,
      review?.parsed ? block('Reviewer', renderReviewOut(review.parsed)) : null);
  }

  private detailPane(): HTMLElement {
    const d = this.detail;
    if (!d) return h('div', { class: 'console-right', attrs: { 'data-role': 'detail-pane', hidden: true } });
    const cur = d.current;
    return h('div', { class: 'console-right', attrs: { 'data-role': 'detail-pane' } },
      h('div', { class: 'detail-body' },
        h('div', { class: 'detail-header' }, h('h3', { text: `${d.key} · ${d.title}` }), chip(d.status),
          button('Close', () => { this.selected = ''; this.detail = null; this.editing = false; this.fresh = true; this.render(); }, { field: 'close-detail', icon: 'cancel' })),
        h('div', { class: 'detail-attempts', text: `Attempts: ${d.attempts}` }),
        d.waiting_reason ? block('Waiting', h('p', { text: d.waiting_reason, attrs: { 'data-role': 'waiting-reason' } })) : null,
        cur ? block('Running now', h('p', { text: `${cur.role} · ${cur.backend}/${cur.model} · ${cur.state}` }),
          h('div', { class: 'row-actions' }, button('Watch live', () => this.stream.open({
            id: cur.stage, role: cur.role, backend: cur.backend, model: cur.model, state: cur.state === 'running' ? 'running' : cur.state, outcome: '', raw_output: '',
          }), { field: 'watch-live', icon: 'view' }))) : null,
        this.editing ? this.editForm(d) : null,
        d.halted && !this.editing ? this.actions(d) : null,
        block('Prompt', mono(d.prompt)),
        d.acceptance?.length ? block('Acceptance', bullets(d.acceptance ?? [])) : null,
        d.files_touched?.length ? block('Files touched', mono((d.files_touched ?? []).join('\n'))) : null,
        d.depends_on?.length ? block('Depends on', h('p', { text: (d.depends_on ?? []).join(', ') })) : null,
        block('Attempts', ...(d.attempt_list.length ? d.attempt_list.map((a) => this.attempt(a)) : [h('p', { class: 'field-hint', text: 'No attempts yet.' })])),
        d.resolutions?.length ? block('Resolver', bullets(d.resolutions.map((r) =>
          `${r.pending ? 'advised' : 'resolved'} by ${r.model ? `${r.model} on ${r.backend}` : 'the engine'}: ${r.decision}: ${r.reason}${r.pending ? ' (not applied yet)' : ''}`)),
          d.resolutions.some((r) => r.pending) && this.deps.applyResolution
            ? h('button', { text: 'Apply the resolver\'s advice and retry', attrs: { type: 'button', 'data-role': 'apply-resolution' }, on: { click: () => void this.applyAdvice(d.key) } })
            : null) : null,
        d.progress.length ? block('Progress log', bullets(d.progress)) : null));
  }

  render(): void {
    if (!this.loaded) {
      replace(this.host, h('p', { class: 'field-hint', text: 'Loading board…' }));
      return;
    }
    const ef = this.current;
    if (!ef) {
      replace(this.host, h('div', { class: 'plan-empty' }, h('h3', { text: 'No effort yet' }), h('p', { text: 'Create an effort on the FRD tab; its tasks appear here once the queue is approved.' })));
      return;
    }
    if (this.body.parentNode !== this.host) replace(this.host, this.header, this.body);
    const { pct, text } = progressText(counts(this.tasks));
    const typed = (this.reasonEl?.value ?? '') !== '' || this.cleanEl?.checked === true || this.actionEls.some((el) => (el.value ?? '') !== '');
    const detailKey = JSON.stringify(this.detail);
    const keep = !this.fresh && this.detailEl !== null && (this.editing || typed || detailKey === this.detailKey);
    if (!keep) {
      this.reasonEl = null;
      this.cleanEl = null;
      this.actionEls = [];
      this.detailEl = this.detailPane();
      replace(this.detailHost, this.detailEl);
      this.detailKey = detailKey;
    }
    this.fresh = false;
    const headerKey = JSON.stringify([this.efforts, ef.id, this.runState, this.stopReason, this.git, pct, text, ef.review_dry_spell]);
    if (this.headerKey !== headerKey) {
      this.headerKey = headerKey;
      const bar = h('div', { class: 'progress-bar-wrap' }, h('div', { class: 'progress-bar', attrs: { style: `width: ${pct}%` } }));
      const controls = buttonsFor(this.runState).map((b) =>
        button(b.label, () => void this.control(b.op), { primary: b.primary, op: b.op, icon: b.icon, word: b.word }));
      replace(this.header,
        effortBar(this.slug, this.efforts, ef, (id) => { this.current = this.efforts.find((e) => e.id === id); void this.load(); }, { deps: this.yolo, onChanged: () => void this.refresh() }),
        h('div', { class: 'console-header' },
          h('span', { class: 'pane-title', text: 'Progress' }), bar, h('span', { class: 'progress-pct', text }), chip(this.runState), ef.run_state !== this.runState && ef.run_state === 'running'
            ? h('span', { class: 'field-hint', text: 'was running before restart', attrs: { 'data-role': 'was-running' } }) : null, ...controls),
        ef.status === 'complete' || ef.release ? mergeCard(ef, this.git, this.deps.copy) : null,
        ef.budget ? budgetBar(ef.budget) : null,
        effortCleanup(ef),
     ef.review_dry_spell
       ? h('div', { class: 'warn-box', attrs: { 'data-role': 'dry-spell' } },
           h('div', { attrs: { 'data-role': 'review-dry-spell' } },
             h('p', { text: ef.review_dry_spell, attrs: { 'data-role': 'dry-spell-warning' } }),
             h('div', { class: 'row-actions' },
               button('Continue', () => void this.reviewDrySpell('continue'), { field: 'dry-spell-continue', word: true, icon: 'approve' }),
               button('Hold', () => void this.reviewDrySpell('hold'), { field: 'dry-spell-hold', word: true, icon: 'pause' }))))
       : null,
        this.runState === 'stopped' && this.stopReason === 'budget'
          ? h('div', { class: 'warn-box', attrs: { 'data-role': 'budget-stop' } },
            h('p', { text: 'The run was stopped because the effort used up its budget. Nothing failed: raise the budget on the FRD tab and start the run again.' })) : null);
    }
    const taskKey = JSON.stringify([this.tasks, this.selected, !!ef.queue]);
    if (this.taskKey !== taskKey) {
      this.taskKey = taskKey;
      replace(this.left,
          h('h3', { class: 'pane-title', text: 'Tasks' }),
          this.tasks.length === 0
            ? h('p', { class: 'field-hint', text: ef.queue ? 'The queue has no tasks.' : 'No queue yet: plan, compile and approve the queue first.' })
            : h('ul', { class: 'task-list' }, ...this.tasks.map((t) =>
              h('li', { class: `task-item status-${statusKey(t.status)}` + (t.key === this.selected ? ' selected' : ''), attrs: { 'data-task': t.key }, on: {
                click: () => void this.select(t.key),
              } },
                h('div', { class: 'task-item-title', text: t.title }),
                h('div', { class: 'task-item-meta' }, chip(t.status), h('span', { text: `${t.key} · attempts ${t.attempts}` })),
                t.waiting_reason ? h('div', { class: 'task-item-meta', text: t.waiting_reason }) : null,
                t.current ? h('div', { class: 'task-item-meta', text: `${t.current.role} · ${t.current.backend}/${t.current.model}` }) : null))));
    }
  }
}

/** mountBoard is the Board sub-tab's mount. */
export function mountBoard(host: HTMLElement, slug: string): () => void {
  const panel = document.getElementById('stream-panel');
  if (!panel) throw new Error('board: #stream-panel is missing from the page');
  return withPeerVisibility(host, (local) => new Board(local, panel, slug, defaultBoardDeps(), defaultStreamDeps()).mount(), slug);
}
