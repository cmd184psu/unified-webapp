// seatspage.ts — the Seats tab (AF-13, AF-16): one card per hand-driven seat with the exact
// message to paste into it (the stopgap's pastes.py rules, now served by the coordinator
// module), its own copy button, its queue file, its screen state, and the owner's nudge policy
// with a pause button. The owner registers seats in the form at the bottom; nothing here types
// into a session, and freebuff/gui seats start with nudges off.

import { api, type CoordReport, type ExternalSeat, type Peer, type RemoteSeat, type SeatInput, type SeatPolicy, peerSeatTerminalURL, seatTerminalURL } from './api.js';
import { h, replace } from './dom.js';
import { subscribe } from './events.js';
import { SeatTerminalWorkspace, type SeatTerminalTab } from './seatsterminals.js';
import type { SeatTerminalFactory } from './seatterminal.js';

export type SeatsPageDeps = Pick<
  typeof api,
  'coordStatus' | 'coordRun' | 'externalSeats' | 'seatQueue' | 'nudgeSeat' | 'saveSeat' | 'deleteSeat' | 'pauseSeat'
> & {
  /** copy writes text to the clipboard; the default tries the Clipboard API, then execCommand. */
  copy?: (text: string) => Promise<boolean>;
  /** The xterm renderer; injected here so the page and its tests never import xterm. */
  factory?: SeatTerminalFactory;
  /** B120's paired-node inventory and Request update contracts. */
  peers?: typeof api.peers;
  peerSeats?: typeof api.peerSeats;
  peerSeatNudge?: typeof api.peerSeatNudge;
  newPeerRequestID?: typeof api.newPeerRequestID;
  seatTerminalInfo?: typeof api.seatTerminalInfo;
  peerSeatTerminalInfo?: typeof api.peerSeatTerminalInfo;
};

/** copyText is the card's copy button: Clipboard API first, a hidden textarea and
 * document.execCommand('copy') when that is unavailable (an insecure origin, an older page). */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the legacy path.
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    const ok = typeof document.execCommand === 'function' && document.execCommand('copy');
    ta.remove();
    return !!ok;
  } catch {
    return false;
  }
}

/** policyLine renders the nudge policy in one line. */
export function policyLine(p: SeatPolicy): string {
  if (!p || !p.enabled) return 'nudges off';
  if (p.paused) return 'nudges paused';
  const parts = [`nudges on (${p.trigger || 'idle'}`];
  if (p.idle_minutes > 0) parts.push(`after ${p.idle_minutes}m idle`);
  if (p.min_gap_minutes > 0) parts.push(`gap ${p.min_gap_minutes}m`);
  if (p.max_per_hour > 0) parts.push(`max ${p.max_per_hour}/h`);
  if (p.quiet_hours) parts.push(`quiet ${p.quiet_hours}`);
  return parts.join(', ') + ')';
}

/** seatState is the card's live state line. A gui seat has no terminal, so it is unknown. */
export function seatState(s: ExternalSeat): string {
  if (s.kind === 'gui') return 'state unknown (no terminal)';
  if (!s.running) return 'no session';
  if (s.dead) return 'session ended';
  if (s.halt) return `waits for the owner: ${s.halt}`;
  return s.ready ? `at its input box since ${new Date(s.since).toLocaleTimeString()}` : 'working';
}

function setText(node: HTMLElement, value: string): void {
  if (node.textContent !== value) node.textContent = value;
}

function setHidden(node: HTMLElement, hidden: boolean): void {
  if (node.hasAttribute('hidden') === hidden) return;
  if (hidden) node.setAttribute('hidden', '');
  else node.removeAttribute('hidden');
}

