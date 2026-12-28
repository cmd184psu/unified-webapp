// homespage.ts — the Seats page: the accounts AF works with, what each of their seats is doing, and what
// needs the owner (H15, U1, U16).

import { confirmDialog, createToggle, promptDialog, showToast } from '@shared';
import { ago, bar, counted, legend, pageHead, statusCard, symbolButton, type Share, type StatusKind } from './bits.js';
import { h, replace } from './dom.js';
import { icon } from './icons.js';
import { OpeningLines } from './openinglines.js';
import { Page } from './page.js';
import { SignInDialog } from './signin.js';
import { ProviderAccounts, providerAccountsDeps, expectedAccounts } from './provideraccounts.js';
import { openWorker } from './watch.js';
import { workApi, type Home, type HomeSeat, type HomeUsedUp, type HomesView, type NodeCheck, type Provider, type ProviderProgram, type SeatJob } from './workapi.js';

const ROLE_WORD: Record<string, string> = { worker: 'Writing', planner: 'Planning', plan_reviewer: 'Reviewing the plan', reviewer: 'Checking', merger: 'Merging' };

/** SeatTab is the provider sub-tab of the Seats page; the open one is kept in the URL as ?tab=<id>. */
export type SeatTab = 'freebuff' | 'grok' | 'codex' | 'api';

/** seatTabs lists the Seats page sub-tabs in order, with the words their buttons show. */
export const seatTabs: Array<{ id: SeatTab; label: string }> = [
  { id: 'freebuff', label: 'Freebuff' },
  { id: 'grok', label: 'Grok' },
  { id: 'codex', label: 'Codex' },
  { id: 'api', label: 'API providers' },
];

/** seatTabQuery is the query parameter that names the open Seats sub-tab. */
export const seatTabQuery = 'tab';

/** TAB_ACCOUNT_PROGRAM names the provider whose accounts and sign-ins a sub-tab shows; Freebuff has none. */
const TAB_ACCOUNT_PROGRAM: Record<SeatTab, ProviderProgram | null> = {
  freebuff: null, grok: 'grok', codex: 'codex', api: 'opencode',
};

/** seatComputerAttr marks a Grok home group on the Grok sub-tab, with the computer (Home.node) as its value. */
export const seatComputerAttr = 'data-computer';

// The tab bar is a .tab-bar element with role="tablist"; each tab is a button with class "tab-btn" (and
// "active" when open), role="tab", data-tab=<id>, data-do="tab" and aria-selected. The Grok tab groups its
// homes by computer in sections marked with seatComputerAttr and shows no Fast/Efficient pace choice.

/** The name a Grok home's computer gets when neither the home nor the page says which one it is. */
const THIS_COMPUTER = 'this computer';

/** seatTabFromSearch reads the open sub-tab from a query string; a name it does not know is Freebuff. */
export function seatTabFromSearch(search: string): SeatTab {
  const wanted = new URLSearchParams(search).get(seatTabQuery) ?? '';
  for (const tab of seatTabs) if (tab.id === wanted) return tab.id;
  return 'freebuff';
}

/** seatTabAddress is the address of a sub-tab: this page, with ?tab=<id>, and the page route kept. */
function seatTabAddress(tab: SeatTab): string {
  const { pathname, hash } = window.location;
  return `${pathname}?${seatTabQuery}=${tab}${hash}`;
}

/** keepSeatTab puts the open sub-tab in the address, so a reload opens it and a link can name it. */
function keepSeatTab(tab: SeatTab): void {
  if (typeof window === 'undefined' || typeof window.history?.replaceState !== 'function') return;
  window.history.replaceState(null, '', seatTabAddress(tab));
}

/** homesOfTab is the homes a sub-tab shows: those of its provider, Freebuff taking the homes that name none. */
function homesOfTab(homes: Home[], tab: SeatTab): Home[] {
  const out: Home[] = [];
  for (const home of homes) if (tab !== 'api' && (home.provider || 'freebuff') === tab) out.push(home);
  return out;
}

