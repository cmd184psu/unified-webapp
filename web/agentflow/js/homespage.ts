// homespage.ts — the Seats page: the accounts AF works with, what each of their seats is doing, and what
// needs the owner (H15, U1, U16). Each maker has a tab, and an account stands on it once.

import { confirmDialog, promptDialog, showToast } from '@shared';
import { ago, pageHead, symbolButton } from './bits.js';
import { h, replace } from './dom.js';
import { freebuffCard, paceWord } from './freebuffcard.js';
import { OpeningLines } from './openinglines.js';
import { Page } from './page.js';
import { ProviderSignIn } from './providersignin.js';
import { offText } from './seathome.js';
import { seatsStatus } from './seatstatus.js';
import { homesOfTab, keepSeatTab, providersOfTab, seatTabBar, seatTabFromSearch, tabNamed, type SeatTab } from './seattabs.js';
import { cards } from './seattiles.js';
import { beamCard, codexCard, computersOr, grokCard, grouped, loginKey, otherCard } from './sharedcards.js';
import { SignInDialog } from './signin.js';
import { openWorker } from './watch.js';
import { workApi, type Computer, type Home, type HomeSeat, type HomesView, type NodeCheck, type Provider, type ProviderLogin, type ProviderProgram } from './workapi.js';

/** The homes a Codex account can be signed in to. AF reports none of them, because it has no Codex seats yet. */
const CODEX_HOMES = ['1', '2', '3', '4'];

export class SeatsPage extends Page {
  private view: HomesView = { homes: [], terminals: [], checks: [] };
  private logins = new Map<string, ProviderLogin>();
  private listOpen = false;
  private tab: SeatTab = seatTabFromSearch(typeof window === 'undefined' ? '' : window.location.search);

  protected async load(): Promise<unknown> {
    this.view = await workApi.homes();
    if (this.tab === 'codex' && this.logins.size === 0) void this.askCodex();
    return this.view;
  }

  protected draw(host: HTMLElement): void {
    if (this.listOpen) return;
    const { terminals, checks } = this.view;
    replace(host, pageHead('Seats', symbolButton('edit', 'The lines AF starts a job with', 'lines', { word: 'Opening lines' })),
      seatTabBar(this.tab, this.view), seatsStatus(this.tab, this.view), cards(this.tabCards()),
      checks.length > 0 ? checksNow(checks) : null, terminals.length > 0 ? ownTerminals(terminals) : null);
  }

  private computers(): Computer[] {
    return computersOr(this.view.computers);
  }

  private tabCards(): HTMLElement[] {
    const homes = homesOfTab(this.view.homes, this.tab);
    const providers = providersOfTab(this.view.providers ?? [], this.tab);
    const computers = this.computers();
    const out: HTMLElement[] = [];
    if (this.tab === 'freebuff') for (const home of homes) out.push(freebuffCard(home, computers, this));
    if (this.tab === 'grok') for (const places of grouped(homes)) out.push(grokCard(places, computers, this));
    if (this.tab === 'codex') for (const n of CODEX_HOMES) out.push(codexCard(`home-${n}`, `Home ${n}`, this.logins, computers));
    if (this.tab === 'beam') for (const places of grouped(providers)) out.push(beamCard(places, computers, this));
    if (this.tab === 'others') for (const places of grouped(providers)) out.push(otherCard(places, computers));
    return out;
  }

  protected press(action: string, el: HTMLElement): void | Promise<void> {
    if (action === 'tab') return this.selectTab(el.getAttribute('data-tab'));
    if (action === 'lines') return void new OpeningLines().open();
    if (action === 'watch' || action === 'output') return openWorker(el);
    if (action === 'provider-signin') return this.signInProvider(el);
    if (action === 'name-provider') return this.nameProvider(el.getAttribute('data-provider') ?? '');
    const home = this.homeNamed(el.getAttribute('data-home') ?? '');
    if (home) return this.pressHome(home, action, el);
  }

  private pressHome(home: Home, action: string, el: HTMLElement): void | Promise<void> {
    if (action === 'signin') return void new SignInDialog(home, this.refresh.bind(this)).start();
    if (action === 'account') return this.changeAccount(home);
    if (action === 'pace') return this.setPace(home, el.getAttribute('data-fast') === 'true');
    if (action === 'accept') return this.show(workApi.setAccount(home.name, home.signed_in, home.provider));
    if (action === 'clear-used-up') return this.show(workApi.clearUsedUp(home.name, el.getAttribute('data-model') ?? '', home.provider));
    if (action === 'move-now') return this.move(home, home.place?.to ?? '', { now: true });
    if (action === 'take') return this.take(home);
  }

