// bits.ts — the small pieces the pages are built from, all in the shared library's styles.

import { h, type Child } from './dom.js';
import { icon, type IconName } from './icons.js';

export interface SymbolOptions {
  /** The word beside the symbol, where the button decides something. Without it the name shows on hover. */
  word?: string;
  primary?: boolean;
  disabled?: boolean;
  pressed?: boolean;
  /** More data- attributes, such as the task the button is about. */
  data?: Record<string, string | number>;
}

/** symbolButton is a button that shows a symbol and calls the page's press() with action. */
export function symbolButton(name: IconName, label: string, action: string, opts: SymbolOptions = {}): HTMLElement {
  const attrs: Record<string, string | number | boolean | undefined> = {
    type: 'button', 'data-do': action, title: label, disabled: opts.disabled,
    'aria-label': opts.word ? undefined : label,
    'aria-pressed': opts.pressed === undefined ? undefined : String(opts.pressed),
  };
  for (const [key, value] of Object.entries(opts.data ?? {})) attrs[`data-${key}`] = value;
  const style = opts.primary ? ' ui-modal-btn-primary' : '';
  return h('button', { class: `ui-modal-btn ui-symbol-btn${style}`, attrs }, icon(name), opts.word ?? '');
}

export type StatusKind = 'fine' | 'needs' | 'waits';

/** statusCard is the card at the top of a page: how things stand, in one line, and what to do about it. */
export function statusCard(kind: StatusKind, head: string, text: Child[], ...rest: Child[]): HTMLElement {
  const edge = kind === 'fine' ? '' : ` ui-status-${kind}`;
  return h('section', { class: `ui-card ui-status${edge}`, attrs: { 'data-status': kind } },
    h('strong', { class: 'ui-status-head', text: head }),
    h('p', { class: 'ui-status-text' }, ...text),
    ...rest);
}

/** marked is a text whose names in backticks are shown as code. A backtick without a partner stays as it is. */
export function marked(text: string): Child[] {
  const parts = text.split('`');
  if (parts.length % 2 === 0) return [text];
  const out: Child[] = [];
  for (let n = 0; n < parts.length; n++) out.push(n % 2 === 0 ? parts[n] : h('code', { text: parts[n] }));
  return out;
}

export type Tone = 'good' | 'busy' | 'warn' | 'bad' | 'idle';

export interface Share {
  tone: Tone;
  count: number;
  label: string;
}

/** bar shows shares side by side, each as wide as its count. */
export function bar(shares: Share[], thin = false): HTMLElement {
  const el = h('div', { class: thin ? 'ui-bar ui-bar-thin' : 'ui-bar' });
  for (const s of shares) {
    if (s.count > 0) el.appendChild(h('span', { class: `ui-tone-${s.tone}`, attrs: { style: `flex:${s.count}` } }));
  }
  return el;
}

export function legend(shares: Share[]): HTMLElement {
  const el = h('div', { class: 'ui-legend' });
  for (const s of shares) {
    if (s.count > 0) el.appendChild(h('span', {}, h('i', { class: `ui-dot ui-tone-${s.tone}` }), `${s.label} ${s.count}`));
  }
  return el;
}

/** agoText says how long ago something was, in the largest unit that fits. */
export function agoText(since: number, now = Date.now()): string {
  const seconds = Math.max(0, Math.round((now - since) / 1000));
  if (seconds < 60) return `${seconds}s ago`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)} h ago`;
  return `${Math.floor(seconds / 86_400)} days ago`;
}

/** ago shows how long ago something was and keeps counting (tickAges). */
export function ago(since: number): HTMLElement {
  return h('span', { text: agoText(since), attrs: { 'data-since': since } });
}

/** tickAges brings every age on the page up to date. */
export function tickAges(host: HTMLElement): void {
  for (const el of host.querySelectorAll('[data-since]')) el.textContent = agoText(Number(el.getAttribute('data-since')));
}

/** elapsedText formats a duration as "42s" or "3m 05s". */
export function elapsedText(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, '0')}s`;
}

/** durationText is a number of minutes in words. */
export function durationText(minutes: number): string {
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? '' : 's'}`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  const text = `${hours} hour${hours === 1 ? '' : 's'}`;
  return rest === 0 ? text : `${text} ${rest} minutes`;
}

export function counted(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** pageHead is the page's title with its buttons. */
export function pageHead(title: string, ...buttons: Child[]): HTMLElement {
  return h('div', { class: 'page-head' }, h('h1', { text: title }), ...buttons);
}

/** workHead is the title of a page about one set of requirements: the project, and which requirements. */
export function workHead(project: string, title: string, ...buttons: Child[]): HTMLElement {
  if (lettersOf(title) === '' || lettersOf(title) === lettersOf(project)) return pageHead(project, ...buttons);
  return h('div', { class: 'page-head' }, h('h1', { text: `${project} ` }, h('small', { text: title })), ...buttons);
}

/** lettersOf is a name without its spaces, dashes and capitals: "Tool Shelf" and "tool-shelf" are one name. */
function lettersOf(name: string): string {
  return name.toLowerCase().replace(/[^\p{L}\p{N}]/gu, '');
}