export class SeatsPage {
  seats: ExternalSeat[] = [];
  report: CoordReport | null = null;
  mode = '';
  msg = '';
  private disposed = false;
  private viewReady = false;
  private loadVersion = 0;
  private statusVersion = 0;
  private queueVersion = 0;
  private queueSeat = '';
  private readonly heading = h('h2');
  private readonly notice = h('p', { class: 'field-hint', attrs: { 'data-role': 'seats-msg', hidden: true } });
  private readonly cardList = h('div', { class: 'seat-cards' });
  private readonly empty = h('p', { class: 'field-hint', text: 'No seats registered yet.' });
  private readonly cards = new Map<string, ReturnType<SeatsPage['card']>>();
  private readonly reportHost = h('div');
  private reportSignature = '';
  private readonly queueView = h('pre', { class: 'mono', attrs: { 'data-role': 'seat-queue-text', hidden: true } });
  private readonly terminals: SeatTerminalWorkspace;
  private readonly terminalHost = h('div', { attrs: { 'data-role': 'seat-terminal-workspace-host' } });
  peers: Peer[] = [];
  remoteSeats: RemoteSeat[] = [];
  private peersLoaded = false;
  private timer: ReturnType<typeof setInterval> | undefined;

  constructor(private host: HTMLElement, private deps: SeatsPageDeps) {
    this.terminals = new SeatTerminalWorkspace({
      factory: deps.factory,
      url: (tab) => tab.node === 'local' ? seatTerminalURL(tab.callsign) : peerSeatTerminalURL(tab.node, tab.callsign),
      requestUpdate: (tab) => this.requestTerminalUpdate(tab),
      metadata: (tab) => this.terminalMetadata(tab),
    });
    this.terminalHost.append(this.terminals.el);
  }

  mount(): () => void {
    void this.load();
    this.timer = setInterval(() => {
      if (!this.disposed) void this.load(true);
    }, 15000);
    const off = subscribe((ev) => {
      if (ev.type === 'seats.update') void this.load(true, true);
      if (ev.type === 'snapshot') void this.load(true);
    });
    return () => {
      this.disposed = true;
      if (this.timer) clearInterval(this.timer);
      off();
    };
  }

  async load(quiet = false, seatsOnly = false): Promise<void> {
    if (this.disposed) return;
    const version = ++this.loadVersion;
    const readStatus = !seatsOnly || !this.viewReady;
    if (readStatus) this.statusVersion = version;
    try {
      const [st, seats] = await Promise.all([
        readStatus ? this.deps.coordStatus({ quiet: true }) : null,
        this.deps.externalSeats({ quiet: true }),
      ]);
      if (this.disposed) return;
      if (st && version === this.statusVersion) {
        this.report = st.last_run;
        this.mode = st.enabled ? (st.dry_run ? 'on, dry run' : 'on') : 'configured, not running';
      }
      if (version === this.loadVersion) this.seats = seats;
      if (version === this.loadVersion || version === this.statusVersion) this.render();
      if (this.deps.peers && !this.peersLoaded) await this.loadPeers();
      else if (this.peersLoaded && this.deps.peers) void this.loadRemote();
    } catch (err) {
      if (this.disposed || version !== this.loadVersion || (quiet && this.viewReady)) return;
      const error = err instanceof Error ? err.message : String(err);
      if (this.viewReady) this.showMessage(error);
      else replace(this.host, h('p', { class: 'field-hint', text: `The coordinator module is off: ${error}` }));
    }
  }

  private showMessage(message: string): void {
    this.msg = message;
    setText(this.notice, message);
    setHidden(this.notice, !message);
  }