/** seatTabBar is the row of sub-tabs, with the open one marked. */
function seatTabBar(open: SeatTab): HTMLElement {
  const bar = h('div', { class: 'tab-bar', attrs: { role: 'tablist' } });
  for (const tab of seatTabs) {
    const isOpen = tab.id === open;
    bar.appendChild(h('button', { class: isOpen ? 'tab-btn active' : 'tab-btn', text: tab.label,
      attrs: { type: 'button', role: 'tab', 'data-tab': tab.id, 'data-do': 'tab', 'aria-selected': String(isOpen) } }));
  }
  return bar;
}

export class SeatsPage extends Page {
  private view: HomesView = { homes: [], terminals: [], checks: [] };
  private accounts = new Map<ProviderProgram, ProviderAccounts>();
  private tab: SeatTab = seatTabFromSearch(typeof window === 'undefined' ? '' : window.location.search);

  dispose(): void {
    for (const accounts of this.accounts.values()) accounts.dispose();
    this.accounts.clear();
    super.dispose();
  }

  protected async load(): Promise<unknown> {
    this.view = await workApi.homes();
    return this.view;
  }

  protected draw(host: HTMLElement): void {
    this.buildAccounts();
    const expected = expectedAccounts(this.view.homes);
    for (const accounts of this.accounts.values()) accounts.setExpected(expected);
    const { homes, terminals, checks, providers = [] } = this.view;
    replace(host, pageHead('Seats', symbolButton('edit', 'The lines AF starts a job with', 'lines', { word: 'Opening lines' })),
      statusOf(homes, providers), seatTabBar(this.tab), this.tabContent(), this.accountsOf(this.tab)?.element,
      checks.length > 0 ? checksNow(checks) : null, terminals.length > 0 ? ownTerminals(terminals) : null);
  }

  /** buildAccounts makes the account section of each provider once, so a sign-in in progress survives a tab change. */
  private buildAccounts(): void {
    if (this.accounts.size > 0) return;
    for (const tab of seatTabs) {
      const program = TAB_ACCOUNT_PROGRAM[tab.id];
      if (program) this.accounts.set(program, new ProviderAccounts(providerAccountsDeps(this.view.homes, this.view.nodes ?? []), [program]));
    }
  }

  /** accountsOf is the accounts and sign-ins of the open sub-tab's provider, or none for Freebuff. */
  private accountsOf(tab: SeatTab): ProviderAccounts | undefined {
    const program = TAB_ACCOUNT_PROGRAM[tab];
    return program ? this.accounts.get(program) : undefined;
  }

  /** tabContent is what the open sub-tab shows: its homes, or its provider cards. */
  private tabContent(): HTMLElement {
    if (this.tab === 'grok') return this.grokComputers();
    const columns = h('div', { class: 'ui-columns homes' });
    for (const home of homesOfTab(this.view.homes, this.tab)) columns.appendChild(this.homeCard(home, true));
    if (this.tab === 'api') for (const provider of this.view.providers ?? []) columns.appendChild(providerCard(provider));
    return columns;
  }

  /** grokComputers shows the Grok homes of each computer in the Freebuff cards, under the computer's name. */
  private grokComputers(): HTMLElement {
    const homes = homesOfTab(this.view.homes, 'grok');
    const wrap = h('div', { class: 'homes' });
    for (const computer of this.computersOf(homes)) {
      const columns = h('div', { class: 'ui-columns homes' });
      for (const home of homes) if (this.computerOf(home) === computer) columns.appendChild(this.homeCard(home, false));
      wrap.appendChild(h('section', { class: 'idle-projects', attrs: { [seatComputerAttr]: computer } },
        h('h3', { class: 'ui-column-title', text: computer }), columns));
    }
    return wrap;
  }

  /** computersOf names each computer once, in the order its first home comes. */
  private computersOf(homes: Home[]): string[] {
    const names: string[] = [];
    for (const home of homes) {
      const computer = this.computerOf(home);
      if (!names.includes(computer)) names.push(computer);
    }
    return names;
  }

