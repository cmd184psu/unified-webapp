// seats.ts — the seat panel (GET /api/seats): every open stage worked by a seat, a BotChat
// callsign or an interactive program agentflow runs in a terminal session. A terminal seat
// shows the command that opens its session (`tmux attach -t <name>`), so the owner can watch
// and type into it. A seat waiting on the owner (a question, or silence past its budget) takes
// an answer, which is typed into its session; Cancel stops the seat and the stage. Hidden while
// no seat is working. Text goes through h().

import { api, type SeatStage } from './api.js';
import { h, replace } from './dom.js';
import { startPoll, subscribe } from './events.js';

export type SeatDeps = Pick<typeof api, 'seats' | 'answerSeat' | 'cancelSeat'>;

/** seatLabel is where the stage sits: project, effort, task and role. */
export function seatLabel(s: SeatStage): string {
  const where = [s.project, s.effort ? `effort ${s.effort}` : '', s.task ?? ''].filter(Boolean).join(', ');
  return `${where} — ${s.role} on ${s.backend} (stage ${s.stage})`;
}

/** seatsHeading says first whether a seat is waiting on the owner: headed "working", nobody looked for the question. */
export function seatsHeading(seats: SeatStage[]): string {
  const waiting = seats.filter((s) => s.waiting).length;
  const working = seats.length - waiting;
  const busy = working === 1 ? 'One seat is working' : `${working} seats are working`;
  if (!waiting) return `${busy}:`;
  const need = waiting === 1 ? 'A seat is waiting for you' : `${waiting} seats are waiting for you`;
  return working ? `${need}. ${busy}:` : `${need}:`;
}

/** yesText is what the Yes button sends; naming the files leaves the seat nothing to guess. */
export function yesText(s: SeatStage): string {
  const files = (s.waiting?.files ?? []).map((f) => f.path).join(', ');
  return files ? `Yes, go ahead: you may change ${files}. Keep it small, then finish the task.` : 'Yes, go ahead, then finish the task.';
}

export const noText = 'No. Stay inside the files your task names, leave the rest out, then finish the task.';

/** questionCard is a waiting question in plain words; the stage number and terminal command stay under Details. */
function questionCard(s: SeatStage): HTMLElement {
  const files = s.waiting?.files ?? [];
  return h('div', { class: 'warn-box', attrs: { 'data-role': 'seat-question' } },
    h('h3', { text: `AF needs your answer. ${s.task ?? `The ${s.role}`} is stopped until you reply.` }),
    h('p', { text: s.waiting?.question ?? '' }),
    files.length ? h('ul', {}, ...files.map((f) => h('li', {}, h('code', { text: f.path }), h('span', { text: f.reason ? ` ${f.reason}` : '' })))) : null,
    h('p', { text: 'Your reply goes to the seat, and it carries on.' }),
    h('details', {}, h('summary', { text: 'Details' }), h('span', { text: seatLabel(s) }),
      s.attach ? h('code', { class: 'seat-attach', text: s.attach, attrs: { 'data-role': 'seat-attach' } }) : null));
}

export class SeatPanel {
  private seats: SeatStage[] = [];
  private readonly count = h('p');
  private readonly list = h('ul');
  private readonly panel = h('div', { class: 'seat-panel', attrs: { 'data-role': 'seat-panel' } }, this.count, this.list);
  private readonly rows = new Map<number, { el: HTMLElement; info: HTMLElement; yes: HTMLElement; no: HTMLElement; input: HTMLElement; signature: string }>();
  private requested = 0;
  private applied = 0;
  private armed = new Set<number>(); // stages whose Cancel was pressed once
  private off: (() => void) | null = null;
  private stopPoll: (() => void) | null = null;

  constructor(private host: HTMLElement, private deps: SeatDeps) {}

  mount(): () => void {
    this.off = subscribe((ev) => { if (ev.type === 'state.changed') void this.load(); });
    this.stopPoll = startPoll(() => true, () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
    };
  }

