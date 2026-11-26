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

export class SeatPanel {
  private seats: SeatStage[] = [];
  private readonly count = h('p');
  private readonly list = h('ul');
  private readonly panel = h('div', { class: 'seat-panel', attrs: { 'data-role': 'seat-panel' } }, this.count, this.list);
  private readonly rows = new Map<number, { el: HTMLElement; info: HTMLElement; signature: string }>();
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
    const label = live.size === 1 ? 'One seat is working:' : `${live.size} seats are working:`;
    if (this.count.textContent !== label) this.count.textContent = label;
    for (const s of this.seats) {
      let row = this.rows.get(s.stage);
      if (!row) {
        const input = h('input', { attrs: { type: 'text', placeholder: 'Answer the seat', 'data-role': 'seat-answer' } }) as HTMLInputElement;
        const cancel = h('button', { text: 'Cancel', attrs: { type: 'button', 'data-role': 'seat-cancel' } });
        cancel.addEventListener('click', () => void this.cancel(s.stage, cancel));
        const info = h('div');
        const el = h('li', { attrs: { 'data-stage': String(s.stage) } }, info,
          h('div', { class: 'seat-actions' }, input,
            h('button', { text: 'Send', attrs: { type: 'button', 'data-role': 'seat-send' }, on: { click: () => void this.answer(s.stage, input) } }), cancel));
        row = { el, info, signature: '' };
        this.rows.set(s.stage, row);
        this.list.appendChild(el);
      }
      const signature = JSON.stringify([seatLabel(s), s.attach, s.model, s.waiting?.message]);
      if (row.signature !== signature) {
        replace(row.info, h('span', { text: seatLabel(s) }),
          s.attach ? h('code', { class: 'seat-attach', text: s.attach, attrs: { 'data-role': 'seat-attach' } }) : h('span', { text: ` — ${s.model} on BotChat` }),
          s.waiting ? h('div', { class: 'warn-box', text: s.waiting.message }) : null);
        row.signature = signature;
      }
    }
    this.host.removeAttribute('hidden');
  }
}
