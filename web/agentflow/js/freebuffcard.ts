// freebuffcard.ts — the card of a Freebuff home. Only one computer at a time works in it: the owner chooses which, or
// leaves that to AF.

import { createToggle } from '@shared';
import { counted, symbolButton } from './bits.js';
import { h, type Child } from './dom.js';
import { busySeats, clock, homeNote, needsSignIn, otherAccount, stateNow } from './seathome.js';
import { cardTitle, seatTile } from './seattiles.js';
import type { Computer, Home, HomeUsedUp } from './workapi.js';

/** FreebuffActs is what the page does when something on a card is switched or chosen. */
export interface FreebuffActs {
  flip(home: Home, on: boolean): void;
  place(home: Home, computer: string): void;
  /** choosing says that the list of computers is open, so the page is not drawn again under it. */
  choosing(open: boolean): void;
}

export function freebuffCard(home: Home, computers: Computer[], acts: FreebuffActs): HTMLElement {
  const data = { home: home.name };
  const on = stateNow(home) !== 'off';
  const toggle = home.state === 'leaving' ? null : createToggle({ checked: on, label: on ? 'On' : 'Off', onChange: acts.flip.bind(acts, home) });
  const card = h('section', { class: 'ui-card home-card', attrs: { 'data-home-card': home.name } },
    h('div', { class: 'home-head' }, cardTitle(home.title, 'freebuff'), toggle),
    h('div', { class: 'home-account' }, h('span', { text: home.account || 'No account yet', attrs: { title: home.account } }), symbolButton('edit', 'Change the account', 'account', { data })),
    on ? worksOn(home, computers, acts) : null, moveNote(home, computers));
  if (home.strikes) card.appendChild(h('span', { class: 'strikes', text: counted(home.strikes, 'strike') }));
  const note = homeNote(home);
  if (note) card.appendChild(h('p', { class: 'ui-tile-note', text: note }));
  if (!on) return card;
  if (otherAccount(home)) {
    card.appendChild(h('div', { class: 'button-row' }, symbolButton('retry', 'Sign in again', 'signin', { word: 'Sign in again', data }), symbolButton('approve', 'Use this account', 'accept', { word: 'Use it anyway', data })));
  }
  card.appendChild(paceChoice(home));
  for (const seat of home.seats) card.appendChild(seatTile(home, seat));
  for (const item of home.used_up ?? []) card.appendChild(usedUpRow(home, item));
  return card;
}

/** worksOn is the list of computers a home can be given to. Automatic leaves the choice to AF. */
function worksOn(home: Home, computers: Computer[], acts: FreebuffActs): HTMLElement | null {
  const place = home.place;
  if (!place || computers.length < 2) return null;
  const select = h('select', { class: 'ui-input', attrs: { 'data-works-on': home.name, title: 'Automatic: an idle home goes to the computer that needs a seat. A computer: the home moves there and stays.' } },
    option('', place.pinned ? 'Automatic' : `Automatic: now on ${place.at || place.to}`, !place.pinned, false)) as HTMLSelectElement;
  for (const c of computers) select.appendChild(option(c.name, c.off ? `${c.name} (off)` : c.name, place.pinned && place.to === c.name, c.off));
  select.addEventListener('change', chosen.bind(null, home, acts));
  select.addEventListener('focus', acts.choosing.bind(acts, true));
  select.addEventListener('blur', acts.choosing.bind(acts, false));
  const now = place.pinned && place.at && place.at !== place.to ? h('small', { text: `Now on ${place.at}` }) : null;
  return h('label', { class: 'works-on' }, h('small', { text: 'Works on' }), select, now);
}

function option(value: string, word: string, selected: boolean, disabled: boolean): HTMLElement {
  return h('option', { text: word, attrs: { value, selected, disabled } });
}

function chosen(home: Home, acts: FreebuffActs, ev: Event): void {
  acts.choosing(false);
  acts.place(home, (ev.target as HTMLSelectElement).value);
}