  /** computerOf names the computer a Grok home belongs to: its node, or this one when it names none. */
  private computerOf(home: Home): string {
    return home.node || this.localNode() || THIS_COMPUTER;
  }

  /** localNode is this computer, which the view names first. */
  private localNode(): string {
    return this.view.nodes?.[0] ?? '';
  }

  /** maySwitch says whether the page may switch a home off: a Grok home only on this computer. */
  private maySwitch(home: Home): boolean {
    if (home.provider !== 'grok') return true;
    if (home.node !== undefined) return home.node === this.localNode();
    return this.localNode() !== '';
  }

  protected press(action: string, el: HTMLElement): void | Promise<void> {
    const home = this.homeNamed(el.getAttribute('data-home') ?? '');
    if (action === 'tab') this.selectTab(el.getAttribute('data-tab'));
    else if (action === 'lines') void new OpeningLines().open();
    else if (action === 'watch' || action === 'output') openWorker(el);
    else if (home && action === 'signin') this.signIn(home);
    else if (home && action === 'account') return this.changeAccount(home);
    else if (home && action === 'pace') return this.setPace(home, el.getAttribute('data-fast') === 'true');
    else if (home && action === 'accept') return this.show(workApi.setAccount(home.name, home.signed_in, home.provider));
    else if (home && action === 'clear-used-up') return this.show(workApi.clearUsedUp(home.name, el.getAttribute('data-model') ?? '', home.provider));
  }

  /** selectTab opens a sub-tab and puts its name in the address, so a reload opens it again. */
  private selectTab(id: string | null): void {
    const tab = seatTabs.find((t) => t.id === id);
    if (!tab || tab.id === this.tab) return;
    this.tab = tab.id;
    keepSeatTab(tab.id);
    this.redraw();
  }

  private homeNamed(name: string): Home | undefined {
    for (const home of homesOfTab(this.view.homes, this.tab)) if (home.name === name) return home;
    return undefined;
  }

  /** homeCard shows a home and its seats; pace is false where the provider has no Fast/Efficient choice. */
  private homeCard(home: Home, pace: boolean): HTMLElement {
    const data = { home: home.name };
    const here = home.state !== 'away' && home.state !== 'leaving';
    const change = symbolButton('edit', 'Change the account', 'account', { data });
    const on = here && home.state !== 'off';
    const switching = here && this.maySwitch(home);
    const toggle = switching ? createToggle({ checked: on, label: on ? 'On' : 'Off', onChange: this.flip.bind(this, home) }) : null;
    const card = h('section', { class: 'ui-card home-card', attrs: { 'data-home-card': home.name } },
      h('div', { class: 'home-head' }, h('h3', { text: home.title }), toggle),
      h('div', { class: 'home-account' }, h('span', { text: home.account || 'No account yet', attrs: { title: home.account } }), here ? change : null),
      !pace || home.state === 'off' ? null : paceChoice(home));
    if (home.strikes) card.appendChild(h('span', { class: 'strikes', text: counted(home.strikes, 'strike') }));
    const note = homeNote(home);
    if (note) card.appendChild(h('p', { class: 'ui-tile-note', text: note }));
    if (home.state === 'signed_out') card.appendChild(symbolButton('signin', 'Sign in', 'signin', { word: 'Sign in', primary: true, data }));
    if (otherAccount(home)) {
      card.appendChild(h('div', { class: 'button-row' }, symbolButton('retry', 'Sign in again', 'signin', { word: 'Sign in again', data }), symbolButton('approve', 'Use this account', 'accept', { word: 'Use it anyway', data })));
    }
    if (on || !here) for (const seat of home.seats) card.appendChild(seatTile(seat, seatWord(home, seat)));
    for (const item of home.used_up ?? []) card.appendChild(usedUpRow(home, item));
    return card;
  }

