// provideraccounts.ts — the Grok and Codex account sections of the Seats page.

import { h } from './dom.js';
import type { Home } from './workapi.js';

export const providerHomes = ['home-1', 'home-2', 'home-3', 'home-4'];
export const providerAccountsPollMs = 2000;
export const providerAccountsRetryMs = 10_000;
export const providerAccountsMaxTries = 5;
export const providerAccountsStartWaitMs = 20_000;

import type { ProviderLogin, ProviderProgram } from './workapi.js';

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
  for (const home of homes) out[home.name] = home.account ?? '';
  return out;
}

export function providerAccountsDeps(homes: Home[], nodes: string[]): ProviderAccountsDeps {
  return {} as ProviderAccountsDeps;
}

export class ProviderAccounts {
  readonly element: HTMLElement;
  constructor(deps: ProviderAccountsDeps) {
    this.element = h('div', { class: 'provider-accounts' });
  }
  setExpected(accounts: Record<string, string>): void {}
  dispose(): void {}
}