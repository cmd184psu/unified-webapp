// seattabs.ts — the tabs of the Seats page, one for each maker. The open one is kept in the address as ?tab=<id>.

import { h } from './dom.js';
import type { HomesView, Provider } from './workapi.js';
import { needsSignIn, type Home } from './seathome.js';

export type SeatTab = 'freebuff' | 'grok' | 'codex' | 'beam' | 'others';

/** seatTabs lists the tabs in order, with the words their buttons show. */
export const seatTabs: Array<{ id: SeatTab; label: string }> = [
  { id: 'freebuff', label: 'Freebuff' },
  { id: 'grok', label: 'Grok' },
  { id: 'codex', label: 'Codex' },
  { id: 'beam', label: 'Beam' },
  { id: 'others', label: 'Others' },
];

const seatTabQuery = 'tab';

/** seatTabFromSearch reads the open tab from a query string; a name it does not know is Freebuff. */
export function seatTabFromSearch(search: string): SeatTab {
  return tabNamed(new URLSearchParams(search).get(seatTabQuery)) ?? 'freebuff';
}

export function tabNamed(id: string | null): SeatTab | undefined {
  for (const tab of seatTabs) if (tab.id === id) return tab.id;
  return undefined;
}

/** keepSeatTab puts the open tab in the address, so a reload opens it and a link can name it. */
export function keepSeatTab(tab: SeatTab): void {
  if (typeof window === 'undefined' || typeof window.history?.replaceState !== 'function') return;
  const { pathname, hash } = window.location;
  window.history.replaceState(null, '', `${pathname}?${seatTabQuery}=${tab}${hash}`);
}

/** homesOfTab is the homes a tab shows, Freebuff taking those that name no maker. */
export function homesOfTab(homes: Home[], tab: SeatTab): Home[] {
  const out: Home[] = [];
  for (const home of homes) if ((home.provider || 'freebuff') === tab) out.push(home);
  return out;
}

/** providersOfTab is the accounts without terminals that a tab shows. */
export function providersOfTab(providers: Provider[], tab: SeatTab): Provider[] {
  const out: Provider[] = [];
  for (const p of providers) if (tab === (p.beam ? 'beam' : 'others')) out.push(p);
  return out;
}

/** seatTabBar is the row of tabs, with the open one marked, and a dot on those with a home that needs the owner. */
export function seatTabBar(open: SeatTab, view: HomesView): HTMLElement {
  const bar = h('div', { class: 'tab-bar seat-tabs', attrs: { role: 'tablist' } });
  for (const { id, label } of seatTabs) {
    const mark = homesOfTab(view.homes, id).some(needsSignIn) ? h('span', { class: 'tab-mark', attrs: { title: 'A home here needs you' } }) : null;
    bar.appendChild(h('button', { class: id === open ? 'tab-btn active' : 'tab-btn',
      attrs: { type: 'button', role: 'tab', 'data-tab': id, 'data-do': 'tab', 'aria-selected': String(id === open) } }, label, mark));
  }
  return bar;
}