  /** setPace sets all seats of a home to the fast form of their model or to the one that costs less. */
  private async setPace(home: Home, fast: boolean): Promise<void> {
    if (fast === (home.fast === true)) return;
    await this.show(workApi.setFast(home.name, fast, home.provider));
    if (typeof document !== 'undefined' && document.body) {
      showToast(`${home.title} works on ${paceWord(fast)} from its next job.`);
    }
  }

  /** flip switches a home on or off, after asking when that stops work. */
  private async flip(home: Home, on: boolean): Promise<void> {
    if (!on && !(await confirmDialog(offText(home), { title: `Switch off ${home.title}?`, confirmLabel: 'Switch off', cancelLabel: 'Keep it on' }))) {
      this.redraw();
      return;
    }
    await this.show(workApi.switchHome(home.name, on, home.provider));
    showToast(`${home.title} is ${on ? 'on again' : 'switched off'}.`);
  }

  private signIn(home: Home): void {
    void new SignInDialog(home, this.refresh.bind(this)).start();
  }

  private async changeAccount(home: Home): Promise<void> {
    const account = await promptDialog('', { title: `Account for ${home.title}`, defaultValue: home.account, confirmLabel: 'Save' });
    if (account !== null) await this.show(workApi.setAccount(home.name, account, home.provider));
  }

  /** show draws what a change came back with. After a change that failed, the switches show again how it is. */
  private async show(change: Promise<HomesView>): Promise<void> {
    try {
      this.view = await change;
    } finally {
      this.redraw();
    }
  }
}

function paceWord(fast: boolean): string {
  return fast ? 'Fast' : 'Efficient';
}

/** usedUpRow shows one model that a home used up and when it is back, with a Clear button (R7, R8). */
export function usedUpRow(home: Home, item: HomeUsedUp): HTMLElement {
  return h('div', { class: 'button-row used-up-row', attrs: { 'data-used-up-model': item.model } }, h('span', { class: 'ui-tile-note', text: `${item.model} used up until ${clock(item.until)}` }), home.state === 'off' ? null : symbolButton('retry', `Clear ${item.model}`, 'clear-used-up', { word: 'Clear', data: { home: home.name, model: item.model } }));
}

/** paceChoice shows both forms of the model a home's seats can use, and marks the one they do use. */
function paceChoice(home: Home): HTMLElement {
  return h('div', { class: 'pace-choice', attrs: { role: 'group', 'aria-label': `The speed of ${home.title}` } },
    paceButton(home, false, 'Slower, and the account\'s hours last longer'), paceButton(home, true, 'Answers sooner and uses up more of the account\'s hours'));
}

function paceButton(home: Home, fast: boolean, title: string): HTMLElement {
  const attrs = { type: 'button', title, 'data-do': 'pace', 'data-home': home.name, 'data-fast': String(fast), 'aria-pressed': String(fast === (home.fast === true)) };
  return h('button', { class: 'ui-modal-btn', text: paceWord(fast), attrs });
}

/** seatsUp are the seats of a home that can be given work. */
function seatsUp(home: Home): HomeSeat[] {
  return home.state === 'ready' || home.there === 'ready' ? home.seats.filter(isUp) : [];
}

/** isUp reports whether a seat runs and has hours left; one that is still working has. */
function isUp(seat: HomeSeat): boolean {
  return seat.open && !outOfHours(seat);
}

function outOfHours(seat: HomeSeat): boolean {
  return !seat.job && !!seat.until;
}

/** seatShares counts the seats of the homes, and of the providers that a role is given to. */
export function seatShares(homes: Home[], providers: Provider[] = []): Share[] {
  const shares: Share[] = [{ tone: 'busy', label: 'Busy', count: 0 }, { tone: 'good', label: 'Free', count: 0 }, { tone: 'idle', label: 'Not available', count: 0 }];
  for (const home of homes) {
    const up = seatsUp(home);
    for (const seat of up) shares[seat.job ? 0 : 1].count++;
    shares[2].count += home.seats.length - up.length;
  }
  for (const provider of providers) {
    const free = freeSeats(provider);
    shares[0].count += provider.jobs.length;
    shares[provider.until ? 2 : 1].count += provider.models.length > 0 ? free : 0;
  }
  return shares;
}

