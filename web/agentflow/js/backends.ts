// backends.ts — the Backends tab: add, edit, retire and re-enable backends at
// runtime (BK1), the ordered model candidates per role with the paid badge and
// explicit opt-in (MB4, MB5), per-project limit overrides where blank means
// inherit (CF2) and the per-model pass rates (MB8). With no backend the tab
// prompts to add one (CI1). A 400 shows next to the field it names, and the
// warnings a retire returns are shown in full (SV3). Every server- or
// user-supplied string reaches the page through h(), so it is text.
import { autosave, type Autosave } from './autosave.js';
import { confirmDialog, openModal, showToast } from '@shared';
import {
  api, type Backend, type BackendInput, type BackendResult, type BackendSyncPlan, type BackendUsage, type Candidate, type CheckView, type EvalView, type EvalSummary, type Family, type ModelCheck, type ModelRest, type Peer, type ProjectView, type Settings,
} from './api.js';
import { h, replace } from './dom.js';
import { subscribe, type AgentflowEvent } from './events.js';
import { defaultInstallDeps, InstallPanel, type InstallDeps } from './installs.js';
import { FormErrors, badge, button, checkbox, type ToggleEl, fieldRow, section, selectInput, textInput } from './forms.js';
import { ROLES, buildBulkEditor, buildRoleEditor, isPaid, unconsented, type CandRow } from './candidates.js';
import { ConfigPanel, defaultConfigDeps } from './configfile.js';
import { FamiliesList, openFamiliesList, type FamiliesDeps } from './familieslist.js';
import { LIMIT_FIELDS } from './settings.js';
import { formatTokens } from './effort-settings.js';
/** isPrivateHost is true when a backend's host (a URL or host:port) is a loopback or private-network address. */
export function isPrivateHost(host: string): boolean {
  const m = /^(?:[a-z][a-z0-9+.-]*:\/\/)?(?:[^@/]*@)?(\[[^\]]*\]|[^:/?#]*)/i.exec(host.trim());
  const name = (m?.[1] ?? '').toLowerCase();
  if (name === 'localhost' || name === '[::1]') return true;
  const ip = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(name);
  if (!ip) return false;
  const [a, b] = [Number(ip[1]), Number(ip[2])];
  return a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31);
}
export { ROLES, isPaid, unconsented };
export type { CandRow };
export /** TIERS are the ratings a model can have; unrated models count as tier 2 where it matters. */
const TIERS: Array<[string, string]> = [['0', 'not rated'], ['1', '1 strong'], ['2', '2 capable'], ['3', '3 light']];
const API_TYPES: Array<[string, string]> = [
  ['ollama', 'ollama'],
  ['openai_compatible', 'openai compatible'],
  ['anthropic', 'anthropic'],
  ['opencode', 'opencode built-in'],
  ['kilo', 'Kilo CLI (free Kilo models)'],
  ['grok', 'Grok CLI (your Grok plan)'],
  ['codex', 'Codex CLI (your ChatGPT plan)'],
  ['claude', 'Claude Code CLI (your Claude login)'],
  ['muse', 'Muse Code CLI (your Muse login)'],
  ['agy', 'Antigravity CLI (your Google login)'],
];
/** How often a running model check is looked at again. */
/** The api types that are a CLI or built-in provider: no host of their own. */
const cliTypes = new Set(['opencode', 'kilo', 'grok', 'codex', 'claude', 'muse', 'agy']);
/** The types the opencode adapter runs, and therefore the ones a CLI path can override. */
const opencodeLike = new Set(['opencode', 'kilo']);
export let checkPollMs = 3000;
export const setCheckPollMs = (ms: number): void => { checkPollMs = ms; };
export type BackendsDeps = Pick<
  typeof api,
  'backends' | 'backendUsage' | 'createBackend' | 'probeBackend' | 'patchBackend' | 'retireBackend' | 'enableBackend' | 'deleteBackend' | 'rests' | 'wakeModel' | 'holds' | 'setHold' | 'checkModels' | 'checkStatus' | 'checkReviewers' | 'evalStatus' | 'extendWindows' | 'candidates' | 'appendCandidates' | 'putCandidates' |
   'projects' | 'limits' | 'putLimits' | 'settings' | 'listFamilies' | 'addFamily' | 'renameFamily' | 'deleteFamily'