/** MoveNote is where a home goes and what it waits for, with what the owner can do about it. */
export interface MoveNote {
  text: string;
  warn: boolean;
  act?: 'now' | 'take' | 'signin';
}

/** moveText says why a home does not work yet where it belongs, or nothing when it does. */
export function moveText(home: Home, computers: Computer[]): MoveNote | null {
  const place = home.place;
  if (stateNow(home) === 'off') return null;
  if (place?.silent) return { text: silentText(place.at, place.moving ? place.free : undefined), warn: true, act: 'take' };
  if (place?.moving && computers.some(isOff.bind(null, place.to))) return { text: `${place.to} is off. The home goes there when it is back.`, warn: true };
  const busy = busySeats(home);
  if (place?.moving && busy > 0) return { text: `Moves to ${place.to} when its ${busy === 1 ? 'job is' : `${busy} jobs are`} done.`, warn: false, act: 'now' };
  if (place?.moving) return { text: `Moving to ${place.to}. Ready in a few seconds.`, warn: false };
  if (needsSignIn(home)) return { text: `Nobody is signed in to this home${place ? ` on ${place.at || place.to}` : ''}. Sign in there once.`, warn: true, act: 'signin' };
  return null;
}

function silentText(node: string, free?: number): string {
  const waits = free ? ` AF waits until ${clock(free)}.` : '';
  return `${node} does not answer and may still use this home.${waits}`;
}

function isOff(name: string, computer: Computer): boolean {
  return computer.name === name && computer.off;
}

function moveNote(home: Home, computers: Computer[]): HTMLElement | null {
  const note = moveText(home, computers);
  if (!note) return null;
  return h('div', { class: note.warn ? 'moving warn' : 'moving', attrs: { role: 'status' } }, h('p', { text: note.text }), moveButton(note.act, { home: home.name }));
}

function moveButton(act: MoveNote['act'], data: Record<string, string>): Child {
  switch (act) {
    case 'now': return symbolButton('stop', 'Stops its jobs; AF does them again', 'move-now', { word: 'Move it now', data });
    case 'take': return symbolButton('warn', 'Only if that computer is really off: one account must not be used on two computers', 'take', { word: 'It is off, take the home', data });
    case 'signin': return symbolButton('signin', 'Sign in', 'signin', { word: 'Sign in', primary: true, data });
    default: return null;
  }
}

/** usedUpRow shows one model that a home used up and when it is back, with a Clear button (R7, R8). */
function usedUpRow(home: Home, item: HomeUsedUp): HTMLElement {
  return h('div', { class: 'button-row used-up-row', attrs: { 'data-used-up-model': item.model } }, h('span', { class: 'ui-tile-note', text: `${item.model} used up until ${clock(item.until)}` }),
    symbolButton('retry', `Clear ${item.model}`, 'clear-used-up', { word: 'Clear', data: { home: home.name, model: item.model } }));
}

export function paceWord(fast: boolean): string {
  return fast ? 'Fast' : 'Efficient';
}

/** paceChoice shows both forms of DeepSeek, and marks the one that the home's DeepSeek seats use. */
function paceChoice(home: Home): HTMLElement {
  return h('div', { class: 'pace-choice', attrs: { role: 'group', 'aria-label': `The speed of ${home.title}` } },
    paceButton(home, false, 'Slower, and the account\'s DeepSeek hours last longer'), paceButton(home, true, 'Answers sooner and uses up more of the account\'s DeepSeek hours'));
}

function paceButton(home: Home, fast: boolean, title: string): HTMLElement {
  const attrs = { type: 'button', title, 'data-do': 'pace', 'data-home': home.name, 'data-fast': String(fast), 'aria-pressed': String(fast === (home.fast === true)) };
  return h('button', { class: 'ui-modal-btn', text: paceWord(fast), attrs });
}
