// seatstatus.ts — the line and the bar at the top of the Seats page. They speak about the open tab only.

import { bar, counted, legend, statusCard, type Share, type StatusKind } from './bits.js';
import { clock, needsSignIn, seatsUp, stateNow } from './seathome.js';
import { homesOfTab, providersOfTab, type SeatTab } from './seattabs.js';
import { freeSeats } from './seattiles.js';
import type { Home, HomesView, Provider } from './workapi.js';

const WORD: Record<SeatTab, string> = { freebuff: 'Freebuff', grok: 'Grok', codex: 'Codex', beam: 'Beam', others: 'other' };

/** seatShares counts the seats of the homes, and of the providers that a role is given to. */
export function seatShares(homes: Home[], providers: Provider[] = []): Share[] {
  const shares: Share[] = [{ tone: 'busy', label: 'Busy', count: 0 }, { tone: 'good', label: 'Free', count: 0 }, { tone: 'idle', label: 'Not available', count: 0 }];
  for (const home of homes) {
    const up = seatsUp(home);
    for (const seat of up) shares[seat.job ? 0 : 1].count++;
    shares[2].count += home.seats.length - up.length;
  }
  for (const provider of providers) {
    shares[0].count += provider.jobs.length;
    shares[provider.until || provider.on === false ? 2 : 1].count += freeSeats(provider);
  }
  return shares;
}

export interface Headline {
  kind: StatusKind;
  head: string;
  text: string;
}

/** seatsHeadline says how the seats of a tab stand and whether the owner has something to do. */
export function seatsHeadline(tab: SeatTab, homes: Home[], providers: Provider[] = []): Headline {
  if (tab === 'codex') return { kind: 'fine', head: 'AF cannot use Codex seats yet.', text: 'You can sign in to the accounts already. Nothing waits for them.' };
  const [busy, free] = seatShares(homes, providers);
  const up = busy.count + free.count;
  const nothing = homes.length + providers.length === 0;
  if (nothing) return { kind: 'fine', head: `There are no ${WORD[tab]} seats yet.`, text: 'Nothing waits for them.' };
  return needsHeadline(tab, homes, up) ?? waitsHeadline(homes, up) ?? restHeadline(tab, homes, providers, busy.count, up);
}

function needsHeadline(tab: SeatTab, homes: Home[], up: number): Headline | null {
  const out = homes.find(needsSignIn);
  if (!out) return null;
  const node = out.place?.at || out.place?.to || out.node;
  const text = up === 0 ? `No other ${WORD[tab]} seat can work now.` : `Work carries on with the other ${counted(up, `${WORD[tab]} seat`)}.`;
  return { kind: 'needs', head: `${out.title} needs you to sign in${node ? ` on ${node}` : ''}.`, text };
}

function waitsHeadline(homes: Home[], up: number): Headline | null {
  const silent = homes.find(isSilent);
  if (silent) return { kind: 'waits', head: `${silent.title} waits for ${silent.place?.at}.`, text: 'Nothing has to be done. If that computer is really off, you can take the home now.' };
  const resting = homes.find(isResting);
  if (resting) return { kind: 'waits', head: `${resting.title} is cooling down until ${clock(resting.until)}.`, text: `Nothing to do: it comes back by itself. ${counted(up, 'seat')} available.` };
  return null;
}

function isSilent(home: Home): boolean {
  return home.place?.silent === true && stateNow(home) !== 'off';
}

function isResting(home: Home): boolean {
  return stateNow(home) === 'resting';
}

function restHeadline(tab: SeatTab, homes: Home[], providers: Provider[], busy: number, up: number): Headline {
  const spent = providers.find(isSpent);
  if (up === 0 && !spent) return { kind: 'fine', head: `All ${WORD[tab]} seats are switched off.`, text: 'Switch one on, and AF gives it work.' };
  const text = spent ? `Nothing needs you. ${spent.account || spent.name} is used up and comes back by itself.` : 'Nothing needs you.';
  return { kind: 'fine', head: `${busy} of ${up} ${WORD[tab]} seats ${busy === 1 ? 'is' : 'are'} busy.`, text };
}

function isSpent(provider: Provider): boolean {
  return !!provider.until;
}

/** seatsStatus is the card for the open tab. */
export function seatsStatus(tab: SeatTab, view: HomesView): HTMLElement {
  const homes = homesOfTab(view.homes, tab);
  const providers = providersOfTab(view.providers ?? [], tab);
  const { kind, head, text } = seatsHeadline(tab, homes, providers);
  const shares = seatShares(homes, providers);
  const count = shares[0].count + shares[1].count + shares[2].count;
  return count === 0 ? statusCard(kind, head, [text]) : statusCard(kind, head, [text], bar(shares), legend(shares));
}