> & { peers?: typeof api.peers; syncBackends?: typeof api.syncBackends; notify(message: string): void; confirm(message: string, confirmLabel?: string): Promise<boolean> };
export const defaultBackendsDeps = (): BackendsDeps => ({
  backends: api.backends,
  backendUsage: api.backendUsage,
  createBackend: api.createBackend,
  probeBackend: api.probeBackend,
  patchBackend: api.patchBackend,
  retireBackend: api.retireBackend,
  enableBackend: api.enableBackend,
  deleteBackend: api.deleteBackend,
  rests: api.rests,
  wakeModel: api.wakeModel,
  holds: api.holds,
  setHold: api.setHold,
  checkModels: api.checkModels,
  checkStatus: api.checkStatus,
  checkReviewers: api.checkReviewers,
  evalStatus: api.evalStatus,
  extendWindows: api.extendWindows,
  candidates: api.candidates,
  putCandidates: api.putCandidates,
  appendCandidates: api.appendCandidates,
  projects: api.projects,
  limits: api.limits,
  putLimits: api.putLimits,
  settings: api.settings,
   listFamilies: api.listFamilies,
   addFamily: api.addFamily,
   renameFamily: api.renameFamily,
   deleteFamily: api.deleteFamily,
    peers: api.peers,
    syncBackends: api.syncBackends,
  notify: (m) => void showToast(m, 'success'),
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
});
/** usedBy names the candidate lists that still hold the backend, as "global worker" or "project p reviewer". */
export function usedBy(cands: Candidate[], name: string): string[] {
  const out = new Set<string>();
  for (const c of cands) {
    if (c.backend !== name) continue;
    out.add(c.scope === 'project' ? `project ${c.project ?? '?'} ${c.role}` : `global ${c.role}`);
  }
  return [...out];
}
/** lastForRoles lists the roles whose only candidates are on the named backend. */
export function lastForRoles(cands: Candidate[], name: string): string[] {
  return ROLES.filter((role) => {
    const mine = cands.filter((c) => c.scope === 'global' && c.role === role);
    return mine.length > 0 && mine.every((c) => c.backend === name);
  });
}
export class BackendsView {
  backends: Backend[] = [];
  peers: Peer[] = [];
  candidates: Candidate[] = [];
  projects: ProjectView[] = [];
  families: Family[] = [];
  globals: Settings = {};
  warnings: string[] = [];
  private loaded = false;
  private disposed = false;
  private adding = false;
  private editing = new Set<string>();
  private retiring = new Set<string>();
  /** The last model check of each backend (H27), refreshed while one runs. */
  private checks = new Map<string, CheckView>();
  /** The models that are resting after a rate limit or a stall, keyed backend + NUL + model. */
  private rests = new Map<string, ModelRest>();
  /** The models held: while one rests its work waits for it, keyed backend + NUL + model. */
  private holds = new Set<string>();
  /** The last seeded-defect reviewer check of each backend (H32), refreshed while one runs. */
  private evals = new Map<string, EvalView>();
  /** Metered token usage by backend (AF-20), refreshed with the list. */
  private usage = new Map<string, BackendUsage>();
  /** role -> rows being edited; present only while the role has unsaved edits. */
  private drafts = new Map<string, CandRow[]>();
  private limitsSlug = '';
  private limitsHost = h('div');
  private off: (() => void) | null = null;
  private configPanel: ConfigPanel | null = null;
  /** One install panel per Ollama backend; each keeps its own list and event subscription. */
  private panels = new Map<string, InstallPanel>();
  constructor(private host: HTMLElement, private deps: BackendsDeps, private installDeps: InstallDeps = defaultInstallDeps()) {}
  private panelFor(name: string): InstallPanel {
    let p = this.panels.get(name);
    if (!p) {
      p = new InstallPanel(name, this.installDeps);
      this.panels.set(name, p);
      p.mount();
    }
    return p;
  }
  mount(): () => void {
    this.disposed = false;
    this.off = subscribe((ev: AgentflowEvent) => {
      switch (ev.type) {
        case 'backend.update': void this.refresh('backends', 'runtime', 'holds', 'checks:' + (ev.backend || '*')); break;
        case 'candidates.update': void this.refreshCandidates(); break;
        case 'state.changed':
        case 'strikes.update':
          // The engine broadcasts unscoped kicks. Coalesce them and fetch only data
          // affected by dispatch (availability, rests and usage).
          if (!this.runtimeTimer) this.runtimeTimer = setTimeout(() => {
            this.runtimeTimer = undefined;
            void this.refresh('backends', 'runtime');
          }, checkPollMs);
          break;
        case 'settings.update': void this.refresh('settings'); break;
        case 'snapshot': void this.load(); break;
        case 'project.update':
        case 'project.delete': void this.refresh('projects'); break;
      }
    });
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.disposed = true;
      clearTimeout(this.runtimeTimer);
      this.runtimeTimer = undefined;
      this.pending.clear();
      this.panels.forEach((p) => p.unmount());
      this.panels.clear();
    };
  }
  async load(): Promise<void> {
    await this.refresh('backends', 'runtime', 'holds', 'checks:*', 'candidates', 'projects', 'settings', 'families', 'peers');
  }
  private refreshCandidates(): Promise<void> {
    return this.refresh('candidates');
  }
  // Combine overlapping notifications, then drain serially so stale responses
  // cannot overwrite newer data. Only the requested resources are fetched.
  private runtimeTimer?: ReturnType<typeof setTimeout>;
  private pending = new Set<string>();
  private refreshing: Promise<void> | null = null;
  private refresh(...resources: string[]): Promise<void> {
    resources.forEach((r) => this.pending.add(r));
    if (!this.refreshing) this.refreshing = Promise.resolve().then(async () => {
      try {
        while (this.pending.size) {
          const wanted = this.pending;
          this.pending = new Set();
          await this.fetchResources(wanted);
          if (!this.disposed) this.render();
        }
      } finally {
        this.refreshing = null;
      }
    });
    return this.refreshing;
  }
  private async fetchResources(wanted: Set<string>): Promise<void> {
    // Read the catalog before requesting usage and status for its members.
    if (wanted.has('backends')) {
      try {
        this.backends = await this.deps.backends();
        this.loaded = true;
      } catch { /* retain the last catalog on a transient error */ }
    }
    const reads: Promise<unknown>[] = [];
    if (wanted.has('candidates')) reads.push(this.deps.candidates().then((v) => { this.candidates = v; }));
    if (wanted.has('settings')) reads.push(this.deps.settings().then((v) => { this.globals = v; }));
    if (wanted.has('projects')) reads.push(this.deps.projects().then((v) => { this.projects = v; }));
     if (wanted.has('families')) reads.push(this.deps.listFamilies().then((v) => { this.families = v; }));
    if (wanted.has('peers')) {
      if (this.deps.peers) reads.push(this.deps.peers({ quiet: true }).then((v) => { this.peers = v.peers ?? []; }).catch(() => { this.peers = []; }));
      else this.peers = [];
    }
    if (wanted.has('holds')) reads.push(this.deps.holds().then((v) => { this.holds = new Set(v.map((r) => r.backend + '\u0000' + r.model)); }));
    if (wanted.has('runtime')) {
      reads.push(this.deps.rests().then((v) => { this.rests = new Map(v.map((r) => [r.backend + '\u0000' + r.model, r])); }));
      const metered = this.backends.filter((b) => b.metered);
      for (const name of this.usage.keys()) if (!metered.some((b) => b.name === name)) this.usage.delete(name);
      for (const b of metered) reads.push(this.deps.backendUsage(b.name).then((v) => this.usage.set(b.name, v)));
    }
    for (const b of this.backends) {
      if (!wanted.has('checks:*') && !wanted.has('checks:' + b.name)) continue;
      reads.push(this.deps.checkStatus(b.name).then((v) => this.checks.set(b.name, v)));
      reads.push(this.deps.evalStatus(b.name).then((v) => this.evals.set(b.name, v)));
    }
    await Promise.allSettled(reads);
  }
  // ─── Backend list ────────────────────────────────────────────────────────
  private showResult(res: BackendResult, what: string): void {
    this.warnings = res.warnings ?? [];
    this.deps.notify(what);
  }
  private backendForm(initial: Backend | null, done: () => void): HTMLElement {
    const errors = new FormErrors();
    // Edits the page makes itself (no input event) still count as a change.
    let auto: Autosave | null = null;
    const bump = (): void => auto?.touch();
    const name = textInput('name', initial?.name ?? '', { readOnly: !!initial });
    const host = textInput('host', initial?.host ?? '', { placeholder: 'http://host:port' });
    const apiType = selectInput('api_type', API_TYPES, initial?.api_type ?? 'ollama');
    const cliPath = textInput('cli_path', initial?.cli_path ?? '', { placeholder: 'blank: auto-detect' });
    const slots = textInput('slots', String(initial?.slots ?? 1), { type: 'number' });
    const budget = textInput('memory_budget_gb', initial?.memory_budget_mb ? String(Math.round(initial.memory_budget_mb / 1024)) : '', { type: 'number', placeholder: 'not set' });
    const cap = textInput('window_cap_tokens', initial?.window_cap_tokens ? String(initial.window_cap_tokens) : '', { type: 'number', placeholder: 'no cap' });
    const hosted = checkbox('hosted', initial?.hosted ?? false);
    const paid = checkbox('paid', initial?.paid ?? false);
    const metered = checkbox('metered', initial?.metered ?? false);
    const dailyCap = textInput('daily_token_cap', initial?.daily_token_cap ? String(initial.daily_token_cap) : '', { type: 'number', placeholder: 'no cap' });
    const monthlyCap = textInput('monthly_token_cap', initial?.monthly_token_cap ? String(initial.monthly_token_cap) : '', { type: 'number', placeholder: 'no cap' });
    // The API key is write-only: typed text is sent, an untouched field keeps the stored key, Clear key removes it.
    const apiKey = textInput('api_key', '', { type: 'password', placeholder: initial?.has_key ? 'unchanged' : 'API key' });
    apiKey.setAttribute('autocomplete', 'new-password');
    let clearKey = false;
    const keyState = h('span', { class: 'row-actions', attrs: { 'data-role': 'key-state' } });
    const drawKey = (): void => replace(keyState,
      initial?.has_key ? (clearKey ? badge('key cleared on save', 'warn') : badge('key set', 'ok')) : null,
      initial?.has_key ? button(clearKey ? 'Keep key' : 'Clear key', () => { clearKey = !clearKey; drawKey(); bump(); }, { field: 'clear-key', icon: clearKey ? 'cancel' : 'remove', word: true }) : null);
    drawKey();
    const keyField = errors.add('api_key', fieldRow('API key', h('div', { class: 'row-actions' }, apiKey, keyState),
      'Sent to the server as its bearer credential, for a hosted service or a local one that asks for a key. Stored write-only; leave blank to keep the stored key'));
    const hostField = errors.add('host', fieldRow('Host', host, 'An http or https URL'));
    const cliField = errors.add('cli_path', fieldRow('CLI path', cliPath, 'Program an opencode or Kilo backend runs; blank auto-detects (opencode for opencode, kilo for Kilo)'));
    // opencode's own provider has no host and no key: its free models are reached through opencode itself.
    const builtin = (): boolean => cliTypes.has(apiType.value);
    const canPickBinary = (): boolean => opencodeLike.has(apiType.value);
    const syncKey = (): void => {
      if (!builtin()) keyField.el.removeAttribute('hidden');
      else keyField.el.setAttribute('hidden', '');
      if (builtin()) hostField.el.setAttribute('hidden', '');
      else hostField.el.removeAttribute('hidden');
      if (canPickBinary()) cliField.el.removeAttribute('hidden');
      else cliField.el.setAttribute('hidden', '');
    };
    (hosted.firstChild as HTMLInputElement).addEventListener('change', syncKey);
    apiType.addEventListener('change', syncKey);
    syncKey();
    type ModelControl = HTMLInputElement | HTMLSelectElement;
    type ModelRow = { model: ModelControl; paid: ToggleEl; max: HTMLInputElement; ctx: HTMLInputElement; tier: HTMLSelectElement; family: HTMLSelectElement; auto: string; warn: HTMLElement; el: HTMLElement };
    const models: ModelRow[] = [];
    // Names the host reported when probed; model rows then pick from them instead of typing.
    let probed: string[] = [];
    // The largest context each model supports, as the host reported it; kept and sent back, never typed (H15).
    let contexts: Record<string, number> = {};
    for (const m of initial?.models ?? []) if (m.context_tokens) contexts[m.model] = m.context_tokens;
    // What the host said about tool calls, by model name (H10); a model it says lacks them cannot be saved.
    let tools: Record<string, string> = {};
    const modelControl = (m: string): ModelControl => probed.length > 0
      ? selectInput('model', probed.map((n): [string, string] => [n, tools[n] === 'no' ? `${n} (no tool support)` : n]), m)
      : textInput('model', m, { placeholder: 'model name (or Probe host)' });
    const modelList = h('div', { class: 'wizard-list' });
    // The host's figure is the model's maximum, not what it is served with, so it no longer fills the window field.
    const prefill = (_row: ModelRow): void => {};
    const flag = (row: ModelRow): void => { row.warn.hidden = tools[row.model.value] !== 'no'; };
    const draw = (row: ModelRow): void => {
      row.model.addEventListener('change', () => { prefill(row); flag(row); });
      replace(row.el,
        row.model, row.warn,
        h('span', { class: 'inline-check' }, row.paid, 'paid'),
        h('span', { class: 'inline-check', attrs: { title: 'The context window the host serves this model with, in tokens. Blank keeps what agentflow knows (learned when a run is cut off, otherwise the context floor in Settings).' } }, 'window', row.ctx),
        h('span', { class: 'inline-check', attrs: { title: 'How capable the model is. Light models are kept off planning roles; a reviewer is never weaker than the worker it checks.' } }, 'tier', row.tier),
        h('span', { class: 'inline-check', attrs: { title: 'Model family label; empty means unlabeled (derived from the name, or its own family).' } }, 'family', row.family),
        h('span', { class: 'inline-check' }, 'at once', row.max),
        button('Remove', () => {
          models.splice(models.indexOf(row), 1);
          row.el.parentNode?.removeChild(row.el);
          bump();
        }, { field: 'remove-model', icon: 'remove' }));
    };
    const addModel = (m = '', p = false, max = 0, ctx = 0, tier = 0, family = ''): void => {
      const row: ModelRow = {
        model: modelControl(m),
        paid: checkbox('model_paid', p),
        max: textInput('max_concurrent', max > 0 ? String(max) : '', { type: 'number', placeholder: 'no limit' }),
        ctx: textInput('window_tokens', ctx > 0 ? String(ctx) : '', { type: 'number', placeholder: '?' }),
        tier: selectInput('tier', TIERS, String(tier)),
        family: selectInput('family', [['', 'self'], ...this.families.map((f): [string, string] => [f.name, f.name])], family),
        auto: '',
        warn: h('span', { class: 'badge badge-warn', text: 'no tool support: remove it', attrs: { 'data-role': 'no-tools', hidden: true, title: 'The host says this model cannot make tool calls, which every agentflow role needs. It cannot be saved.' } }),
        el: h('div', { class: 'inline-row', attrs: { 'data-role': 'model-row' } }),
      };
      models.push(row);
      draw(row);
      modelList.appendChild(row.el);
    };
    for (const m of initial?.models ?? []) addModel(m.model, m.paid, m.max_concurrent, m.window_tokens ?? 0, m.tier ?? 0, m.family ?? '');
    if (!initial) addModel();
    const probe = async (): Promise<void> => {
      errors.clear();
      try {
        const res = await this.deps.probeBackend(builtin() ? '' : host.value.trim(), apiType.value, apiKey.value, initial?.name ?? '', canPickBinary() ? cliPath.value.trim() : '');
        probed = res.models;
        contexts = res.contexts ?? {};
        tools = res.tools ?? {};
        if (probed.length === 0) throw new Error('the host reported no models');
        // Swap each row's control for a picker, keeping a name the host still serves.
        for (const row of models) {
          const keep = row.model.value;
          row.model = modelControl(keep);
          draw(row);
          prefill(row);
          flag(row);
        }
        bump();
        this.deps.notify(`${probed.length} model(s) found${builtin() ? '' : ` on ${host.value.trim()}`}`);
      } catch (err) {
        errors.show(err);
      }
    };
    const modelsField = errors.add('models', fieldRow('Models', modelList,
      'Probe lists what the host serves. A paid model is only used when listed for a role. "At once" caps how many stages run it together (blank = the slots limit)'));
    modelsField.el.appendChild(button('Probe host for models', () => void probe(), { field: 'probe-host', icon: 'probe' }));
    modelsField.el.appendChild(button('Add model', () => addModel(), { field: 'add-model', icon: 'add' }));
    modelsField.el.appendChild(button('Families', () => void this.openFamiliesList(), { field: 'families', icon: 'edit', word: true }));
    const readBody = (): BackendInput => {
      const body: BackendInput = {
        name: name.value.trim(),
        host: builtin() ? '' : host.value.trim(),
        api_type: apiType.value,
        hosted: hosted.checked,
        paid: paid.checked,
        slots: Number(slots.value),
        memory_budget_mb: Math.max(0, Math.round((Number(budget.value) || 0) * 1024)),
        window_cap_tokens: Math.max(0, Math.round(Number(cap.value) || 0)),
        models: models.map((m) => ({ model: m.model.value.trim(), paid: m.paid.checked, max_concurrent: Number(m.max.value) || 0, context_tokens: contexts[m.model.value.trim()] ?? 0, window_tokens: Math.max(0, Math.round(Number(m.ctx.value) || 0)), tier: Number(m.tier.value) || 0, family: m.family.value })).filter((m) => m.model !== ''),
      };
      // An existing backend always sends the metering fields, so turning it off
      // or clearing a cap takes effect. A new backend omits the defaults.
      if (initial || metered.checked || Number(dailyCap.value) > 0 || Number(monthlyCap.value) > 0) {
        body.metered = metered.checked;
        body.daily_token_cap = Math.max(0, Math.round(Number(dailyCap.value) || 0));
        body.monthly_token_cap = Math.max(0, Math.round(Number(monthlyCap.value) || 0));
      }
      if (canPickBinary()) body.cli_path = cliPath.value.trim();
      if (!builtin() && apiKey.value !== '') body.api_key = apiKey.value;
      else if (clearKey) body.api_key = '';
      return body;
    };
    // Adding is one deliberate step; editing a card saves itself after a pause.
    const save = async (): Promise<boolean> => {
      errors.clear();
      const body = readBody();
      try {
        const res = initial
          ? await this.deps.patchBackend(initial.name, body, { quiet: true })
          : await this.deps.createBackend(body, { quiet: true });
        this.showResult(res, initial ? `Saved ${body.name}` : `Added ${body.name}`);
      } catch (err) {
        errors.show(err);
        return false;
      }
      if (!initial) done();
      return true;
    };
    auto = initial ? autosave({ snapshot: () => JSON.stringify(readBody()), save }) : null;
    const card = h('div', { class: 'profile-card', attrs: { 'data-form': initial ? 'edit' : 'add' } },
      h('div', { class: 'profile-fields' },
        errors.add('name', fieldRow('Name', name, 'Letters, digits and dashes; fixed once added')).el,
        hostField.el,
        errors.add('api_type', fieldRow('API type', apiType)).el,
        cliField.el,
        errors.add('slots', fieldRow('Slots', slots, 'Stages this backend runs at once')).el,
        errors.add('memory_budget_mb', fieldRow('Memory budget (GB)', budget, 'What one loaded model may use on the host, weights and context together. Needed to extend windows')).el,
        errors.add('window_cap_tokens', fieldRow('Window cap (tokens)', cap, 'Never extend a window past this, for a host where a long context is too slow')).el,
        errors.add('hosted', fieldRow('Hosted', hosted, 'A remote service rather than your own machine')).el,
        errors.add('paid', fieldRow('Paid', paid, 'Every model on it costs money')).el,
        errors.add('metered', fieldRow('Metered', metered, 'Tokens on this backend cost money; its daily and monthly caps below apply (AF-20)')).el,
        errors.add('daily_token_cap', fieldRow('Daily token cap', dailyCap, 'Runner tokens per UTC day; blank or 0 is no cap')).el,
        errors.add('monthly_token_cap', fieldRow('Monthly token cap', monthlyCap, 'Runner tokens per UTC month; blank or 0 is no cap')).el,
        keyField.el),
      modelsField.el,
      errors.general,
      h('div', { class: 'settings-actions' },
        auto?.status ?? null,
        initial ? null : button('Cancel', done, { field: 'cancel', icon: 'cancel' }),
        initial
          ? button('Done', () => void auto?.flush().then(done), { primary: true, field: 'close', icon: 'approve' })
          : button('Add backend', () => void save(), { primary: true, field: 'save', icon: 'approve' })));
    if (auto) auto.watch(card);
    return card;
  }
  private openFamiliesList(): void {
    const modal = openFamiliesList(this.deps as unknown as FamiliesDeps);
    const close = modal.close.bind(modal);
    modal.close = () => { close(); void this.refresh('families'); };
  }
  private renderSyncPlan(plan: BackendSyncPlan): HTMLElement {
    const group = (label: string, role: string, items: string[]): HTMLElement =>
      h('div', { class: 'sync-group', attrs: { 'data-role': role } },
        h('h5', { text: `${label} (${items.length})` }),
        items.length
          ? h('ul', { class: 'sync-list' }, ...items.map((t) => h('li', { text: t })))
          : h('p', { class: 'field-hint', text: 'none' }));
    return h('div', { class: 'sync-plan', attrs: { 'data-role': 'sync-plan' } },
      group('Create', 'create', plan.create ?? []),
      group('Update', 'update', (plan.update ?? []).map((u) => `${u.name}: ${(u.fields_changed ?? []).join(', ')}`)),
      group('Unchanged', 'unchanged', plan.same ?? []),
      group('Skipped', 'skipped', (plan.skipped ?? []).map((s) => `${s.name}: ${s.reason}`)));
  }
  private openSyncModal(): void {
    const peers = this.pairedEnabledPeers();
    const peerSelect = selectInput('peer', peers.map((p): [string, string] => [p.name, p.name]), peers[0]?.name ?? '');
    const includeKeys = checkbox('include-keys', false);
    // The toggle is found under both field names; the body field is include_keys.
    const toggleInput = includeKeys.firstChild as HTMLInputElement;
    toggleInput.setAttribute('name', 'include_keys');
    toggleInput.setAttribute('data-field', 'include_keys');
    const tooltip = 'Keys are copied to that node';
    includeKeys.setAttribute('title', tooltip);
    toggleInput.setAttribute('title', tooltip);
    const planHost = h('div', { class: 'sync-plan-host', attrs: { 'data-role': 'sync-plan' } });
    let previewed = false;
    const disableApply = (): void => {
      applyBtn.setAttribute('disabled', 'true');
      (applyBtn as unknown as { disabled: boolean }).disabled = true;
    };
    const enableApply = (): void => {
      applyBtn.removeAttribute('disabled');
      (applyBtn as unknown as { disabled: boolean }).disabled = false;
    };
    const clearPreview = (): void => {
      previewed = false;
      disableApply();
    };
    const doApply = async (): Promise<void> => {
      if (!previewed) return;
      const peer = peerSelect.value;
      const include = includeKeys.checked;
      try {
        const plan = await this.deps.syncBackends!(peer, { include_keys: include, dry_run: false });
        replace(planHost, this.renderSyncPlan(plan));
        await this.load();
        this.deps.notify('Backends synced');
      } catch (err) {
        showToast(err instanceof Error ? err.message : String(err), 'error');
        return;
      }
    };
    const applyBtn = button('Apply', () => void doApply(), { field: 'apply', icon: 'approve', primary: true }); disableApply();
    const doPreview = async (): Promise<void> => {
      const peer = peerSelect.value;
      const include = includeKeys.checked;
      try {
        const plan = await this.deps.syncBackends!(peer, { include_keys: include, dry_run: true });
        previewed = true;
        enableApply();
        replace(planHost, this.renderSyncPlan(plan));
      } catch (err) {
        showToast(err instanceof Error ? err.message : String(err), 'error');
        return;
      }
    };
    peerSelect.addEventListener('change', clearPreview); toggleInput.addEventListener('change', clearPreview); includeKeys.addEventListener('change', clearPreview);
    const previewBtn = button('Preview', () => void doPreview(), { field: 'preview', icon: 'view', primary: true }); const body = h('div', { class: 'sync-modal', attrs: { 'data-role': 'sync-modal' } },
      fieldRow('Node', peerSelect, 'Paired node to sync to').el,
      fieldRow('Include API keys', includeKeys, tooltip).el,
      h('div', { class: 'row-actions' }, previewBtn, applyBtn),
      planHost);
    openModal(body, { title: 'Sync to node' });
  }
  private retirePanel(b: Backend): HTMLElement {
    const cancel = checkbox('cancel_running', true);
    const last = lastForRoles(this.candidates, b.name);
    const onlyActive = this.backends.filter((x) => !x.retired && x.name !== b.name).length === 0;
    const notes = [
      ...(onlyActive ? ['This is the only active backend: while it is disabled nothing can be dispatched until you add one or enable one.'] : []),
      ...(last.length ? [`It is the only backend listed for: ${last.join(', ')}. Those roles will wait with no eligible backend.`] : []),
    ];
    const run = async (): Promise<void> => {
      let res: BackendResult;
      try {
        res = await this.deps.retireBackend(b.name, cancel.checked);
      } catch {
        return;
      }
      this.retiring.delete(b.name);
      this.showResult(res, `${b.name} is disabled`);
      await this.refresh('backends', 'runtime');
    };
    return h('div', { class: 'warn-box', attrs: { 'data-panel': 'retire' } },
      ...notes.map((n) => h('p', { text: n })),
      h('span', { class: 'inline-check' }, cancel, 'Stop what is running on this backend now'),
      h('div', { class: 'row-actions' },
        button('Disable', () => void run(), { primary: true, field: 'confirm-retire', icon: 'pause', word: true }),
        button('Keep enabled', () => { this.retiring.delete(b.name); this.render(); }, { field: 'cancel-retire', icon: 'cancel', word: true })));
  }
  private card(b: Backend): HTMLElement {
    if (this.editing.has(b.name)) {
      return this.backendForm(b, () => { this.editing.delete(b.name); void this.refresh('backends'); });
    }
    const checked = new Map((this.checks.get(b.name)?.results ?? []).map((c) => [c.Model, c]));
    const models = b.models.map((m) => h('div', { class: 'model-row' }, h('strong', { class: 'model-name', text: m.model }), m.paid ? badge('paid') : null,
      this.checkBadge(checked.get(m.model), this.checks.get(b.name)?.current === m.model),
      ...this.evalBadges(b.name, m.model),
      m.max_concurrent > 0 ? badge(`max ${m.max_concurrent} at once`, 'muted') : null,
      m.window_tokens ? badge(`window ${formatTokens(m.window_tokens)}${m.window_source === 'observed' ? ' (learned)' : ''}`, m.window_source === 'observed' ? 'warn' : 'muted') : null,
      m.context_tokens ? badge(`max ${formatTokens(m.context_tokens)}`, 'muted') : null,
      m.tier ? badge(`tier ${m.tier}`, m.tier === 3 ? 'warn' : 'muted') : null,
      m.too_big ? badge('too big for host', 'warn') : null,
      ...this.restParts(b.name, m.model),
      ...this.holdParts(b, m.model),
      m.tools === 'no' ? badge('no tools', 'warn') : null));
    return h('div', { class: 'profile-card', attrs: { 'data-backend': b.name } },
      h('div', { class: 'profile-header' },
        h('span', { class: 'row-actions' },
          h('strong', { text: b.name }),
          b.paid ? badge('paid') : null,
          b.metered ? badge('metered', 'warn') : null,
          b.hosted ? badge('hosted', 'muted') : null,
          b.has_key ? badge('key set', 'ok') : null,
          b.hosted && !cliTypes.has(b.api_type) && isPrivateHost(b.host) ? h('span', { class: 'badge badge-warn', text: '\u26A0 hosted?', attrs: { title: 'Flagged hosted, but the host is a private or local address: it may be mis-flagged. Edit the backend and untick Hosted if it runs on your own machine or network.', 'data-role': 'hosted-warning' } }) : null,
          b.retired ? badge('disabled', 'warn') : null,
          b.unconfined_verification ? badge('unconfined verification', 'warn') : null,
          b.suspended_since ? badge('suspended: not answering', 'warn') : b.down_until ? badge(b.down_reason === 'credential_rejected' ? 'credential rejected' : 'unreachable', 'warn') : null),
        h('div', { class: 'profile-actions' },
          b.api_type === 'ollama' && !b.retired && (b.memory_budget_mb ?? 0) > 0
            ? button('Extend windows', () => void this.extend(b.name), { field: 'extend-windows', icon: 'approve', word: true })
            : null,
          b.retired ? null : button(this.checks.get(b.name)?.state === 'running' ? 'Checking\u2026' : 'Check models', () => void this.check(b.name), { field: 'check-models', icon: 'approve', word: true }),
          b.retired ? null : button(this.evals.get(b.name)?.state === 'running' ? `Checking reviewers\u2026 ${this.evals.get(b.name)?.done}/${this.evals.get(b.name)?.total}` : 'Check reviewers', () => void this.checkReviewers(b.name), { field: 'check-reviewers', icon: 'approve', word: true }),
          button('Edit', () => { this.editing.add(b.name); this.render(); }, { field: 'edit', icon: 'edit' }),
          b.retired
            ? button('Enable', () => void this.enable(b.name), { field: 'enable', icon: 'approve', word: true })
            : button('Disable', () => { this.retiring.add(b.name); this.render(); }, { field: 'retire', icon: 'pause', word: true }),
          button('Delete', () => void this.remove(b), { field: 'delete', icon: 'trash', unavailable: this.whyNotDelete(b) || undefined }))),
      h('div', { class: 'profile-fields' },
        cliTypes.has(b.api_type) ? null : h('div', {}, h('label', { text: 'Host' }), h('span', { text: b.host })),
        h('div', {}, h('label', { text: 'API type' }), h('span', { text: b.api_type })),
        h('div', {}, h('label', { text: 'Slots' }), h('span', { text: String(b.slots) })),
        b.metered ? h('div', {}, h('label', { text: 'Token caps' }), h('span', { text: `${b.daily_token_cap ? formatTokens(b.daily_token_cap) + ' / day' : 'no daily cap'} · ${b.monthly_token_cap ? formatTokens(b.monthly_token_cap) + ' / month' : 'no monthly cap'}` })) : null,
        b.retired ? null : h('div', {}, h('label', { text: 'Pace' }), this.paceSelect(b)),
        b.memory_budget_mb ? h('div', {}, h('label', { text: 'Memory budget' }), h('span', { text: `${Math.round(b.memory_budget_mb / 1024)} GB${b.window_cap_tokens ? `, windows capped at ${formatTokens(b.window_cap_tokens)}` : ''}` })) : null,
        h('div', { class: 'profile-wide' }, h('label', { text: 'Models' }), h('div', { class: 'model-list' }, ...models))),
      b.api_type === 'ollama' && !b.retired ? this.panelFor(b.name).el : null,
      this.retiring.has(b.name) ? this.retirePanel(b) : null);
  }
  /** Pace is the duty cap (H20): how much of the time the backend may be kept busy. It applies at once, with no restart. */
  private paceSelect(b: Backend): HTMLElement {
    const now = b.duty_percent && b.duty_percent < 100 ? b.duty_percent : 100;
    const opts: Array<[string, string]> = [['100', 'Full speed'], ['75', 'Busy 75% of the time'], ['50', 'Busy 50% of the time'], ['25', 'Busy 25% of the time']];
    if (!opts.some(([v]) => v === String(now))) opts.push([String(now), `Busy ${now}% of the time`]);
    const sel = selectInput('duty_percent', opts, String(now));
    sel.addEventListener('change', () => {
      void (async () => {
        try {
          await this.deps.patchBackend(b.name, { duty_percent: Number(sel.value) }, { quiet: true });
          this.deps.notify(Number(sel.value) >= 100 ? `${b.name} runs at full speed` : `${b.name} is held to ${sel.value}% busy`);
        } catch {
          // the server's message is already shown
        }
        await this.refresh('backends');
      })();
    });
    return sel;
  }
  /** One model's last check: answered, or why not. A failed model is passed over until it passes again. */
  private checkBadge(c: ModelCheck | undefined, now: boolean): HTMLElement | null {
    if (now) return badge('checking\u2026', 'muted');
    if (!c) return null;
    const label: Record<string, string> = { failing: 'not answering', rate_limited: 'out of quota', unreachable: 'unreachable', timeout: 'too slow', empty: 'empty reply' };
    const span = c.OK ? badge(`answers (${(c.Millis / 1000).toFixed(1)}s)`, 'ok') : badge(label[c.Class] ?? c.Class, 'warn');
    span.setAttribute('title', `${c.OK ? 'Passed' : c.Message || 'Failed'} \u2014 checked ${new Date(c.Checked).toLocaleString()}`);
    span.setAttribute('data-role', c.OK ? 'check-ok' : 'check-failed');
    return span;
  }
  /**
   * One model's score on the seeded-defect cases (H32), one badge per layer:
   * how many planted defects it caught, and how many fixed versions it
   * wrongly flagged. A reviewer that misses defects, or flags clean code, is
   * not one to trust with a gate.
   */
  private evalBadges(backend: string, mdl: string): HTMLElement[] {
    const ev = this.evals.get(backend);
    if (!ev) return [];
    const rows = ev.rows.filter((r) => r.model === mdl);
    return ev.summary.filter((s: EvalSummary) => s.model === mdl).map((s) => {
      const bad = s.caught < s.defects || s.false_alarms > 0 || s.unread > 0;
      const label = `${s.layer === 'task' ? 'task review' : 'acceptance'} ${s.caught}/${s.defects}${s.false_alarms ? `, ${s.false_alarms} false alarm${s.false_alarms === 1 ? '' : 's'}` : ''}${s.unread ? `, ${s.unread} unread` : ''}`;
      const el = badge(label, bad ? 'warn' : 'ok');
      el.setAttribute('title', rows.filter((r) => r.layer === s.layer).map((r) => `${r.case} (${r.variant}): ${r.outcome}${r.detail ? ` \u2014 ${r.detail}` : ''}`).join('\n'));
      el.setAttribute('data-role', 'eval-score');
      return el;
    });
  }
  /** Run the seeded-defect cases through every model of a backend (H32) and follow the run until it ends. */
  private async checkReviewers(name: string): Promise<void> {
    try {
      this.evals.set(name, await this.deps.checkReviewers(name, { layers: ['task', 'acceptance'] }));
    } catch {
      return;
    }
    this.drawCards();
    while (this.evals.get(name)?.state === 'running') {
      await new Promise((r) => setTimeout(r, checkPollMs));
      if (this.disposed) return;
      try {
        this.evals.set(name, await this.deps.evalStatus(name));
      } catch {
        break;
      }
      if (this.disposed) return;
      this.drawCards();
    }
    const weak = (this.evals.get(name)?.summary ?? []).filter((s) => s.caught < s.defects || s.false_alarms > 0);
    this.deps.notify(weak.length ? `${weak.length} model score${weak.length === 1 ? '' : 's'} on ${name} missed a defect or raised a false alarm` : `Every model on ${name} caught every planted defect`);
  }
  /** Check every model of a backend, one after the other (H27), and follow the run until it ends. */
  private async check(name: string): Promise<void> {
    try {
      this.checks.set(name, await this.deps.checkModels(name));
    } catch {
      return;
    }
    this.drawCards();
    while (this.checks.get(name)?.state === 'running') {
      await new Promise((r) => setTimeout(r, checkPollMs));
      if (this.disposed) return;
      try {
        this.checks.set(name, await this.deps.checkStatus(name));
      } catch {
        break;
      }
      if (this.disposed) return;
      this.drawCards();
    }
    const bad = (this.checks.get(name)?.results ?? []).filter((c) => !c.OK);
    this.deps.notify(bad.length ? `${bad.length} model${bad.length === 1 ? '' : 's'} on ${name} did not answer: ${bad.map((c) => c.Model).join(', ')}` : `Every model on ${name} answered`);
  }
  /** Raise each model's served window as far as the backend's memory budget allows (H15d). */
  private async extend(name: string): Promise<void> {
    try {
      const res = await this.deps.extendWindows(name);
      const done = res.filter((r) => r.applied).length;
      this.deps.notify(done > 0 ? `Extended ${done} of ${res.length} model windows on ${name}` : `No window changed on ${name}: ${res.map((r) => `${r.model}: ${r.note}`).join('; ')}`);
    } catch {
      return;
    }
    await this.refresh('backends');
  }
  private pairedEnabledPeers(): Peer[] {
    return this.peers.filter((p) => p.enabled && (p.paired_at === undefined || p.paired_at > 0));
  }
  /** Why a backend cannot be deleted yet, or '' when it can. The server enforces the same two rules. */
  private whyNotDelete(b: Backend): string {
    if (!b.retired) return 'Disable this backend first; only a disabled backend can be deleted.';
    const lists = usedBy(this.candidates, b.name);
    return lists.length > 0 ? `Still on these candidate lists: ${lists.join(', ')}. Remove it from them to delete it.` : '';
  }
  /** restParts shows a resting model with the time it comes back and a way to wake it now. */
  private restParts(backend: string, model: string): (HTMLElement | null)[] {
    const r = this.rests.get(backend + '\u0000' + model);
    if (!r || r.until <= Date.now()) return [];
    const at = new Date(r.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    return [
      badge(`resting until ${at} (${r.reason}${r.streak > 1 ? `, ${r.streak} in a row` : ''})`, 'warn'),
      button('Wake', () => void this.wake(backend, model), { field: 'wake-model', word: true }),
    ];
  }
  /** holdParts is the Hold toggle of a hosted model: held, its work waits while it rests instead of moving on. */
  private holdParts(b: Backend, model: string): (HTMLElement | null)[] {
    if (!b.hosted) return [];
    const held = this.holds.has(b.name + '\u0000' + model);
    return [
      held ? badge('held: work waits for it when it rests', 'muted') : null,
      button(held ? 'Release' : 'Hold', () => void this.hold(b.name, model, !held), { field: 'hold-model', word: true }),
    ];
  }
  private async hold(backend: string, model: string, on: boolean): Promise<void> {
    try {
      await this.deps.setHold(backend, model, on);
      this.deps.notify(on ? `${model} is held: its work waits for it when it rests` : `${model} is released`);
    } catch {
      return;
    }
    await this.refresh('holds');
  }
  private async wake(backend: string, model: string): Promise<void> {
    try {
      await this.deps.wakeModel(backend, model);
      this.deps.notify(`${model} is back in use`);
    } catch {
      return;
    }
    await this.refresh('runtime');
  }
  private async remove(b: Backend): Promise<void> {
    const sure = await this.deps.confirm(
      `Delete backend ${b.name} and its ${b.models.length} model${b.models.length === 1 ? '' : 's'}? Past stages keep the name, so history stays. This cannot be undone.`, 'Delete');
    if (!sure) return;
    try {
      await this.deps.deleteBackend(b.name);
      this.deps.notify(`${b.name} is deleted`);
    } catch {
      return;
    }
    await this.refresh('backends', 'runtime');
  }
  private async enable(name: string): Promise<void> {
    try {
      this.showResult(await this.deps.enableBackend(name), `${name} is enabled`);
    } catch {
      return;
    }
    await this.refresh('backends', 'runtime');
  }
  /** meteredUsageSection is the dashboard card that shows where metered tokens go (AF-20). */
  private meteredUsageSection(): HTMLElement | null {
    const rows = [...this.usage.values()];
    if (rows.length === 0) return null;
    return section('Metered usage',
      h('p', { class: 'field-hint', text: 'Runner tokens per UTC day and month. A metered backend at its cap rests until the window resets; work moves to the next candidate.' }),
      h('div', { class: 'profile-list' }, ...rows.map((u) => h('div', { class: 'profile-card', attrs: { 'data-role': 'metered-usage', 'data-backend': u.backend } },
        h('div', { class: 'profile-header' }, h('strong', { text: u.backend }), u.at_cap ? badge(`at cap until ${new Date(u.cap_resets ?? 0).toLocaleString()} (${u.cap_window})`, 'warn') : badge('under cap', 'ok')),
        h('p', { text: `Today ${formatTokens(u.day_tokens)}${u.daily_token_cap ? ` of ${formatTokens(u.daily_token_cap)}` : ' (no cap)'} · this month ${formatTokens(u.month_tokens)}${u.monthly_token_cap ? ` of ${formatTokens(u.monthly_token_cap)}` : ' (no cap)'}` })))));
  }
  // ─── Role candidates ─────────────────────────────────────────────────────
  private bulkEditor(): HTMLElement {
    return buildBulkEditor({
      backends: this.backends,
      editors: this.rolesHost,
      onCatalogUpdate: (update) => { this.bulkUpdate = update; },
      hasDraft: (role) => this.drafts.has(role),
      append: (body) => this.deps.appendCandidates(body, { quiet: true }),
      refresh: () => this.refreshCandidates(),
    });
  }
  private serverRows(role: string): CandRow[] {
    return this.candidates
      .filter((c) => c.scope === 'global' && c.role === role)
      .sort((a, b) => a.position - b.position)
      .map((c) => ({ backend: c.backend, model: c.model, optIn: true }));
  }
  private roleEditor(role: string): HTMLElement {
    return buildRoleEditor({
      role,
      onRefresh: (fn) => this.roleUpdates.set(role, fn),
      backends: this.backends,
      rows: () => this.drafts.get(role) ?? this.serverRows(role),
      hasDraft: () => this.drafts.has(role),
      setDraft: (rows) => { if (rows) this.drafts.set(role, rows); else this.drafts.delete(role); },
      save: async (body) => {
        this.candidates = await this.deps.putCandidates(role, body, { quiet: true });
        this.deps.notify(`Saved ${role} candidates`);
      },
      emptyNote: 'No candidates: this role has no eligible backend and its stages wait.',
    });
  }
  // ─── Per-project limits ──────────────────────────────────────────────────
  private limitsAuto: Autosave | null = null;
  private async drawLimits(): Promise<void> {
    // Leaving a project with a change pending saves it first (to that project).
    void this.limitsAuto?.flush();
    const slug = this.limitsSlug;
    const seq = ++this.limitRead;
    this.limitInputs = new Map();
    if (!slug) {
      replace(this.limitsHost, h('p', { class: 'field-hint', text: 'No projects yet.' }));
      return;
    }
    let overrides: Record<string, string>;
    try {
      overrides = (await this.deps.limits(slug)).limits ?? {};
    } catch {
      return;
    }
    if (this.disposed || seq !== this.limitRead) return;
    this.limitValues = overrides;
    const errors = new FormErrors();
    const inputs = new Map<string, HTMLInputElement>();
    this.limitInputs = inputs;
    const rows = LIMIT_FIELDS.map((f) => {
      const input = textInput(f.key, overrides[f.key] ?? '', { placeholder: `inherit (${String(this.globals[f.key] ?? '')})` });
      inputs.set(f.key, input);
      return errors.add(f.key, fieldRow(f.label, input, 'Blank uses the global value')).el;
    });
    const read = (): Record<string, string> => {
      const body: Record<string, string> = {};
      for (const [k, input] of inputs) body[k] = input.value.trim();
      return body;
    };
    const save = async (): Promise<boolean> => {
      errors.clear();
      try {
        const saved = await this.deps.putLimits(slug, read(), { quiet: true });
        if (seq === this.limitRead) this.limitValues = saved.limits ?? {};
      } catch (err) {
        errors.show(err);
        return false;
      }
      return true;
    };
    const auto = autosave({ snapshot: () => JSON.stringify(read()), save });
    this.limitsAuto = auto;
    const box = h('div', { class: 'profile-fields', attrs: { 'data-role': 'project-limits' } }, ...rows);
    replace(this.limitsHost, box, errors.general, h('div', { class: 'settings-actions' }, auto.status));
    auto.watch(box);
  }
  // ─── Whole view ──────────────────────────────────────────────────────────
  /** The configuration file section: export, and a previewed import (H13). The panel keeps its state across renders. */
  private configSection(): HTMLElement {
    if (!this.configPanel) {
      this.configPanel = new ConfigPanel(defaultConfigDeps(), () => void this.load());
      this.configPanel.render();
    }
    return section('Configuration file', this.configPanel.el);
  }
  private readonly warningsHost = h('div');
  private readonly backendHeader = h('div', { class: 'section-header' });
  private readonly addHost = h('div');
  private readonly cardsHost = h('div', { class: 'profile-list profile-grid' });
  private readonly usageHost = h('div');
  private bulkUpdate?: (backends: Backend[]) => void;
  private readonly bulkHost = h('div');
  private readonly rolesHost = h('div', { class: 'profile-list' });
  private readonly projectPicker = selectInput('project', [], '');
  private readonly roleUpdates = new Map<string, (backends: Backend[], catalogChanged: boolean) => void>();
  private readonly deferredCards = new WeakSet<Element>();
  private readonly cards = new Map<string, HTMLElement>();
  private readonly signatures = new Map<string, string>();
  private limitValues: Record<string, string> = {};
  private limitRead = 0;
  private limitInputs = new Map<string, HTMLInputElement>();
  private shellReady = false;
  private changed(key: string, value: unknown): boolean {
    const signature = JSON.stringify(value);
    if (this.signatures.get(key) === signature) return false;
    this.signatures.set(key, signature);
    return true;
  }
  private drawCards(): void {
    for (const [name, slot] of this.cards) {
      if (this.backends.some((b) => b.name === name)) continue;
      this.cardsHost.removeChild(slot);
      this.cards.delete(name);
      this.signatures.delete('card:' + name);
      this.panels.get(name)?.unmount();
      this.panels.delete(name);
    }
    for (const b of this.backends) {
      let slot = this.cards.get(b.name);
      if (!slot) {
        slot = h('div');
        this.cards.set(b.name, slot);
        this.cardsHost.appendChild(slot);
      }
      // Inputs on open edit/disable forms belong to the operator until closed.
      const state = this.editing.has(b.name) ? 'editing' : this.retiring.has(b.name) ? 'retiring' : [
        b, this.checks.get(b.name), this.evals.get(b.name), this.whyNotDelete(b),
        ...b.models.map((m) => {
          const key = b.name + '\u0000' + m.model;
          const rest = this.rests.get(key);
          return [rest && rest.until > Date.now() ? rest : null, this.holds.has(key)];
        }),
      ];
      // Keep an open pace selector or install form mounted while its backend reports progress.
      const active = document.activeElement;
      if (Array.isArray(state) && active && ['INPUT', 'SELECT', 'TEXTAREA'].includes(active.tagName) && slot.contains(active)) {
        if (!this.deferredCards.has(active)) {
          this.deferredCards.add(active);
          active.addEventListener('blur', () => {
            this.deferredCards.delete(active);
            queueMicrotask(() => { if (!this.disposed) this.drawCards(); });
          }, { once: true });
        }
        continue;
      }
      if (this.changed('card:' + b.name, state)) replace(slot, this.card(b));
    }
  }
  render(): void {
    if (!this.loaded) return;
    if (!this.shellReady) {
      this.projectPicker.addEventListener('change', () => {
        this.limitsSlug = this.projectPicker.value;
        void this.drawLimits();
      });
      replace(this.host, h('div', { class: 'settings-host' },
        this.warningsHost,
        section('Backends', this.backendHeader, this.addHost, this.cardsHost),
        this.usageHost,
        section('Role candidates',
          h('p', { class: 'field-hint', text: 'Tried in order; a paid model is used only when you list it here and opt in.' }),
          this.bulkHost, this.rolesHost),
        section('Project limits', fieldRow('Project', this.projectPicker).el, this.limitsHost),
        this.configSection()));
      this.shellReady = true;
    }
    if (this.changed('warnings', this.warnings)) replace(this.warningsHost,
      this.warnings.length ? h('div', { class: 'warn-box', attrs: { 'data-role': 'warnings' } },
        ...this.warnings.map((w) => h('p', { text: w })),
        button('Dismiss', () => { this.warnings = []; this.render(); }, { field: 'dismiss', icon: 'remove' })) : null);
    if (this.changed('header', [this.backends.length, this.adding, this.pairedEnabledPeers().map((p) => p.name)])) {
      const hasPeer = this.pairedEnabledPeers().length > 0;
      replace(this.backendHeader, this.backends.length
        ? h('span', { class: 'field-hint', text: `${this.backends.length} configured` })
        : h('div', { class: 'plan-empty', attrs: { 'data-role': 'no-backends' } },
          h('h3', { text: 'No backends configured' }),
          h('p', { text: 'Nothing is dispatched until you add a backend that serves at least one model.' })),
      h('div', { class: 'row-actions' },
        hasPeer ? button('Sync to node', () => this.openSyncModal(), { field: 'sync-backends', icon: 'refresh' }) : null,
        this.adding ? null : button('Add backend', () => { this.adding = true; this.render(); },
          { primary: true, field: 'add-backend', icon: 'add' })));
    }
    if (this.changed('adding', this.adding)) replace(this.addHost,
      this.adding ? this.backendForm(null, () => { this.adding = false; void this.refresh('backends', 'runtime', 'checks:*'); }) : null);
    this.drawCards();
    if (this.changed('usage', [...this.usage.values()])) replace(this.usageHost, this.meteredUsageSection());
    const catalogChanged = this.changed('choices', this.backends.map((b) =>
      [b.name, b.retired, b.paid, b.models.map((m) => [m.model, m.paid, m.tier, m.tools, m.too_big])]));
    if (catalogChanged) {
      if (this.bulkUpdate) this.bulkUpdate(this.backends);
      else replace(this.bulkHost, this.bulkEditor());
    }
    for (const role of ROLES) {
      const rowsChanged = this.changed('role:' + role, this.serverRows(role));
      const update = this.roleUpdates.get(role);
      if (!update) this.rolesHost.appendChild(this.roleEditor(role));
      else if (rowsChanged || catalogChanged) update(this.backends, catalogChanged);
    }
    const slugs = this.projects.map((p) => p.slug);
    if (this.changed('projects', slugs)) {
      replace(this.projectPicker, ...slugs.map((slug) => h('option', { text: slug, attrs: { value: slug } })));
      const slug = slugs.includes(this.limitsSlug) ? this.limitsSlug : slugs[0] ?? '';
      this.projectPicker.value = slug;
      if (slug !== this.limitsSlug || !slug) {
        this.limitsSlug = slug;
        void this.drawLimits();
      }
    }
    const stored = this.projects.find((p) => p.slug === this.limitsSlug)?.limits ?? {};
    if (this.changed('limits', [this.limitsSlug, stored]) && this.limitInputs.size) {
      for (const [key, input] of this.limitInputs) {
        if (input.value === (this.limitValues[key] ?? '')) input.value = stored[key] ?? '';
      }
      this.limitValues = stored;
    }
    for (const [key, input] of this.limitInputs) {
      const hint = `inherit (${String(this.globals[key] ?? '')})`;
      if (input.getAttribute('placeholder') !== hint) input.setAttribute('placeholder', hint);
    }
  }
}
/** mountBackends is the Backends tab's mount. */
export function mountBackends(host: HTMLElement): () => void {
  return new BackendsView(host, defaultBackendsDeps()).mount();
}