  /** selectTab opens a tab and puts its name in the address, so a reload opens it again. */
  private selectTab(id: string | null): void {
    const tab = tabNamed(id);
    if (!tab || tab === this.tab) return;
    this.tab = tab;
    keepSeatTab(tab);
    if (tab === 'codex') void this.askCodex();
    this.redraw();
  }

  private homeNamed(name: string): Home | undefined {
    for (const home of homesOfTab(this.view.homes, this.tab)) if (home.name === name) return home;
    return undefined;
  }

  /** choosing keeps the page as it is while the list of computers is open. */
  choosing(open: boolean): void {
    this.listOpen = open;
    if (!open) this.redraw();
  }

  /** place gives a home to a computer for good, or with no name leaves the place to AF again. */
  place(home: Home, computer: string): Promise<void> {
    if (computer) return this.move(home, computer, { pin: true });
    return this.move(home, home.place?.at || home.place?.to || '', { pin: false });
  }

  private async move(home: Home, to: string, how: { now?: boolean; force?: boolean; pin?: boolean }): Promise<void> {
    await workApi.moveHome(home.name, to, how);
    await this.refresh();
  }

  /** take brings a home here, or where it was going, without waiting for a computer that does not answer. */
  private async take(home: Home): Promise<void> {
    const place = home.place;
    if (!place) return;
    const to = place.to !== place.at ? place.to : this.computers().find(isHere)?.name ?? '';
    const text = `One account must not be used on two computers at once. Take the home only when ${place.at} is really off.`;
    if (!(await confirmDialog(text, { title: `Is ${place.at} off?`, confirmLabel: 'It is off, take the home', cancelLabel: 'Wait for it' }))) return;
    await this.move(home, to, { force: true, pin: false });
  }

  /** setPace sets the DeepSeek seats of a home to the fast form of their model or to the one that costs less. */
  private async setPace(home: Home, fast: boolean): Promise<void> {
    if (fast === (home.fast === true)) return;
    await this.show(workApi.setFast(home.name, fast, home.provider));
    showToast(`The DeepSeek seats of ${home.title} work on ${paceWord(fast)} from their next job.`);
  }

  /** flip switches a home on or off on its computer, after asking when that stops work. */
  async flip(home: Home, on: boolean): Promise<void> {
    if (!on && !(await confirmDialog(offText(home), { title: `Switch off ${home.title}?`, confirmLabel: 'Switch off', cancelLabel: 'Keep it on' }))) {
      this.redraw();
      return;
    }
    await this.show(workApi.switchHome(home.name, on, home.provider, home.node));
    showToast(`${home.title} is ${on ? 'on again' : 'switched off'}.`);
  }

  /** flipProvider switches an account on or off for one computer. Jobs that run already are finished. */
  async flipProvider(provider: Provider, on: boolean): Promise<void> {
    const here = this.computers().find(isHere)?.name;
    const node = provider.node ?? '';
    await this.show(workApi.switchProvider(provider.name, node === here ? '' : node, on));
    showToast(`${provider.account || provider.name} is ${on ? 'on again' : 'switched off'} for ${node}.`);
  }

  private signInProvider(el: HTMLElement): void {
    const program = el.getAttribute('data-program') as ProviderProgram;
    void new ProviderSignIn(program, el.getAttribute('data-home') ?? '', el.getAttribute('data-node') ?? '', this.signedIn.bind(this)).start();
  }

  private signedIn(): void {
    if (this.tab === 'codex') void this.askCodex();
    void this.refresh();
  }

  /** askCodex finds out on which computers the Codex accounts are signed in. */
  private async askCodex(): Promise<void> {
    const asked: Promise<void>[] = [];
    for (const computer of this.computers()) if (!computer.off) for (const n of CODEX_HOMES) asked.push(this.askLogin(`home-${n}`, computer.name));
    await Promise.all(asked);
    this.redraw();
  }

  private async askLogin(home: string, node: string): Promise<void> {
    const key = loginKey('codex', home, node);
    try {
      this.logins.set(key, await workApi.providerState('codex', home, node));
    } catch {
      this.logins.set(key, { state: 'not_answering' });
    }
  }

  private async nameProvider(name: string): Promise<void> {
    const provider = (this.view.providers ?? []).find(isNamed.bind(null, name));
    const account = await promptDialog('', { title: `Whose key is ${name}?`, defaultValue: provider?.account ?? '', confirmLabel: 'Save' });
    if (account === null) return;
    await workApi.nameProvider(name, account.trim());
    await this.refresh();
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

function isHere(computer: Computer): boolean {
  return computer.here;
}

function isNamed(name: string, provider: Provider): boolean {
  return provider.name === name;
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
