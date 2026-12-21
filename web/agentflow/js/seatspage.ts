// seatspage.ts — the Seats tab (AF-13): the seats the owner runs by hand (deepseek4, fb-beam),
// as the coordinator module sees them: the task fed to each, its queue file, whether its
// screen is idle or shows a halt text, and a Nudge button; then the newest coordinator pass's
// decisions with a "Dry run now" button. Managed seats (D1-D7) are listed alongside, with
// state, current stage, lifecycle actions and Open terminal. Text goes through h().

import { copyText, openModal, promptDialog, type ModalHandle } from '@shared';
import { api, type CoordReport, type ExternalSeat, type ManagedSeat, seatTerminalURL, peerSeatTerminalURL } from './api.js';
import { h, replace } from './dom.js';
import { elapsedText } from './plan-view.js';
import { SeatTaskBacklog } from './seatbacklog.js';
import { SeatTerminalWorkspace } from './seatsterminals.js';
import { createSeatTerminal } from './seatterminal.js';

export type SeatsPageDeps = Partial<typeof api> & {
  terminalWorkspace?: any;
  terminals?: any;
  seatTerminals?: any;
  terminalFactory?: any;
  terminalUrl?: (tab: any) => string;
  openTerminal?: (tab: any) => void;
  /** Puts text on the clipboard and says whether it worked; the page default is the shared copyText. */
  copyText?: (text: string) => Promise<boolean>;
  /** Milliseconds between polls of a login in progress. */
  loginPollMs?: number;
  /** Asks for a line of text in a dialog and resolves it, or null when cancelled; the page default is the shared promptDialog. */
  promptName?: (message: string, opts?: { title?: string; defaultValue?: string; confirmLabel?: string }) => Promise<string | null>;
};

function seatState(s: ExternalSeat): string {
  if (!s.running) return 'no session';
  if (s.dead) return 'session ended';
  if (s.halt) return `waits for the owner: ${s.halt}`;
  return s.ready ? `at its input box since ${new Date(s.since).toLocaleTimeString()}` : 'working';
}

/** blockReason returns the reason a seat is blocked, or null when it is not. */
function blockReason(s: ExternalSeat): string | null {
  const any = s as any;
  for (const key of Object.keys(any)) {
    if (/block/i.test(key) && typeof any[key] === 'string' && any[key]) return any[key];
  }
  if (any.state === 'blocked' || any.status === 'blocked' || any.blocked === true) {
    for (const key of Object.keys(any)) {
      if (/reason/i.test(key) && typeof any[key] === 'string' && any[key]) return any[key];
    }
    if (typeof any.halt === 'string' && any.halt) return any.halt;
    if (typeof any.message === 'string' && any.message) return any.message;
    if (typeof any.detail === 'string' && any.detail) return any.detail;
  }
  return null;
}

/** seatFamily reads the family label off a hand-run seat, from whichever field the server (or a test) supplies. */
function seatFamily(s: ExternalSeat): string {
  const any = s as any;
  for (const key of ['family', 'seat_family', 'model_family', 'family_label', 'Family']) {
    if (typeof any[key] === 'string' && any[key]) return any[key];
  }
  if (any.backend_model && typeof any.backend_model.family === 'string' && any.backend_model.family) return any.backend_model.family;
  return '';
}

function managedState(s: ManagedSeat): string {
  const any = s as any;
  return String(any.state ?? any.status ?? any.desired_state ?? '');
}

function managedStage(s: ManagedSeat): string {
  const any = s as any;
  const v = any.current_stage ?? any.stage;
  if (v != null) return String(v);
  // fall back to task key only when no stage id is present
  return any.current == null ? '' : String(any.current);
}

function managedTask(s: ManagedSeat): string {
  const any = s as any;
  for (const key of ['current', 'task', 'task_key', 'taskKey', 'title']) {
    if (any[key] != null && any[key] !== '') return String(any[key]);
  }
  return '';
}