function homesIn(homes: Home[], state: Home['state']): Home[] {
  const out: Home[] = [];
  for (const home of homes) if (home.state === state) out.push(home);
  return out;
}

/** seatsHeadline says how the seats stand and whether the owner has something to do. */
export function seatsHeadline(homes: Home[], providers: Provider[] = []): { kind: StatusKind; head: string; text: string } {
  const [busy, free] = seatShares(homes, providers);
  const up = busy.count + free.count;
  const out = homesIn(homes, 'signed_out')[0];
  const resting = homesIn(homes, 'resting')[0];
  if (homes.length === 0) return { kind: 'fine', head: 'There are no seats yet.', text: 'Work goes to the providers on the Backends page.' };
  if (up === 0 && out) return { kind: 'needs', head: 'Sign in to your accounts.', text: 'Nothing can be written until at least one home is signed in.' };
  if (out) return { kind: 'needs', head: `${out.title} needs you to sign in.`, text: `Work carries on with the other seats, only slower. ${counted(up, 'seat')} available.` };
  if (resting) return { kind: 'waits', head: `${resting.title} is cooling down until ${clock(resting.until)}.`, text: `Nothing to do: it comes back by itself. ${counted(up, 'seat')} available.` };
  return { kind: 'fine', head: `${busy.count} of ${up} seats ${busy.count === 1 ? 'is' : 'are'} busy.`, text: `Nothing needs you.${offNames(homes)}` };
}

function offNames(homes: Home[]): string {
  const names: string[] = [];
  for (const home of homesIn(homes, 'off')) names.push(home.title);
  if (names.length === 0) return '';
  return ` ${names.join(', ')} ${names.length === 1 ? 'is' : 'are'} switched off.`;
}

function statusOf(homes: Home[], providers: Provider[]): HTMLElement {
  const { kind, head, text } = seatsHeadline(homes, providers);
  const shares = seatShares(homes, providers);
  return homes.length === 0 ? statusCard(kind, head, [text]) : statusCard(kind, head, [text], bar(shares), legend(shares));
}

