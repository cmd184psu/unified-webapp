// sharedcards.ts — the cards of the accounts that every computer uses at the same time: Grok, Codex, Beam and the
// other providers. Each card has one row for each computer.

import { createToggle } from '@shared';
import { counted, symbolButton } from './bits.js';
import { h, type Child } from './dom.js';
import { clock, stateNow } from './seathome.js';
import { cardTitle, computerRow, providerTiles, seatTile } from './seattiles.js';
import type { Computer, Home, Provider, ProviderLogin } from './workapi.js';

/** SharedActs is what the page does when an account is switched for a computer. */
export interface SharedActs {
  flip(home: Home, on: boolean): void;
  flipProvider(provider: Provider, on: boolean): void;
}

/** grouped puts what the computers say about the same account together, in the order it first comes. */
export function grouped<T extends { name: string }>(list: T[]): T[][] {
  const byName = new Map<string, T[]>();
  for (const item of list) byName.set(item.name, [...(byName.get(item.name) ?? []), item]);
  return [...byName.values()];
}

/** computersOr are the computers of the page, or this one when AF runs alone. */
export function computersOr(computers: Computer[] | undefined): Computer[] {
  return computers && computers.length > 0 ? computers : [{ name: 'this computer', here: true, off: false }];
}

/** at finds what a computer said. What this one says itself names no computer. */
function at<T extends { node?: string }>(list: T[], computer: Computer): T | undefined {
  for (const item of list) if (item.node === computer.name || (computer.here && !item.node)) return item;
  return undefined;
}

function offRow(computer: Computer): HTMLElement {
  return computerRow(computer.name, h('small', { text: 'off' }));
}

/** grokCard shows a Grok account and its seats on each computer. */
export function grokCard(places: Home[], computers: Computer[], acts: SharedActs): HTMLElement {
  const [first] = places;
  const account = places.find(hasAccount)?.account ?? '';
  const card = h('section', { class: 'ui-card home-card', attrs: { 'data-home-card': first.name } },
    h('div', { class: 'home-head' }, cardTitle(first.title, 'grok')),
    h('div', { class: 'home-account' }, h('span', { text: account || 'No account yet', attrs: { title: account } }), symbolButton('edit', 'Change the account', 'account', { data: { home: first.name } })));
  for (const computer of computers) {
    const home = at(places, computer);
    if (home) card.appendChild(grokRow(home, computer, acts));
    else if (computer.off) card.appendChild(offRow(computer));
  }
  return card;
}

function hasAccount(home: Home): boolean {
  return home.account !== '';
}

function grokRow(home: Home, computer: Computer, acts: SharedActs): HTMLElement {
  const state = stateNow(home);
  if (state === 'signed_out') {
    return computerRow(computer.name, symbolButton('signin', `Sign in to this account on ${computer.name}`, 'provider-signin', { word: 'Sign in', data: { program: 'grok', home: home.name, node: computer.name } }),
      h('small', { text: `Not signed in here. ${counted(home.seats.length, 'seat')} ${home.seats.length === 1 ? 'waits' : 'wait'} for it.` }));
  }
  const on = state !== 'off';
  const toggle = createToggle({ checked: on, label: on ? 'On' : 'Off', onChange: acts.flip.bind(acts, home) });
  const rest = state === 'resting' ? h('small', { text: `Used up until ${clock(home.until)}.` }) : null;
  const seats: Child[] = [];
  if (on) for (const seat of home.seats) seats.push(seatTile(home, seat));
  return computerRow(computer.name, toggle, rest, ...seats);
}

/** codexCard shows on which computers a Codex account is signed in. AF cannot use its seats yet. */
export function codexCard(name: string, title: string, logins: Map<string, ProviderLogin>, computers: Computer[]): HTMLElement {
  const rows: HTMLElement[] = [];
  let account = '';
  for (const computer of computers) {
    const login = logins.get(loginKey('codex', name, computer.name));
    if (login?.state === 'signed_in' && login.email) account = login.email;
    rows.push(computer.off ? offRow(computer) : codexRow(name, computer, login));
  }
  return h('section', { class: 'ui-card home-card', attrs: { 'data-home-card': name } }, h('div', { class: 'home-head' }, cardTitle(title, 'codex')),
    h('div', { class: 'home-account' }, h('span', { text: account || 'No account yet', attrs: { title: account } })), ...rows);
}

function codexRow(home: string, computer: Computer, login: ProviderLogin | undefined): HTMLElement {
  if (!login) return computerRow(computer.name, null, h('small', { text: 'Asking whether it is signed in…' }));
  if (login.state === 'signed_in') return computerRow(computer.name, null, h('small', { text: 'Signed in. AF cannot use its seats yet.' }));
  if (login.state === 'not_answering') return computerRow(computer.name, null, h('small', { text: 'It does not answer.' }));
  return computerRow(computer.name, symbolButton('signin', `Sign in to this account on ${computer.name}`, 'provider-signin', { word: 'Sign in', data: { program: 'codex', home, node: computer.name } }),
    h('small', { text: 'Not signed in here.' }));
}

export function loginKey(program: string, home: string, node: string): string {
  return `${program}|${home}|${node}`;
}

/** beamCard shows a Beam account, which has a key instead of a sign-in, and its seats on each computer. */
export function beamCard(places: Provider[], computers: Computer[], acts: SharedActs): HTMLElement {
  const [first] = places;
  const card = h('section', { class: 'ui-card home-card', attrs: { 'data-provider-card': first.name } },
    h('div', { class: 'home-head' }, cardTitle(first.account || first.name, 'beam'), symbolButton('edit', 'Name the account of this key', 'name-provider', { data: { provider: first.name } })),
    usedUpNote(places));
  for (const computer of computers) {
    const provider = at(places, computer);
    if (provider) card.appendChild(beamRow(provider, computer, acts));
    else if (computer.off) card.appendChild(offRow(computer));
  }
  return card;
}

function beamRow(provider: Provider, computer: Computer, acts: SharedActs): HTMLElement {
  const on = provider.on !== false;
  const toggle = createToggle({ checked: on, label: on ? 'On' : 'Off', onChange: acts.flipProvider.bind(acts, { ...provider, node: computer.name }) });
  return computerRow(computer.name, toggle, ...providerTiles(provider));
}

/** otherCard shows any other provider, with its models and its seats on each computer. */
export function otherCard(places: Provider[], computers: Computer[]): HTMLElement {
  const [first] = places;
  const models = first.models.join(', ') || 'No role is given to it';
  const card = h('section', { class: 'ui-card home-card', attrs: { 'data-provider-card': first.name } }, h('div', { class: 'home-head' }, h('h3', { text: first.name })),
    h('div', { class: 'home-account' }, h('span', { text: models, attrs: { title: models } })), usedUpNote(places));
  for (const computer of computers) {
    const provider = at(places, computer);
    if (provider) card.appendChild(computerRow(computer.name, null, ...providerTiles(provider)));
  }
  return card;
}

function usedUpNote(places: Provider[]): HTMLElement | null {
  const until = usedUpUntil(places);
  return until ? h('div', { class: 'moving warn', attrs: { role: 'status' } }, h('p', { text: `Used up. AF asks again at ${clock(until)}.` })) : null;
}

/** usedUpUntil is when a used-up account is asked again, 0 for one that works. */
export function usedUpUntil(places: Provider[]): number {
  let until = 0;
  for (const p of places) until = Math.max(until, p.until ?? 0);
  return until;
}
