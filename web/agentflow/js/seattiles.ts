// seattiles.ts — the pieces all cards of the Seats page are made of.

import { ago } from './bits.js';
import { h, type Child } from './dom.js';
import { icon } from './icons.js';
import { outOfHours, seatWord } from './seathome.js';
import type { Home, HomeSeat, Provider, SeatJob } from './workapi.js';

const ROLE_WORD: Record<string, string> = { worker: 'Writing', planner: 'Planning', plan_reviewer: 'Reviewing the plan', reviewer: 'Checking', merger: 'Merging' };
const MAKERS: Record<string, string> = { freebuff: 'Freebuff', grok: 'Grok', codex: 'Codex', beam: 'Beam' };

/** cardTitle is the name of an account with the coloured label of its maker. */
export function cardTitle(title: string, maker: string): HTMLElement {
  return h('h3', {}, `${title} `, h('span', { class: `maker ${maker}`, text: MAKERS[maker] ?? maker }));
}

/** cards is the grid the accounts of a tab stand in. */
export function cards(list: HTMLElement[]): HTMLElement {
  return h('div', { class: 'seat-cards' }, ...list);
}

/** computerRow is one computer on the card of an account that every computer uses. */
export function computerRow(name: string, right: Child, ...body: Child[]): HTMLElement {
  return h('div', { class: 'on-computer', attrs: { 'data-computer': name } }, h('div', { class: 'home-head' }, h('strong', { text: name }), right), ...body);
}

export function jobWord(job: SeatJob): string {
  return `${ROLE_WORD[job.role] ?? 'Working on'} ${job.name ?? job.project}`;
}

/** seatTile shows what a seat is doing, or how it stands. Pressing it opens the seat's terminal (U4). */
export function seatTile(home: Home, seat: HomeSeat): HTMLElement {
  const job = seat.job;
  const name = seat.model ? `${seat.callsign} · ${seat.model.split(' ')[0]}` : seat.callsign;
  const note = job ? h('small', {}, `${name} · ${job.project}${job.for ? ` for ${job.for}` : ''} · `, ago(job.last_output)) : h('small', { text: name });
  const attrs = { type: 'button', 'data-do': 'watch', 'data-seat': seat.callsign, 'data-peer': seat.peer ?? '', title: `Open the terminal of ${seat.callsign}`, disabled: !seat.open };
  return h('button', { class: outOfHours(seat) ? 'ui-tile seat-tile spent' : 'ui-tile seat-tile', attrs },
    h('span', {}, job ? jobWord(job) : seatWord(home, seat), h('br', {}), note), icon('terminal'));
}

/** freeSeats is how many more jobs a provider can do at once. */
export function freeSeats(provider: Provider): number {
  return provider.models.length === 0 ? 0 : Math.max(0, provider.seats - provider.jobs.length);
}

/** providerTiles are the jobs of a provider on one computer, and its free seats. */
export function providerTiles(provider: Provider): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (const job of provider.jobs) out.push(outputTile(provider, job));
  if (provider.until || provider.on === false) return out;
  for (let i = 0; i < freeSeats(provider); i++) out.push(h('div', { class: 'ui-tile seat-tile' }, h('span', { text: 'Free' })));
  return out;
}

/** outputTile shows a job of a provider without terminals. Pressing it opens what the job has written so far (U4). */
function outputTile(provider: Provider, job: SeatJob): HTMLElement {
  const attrs = { type: 'button', title: 'Show its output', 'data-do': 'output', 'data-stage': job.stage, 'data-seat': provider.name, 'data-task': job.task ?? '' };
  return h('button', { class: 'ui-tile seat-tile', attrs }, h('span', {}, jobWord(job), h('br', {}), h('small', {}, `${job.project} · `, ago(job.last_output))), icon('log'));
}