function managedRole(s: ManagedSeat): string {
  const any = s as any;
  if (any.role == null || any.role === '') return '';
  return String(any.role);
}

function managedEffort(s: ManagedSeat): number {
  const any = s as any;
  const v = any.effort ?? any.effort_id;
  return typeof v === 'number' ? v : (v == null || v === '' ? 0 : Number(v) || 0);
}

function managedStarted(s: ManagedSeat): number {
  const any = s as any;
  for (const key of ['started', 'since', 'started_at', 'startedAt']) {
    const v = any[key];
    if (v != null && v !== '') return typeof v === 'number' ? v : Number(v) || 0;
  }
  return 0;
}

/** isFreebuffSeat says the seat runs the Freebuff program, the only one with this login. */
function isFreebuffSeat(s: ManagedSeat): boolean {
  const any = s as any;
  if (String(any.provider ?? '').toLowerCase() === 'freebuff') return true;
  const cmd: string[] = Array.isArray(any.command) ? any.command : [];
  return cmd.length > 0 && /(^|\/)freebuff$/.test(cmd[0]);
}

function managedTerminal(s: ManagedSeat): boolean {
  const any = s as any;
  const t = any.terminal;
  if (typeof t === 'boolean') return t;
  if (typeof t === 'string') return t.trim().length > 0;
  return !!t;
}