  async load(): Promise<void> {
    const request = ++this.requested;
    try {
      const next = await this.deps.seats({ quiet: true });
      if (request < this.applied) return;
      this.applied = request;
      this.seats = next;
    } catch {
      return;
    }
    this.render();
  }

  private async reply(stage: number, text: string): Promise<void> {
    await this.deps.answerSeat(stage, text);
    await this.load();
  }

  private async answer(stage: number, input: HTMLInputElement): Promise<void> {
    const text = input.value.trim();
    if (!text) return;
    await this.deps.answerSeat(stage, text);
    input.value = '';
    await this.load();
  }

  private async cancel(stage: number, button: HTMLElement): Promise<void> {
    if (!this.armed.has(stage)) {
      this.armed.add(stage);
      button.textContent = 'Really cancel the stage';
      return;
    }
    await this.deps.cancelSeat(stage);
    this.armed.delete(stage);
    button.textContent = 'Cancel';
    await this.load();
  }

  render(): void {
    const live = new Set(this.seats.map((s) => s.stage));
    for (const [stage, row] of this.rows) {
      if (live.has(stage)) continue;
      this.list.removeChild(row.el);
      this.rows.delete(stage);
      this.armed.delete(stage);
    }
    if (!live.size) {
      this.host.setAttribute('hidden', '');
      return;
    }
    if (this.panel.parentNode !== this.host) replace(this.host, this.panel);
    const label = seatsHeading(this.seats);
    if (this.count.textContent !== label) this.count.textContent = label;
    for (const s of this.seats) {
      let row = this.rows.get(s.stage);
      if (!row) {
        const input = h('input', { attrs: { type: 'text', placeholder: 'Answer the seat', 'data-role': 'seat-answer' } }) as HTMLInputElement;
        const cancel = h('button', { text: 'Cancel', attrs: { type: 'button', 'data-role': 'seat-cancel' } });
        cancel.addEventListener('click', () => void this.cancel(s.stage, cancel));
        const info = h('div');
        const quick = (text: string, role: string, say: () => string) =>
          h('button', { text, attrs: { type: 'button', 'data-role': role, hidden: '' }, on: { click: () => void this.reply(s.stage, say()) } });
        const yes = quick('Yes, go ahead', 'seat-yes', () => yesText(this.seats.find((x) => x.stage === s.stage) ?? s));
        const no = quick('No, stay inside the task', 'seat-no', () => noText);
        const el = h('li', { attrs: { 'data-stage': String(s.stage) } }, info,
          h('div', { class: 'seat-actions' }, yes, no, input,
            h('button', { text: 'Send', attrs: { type: 'button', 'data-role': 'seat-send' }, on: { click: () => void this.answer(s.stage, input) } }), cancel));
        row = { el, info, yes, no, input, signature: '' };
        this.rows.set(s.stage, row);
        this.list.appendChild(el);
      }
      const signature = JSON.stringify([seatLabel(s), s.attach, s.model, s.waiting?.message]);
      if (row.signature !== signature) {
        const asking = s.waiting?.kind === 'seat_question' && !!s.waiting.question;
        for (const b of [row.yes, row.no]) {
          if (asking) b.removeAttribute('hidden');
          else b.setAttribute('hidden', '');
        }
        row.input.setAttribute('placeholder', asking ? 'or type a reply' : 'Answer the seat');
        if (asking) replace(row.info, questionCard(s));
        else {
          replace(row.info, h('span', { text: seatLabel(s) }),
            s.attach ? h('code', { class: 'seat-attach', text: s.attach, attrs: { 'data-role': 'seat-attach' } }) : h('span', { text: ` — ${s.model} on BotChat` }),
            s.waiting ? h('div', { class: 'warn-box', text: s.waiting.message }) : null);
        }
        row.signature = signature;
      }
    }
    this.host.removeAttribute('hidden');
  }
}
