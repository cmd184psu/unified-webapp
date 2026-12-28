// wallofwork.ts — the Wall of work: one closed card for every running job of every provider and computer.

import { openModal } from '@shared';
import { ago } from './bits.js';
import { h, replace } from './dom.js';
import { icon } from './icons.js';
import { Page } from './page.js';
import { openWorker } from './watch.js';
import { workApi, type HomesView, type SeatJob } from './workapi.js';

/** What a seat's role says the job does, as the first word of its card. */
const WALL_ROLE_WORD: Record<string, string> = { worker: 'Writing', planner: 'Planning', plan_reviewer: 'Reviewing the plan', reviewer: 'Checking', merger: 'Merging' };

/** WallCard is one running job as the Wall of work shows it. */
export interface WallCard {
  /** What the job does, such as "Writing a.go". */
  what: string;
  /** The seat that does the job; the provider's name for a job without a seat. */
  seat: string;
  /** The home or provider that the job works for. */
  provider: string;
  /** The computer that runs the job, "local" for this one. */
  computer: string;
  project: string;
  /** Unix ms when the job last wrote. */
  last_output: number;
  /** How pressing the card opens its live output. */
  action: 'watch' | 'output';
  /** The stage whose live output or terminal opens. */
  stage: number;
  /** The paired node that has the job, empty for this computer. */
  peer: string;
  /** The task the job belongs to, empty when it has none. */
  task: string;
}

/** wallCards lists one card for every running job in the homes view, of every home and provider. */
export function wallCards(view: HomesView): WallCard[] {
  const cards: WallCard[] = [];
  for (const home of view.homes) {
    for (const seat of home.seats) {
      if (seat.job) cards.push(wallCardOf(seat.job, seat.callsign, home.title, seat.peer ?? '', 'watch'));
    }
  }
  for (const provider of view.providers ?? []) {
    const peer = provider.node ?? '';
    for (const job of provider.jobs) cards.push(wallCardOf(job, provider.name, provider.name, peer, 'output'));
  }
  return cards;
}

/** wallCardOf makes the card of one running job. A job on a peer node opens that node's terminal. */
function wallCardOf(job: SeatJob, seat: string, provider: string, peer: string, action: WallCard['action']): WallCard {
  return {
    what: `${WALL_ROLE_WORD[job.role] ?? 'Working on'} ${job.name ?? job.project}`,
    seat,
    provider,
    computer: peer || 'local',
    project: job.project,
    last_output: job.last_output,
    action,
    stage: job.stage,
    peer,
    task: job.task ?? '',
  };
}

/** wallCardEl is one closed card; pressing it opens the job's live output through openWorker. */
function wallCardEl(card: WallCard): HTMLElement {
  const attrs = {
    type: 'button', title: `Open the live output of ${card.seat}`,
    'data-wall-card': '', 'data-do': card.action, 'data-seat': card.seat, 'data-peer': card.peer,
    'data-stage': card.stage, 'data-task': card.task,
  };
  return h('button', { class: 'ui-tile seat-tile ui-tile-open', attrs },
    h('span', {}, h('strong', { text: card.what }), h('br', {}),
      h('small', { text: `${card.seat} · ${card.provider} · ${card.project} · ${card.computer}` }), h('br', {}),
      h('small', {}, ago(card.last_output))),
    icon(card.action === 'watch' ? 'terminal' : 'log'));
}

/** WallOfWork shows every running job as a closed card; pressing one opens its live output. */
export class WallOfWork extends Page {
  private cards: WallCard[] = [];

  protected async load(): Promise<unknown> {
    this.cards = wallCards(await workApi.homes());
    return this.cards;
  }

  protected draw(host: HTMLElement): void {
    replace(host, this.cards.length === 0 ? h('p', { class: 'ui-tile-note', text: 'No job is running.' }) : this.board());
  }

  private board(): HTMLElement {
    const board = h('div', { class: 'ui-columns' });
    for (const card of this.cards) board.appendChild(wallCardEl(card));
    return board;
  }

  protected press(action: string, el: HTMLElement): void {
    if (action === 'watch' || action === 'output') openWorker(el);
  }
}

/** openWallOfWork opens the Wall of work in the shared modal. */
export function openWallOfWork(): void {
  const host = h('div');
  const page = new WallOfWork();
  function close(): void {
    page.dispose();
  }
  openModal(host, { title: 'Wall of work', panelClass: 'af-dialog', onClose: close });
  page.mount(host);
}
