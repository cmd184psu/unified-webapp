// provideraccounts.ts — the Grok and Codex account sections of the Seats page.

import { copyText, showToast } from '@shared';
import { actionElement } from './page.js';
import { symbolButton } from './bits.js';
import { h } from './dom.js';
import { workApi, type Home, type ProviderLogin, type ProviderProgram } from './workapi.js';

export const providerHomes = ['home-1', 'home-2', 'home-3', 'home-4'];
export const providerAccountsPollMs = 2000;
export const providerAccountsRetryMs = 10_000;
export const providerAccountsMaxTries = 5;
export const providerAccountsStartWaitMs = 20_000;
const providerOpenCodeNote = 'works without an account at a smaller allowance';

/** programTitles names the account section of each program. */
const programTitles: Record<ProviderProgram, string> = {
  grok: 'Grok accounts', codex: 'Codex accounts', opencode: 'OpenCode accounts',
};

export interface ProviderAccountsDeps {
  nodes: string[]; // this node first, then paired nodes
  state(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin>;
  start(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin>;
  poll(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin>;
  copyText(text: string): Promise<boolean>;
  notify(text: string): void;
  now(): number;
  every(ms: number, fn: () => void): () => void;
  after(ms: number, fn: () => void): () => void;
  watchVisible(el: HTMLElement, onChange: (visible: boolean) => void): () => void;
  tabVisible(): boolean;
  watchTab(onChange: () => void): () => void;
}

export function expectedAccounts(homes: Home[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const home of homes) out[home.name] = home.account || '';
  return out;
}

export function providerAccountsDeps(_homes: Home[], nodes: string[]): ProviderAccountsDeps {
  return {
    nodes,
    state: (program, home, node) => workApi.providerState(program, home, node),
    start: (program, home, node) => workApi.providerStart(program, home, node),
    poll: (program, home, node) => workApi.providerPoll(program, home, node),
    copyText,
    notify: showToast,
    now: () => Date.now(),
    every: (ms, fn) => {
      const id = setInterval(fn, ms);
      return () => clearInterval(id);
    },
    after: (ms, fn) => {
      const id = setTimeout(fn, ms);
      return () => clearTimeout(id);
    },
    watchVisible: (el, onChange) => {
      if (typeof IntersectionObserver === 'undefined') {
        onChange(false);
        return () => {};
      }
      const observer = new IntersectionObserver((entries) => {
        for (const entry of entries) onChange(entry.isIntersecting);
      });
      observer.observe(el);
      return () => observer.disconnect();
    },
    tabVisible: () => document.visibilityState === undefined ? true : document.visibilityState === 'visible',
    watchTab: (onChange) => {
      if (typeof document === 'undefined' || typeof document.addEventListener !== 'function') return () => {};
      document.addEventListener('visibilitychange', onChange);
      return () => document.removeEventListener('visibilitychange', onChange);
    },
  };
}

type ProviderLineStatus = 'new' | 'starting' | 'waiting' | 'signed_in' | 'failed' | 'not_answering';

interface ProviderLine {
  program: ProviderProgram;
  home: string;
  node: string;
  status: ProviderLineStatus;
  url: string;
  code: string;
  email: string;
  reason: string;
  failures: number;
  failedAt: number;
  seq: number;
  guardCancel?: () => void;
  retryCancel?: () => void;
  element: HTMLElement;
  statusEl: HTMLElement;
  addressBox: HTMLElement;
  addressEl: HTMLElement;
  openEl: HTMLElement;
  codeBox: HTMLElement | null;
  codeEl: HTMLElement | null;
  retryBtn: HTMLElement;
}

interface ProviderCard {
  program: ProviderProgram;
  home: string;
  expectedEl: HTMLElement;
}

interface GuardState {
  fired: boolean;
}

function providerHomeTitle(name: string): string {
  const match = /^home-(.+)$/.exec(name);
  return match ? `Home ${match[1]}` : name;
}

function providerLineKey(program: string, home: string, node: string): string {
  return `${program}|${home}|${node}`;
}

export class ProviderAccounts {
  readonly element: HTMLElement;
  private readonly deps: ProviderAccountsDeps;
  private readonly lines: ProviderLine[] = [];
  private readonly lineByKey = new Map<string, ProviderLine>();
  private readonly cards: ProviderCard[] = [];
  private expected: Record<string, string> = {};
  private visible = false;
  private shown = false;
  private disposed = false;
  private generation = 0;
  private pollCancel?: () => void;
  private stopVisible?: () => void;
  private stopTab?: () => void;

  constructor(deps: ProviderAccountsDeps, programs: ProviderProgram[]) {
    this.deps = deps;
    this.element = h('div', { class: 'provider-accounts', on: { click: (ev: Event) => this.handleClick(ev) } });
    this.buildSections(programs);
    this.renderExpected();
    for (const line of this.lines) this.renderLine(line);
    this.stopVisible = deps.watchVisible(this.element, (visible) => this.setVisible(visible));
    this.stopTab = deps.watchTab(() => this.updateShown());
  }

  setExpected(accounts: Record<string, string>): void {
    this.expected = { ...accounts };
    this.renderExpected();
    for (const line of this.lines) this.renderLine(line);
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.visible = false;
    this.shown = false;
    this.onHide();
    this.stopVisible?.();
    this.stopVisible = undefined;
    this.stopTab?.();
    this.stopTab = undefined;
  }

  private buildSections(programs: ProviderProgram[]): void {
    for (const program of programs) {
      const section = h('section', { class: 'provider-accounts-section', attrs: { 'data-program': program } },
        h('h3', { class: 'ui-column-title', text: programTitles[program] }));
      for (const home of providerHomes) {
        const expectedEl = h('span', { class: 'provider-card-expected' });
        const card = h('div', { class: 'provider-account', attrs: { 'data-program': program, 'data-home': home } },
          h('div', { class: 'provider-card-head' },
            h('strong', { class: 'provider-card-title', text: providerHomeTitle(home) }),
            expectedEl));
        this.cards.push({ program, home, expectedEl });
        for (const node of this.deps.nodes) {
          const line = this.createLine(program, home, node);
          this.lines.push(line);
          this.lineByKey.set(providerLineKey(program, home, node), line);
          card.appendChild(line.element);
        }
        section.appendChild(card);
      }
      this.element.appendChild(section);
    }
  }

  private createLine(program: ProviderProgram, home: string, node: string): ProviderLine {
    const statusEl = h('span', { class: 'provider-status' });
    const addressEl = h('span', { class: 'provider-address', attrs: { 'data-role': 'address' } });
    const openEl = h('a', { text: 'Open \u2197', attrs: { 'data-role': 'open', target: '_blank', rel: 'noopener noreferrer' } });
    const copyAddress = this.actionButton('copy', 'Copy the address', 'copy-address', program, home, node);
    const addressBox = h('span', { class: 'provider-address-box', attrs: { hidden: '' } }, addressEl, copyAddress);

    let codeEl: HTMLElement | null = null;
    let codeBox: HTMLElement | null = null;
    if (program === 'codex' || program === 'opencode') {
      codeEl = h('span', { class: 'provider-code', attrs: { 'data-role': 'code' } });
      const copyCode = this.actionButton('copy', 'Copy the code', 'copy-code', program, home, node);
      codeBox = h('span', { class: 'provider-code-box', attrs: { hidden: '' } }, codeEl, copyCode);
    }

    const retryBtn = this.actionButton('retry', 'Retry', 'retry', program, home, node, 'Retry');
    retryBtn.setAttribute('hidden', '');

    const element = h('div', { class: 'provider-node-line', attrs: { 'data-node': node } },
      h('span', { class: 'provider-node-name', text: node }),
      statusEl,
      addressBox,
      codeBox,
      retryBtn);

    return {
      program, home, node,
      status: 'new',
      url: '', code: '', email: '', reason: '',
      failures: 0,
      failedAt: 0,
      seq: 0,
      element, statusEl, addressBox, addressEl, openEl, codeBox, codeEl, retryBtn,
    };
  }

  private actionButton(name: 'copy' | 'retry', label: string, action: string,
    program: ProviderProgram, home: string, node: string, word?: string): HTMLElement {
    const button = symbolButton(name, label, action, { word, data: { program, home, node } });
    button.addEventListener('click', (ev: Event) => {
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      this.handleClick(ev);
    });
    return button;
  }

  private setVisible(visible: boolean): void {
    this.visible = visible;
    this.updateShown();
  }

  private updateShown(): void {
    const now = this.visible && !this.disposed && this.deps.tabVisible();
    if (now === this.shown) return;
    this.shown = now;
    if (now) this.onShow();
    else this.onHide();
  }

  private isShown(): boolean {
    return this.shown && !this.disposed;
  }

  private onShow(): void {
    this.clearAllTimers();
    const gen = ++this.generation;
    this.pollCancel = this.deps.every(providerAccountsPollMs, () => this.pollRound(gen));
    void this.showRound(gen);
  }

  private onHide(): void {
    this.generation++;
    this.pollCancel?.();
    this.pollCancel = undefined;
    for (const line of this.lines) this.cancelLineTimers(line);
  }

  private clearAllTimers(): void {
    this.pollCancel?.();
    this.pollCancel = undefined;
    for (const line of this.lines) this.cancelLineTimers(line);
  }

  private cancelLineTimers(line: ProviderLine): void {
    line.guardCancel?.();
    line.guardCancel = undefined;
    line.retryCancel?.();
    line.retryCancel = undefined;
  }

  private current(line: ProviderLine, seq: number, gen: number): boolean {
    return gen === this.generation && line.seq === seq && this.isShown();
  }

  private async showRound(gen: number): Promise<void> {
    await Promise.all(this.lines.map((line) => this.askState(line, gen)));
    if (gen !== this.generation || !this.isShown()) return;
    for (const line of this.lines) {
      if (line.status === 'signed_in' || line.status === 'failed' || line.status === 'not_answering') continue;
      this.startLine(line);
    }
  }

  private async askState(line: ProviderLine, gen: number): Promise<void> {
    const seq = ++line.seq;
    let answer: ProviderLogin;
    try {
      answer = await this.deps.state(line.program, line.home, line.node);
    } catch {
      if (this.current(line, seq, gen)) this.setNotAnswering(line);
      return;
    }
    if (this.current(line, seq, gen)) this.applyAnswer(line, answer, false);
  }

  private startLine(line: ProviderLine): void {
    if (!this.isShown()) return;
    this.cancelLineTimers(line);
    const seq = ++line.seq;
    const gen = this.generation;
    const guard: GuardState = { fired: false };
    line.status = 'starting';
    this.renderLine(line);
    line.guardCancel = this.deps.after(providerAccountsStartWaitMs, () => {
      line.guardCancel = undefined;
      if (!this.current(line, seq, gen)) return;
      guard.fired = true;
      this.setNotAnswering(line);
    });
    void this.awaitStart(line, seq, gen, guard);
  }

  private async awaitStart(line: ProviderLine, seq: number, gen: number, guard: GuardState): Promise<void> {
    let answer: ProviderLogin;
    try {
      answer = await this.deps.start(line.program, line.home, line.node);
    } catch {
      if (!guard.fired && this.current(line, seq, gen)) {
        line.guardCancel?.();
        line.guardCancel = undefined;
        this.setNotAnswering(line);
      }
      return;
    }
    if (guard.fired || !this.current(line, seq, gen)) return;
    line.guardCancel?.();
    line.guardCancel = undefined;
    this.applyAnswer(line, answer, true);
  }

  private pollRound(gen: number): void {
    if (gen !== this.generation || !this.isShown()) return;
    for (const line of this.lines) {
      if (line.status !== 'waiting' && line.status !== 'not_answering') continue;
      void this.pollLine(line, gen);
    }
  }

  private async pollLine(line: ProviderLine, gen: number): Promise<void> {
    const seq = ++line.seq;
    let answer: ProviderLogin;
    try {
      answer = await this.deps.poll(line.program, line.home, line.node);
    } catch {
      if (this.current(line, seq, gen)) this.setNotAnswering(line);
      return;
    }
    if (this.current(line, seq, gen)) this.applyAnswer(line, answer, true);
  }

  private setNotAnswering(line: ProviderLine): void {
    this.cancelLineTimers(line);
    line.status = 'not_answering';
    this.renderLine(line);
  }

  private applyAnswer(line: ProviderLine, answer: ProviderLogin, allowStart: boolean): void {
    const previous = line.status;
    switch (answer.state) {
      case 'signed_in':
        this.cancelLineTimers(line);
        line.status = 'signed_in';
        line.email = answer.email ?? '';
        line.url = '';
        line.code = '';
        line.reason = '';
        line.failures = 0;
        line.failedAt = 0;
        this.renderLine(line);
        return;
      case 'waiting':
        line.status = 'waiting';
        line.email = '';
        if (answer.url) line.url = answer.url;
        if (answer.code) line.code = answer.code;
        this.renderLine(line);
        return;
      case 'failed': {
        this.cancelLineTimers(line);
        line.reason = answer.reason ?? '';
        const counts = (previous === 'starting' || previous === 'waiting')
          && line.reason !== 'ran out after 15 minutes';
        if (previous !== 'failed') line.failedAt = this.deps.now();
        if (counts) line.failures = Math.min(providerAccountsMaxTries, line.failures + 1);
        line.status = 'failed';
        line.email = '';
        line.url = '';
        line.code = '';
        this.renderLine(line);
        if (line.failures < providerAccountsMaxTries) this.scheduleFailedRetry(line);
        return;
      }
      case 'none':
        this.cancelLineTimers(line);
        line.status = 'new';
        line.email = '';
        line.url = '';
        line.code = '';
        line.reason = '';
        this.renderLine(line);
        if (allowStart && this.isShown()) this.startLine(line);
        return;
      case 'not_answering':
        this.setNotAnswering(line);
        return;
    }
  }

  private scheduleFailedRetry(line: ProviderLine): void {
    const gen = this.generation;
    const elapsed = this.deps.now() - line.failedAt;
    const delay = Math.max(0, providerAccountsRetryMs - elapsed);
    line.retryCancel = this.deps.after(delay, () => {
      line.retryCancel = undefined;
      if (gen !== this.generation || !this.isShown() || line.status !== 'failed') return;
      if (line.failures >= providerAccountsMaxTries) return;
      this.startLine(line);
    });
  }


  private renderExpected(): void {
    for (const card of this.cards) {
      if (card.program === 'opencode') {
        card.expectedEl.textContent = '';
        continue;
      }
      const account = this.expected[card.home] ?? '';
      card.expectedEl.textContent = account ? `expected ${account}` : 'no account expected';
    }
  }

  private statusText(line: ProviderLine): string {
    switch (line.status) {
      case 'starting': return 'starting';
      case 'waiting': return line.program === 'opencode' ? providerOpenCodeNote : 'waiting';
      case 'signed_in': {
        if (line.program === 'opencode') return `signed in as ${line.email}`;
        const expected = this.expected[line.home] ?? '';
        if (expected && line.email.toLowerCase() !== expected.toLowerCase()) {
          return `signed in as ${line.email}, expected ${expected}`;
        }
        return `signed in as ${line.email}`;
      }
      case 'failed': return `failed: ${line.reason}`;
      case 'not_answering': return 'not answering';
      default: return line.program === 'opencode' ? providerOpenCodeNote : '';
    }
  }

  private renderLine(line: ProviderLine): void {
    line.statusEl.textContent = this.statusText(line);
    line.addressEl.textContent = line.url;
    if (line.url) {
      line.addressBox.removeAttribute('hidden');
      line.openEl.setAttribute('href', line.url);
      if (line.openEl.parentNode !== line.addressBox) line.addressBox.appendChild(line.openEl);
    } else {
      line.addressBox.setAttribute('hidden', '');
      line.openEl.removeAttribute('href');
      line.openEl.remove();
    }
    if (line.codeEl && line.codeBox) {
      line.codeEl.textContent = line.code;
      if (line.code) line.codeBox.removeAttribute('hidden');
      else line.codeBox.setAttribute('hidden', '');
    }
    if (line.status === 'failed' && line.failures >= providerAccountsMaxTries) line.retryBtn.removeAttribute('hidden');
    else line.retryBtn.setAttribute('hidden', '');
  }

  private handleClick(ev: Event): void {
    const target = actionElement(ev.target as HTMLElement | null);
    const action = target?.getAttribute('data-do');
    if (!target || !action) return;
    const program = target.getAttribute('data-program') as ProviderProgram | null;
    const home = target.getAttribute('data-home');
    const node = target.getAttribute('data-node');
    if (!program || !home || !node) return;
    const line = this.lineByKey.get(providerLineKey(program, home, node));
    if (!line) return;
    if (action === 'copy-address') void this.copyValue(line.url, 'Address copied.');
    else if (action === 'copy-code') void this.copyValue(line.code, 'Code copied.');
    else if (action === 'retry') this.startLine(line);
  }

  private async copyValue(text: string, success: string): Promise<void> {
    let copied = false;
    try {
      copied = await this.deps.copyText(text);
    } catch {
      copied = false;
    }
    this.deps.notify(copied ? success : 'The text could not be copied.');
  }
}