  private render(): void {
    if (!this.viewReady) {
      replace(this.host, this.heading, this.notice, this.terminalHost, this.cardList, this.empty, this.addForm(), this.reportHost,
        h('button', { text: 'Dry run now', attrs: { type: 'button', 'data-role': 'coord-dry' }, on: { click: () => void this.dryRun() } }), this.queueView);
      this.viewReady = true;
    }
    this.terminals.sync(this.terminalTabs());
    setText(this.heading, `Hand-run seats (coordinator ${this.mode})`);
    this.showMessage(this.msg);

    const present = new Set(this.seats.map((seat) => seat.callsign));
    for (const [cs, card] of this.cards) {
      if (!present.has(cs)) {
        this.cardList.removeChild(card.el);
        this.cards.delete(cs);
      }
    }
    if (this.queueSeat && !present.has(this.queueSeat)) {
      this.queueSeat = '';
      this.queueVersion++;
      setHidden(this.queueView, true);
      this.queueView.textContent = '';
    }
    for (const [index, seat] of this.seats.entries()) {
      let card = this.cards.get(seat.callsign);
      if (!card) {
        card = this.card(seat);
        this.cards.set(seat.callsign, card);
      }
      card.update(seat);
      const at = this.cardList.childNodes[index];
      if (!at) this.cardList.appendChild(card.el);
      else if (at !== card.el) this.cardList.insertBefore(card.el, at);
    }
    setHidden(this.empty, this.seats.length > 0);

    const report = this.report;
    const reportSignature = JSON.stringify([report?.finished, report?.dry, report?.decisions, report?.error]);
    if (reportSignature !== this.reportSignature) {
      this.reportSignature = reportSignature;
      replace(this.reportHost,
        h('h3', { text: report ? `Last pass ${new Date(report.finished).toLocaleString()}${report.dry ? ' (dry run)' : ''}` : 'No pass yet' }),
        report?.error ? h('p', { class: 'warn-box', text: report.error }) : null,
        h('ul', { attrs: { 'data-role': 'coord-decisions' } }, ...(report?.decisions ?? []).map((d) =>
          h('li', { text: `${d.kind} ${d.task ?? ''} ${d.seat ?? ''}: ${d.detail}` }))));
    }
  }

  private card(initial: ExternalSeat): { el: HTMLElement; update(s: ExternalSeat): void } {
    let current = initial;
    const cs = initial.callsign;
    const heading = h('h3');
    const state = h('p', { class: 'field-hint' });
    const policy = h('p', { class: 'field-hint' });
    const status = h('p');
    const messageHost = h('div');
    const copyHost = h('span');
    const nudgeHost = h('span');
    const log = h('div');
    let logSignature = '';
    const text = h('textarea', { class: 'mono', attrs: { readonly: true, rows: 4, 'data-role': 'seat-message' } }) as HTMLTextAreaElement;
    const empty = h('p', { class: 'field-hint', attrs: { 'data-role': 'seat-empty' }, text: 'nothing to send' });
    const action = (name: string, label: string, run: () => void): HTMLElement =>
      h('button', { text: label, attrs: { type: 'button', 'data-role': `seat-${name}`, 'data-seat': cs }, on: { click: run } });
    const copy = action('copy', 'Copy', () => void this.copy(current.suggested?.message ?? '', copy));
    const pause = action('pause', '', () => void this.pause(current));
    const nudge = action('nudge', 'Nudge', () => void this.nudge(cs));
    const el = h('section', { class: 'seat-card', attrs: { 'data-seat': cs } }, heading, state, policy, status, messageHost,
      h('div', { class: 'row-actions' }, copyHost, pause, action('queue', 'Queue', () => void this.showQueue(cs)), nudgeHost,
        action('remove', 'Remove', () => void this.remove(cs))), log);

    return { el, update: (s) => {
      current = s;
      setText(heading, `${cs} (${s.kind})`);
      setText(state, `${s.where} — ${seatState(s)}; task ${s.current ?? 'none'}`);
      setText(policy, policyLine(s.policy));
      setText(status, s.suggested?.status ? `status: ${s.suggested.status}` : '');
      setHidden(status, !status.textContent);
      setText(pause, s.policy?.paused ? 'Resume nudges' : 'Pause nudges');

      const message = s.suggested?.message ?? '';
      if (text.value !== message) {
        text.value = message;
        text.textContent = message;
      }
      const messageNode = message ? text : empty;
      if (messageHost.firstChild !== messageNode) {
        replace(messageHost, messageNode);
        replace(copyHost, message ? copy : null);
      }
      if (s.nudge !== Boolean(nudgeHost.firstChild)) replace(nudgeHost, s.nudge ? nudge : null);
      const entries = (s.nudge_log ?? []).slice(-3);
      const signature = JSON.stringify(entries);
      if (logSignature !== signature) {
        logSignature = signature;
        replace(log, ...entries.map((e) => h('p', { class: 'field-hint',
          text: `nudged ${new Date(e.at).toLocaleString()}${e.typed ? '' : ' (not typed)'}: ${e.message.slice(0, 80)}` })));
      }
    } };
  }