function clock(at = 0): string {
  return new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

function otherAccount(home: Home): boolean {
  return home.state !== 'off' && home.state !== 'away' && home.signed_in !== '' && home.account !== home.signed_in;
}

/** homeNote says why a home gets no work, or what is odd about it. */
export function homeNote(home: Home): string {
  if (home.state === 'off') return `Switched off. Its ${counted(home.seats.length, 'seat')} are not used.`;
  if (home.state === 'away') return `${home.node} uses it now.${noteThere(home)}`;
  if (home.state === 'leaving') return `Moves to ${home.node} when its last jobs are done.`;
  if (home.state === 'signed_out') return 'Signed out.';
  if (home.state === 'resting') return `Cooling down until ${clock(home.until)}. Its work went back in the queue.`;
  if (otherAccount(home)) return `Signed in as ${home.signed_in}, not ${home.account}. Two homes on one account share one limit.`;
  return '';
}

/** noteThere says what keeps a home from working on the node that uses it. */
function noteThere(home: Home): string {
  if (home.there === 'signed_out') return ` Sign in on ${home.node}.`;
  if (home.there === 'resting') return ` It is cooling down until ${clock(home.until)}.`;
  if (home.there === 'off') return ' It is switched off there.';
  return '';
}

function offText(home: Home): string {
  let busy = 0;
  for (const seat of home.seats) if (seat.job) busy++;
  const jobs = busy === 0 ? '' : ` What they are doing (${counted(busy, 'job')}) goes back in the queue.`;
  return `Its ${counted(home.seats.length, 'seat')} get no more work.${jobs}`;
}

/** seatWord is what a seat without a job can do. */
export function seatWord(home: Home, seat: HomeSeat): string {
  if (!seat.open) return 'Not running';
  if (outOfHours(seat)) return `No hours left until ${clock(seat.until)}`;
  return seatsUp(home).includes(seat) ? 'Free' : 'Not available';
}

/** seatTile shows what a seat is doing, or how it stands. Pressing it opens the seat's terminal (U4). */
function seatTile(seat: HomeSeat, standing: string): HTMLElement {
  const job = seat.job;
  const what = job ? jobWord(job) : standing;
  const note = job ? h('small', {}, `${seat.callsign} · ${job.project}${job.for ? ` for ${job.for}` : ''} · `, ago(job.last_output)) : h('small', { text: seat.callsign });
  return h('button', { class: outOfHours(seat) ? 'ui-tile seat-tile spent' : 'ui-tile seat-tile', attrs: { type: 'button', 'data-do': 'watch', 'data-seat': seat.callsign, 'data-peer': seat.peer ?? '', title: `Open the terminal of ${seat.callsign}`, disabled: !seat.open } },
    h('span', {}, what, h('br', {}), note), icon('terminal'));
}

function jobWord(job: SeatJob): string {
  return `${ROLE_WORD[job.role] ?? 'Working on'} ${job.name ?? job.project}`;
}

function freeSeats(provider: Provider): number {
  return Math.max(0, provider.seats - provider.jobs.length);
}

/** providerCard shows an account without terminals like a home: one tile for each job it can do at once (R20). */
function providerCard(provider: Provider): HTMLElement {
  const models = provider.models.join(', ') || 'No role is given to it';
  const card = h('section', { class: 'ui-card home-card', attrs: { 'data-provider-card': provider.name } },
    h('div', { class: 'home-head' }, h('h3', { text: provider.name })),
    h('div', { class: 'home-account' }, h('span', { text: models, attrs: { title: models } })));
  for (const job of provider.jobs) card.appendChild(outputTile(provider, job));
  if (provider.models.length === 0) return card;
  const standing = provider.until ? `Used up. Asked again at ${clock(provider.until)}` : 'Free';
  for (let i = 0; i < freeSeats(provider); i++) {
    card.appendChild(h('div', { class: provider.until ? 'ui-tile seat-tile spent' : 'ui-tile seat-tile' }, h('span', { text: standing })));
  }
  return card;
}

/** outputTile shows a job of a provider without terminals. Pressing it opens what the job has written so far (U4). */
function outputTile(provider: Provider, job: SeatJob): HTMLElement {
  const attrs = { type: 'button', title: 'Show its output', 'data-do': 'output', 'data-stage': job.stage, 'data-seat': provider.name, 'data-task': job.task ?? '' };
  return h('button', { class: 'ui-tile seat-tile', attrs }, h('span', {}, jobWord(job), h('br', {}), h('small', {}, `${job.project} · `, ago(job.last_output))), icon('log'));
}

export function checkNote(c: NodeCheck): string {
  return `on ${c.node} · ${c.project} · started `;
}

/** checksNow shows what the computers test at the moment, and which one tests it. */
function checksNow(checks: NodeCheck[]): HTMLElement {
  const list = h('div', { class: 'ui-columns' });
  for (const c of checks) list.appendChild(h('div', { class: 'ui-tile' }, h('span', {}, c.name, h('br', {}), h('small', {}, checkNote(c), ago(c.since)))));
  return h('section', { class: 'idle-projects' }, h('h3', { class: 'ui-column-title', text: 'Checks running now' }), list);
}

function ownTerminals(terminals: HomeSeat[]): HTMLElement {
  const list = h('div', { class: 'button-row' });
  for (const t of terminals) list.appendChild(symbolButton('terminal', `Open ${t.callsign}`, 'watch', { word: t.callsign, data: { seat: t.callsign, peer: t.peer ?? '' } }));
  return h('section', { class: 'idle-projects' }, h('h3', { class: 'ui-column-title', text: 'Your own terminals' }), list);
}
