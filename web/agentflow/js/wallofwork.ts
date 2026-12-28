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

/** MAKER_LABEL names each maker as the Wall of work shows it, by the name a home or provider gives. */
const MAKER_LABEL: Record<string, string> = { freebuff: 'Freebuff', grok: 'Grok', codex: 'Codex', beam: 'Beam' };

/** makerOf is the maker of a home or provider: the known name, or the name with a capital letter. */
function makerOf(name: string): string {
  const known = MAKER_LABEL[name.toLowerCase()];
  if (known) return known;
  return name.charAt(0).toUpperCase() + name.slice(1);
}

/** WallCard is one running job as the Wall of work shows it. */
export interface WallCard {
  /** What the job does, such as "Writing a.go". */
  what: string;
  /** The seat that does the job; the provider's name for a job without a seat. */
  seat: string;
  /** Who makes the seat's model: Freebuff, Grok, Codex or Beam. */
  maker: string;
  /** The home or account that the job works for. */
  account: string;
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
      if (seat.job) cards.push(wallCardOf(seat.job, seat.callsign, home.title, makerOf(home.provider ?? 'freebuff'), seat.peer ?? '', 'watch'));
    }
  }
  for (const provider of view.providers ?? []) {
    const peer = provider.node ?? '';
    for (const job of provider.jobs) cards.push(wallCardOf(job, provider.name, provider.name, makerOf(provider.name), peer, 'output'));
  }
  return cards;
}

/** wallCardOf makes the card of one running job. A job on a peer node opens that node's terminal. */
function wallCardOf(job: SeatJob, seat: string, account: string, maker: string, peer: string, action: WallCard['action']): WallCard {
  return {
    what: `${WALL_ROLE_WORD[job.role] ?? 'Working on'} ${job.name ?? job.project}`,
    seat,
    maker,
    account,
    computer: peer || 'local',
    project: job.project,
    last_output: job.last_output,
    action,
    stage: job.stage,
    peer,
    task: job.task ?? '',
  };
}

/** makerBadge is the maker's name as a coloured label, in the project's existing badge style. */
function makerBadge(maker: string): HTMLElement {
  return h('span', { class: `badge maker-${maker.toLowerCase()}`, text: maker, attrs: { 'data-maker': maker } });
}

/** wallCardEl is one closed card; pressing it opens the job's live output through openWorker. */
function wallCardEl(card: WallCard): HTMLElement {
  const attrs = {
    type: 'button', title: `Open the live output of ${card.seat}`,
    'data-wall-card': '', 'data-do': card.action, 'data-seat': card.seat, 'data-peer': card.peer,
    'data-stage': card.stage, 'data-task': card.task, 'data-maker': card.maker,
  };
  return h('button', { class: 'ui-tile seat-tile ui-tile-open', attrs },
    h('span', {}, h('strong', { text: card.what }), h('br', {}),
      h('small', {}, makerBadge(card.maker),
        h('span', { text: ` ${card.seat} · ${card.account} · ${card.project} · ${card.computer}` })), h('br', {}),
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