export class SeatsPage {
  private msg = '';
  private managedMsg = '';
  private managed: ManagedSeat[] = [];
  private editing = new Set<string>();
  private logins = new Map<string, { state: string; url?: string; email?: string; note?: string }>();
  private backlogHost = h('div', { attrs: { 'data-role': 'seat-backlog-panel' } });
  private lightbox: ModalHandle | null = null;
  terminalWorkspace: SeatTerminalWorkspace | null;
  constructor(private host: HTMLElement, private deps: SeatsPageDeps, third?: any) {
    let ws = third;
    if (third && typeof third === 'object' && typeof third.open !== 'function') {
      ws = third.terminalWorkspace ?? third.workspace ?? third.terminals ?? third.seatTerminals ?? null;
    }
    if (ws == null && third && typeof third.factory === 'function') {
      ws = new SeatTerminalWorkspace({ factory: third.factory, url: third.url ?? ((tab: any) => (tab?.node && tab.node !== 'local' ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign))) });
    }
    this.terminalWorkspace = ws ?? this.deps.terminalWorkspace ?? this.deps.terminals ?? this.deps.seatTerminals ?? null;
  }

  mount(): () => void {
    const unmountBacklog = new SeatTaskBacklog(this.backlogHost, this.deps as any).mount();
    void this.load();
    return () => { unmountBacklog(); this.lightbox?.close(); this.terminalWorkspace?.destroy?.(); };
  }

  async load(): Promise<void> {
    // Managed seats do not depend on the coordinator module, so load them even
    // when the hand-run coordinator is unavailable.
    const managedFn = (this.deps.managedSeats ?? this.deps.listManagedSeats) as any;
    if (managedFn) {
      try { this.managed = await managedFn('local'); }
      catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); this.managed = []; }
    }

    const hasCoord = typeof this.deps.coordStatus === 'function';
    if (!hasCoord) {
      this.renderManagedOnly();
      return;
    }
    let seats: ExternalSeat[] = [];
    let report: CoordReport | null = null;
    try {
      const st = await (this.deps.coordStatus as any)({ quiet: true });
      report = st.last_run;
      seats = (await this.deps.externalSeats?.({ quiet: true })) ?? [];
      this.render(seats, report, st.enabled ? (st.dry_run ? 'on, dry run' : 'on') : 'configured, not running');
    } catch (err) {
      if (!managedFn) {
        replace(this.host, h('p', { class: 'field-hint', text: `The coordinator module is off: ${err instanceof Error ? err.message : String(err)}` }));
        return;
      }
      this.msg = `The coordinator module is off: ${err instanceof Error ? err.message : String(err)}`;
      this.render([], null, 'off');
    }
  }

  private renderManagedOnly(): void {
    replace(this.host, this.managedSection(), this.backlogHost);
  }

  private render(seats: ExternalSeat[], report: CoordReport | null, mode: string): void {
    replace(this.host,
      h('h2', { text: `Hand-run seats (coordinator ${mode})` }),
      this.msg ? h('p', { class: 'field-hint', attrs: { 'data-role': 'seats-msg' }, text: this.msg }) : null,
      h('ul', { class: 'seat-list' }, ...seats.map((s) => h('li', { attrs: { 'data-seat': s.callsign } },
        h('strong', { text: s.callsign }),
        h('span', { class: 'seat-family', attrs: { 'data-role': 'seat-family' }, text: seatFamily(s) }),
        seatFamily(s) ? null : h('span', { class: 'field-hint', attrs: { 'data-role': 'seat-family-hint' }, text: 'the model is chosen in the TUI: label it so reviews stay independent' }),
        h('span', { text: ` (${s.session}) — ${seatState(s)}${s.current ? `; task ${s.current}` : ''}${s.last_action ? `; ${s.last_action}` : ''}` }),
         (() => { const r = blockReason(s); return r ? h('span', { class: 'badge badge-blocked', text: 'Blocked', attrs: { title: r, 'data-role': 'seat-blocked' } }) : null; })(),
        h('button', { text: 'Queue', attrs: { type: 'button', 'data-role': 'seat-queue' }, on: { click: () => void this.showQueue(s.callsign) } }),
        s.nudge ? h('button', { text: 'Nudge', attrs: { type: 'button', 'data-role': 'seat-nudge' }, on: { click: () => void this.nudge(s.callsign) } }) : null))),
      this.managedSection(),
      this.backlogHost,
      h('h3', { text: report ? `Last pass ${new Date(report.finished).toLocaleString()}${report.dry ? ' (dry run)' : ''}` : 'No pass yet' }),
      report?.error ? h('p', { class: 'warn-box', text: report.error }) : null,
      h('ul', { attrs: { 'data-role': 'coord-decisions' } }, ...(report?.decisions ?? []).map((d) =>
        h('li', { text: `${d.kind} ${d.task ?? ''} ${d.seat ?? ''}: ${d.detail}` }))),
      h('button', { text: 'Dry run now', attrs: { type: 'button', 'data-role': 'coord-dry' }, on: { click: () => void this.dryRun() } }));
  }

  private managedSection(): HTMLElement {
    const addForm = this.managedAddForm();
    const list = this.managed.length
      ? h('ul', { attrs: { 'data-role': 'managed-seat-list' } }, ...this.managed.map((s) => this.managedRow(s)))
      : h('p', { class: 'field-hint', attrs: { 'data-role': 'managed-empty' }, text: 'No managed seats yet.' });
    return h('section', { attrs: { 'data-role': 'managed-seats' } },
      h('h2', { text: 'Managed seats' }),
      this.managedMsg ? h('p', { class: 'field-hint', attrs: { 'data-role': 'managed-msg' }, text: this.managedMsg }) : null,
      list,
      addForm);
  }

  private managedRow(s: ManagedSeat): HTMLElement {
    const state = managedState(s);
    const stage = managedStage(s);
    const task = managedTask(s);
    const role = managedRole(s);
    const effort = managedEffort(s);
    const started = managedStarted(s);
    const needsAttention = !!(s as any).needs_attention || /needs.attention/i.test(state) || /needs.attention/i.test(String((s as any).status ?? ''));
    const isEditing = this.editing.has(s.callsign);
    const detail = stage !== ''
      ? `, current stage: ${stage}`
        + (effort ? ` (effort ${effort})` : '')
        + (task ? `, task ${task}` : '')
        + (role ? `, role ${role}` : '')
      : '';
    const children: any[] = [
      h('strong', { text: s.callsign }),
      h('span', { attrs: { 'data-role': 'managed-seat-state' }, text: ` — state: ${state}` }),
      h('span', { class: 'field-hint', attrs: { 'data-role': 'managed-seat-account' }, text: (s as any).account_email ? ` · ${(s as any).account_email}` : ' · not signed in' }),
      h('span', { attrs: { 'data-role': 'managed-seat-stage' }, text: detail },
        started > 0 ? h('span', { attrs: { 'data-role': 'elapsed' }, class: 'field-hint', text: `, elapsed ${elapsedText(Date.now() - started)}` }) : null),
    ];
    if (needsAttention) {
      children.push(h('span', { class: 'badge badge-blocked', attrs: { 'data-role': 'needs-attention' }, text: 'Needs attention' }));
      children.push(h('button', { text: 'Terminal', attrs: { type: 'button', 'data-role': 'terminal-link' }, on: { click: () => this.openTerminal(s) } }));
    }
    children.push(h('button', { text: 'Start', attrs: { type: 'button', 'data-role': 'managed-start' }, on: { click: () => void this.startManaged(s.callsign) } }));
    children.push(h('button', { text: 'Stop', attrs: { type: 'button', 'data-role': 'managed-stop' }, on: { click: () => void this.stopManaged(s.callsign) } }));
    children.push(h('button', { text: 'Restart', attrs: { type: 'button', 'data-role': 'managed-restart' }, on: { click: () => void this.restartManaged(s.callsign) } }));
    children.push(h('button', { text: 'Rename', attrs: { type: 'button', 'data-role': 'managed-rename', title: 'Give this stopped seat a new name. Its login stays.' }, on: { click: () => void this.renameManaged(s.callsign) } }));
    children.push(h('button', { text: 'Edit', attrs: { type: 'button', 'data-role': 'managed-edit' }, on: { click: () => { if (isEditing) this.editing.delete(s.callsign); else this.editing.add(s.callsign); void this.load(); } } }));
    children.push(h('button', { text: 'Delete', attrs: { type: 'button', 'data-role': 'managed-delete' }, on: { click: () => void this.deleteManaged(s.callsign) } }));
    children.push(h('button', { text: 'Open terminal', attrs: { type: 'button', 'data-role': 'managed-open-terminal' }, on: { click: () => this.openTerminal(s) } }));
    if (isFreebuffSeat(s)) {
      children.push(h('button', { text: 'Freebuff login', attrs: { type: 'button', 'data-role': 'managed-login' }, on: { click: () => void this.startLogin(s.callsign) } }));
      const login = this.logins.get(s.callsign);
      if (login) children.push(this.loginBlock(s.callsign, login));
    }
    if (isEditing) {
      const providerInput = h('input', { attrs: { 'data-field': 'managed-provider', value: s.provider ?? '' } }) as HTMLInputElement;
      const commandInput = h('input', { attrs: { 'data-field': 'managed-command', value: (s.command ?? []).join(' ') } }) as HTMLInputElement;
      const workdirInput = h('input', { attrs: { 'data-field': 'managed-workdir', value: s.workdir ?? '' } }) as HTMLInputElement;
      const backendInput = h('input', { attrs: { 'data-field': 'managed-backend', value: s.backend ?? '' } }) as HTMLInputElement;
      const profileInput = h('input', { attrs: { 'data-field': 'managed-profile', value: s.profile ?? '' } }) as HTMLInputElement;
      const sessionInput = h('input', { attrs: { 'data-field': 'managed-session', value: s.session ?? '' } }) as HTMLInputElement;
      const desiredInput = h('input', { attrs: { 'data-field': 'managed-desired-state', value: s.desired_state ?? 'stopped' } }) as HTMLInputElement;
      children.push(providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput);
      children.push(h('button', { text: 'Save', attrs: { type: 'button', 'data-role': 'managed-save' }, on: { click: () => void this.saveManaged(s.callsign, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) } }));
    }
    return h('li', { attrs: { 'data-role': 'managed-seat', 'data-seat': s.callsign } }, ...children);
  }

  private managedAddForm(): HTMLElement {
    const callsignInput = h('input', { attrs: { 'data-field': 'managed-callsign', placeholder: 'callsign' } }) as HTMLInputElement;
    const providerInput = h('input', { attrs: { 'data-field': 'managed-provider', placeholder: 'provider' } }) as HTMLInputElement;
    const commandInput = h('input', { attrs: { 'data-field': 'managed-command', placeholder: 'command' } }) as HTMLInputElement;
    const workdirInput = h('input', { attrs: { 'data-field': 'managed-workdir', placeholder: 'workdir' } }) as HTMLInputElement;
    const backendInput = h('input', { attrs: { 'data-field': 'managed-backend', placeholder: 'backend' } }) as HTMLInputElement;
    const profileInput = h('input', { attrs: { 'data-field': 'managed-profile', placeholder: 'profile' } }) as HTMLInputElement;
    const sessionInput = h('input', { attrs: { 'data-field': 'managed-session', placeholder: 'session' } }) as HTMLInputElement;
    const desiredInput = h('input', { attrs: { 'data-field': 'managed-desired-state', placeholder: 'desired state' } }) as HTMLInputElement;
    return h('div', { class: 'row-actions', attrs: { 'data-role': 'managed-add-form' } },
      callsignInput, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput,
      h('button', { text: 'Add', attrs: { type: 'button', 'data-role': 'managed-add' }, on: { click: () => void this.addManaged(callsignInput, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) } }));
  }

  private async addManaged(callsignInput: HTMLInputElement, providerInput: HTMLInputElement, commandInput: HTMLInputElement, workdirInput: HTMLInputElement, backendInput: HTMLInputElement, profileInput: HTMLInputElement, sessionInput: HTMLInputElement, desiredInput: HTMLInputElement): Promise<void> {
    const callsign = callsignInput.value.trim() || 'new-seat';
    const createFn = this.deps.createManagedSeat ?? this.deps.addManagedSeat;
    if (!createFn) return;
    this.managedMsg = '';
    const command = commandInput.value.trim().split(/\s+/).filter((v) => v.length > 0);
    try {
      await createFn({
        callsign,
        node: 'local',
        provider: providerInput.value.trim(),
        command,
        workdir: workdirInput.value.trim(),
        backend: backendInput.value.trim() || callsign,
        profile: profileInput.value.trim() || 'freebuff',
        session: sessionInput.value.trim(),
        desired_state: desiredInput.value.trim() || 'stopped',
      }, 'local');
      this.managedMsg = `added ${callsign}`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }

  private async startManaged(callsign: string): Promise<void> {
    const fn = this.deps.startManagedSeat;
    if (!fn) return;
    try { await fn(callsign, 'local'); this.managedMsg = `${callsign} started`; }
    catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); }
    await this.load();
  }

  private async stopManaged(callsign: string): Promise<void> {
    const fn = this.deps.stopManagedSeat;
    if (!fn) return;
    try { await fn(callsign, 'local'); this.managedMsg = `${callsign} stopped`; }
    catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); }
    await this.load();
  }

  /** loginBlock shows a seat's sign-in: the URL to copy or open while it waits, then who signed in. */
  private loginBlock(callsign: string, login: { state: string; url?: string; email?: string; note?: string }): HTMLElement {
    const parts: any[] = [];
    if (login.state === 'waiting' && login.url) {
      parts.push(
        h('span', { class: 'field-hint', text: ' sign in at: ' }),
        h('code', { class: 'mono', attrs: { 'data-role': 'managed-login-url' }, text: login.url }),
        h('button', { text: 'Copy login URL', attrs: { type: 'button', 'data-role': 'managed-login-copy' }, on: { click: () => void this.copyLogin(callsign, login.url!) } }),
        h('a', { text: 'Open \u2197', attrs: { 'data-role': 'managed-login-open', href: login.url, target: '_blank', rel: 'noopener noreferrer' } }),
      );
    }
    const note = login.state === 'signed_in' ? `signed in as ${login.email || 'the account'}`
      : login.state === 'failed' ? 'the login program ended without signing in'
      : login.state === 'waiting' && !login.url ? 'waiting for the login URL...'
      : login.note ?? '';
    if (note) parts.push(h('span', { class: 'field-hint', attrs: { 'data-role': 'managed-login-note' }, text: ` ${note}` }));
    return h('span', { attrs: { 'data-role': 'managed-login-block', 'data-seat': callsign } }, ...parts);
  }

  private async copyLogin(callsign: string, url: string): Promise<void> {
    const login = this.logins.get(callsign);
    const ok = await (this.deps.copyText ?? copyText)(url);
    if (login) login.note = ok ? 'copied' : 'could not copy: select the URL and copy it by hand';
    await this.load();
  }

  /** startLogin runs the seat's Freebuff login and polls it until the person has signed in. */
  private async startLogin(callsign: string): Promise<void> {
    const start = this.deps.startSeatLogin;
    if (!start) { this.managedMsg = 'Freebuff login is not available on this page'; await this.load(); return; }
    try { this.logins.set(callsign, await start(callsign)); }
    catch (err) { this.logins.delete(callsign); this.managedMsg = err instanceof Error ? err.message : String(err); await this.load(); return; }
    await this.load();
    const poll = this.deps.pollSeatLogin;
    if (!poll) return;
    for (let i = 0; i < 600; i++) {
      await new Promise((r) => setTimeout(r, this.deps.loginPollMs ?? 2000));
      if (!this.logins.has(callsign)) return;
      let r;
      try { r = await poll(callsign); } catch { continue; }
      if (r.state === 'waiting') {
        const cur = this.logins.get(callsign);
        if (cur && r.url && r.url !== cur.url) { this.logins.set(callsign, { ...cur, ...r }); await this.load(); }
        continue;
      }
      this.logins.set(callsign, r);
      await this.load();
      return;
    }
  }

  private async restartManaged(callsign: string): Promise<void> {
    const fn = this.deps.restartManagedSeat;
    if (!fn) return;
    try { await fn(callsign, 'local'); this.managedMsg = `${callsign} restarted`; }
    catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); }
    await this.load();
  }

  /** Rename asks for the new name in the shared prompt dialog and sends it; a stopped seat keeps its login. */
  private async renameManaged(callsign: string): Promise<void> {
    const fn = this.deps.renameManagedSeat;
    if (!fn) return;
    const ask = this.deps.promptName ?? promptDialog;
    const answer = await ask(`New name for ${callsign}:`, { title: 'Rename seat', defaultValue: callsign, confirmLabel: 'Rename' });
    const to = (answer ?? '').trim();
    if (!to || to === callsign) return;
    try { await fn(callsign, to, 'local'); this.managedMsg = `${callsign} renamed to ${to}`; }
    catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); }
    await this.load();
  }

  private async deleteManaged(callsign: string): Promise<void> {
    const fn = this.deps.deleteManagedSeat ?? this.deps.removeManagedSeat;
    if (!fn) return;
    try { await fn(callsign, 'local'); this.managedMsg = `${callsign} deleted`; }
    catch (err) { this.managedMsg = err instanceof Error ? err.message : String(err); }
    await this.load();
  }

  private async saveManaged(callsign: string, providerInput: HTMLInputElement, commandInput: HTMLInputElement, workdirInput: HTMLInputElement, backendInput: HTMLInputElement, profileInput: HTMLInputElement, sessionInput: HTMLInputElement, desiredInput: HTMLInputElement): Promise<void> {
    const fn = this.deps.updateManagedSeat ?? this.deps.editManagedSeat ?? this.deps.patchManagedSeat;
    if (!fn) return;
    const command = commandInput.value.trim().split(/\s+/).filter((v) => v.length > 0);
    try {
      await fn(callsign, {
        callsign,
        provider: providerInput.value.trim(),
        command,
        workdir: workdirInput.value.trim(),
        backend: backendInput.value.trim(),
        profile: profileInput.value.trim(),
        session: sessionInput.value.trim(),
        desired_state: desiredInput.value.trim(),
      }, 'local');
      this.editing.delete(callsign);
      this.managedMsg = `${callsign} updated`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }

  private openTerminal(seat: ManagedSeat): void {
    const ws = this.ensureWorkspace();
    const node = (seat as any).node ?? 'local';
    const tab = {
      key: node && node !== 'local' ? `peer:${node}:${seat.callsign}` : `local:${seat.callsign}`,
      node: node || 'local',
      callsign: seat.callsign,
      kind: (seat as any).provider ?? (seat as any).profile ?? 'managed',
      provider: (seat as any).provider ?? '',
      session: (seat as any).session ?? (seat as any).terminal ?? '',
      queueFile: (seat as any).queue_file ?? (seat as any).queueFile,
      account: (seat as any).account_email ?? '',
      terminal: (seat as any).terminal,
    };
    // The lightbox goes in first: a terminal created before it is in the page measures itself at
    // zero size, and its last rows then run under the send bar.
    this.showLightbox(ws);
    if (typeof ws.open === 'function') ws.open(tab);
    else if (typeof ws.openTab === 'function') ws.openTab(tab);
    else if (typeof ws.openTerminal === 'function') ws.openTerminal(tab);
    else if (typeof ws.addTab === 'function') ws.addTab(tab);
    this.deps.openTerminal?.(tab);
  }

  /**
   * showLightbox puts the terminal workspace in a lightbox over the page. In a terminal Escape and
   * Tab belong to the program, so the lightbox does not close on Escape or trap Tab; it closes from
   * its Close button or a click on the backdrop. Closing detaches the viewer only, the seat session
   * keeps running, and opening it again reattaches.
   */
  private showLightbox(ws: SeatTerminalWorkspace): void {
    if (this.lightbox) return;
    const modal = openModal(ws.el, {
      panelClass: 'seat-terminal-lightbox',
      closeOnEscape: false,
      trapFocus: false,
      onClose: () => { this.lightbox = null; ws.setCloser(null); ws.detach(); },
    });
    modal.panel.setAttribute('aria-label', 'Seat terminal');
    ws.setCloser(() => modal.close());
    this.lightbox = modal;
  }

  private ensureWorkspace(): SeatTerminalWorkspace {
    if (this.terminalWorkspace) return this.terminalWorkspace;
    const factory = this.deps.terminalFactory ?? createSeatTerminal;
    const url = this.deps.terminalUrl ?? ((tab: any) => (tab?.node && tab.node !== 'local' ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign)));
    const ws = new SeatTerminalWorkspace({ factory, url });
    this.terminalWorkspace = ws;
    return ws;
  }

  private async showQueue(cs: string): Promise<void> {
    try {
      const q = await (this.deps as any).seatQueue(cs);
      this.msg = '';
      await this.load();
      this.host.append(h('pre', { class: 'mono', attrs: { 'data-role': 'seat-queue-text' }, text: q.text || '(empty)' }));
    } catch (err) {
      this.msg = `${cs}: ${err instanceof Error ? err.message : String(err)}`;
      await this.load();
    }
  }

  private async nudge(cs: string): Promise<void> {
    try {
      await (this.deps as any).nudgeSeat(cs);
      this.msg = `${cs} nudged`;
    } catch (err) {
      this.msg = `${cs}: ${err instanceof Error ? err.message : String(err)}`;
    }
    await this.load();
  }

  private async dryRun(): Promise<void> {
    try {
      const r = await (this.deps.coordRun as any)?.(true);
      this.msg = `dry run: ${(r.decisions ?? []).length} decision(s), ${(r.writes ?? []).length} BotChat write(s) held back`;
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
}

export function mountSeatsPage(host: HTMLElement): () => void {
  const ws = new SeatTerminalWorkspace({ factory: createSeatTerminal, url: (tab: any) => (tab?.node && tab.node !== 'local' ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign)) });
  return new SeatsPage(host, api, ws).mount();
}