  private addForm(): HTMLElement {
    const callsign = h('input', { attrs: { placeholder: 'callsign', 'data-field': 'callsign' } }) as HTMLInputElement;
    const kind = h('select', { attrs: { 'data-field': 'kind' } },
      ...['freebuff', 'kilo', 'opencode', 'gui', 'other'].map((k) => h('option', { attrs: { value: k }, text: k }))) as HTMLSelectElement;
    const where = h('input', { attrs: { placeholder: 'tmux session or GUI label', 'data-field': 'where' } }) as HTMLInputElement;
    const queue = h('input', { attrs: { placeholder: 'queue file (optional)', 'data-field': 'queue_file' } }) as HTMLInputElement;
    const enabled = h('input', { attrs: { type: 'checkbox', 'data-field': 'enabled' } }) as HTMLInputElement;
    return h('section', { class: 'seat-add' },
      h('h3', { text: 'Register a seat' }),
      callsign, kind, where, queue,
      h('label', { class: 'field-hint' }, enabled, ' nudges on'),
      h('button', {
        text: 'Add seat',
        attrs: { type: 'button', 'data-role': 'seat-add' },
        on: { click: () => void this.add(callsign, kind, where, queue, enabled) },
      }),
    );
  }

  private async add(callsign: HTMLInputElement, kind: HTMLSelectElement, where: HTMLInputElement, queue: HTMLInputElement, enabled: HTMLInputElement): Promise<void> {
    const seat: SeatInput = {
      callsign: callsign.value.trim(),
      kind: kind.value,
      where: where.value.trim(),
      queue_file: queue.value.trim() || undefined,
      policy: {
        enabled: enabled.checked,
        trigger: 'both',
        idle_minutes: 60,
        min_gap_minutes: 60,
        max_per_hour: 1,
      },
    };
    try {
      await this.deps.saveSeat(seat);
      this.msg = `registered ${seat.callsign}`;
      if (callsign.value.trim() === seat.callsign && kind.value === seat.kind && where.value.trim() === seat.where &&
          queue.value.trim() === (seat.queue_file ?? '') && enabled.checked === seat.policy?.enabled) {
        callsign.value = where.value = queue.value = '';
        kind.value = 'freebuff';
        enabled.checked = false;
      }
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load(false, true);
  }

  private async copy(message: string, b: HTMLElement): Promise<void> {
    const ok = await (this.deps.copy ?? copyText)(message);
    b.textContent = ok ? 'Copied' : 'Copy failed';
    setTimeout(() => { b.textContent = 'Copy'; }, 1500);
  }

  private async pause(s: ExternalSeat): Promise<void> {
    try {
      await this.deps.pauseSeat(s.callsign, !s.policy?.paused);
      this.msg = `${s.callsign}: nudges ${s.policy?.paused ? 'resumed' : 'paused'}`;
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load(false, true);
  }

  private async remove(cs: string): Promise<void> {
    try {
      await this.deps.deleteSeat(cs);
      this.msg = `removed ${cs}`;
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load(false, true);
  }

  private async showQueue(cs: string): Promise<void> {
    const version = ++this.queueVersion;
    if (this.queueSeat !== cs) setHidden(this.queueView, true);
    this.queueSeat = cs;
    try {
      const q = await this.deps.seatQueue(cs);
      if (this.disposed || version !== this.queueVersion) return;
      this.showMessage(`${cs} queue: ${q.text ? 'read' : '(empty)'}`);
      setText(this.queueView, q.text || '(empty)');
      setHidden(this.queueView, false);
    } catch (err) {
      if (this.disposed || version !== this.queueVersion) return;
      setHidden(this.queueView, true);
      this.showMessage(`${cs}: ${err instanceof Error ? err.message : String(err)}`);
    }
  }

  private async nudge(cs: string): Promise<void> {
    try {
      await this.deps.nudgeSeat(cs);
      this.msg = `${cs} nudged`;
    } catch (err) {
      this.msg = `${cs}: ${err instanceof Error ? err.message : String(err)}`;
    }
    await this.load(false, true);
  }

  private async loadPeers(): Promise<void> {
    this.peersLoaded = true;
    if (!this.deps.peers) return;
    try {
      const view = await this.deps.peers({ quiet: true });
      this.peers = (view.peers ?? []).filter((p) => p.enabled);
    } catch {
      this.peers = [];
    }
    await this.loadRemote();
  }

  private async loadRemote(): Promise<void> {
    if (!this.deps.peerSeats || this.peers.length === 0) {
      this.remoteSeats = [];
      if (!this.disposed) this.render();
      return;
    }
    const lists = await Promise.all(this.peers.map(async (p) => {
      try {
        const view = await this.deps.peerSeats!(p.name, { quiet: true });
        return (view.seats ?? []).map((seat) => ({ ...seat, node: p.name }));
      } catch {
        return [];
      }
    }));
    if (this.disposed) return;
    this.remoteSeats = lists.flat();
    this.render();
  }

  private terminalTabs(): SeatTerminalTab[] {
    const local = this.seats.map((seat): SeatTerminalTab => ({
      key: `local:${seat.callsign}`,
      node: 'local',
      callsign: seat.callsign,
      kind: seat.kind,
      provider: seat.kind,
      session: seat.where,
      queueFile: seat.queue_file,
      terminal: seat.kind !== 'gui' && !!seat.where,
    }));
    const remote = this.remoteSeats.map((seat): SeatTerminalTab => ({
      key: `peer:${seat.node}:${seat.callsign}`,
      node: seat.node,
      callsign: seat.callsign,
      kind: seat.kind,
      provider: seat.kind,
      session: seat.session,
      queueFile: seat.queue_file ?? seat.queue_name,
      terminal: seat.kind !== 'gui',
    }));
    return [...local, ...remote];
  }

  private async terminalMetadata(tab: SeatTerminalTab): Promise<Partial<SeatTerminalTab>> {
    if (tab.node === 'local') {
      if (!this.deps.seatTerminalInfo) return {};
      const info = await this.deps.seatTerminalInfo(tab.callsign, { quiet: true });
      return { node: info.node || tab.node, provider: info.provider || tab.provider, session: info.session, queueFile: info.queue_file, terminal: info.terminal };
    }
    if (!this.deps.peerSeatTerminalInfo) return {};
    const info = await this.deps.peerSeatTerminalInfo(tab.node, tab.callsign, { quiet: true });
    return { node: info.node || tab.node, provider: info.provider || tab.provider, session: info.session, queueFile: info.queue_file, terminal: info.terminal };
  }

  private async requestTerminalUpdate(tab: SeatTerminalTab): Promise<string> {
    if (tab.node === 'local') {
      await this.deps.nudgeSeat(tab.callsign);
      return `update requested for ${tab.callsign}`;
    }
    if (!this.deps.peerSeatNudge || !this.deps.newPeerRequestID) {
      throw new Error('the paired-node nudge contract is not available');
    }
    const receipt = await this.deps.peerSeatNudge(tab.node, tab.callsign, this.deps.newPeerRequestID());
    return receipt.detail || `update requested for ${tab.callsign}`;
  }

  private async dryRun(): Promise<void> {
    try {
      const r = await this.deps.coordRun(true);
      this.msg = `dry run: ${(r.decisions ?? []).length} decision(s), ${(r.writes ?? []).length} BotChat write(s) held back`;
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
}

export function mountSeatsPage(host: HTMLElement, factory?: SeatTerminalFactory): () => void {
  return new SeatsPage(host, factory ? { ...api, factory } : api).mount();
}
