// seathome.ts — how a home and its seats stand, in plain words.

import { counted } from './bits.js';
import type { Home, HomeSeat, HomeState } from './workapi.js';

export type { Home } from './workapi.js';

export function clock(at = 0): string {
  return new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

/** stateNow is what a home can do on the computer that has it. */
export function stateNow(home: Home): HomeState {
  return home.state === 'away' ? home.there ?? 'away' : home.state;
}

export function needsSignIn(home: Home): boolean {
  return stateNow(home) === 'signed_out';
}

/** seatsUp are the seats of a home that can be given work. */
export function seatsUp(home: Home): HomeSeat[] {
  return stateNow(home) === 'ready' ? home.seats.filter(isUp) : [];
}

/** isUp reports whether a seat runs, is not stuck and has hours left; one that is still working has. */
function isUp(seat: HomeSeat): boolean {
  return seat.open && !seat.stuck && !outOfHours(seat);
}

export function outOfHours(seat: HomeSeat): boolean {
  return !seat.job && !!seat.until;
}

export function busySeats(home: Home): number {
  let busy = 0;
  for (const seat of home.seats) if (seat.job) busy++;
  return busy;
}

/** otherAccount says that a home is signed in with another account than the one that belongs to it. */
export function otherAccount(home: Home): boolean {
  return stateNow(home) !== 'off' && home.signed_in !== '' && home.account !== home.signed_in;
}

/** homeNote says why a home gets no work, or what is odd about it. */
export function homeNote(home: Home): string {
  const state = stateNow(home);
  if (state === 'off') return `Switched off. Its ${counted(home.seats.length, 'seat')} are not used.`;
  if (state === 'resting') return `Cooling down until ${clock(home.until)}. Its work went back in the queue.`;
  if (otherAccount(home)) return `Signed in as ${home.signed_in}, not ${home.account}. Two homes on one account share one limit.`;
  return '';
}

/** seatWord is what a seat without a job can do. */
export function seatWord(home: Home, seat: HomeSeat): string {
  if (!seat.open) return 'Not running';
  if (seat.stuck) return seat.stuck;
  if (outOfHours(seat)) return `No hours left until ${clock(seat.until)}`;
  if (needsSignIn(home)) return 'Waits for the sign-in';
  if (home.place?.moving) return 'Moving';
  return seatsUp(home).includes(seat) ? 'Free' : 'Not available';
}

/** offText says what switching a home off stops. */
export function offText(home: Home): string {
  const busy = busySeats(home);
  const jobs = busy === 0 ? '' : ` What they are doing (${counted(busy, 'job')}) goes back in the queue.`;
  return `Its ${counted(home.seats.length, 'seat')} get no more work.${jobs}`;
}
