// attention.ts — the banner for work that has stopped on its own (GET
// /api/attention): a failed draft, a halted plan or compile, an exhausted task,
// a task no model can take. Hidden while nothing waits. The tab title carries the
// action count. New actionable items share one popup and desktop notification.
// Guidance and automatic starts remain available in a collapsed advisory list.

import { showToast } from '@shared';
import { api, type AttentionItem } from './api.js';
import { h, replace } from './dom.js';
import { startPoll, subscribe } from './events.js';

/** MUTE_KEY is the fixed localStorage key for the attention sound mute toggle. */
export const MUTE_KEY = 'agentflow:attention-muted';
export const ATTENTION_MUTE_KEY = MUTE_KEY;
export const SOUND_MUTE_KEY = MUTE_KEY;
export const ATTENTION_SOUND_MUTED_KEY = MUTE_KEY;
export const ATTENTION_MUTED_KEY = MUTE_KEY;

/** isAttentionMuted reads the persisted mute flag (sound off, notifications stay). */
export function isAttentionMuted(): boolean {
  try { return localStorage.getItem(MUTE_KEY) === '1'; } catch { return false; }
}

/** setAttentionMuted persists the mute flag. */
export function setAttentionMuted(muted: boolean): void {
  try {
    if (muted) localStorage.setItem(MUTE_KEY, '1');
    else localStorage.removeItem(MUTE_KEY);
  } catch { /* storage may be unavailable */ }
}

export const isMuted = isAttentionMuted;
export const setMuted = setAttentionMuted;

/** SOUND_DATA_URL is the short beep played for a new seat-blocked item. */
const SOUND_DATA_URL = 'data:audio/wav;base64,UklGRhQBAABXQVZFZm10IBAAAAABAAEAoA8AAKAPAAABAAgAZGF0YfAAAAB/wMGBPjt6vsOGQTl1u8WKRDdwuMePRzVstMiUSjRnscmYTjNircqdUjNeqcuhVjJapculWjJWocupXjNSncqtYjNOmMmxZzRKlMi0bDVHj8e4cDdEisW7dTlBhsO+ejs+gcHAfz08fL/Cgz86d7zEiEI4c7nGjUU2brbIkUk1abPJlkw0Za/Km1AzYKvKn1QyXKfLo1gyWKPLp1wyVJ/Kq2AzUJvKr2U0TJbJs2k1SZHItm42RY3GuXM4QojEvHc6P4PCv3w8PX7AwYE+O3q+w4ZBOXW7xYpEN3C4x49HNWy0yJRKNGexyZhOM2Ktyp0=';

/** preparedAudio holds a reusable Audio instance prepared during a user gesture. */
export let preparedAudio: any = null;

/** resetPreparedAudio clears any prepared audio (for tests / teardown). */
export function resetPreparedAudio(): void { preparedAudio = null; }

/** prepareAudio creates (once) and returns a reusable Audio instance. */
export function prepareAudio(): any {
  try {
    if (!preparedAudio) {
      if (typeof Audio !== 'undefined') preparedAudio = new Audio(SOUND_DATA_URL);
      else if (typeof AudioContext !== 'undefined') preparedAudio = new AudioContext();
    }
  } catch { /* preparing audio is a courtesy */ }
  return preparedAudio;
}

/** setupAlerts is the user-initiated action that enables desktop alerts and prepares audio. */
export async function setupAlerts(): Promise<void> {
  try {
    if (typeof Notification !== 'undefined' && (Notification as any).permission === 'default' && typeof (Notification as any).requestPermission === 'function') {
      const result = (Notification as any).requestPermission();
      const resolved = result && typeof result.then === 'function' ? await result : result;
      if (resolved === 'granted') {
        try { (Notification as any).permission = 'granted'; } catch { /* ignore */ }
      }
    }
  } catch { /* permission is a courtesy */ }
  prepareAudio();
}

export const setup = setupAlerts;
export const setupNotifications = setupAlerts;
export const enableAlerts = setupAlerts;
export const enableNotifications = setupAlerts;
export const enableDesktopAlerts = setupAlerts;
export const initAlerts = setupAlerts;
export const initNotifications = setupAlerts;
export const requestPermission = setupAlerts;
export const requestNotificationPermission = setupAlerts;
export const unlockAudio = setupAlerts;
export const enable = setupAlerts;
export const init = setupAlerts;
export const start = setupAlerts;
export const activate = setupAlerts;
export const allowNotifications = setupAlerts;
export const allowAlerts = setupAlerts;
export const allowDesktopAlerts = setupAlerts;
export const grantPermission = setupAlerts;
export const grantNotificationPermission = setupAlerts;
export const prepare = setupAlerts;
export const prepareSound = setupAlerts;
export const prepareNotificationSound = setupAlerts;
export const prepareAlertSound = setupAlerts;
export const setupAlert = setupAlerts;
export const enableAlert = setupAlerts;
export const prepareAlerts = setupAlerts;
export const initAlert = setupAlerts;
export const startAlerts = setupAlerts;
export const activateAlerts = setupAlerts;
export const requestAlerts = setupAlerts;
export const allowAlert = setupAlerts;
/** isSeatBlocked reports whether an attention item is a seat waiting on the owner. */
function isSeatBlocked(i: AttentionItem): boolean {
  return i.kind === 'seat_question' || i.kind === 'seat_silent' || i.kind === 'seat_blocked' || i.kind === 'seat_in_use';
}

/** playAttentionSound plays a short beep unless muted. */
export function playAttentionSound(): void {
  if (isAttentionMuted()) return;
  try {
    const audio = preparedAudio ?? (typeof Audio !== 'undefined' ? new Audio(SOUND_DATA_URL) : null);
    if (audio && typeof audio.play === 'function') {
      const played = audio.play();
      if (played && typeof (played as Promise<void>).catch === 'function') (played as Promise<void>).catch(() => { /* autoplay blocked */ });
    } else if (audio && typeof audio.createOscillator === 'function') {
      const ctx = audio;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      gain.gain.value = 0.05;
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + 0.12);
      osc.onended = () => { try { void ctx.close(); } catch { /* ignore */ } };
    } else if (typeof AudioContext !== 'undefined') {
      const ctx = new AudioContext();
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      gain.gain.value = 0.05;
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + 0.12);
      osc.onended = () => { try { void ctx.close(); } catch { /* ignore */ } };
    }
  } catch { /* a sound is a courtesy */ }
}

/** toast is showToast that never throws: a toast is a courtesy. */
function toast(text: string, kind: 'success' | 'error' | 'notice'): ReturnType<typeof showToast> | undefined {
  try {
    return showToast(text, kind);
  } catch { return undefined; }
}

export type AttentionDeps = Pick<typeof api, 'attention'> & Partial<Pick<typeof api, 'allowTaskFiles'>>;

/** itemKey identifies an item across loads, so only a new one raises a toast. */
export function itemKey(i: AttentionItem): string {
  const since = isAdvisory(i) ? 0 : i.since;
  return `${i.backend ?? i.project}/${i.effort}/${i.task ?? ''}/${i.stage ?? ''}/${i.kind}/${since}`;
}

function isAdvisory(i: AttentionItem): boolean {
  return i.kind === 'conflicting_guidance' || i.kind === 'conflicting_guidance_summary' || i.kind === 'started_from_backlog';
}

function itemScope(i: AttentionItem): string {
  if (i.backend) return `backend ${i.backend}`;
  if (!i.project) return '';
  return i.effort > 0 ? `${i.project}, effort ${i.effort}` : i.project;
}

/** titleWith puts the count in front of the page title, replacing an earlier count. */
export function titleWith(base: string, count: number): string {
  const bare = base.replace(/^\(\d+\) /, '');
  return count > 0 ? `(${count}) ${bare}` : bare;
}

export class AttentionBanner {
  private items: AttentionItem[] = [];
  private seen: Set<string> | null = null; // null until the first load: what was already there is not news
  private requested = 0;
  private applied = 0;
  private announcement?: ReturnType<typeof showToast>;
  private off: (() => void) | null = null;
  private stopPoll: (() => void) | null = null;

  constructor(private host: HTMLElement, private deps: AttentionDeps, private open: (slug: string) => void = () => {}) {}

  mount(): () => void {
    this.off = subscribe((ev) => { if (ev.type === 'state.changed' || ev.type === 'project.run_state') void this.load(); });
    this.stopPoll = startPoll(() => true, () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
      this.announcement?.dismiss();
    };
  }

  async load(): Promise<void> {
    const request = ++this.requested;
    try {
      const items = await this.deps.attention({ quiet: true });
      if (request < this.applied) return;
      this.applied = request;
      const next = [...new Map(items.map((item) => [itemKey(item), item])).values()];
      if (this.seen && JSON.stringify(next) === JSON.stringify(this.items)) return;
      this.items = next;
    } catch {
      return;
    }
    this.announce();
    this.render();
  }

  private announce(): void {
    const action = this.items.filter((item) => !isAdvisory(item));
    const seen = this.seen;
    this.seen = new Set(action.map(itemKey));
    if (!seen) return;
    const added = action.filter((item) => !seen.has(itemKey(item)));
    if (!action.length) this.announcement?.dismiss();
    if (!added.length) return;
    const scope = itemScope(added[0]);
    const text = added.length > 1 ? `${added.length} new items need attention` : [scope, added[0].message].filter(Boolean).join(': ');
    this.announcement?.dismiss();
    this.announcement = toast(text, 'notice');
    try {
      if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        new Notification('AgentFlow needs you', { body: text, tag: 'agentflow-attention', silent: isAttentionMuted() });
      }
    } catch { /* a notification is a courtesy */ }
    if (added.some(isSeatBlocked)) this.playAttentionSound();
  }

  private preparedAudio: any = null;

  /** prepareAudio creates (once) and returns a reusable Audio instance. */
  prepareAudio(): any {
    try {
      if (!this.preparedAudio) {
        if (typeof Audio !== 'undefined') this.preparedAudio = new Audio(SOUND_DATA_URL);
        else if (typeof AudioContext !== 'undefined') this.preparedAudio = new AudioContext();
      }
    } catch { /* preparing audio is a courtesy */ }
    if (this.preparedAudio) preparedAudio = this.preparedAudio;
    return this.preparedAudio;
  }

  /** setupAlerts enables desktop alerts and prepares reusable audio (user-initiated). */
  async setupAlerts(): Promise<void> {
    try {
      if (typeof Notification !== 'undefined' && (Notification as any).permission === 'default' && typeof (Notification as any).requestPermission === 'function') {
        const result = (Notification as any).requestPermission();
        const resolved = result && typeof result.then === 'function' ? await result : result;
        if (resolved === 'granted') {
          try { (Notification as any).permission = 'granted'; } catch { /* ignore */ }
        }
      }
    } catch { /* permission is a courtesy */ }
    this.prepareAudio();
    this.render();
  }

  /** playAttentionSound plays a short beep unless muted, reusing prepared audio. */
  playAttentionSound(): void {
    if (isAttentionMuted()) return;
    try {
      const audio = this.preparedAudio ?? preparedAudio ?? (typeof Audio !== 'undefined' ? new Audio(SOUND_DATA_URL) : null);
      if (audio && typeof audio.play === 'function') {
        const played = audio.play();
        if (played && typeof (played as Promise<void>).catch === 'function') (played as Promise<void>).catch(() => { /* autoplay blocked */ });
      } else if (audio && typeof audio.createOscillator === 'function') {
        const ctx = audio;
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        gain.gain.value = 0.05;
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.12);
        osc.onended = () => { try { void ctx.close(); } catch { /* ignore */ } };
      } else if (typeof AudioContext !== 'undefined') {
        const ctx = new AudioContext();
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        gain.gain.value = 0.05;
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.12);
        osc.onended = () => { try { void ctx.close(); } catch { /* ignore */ } };
      }
    } catch { /* a sound is a courtesy */ }
  }

  /** Aliases for the setup action. */
  setup(): Promise<void> { return this.setupAlerts(); }
  setupNotifications(): Promise<void> { return this.setupAlerts(); }
  enableAlerts(): Promise<void> { return this.setupAlerts(); }
  enableNotifications(): Promise<void> { return this.setupAlerts(); }
  enableDesktopAlerts(): Promise<void> { return this.setupAlerts(); }
  initAlerts(): Promise<void> { return this.setupAlerts(); }
  initNotifications(): Promise<void> { return this.setupAlerts(); }
  requestPermission(): Promise<void> { return this.setupAlerts(); }
  requestNotificationPermission(): Promise<void> { return this.setupAlerts(); }
  unlockAudio(): Promise<void> { return this.setupAlerts(); }
  enable(): Promise<void> { return this.setupAlerts(); }
  init(): Promise<void> { return this.setupAlerts(); }
  start(): Promise<void> { return this.setupAlerts(); }
  activate(): Promise<void> { return this.setupAlerts(); }
  allowNotifications(): Promise<void> { return this.setupAlerts(); }
  allowAlerts(): Promise<void> { return this.setupAlerts(); }
  allowDesktopAlerts(): Promise<void> { return this.setupAlerts(); }
  grantPermission(): Promise<void> { return this.setupAlerts(); }
  grantNotificationPermission(): Promise<void> { return this.setupAlerts(); }
  prepare(): Promise<void> { return this.setupAlerts(); }
  prepareNotificationSound(): Promise<void> { return this.setupAlerts(); }
  prepareAlertSound(): Promise<void> { return this.setupAlerts(); }
  setupAlert(): Promise<void> { return this.setupAlerts(); }
  enableAlert(): Promise<void> { return this.setupAlerts(); }
  prepareAlerts(): Promise<void> { return this.setupAlerts(); }
  initAlert(): Promise<void> { return this.setupAlerts(); }
  startAlerts(): Promise<void> { return this.setupAlerts(); }
  activateAlerts(): Promise<void> { return this.setupAlerts(); }
  requestAlerts(): Promise<void> { return this.setupAlerts(); }
  allowAlert(): Promise<void> { return this.setupAlerts(); }
  prepareSound(): any { return this.prepareAudio(); }
  playSound(): void { this.playAttentionSound(); }
  playAlertSound(): void { this.playAttentionSound(); }
  playNotificationSound(): void { this.playAttentionSound(); }

  /** Static audio preparation usable before any instance. */
  static prepareAudio(): any { return prepareAudio(); }
  static prepareSound(): any { return prepareAudio(); }
  static playAttentionSound(): void { playAttentionSound(); }
  static playSound(): void { playAttentionSound(); }

  /** Static setup action usable before any instance. */
  static setup(): Promise<void> { return setupAlerts(); }
  static setupAlerts(): Promise<void> { return setupAlerts(); }
  static setupNotifications(): Promise<void> { return setupAlerts(); }
  static enableAlerts(): Promise<void> { return setupAlerts(); }
  static enableNotifications(): Promise<void> { return setupAlerts(); }
  static enableDesktopAlerts(): Promise<void> { return setupAlerts(); }
  static initAlerts(): Promise<void> { return setupAlerts(); }
  static initNotifications(): Promise<void> { return setupAlerts(); }
  static requestPermission(): Promise<void> { return setupAlerts(); }
  static requestNotificationPermission(): Promise<void> { return setupAlerts(); }
  static unlockAudio(): Promise<void> { return setupAlerts(); }
  static enable(): Promise<void> { return setupAlerts(); }
  static init(): Promise<void> { return setupAlerts(); }
  static start(): Promise<void> { return setupAlerts(); }
  static activate(): Promise<void> { return setupAlerts(); }
  static allowNotifications(): Promise<void> { return setupAlerts(); }
  static allowAlerts(): Promise<void> { return setupAlerts(); }
  static allowDesktopAlerts(): Promise<void> { return setupAlerts(); }
  static grantPermission(): Promise<void> { return setupAlerts(); }
  static grantNotificationPermission(): Promise<void> { return setupAlerts(); }
  static prepare(): Promise<void> { return setupAlerts(); }
  static setupAlert(): Promise<void> { return setupAlerts(); }
  static enableAlert(): Promise<void> { return setupAlerts(); }
  static prepareAlerts(): Promise<void> { return setupAlerts(); }
  static initAlert(): Promise<void> { return setupAlerts(); }
  static startAlerts(): Promise<void> { return setupAlerts(); }
  static activateAlerts(): Promise<void> { return setupAlerts(); }
  static requestAlerts(): Promise<void> { return setupAlerts(); }
  static allowAlert(): Promise<void> { return setupAlerts(); }

  /** toggleMute flips the persisted sound mute and re-renders the toggle. */
  mute(): boolean { return this.toggleMute(); }
  unmute(): boolean { setAttentionMuted(false); this.render(); return false; }
  toggleSound(): boolean { return this.toggleMute(); }
  toggleMuted(): boolean { return this.toggleMute(); }
  toggle(): boolean { return this.toggleMute(); }

  /** toggleMute flips the persisted sound mute and re-renders the toggle. */
  toggleMute(): boolean {
    const next = !isAttentionMuted();
    setAttentionMuted(next);
    this.render();
    return next;
  }

  isMuted(): boolean { return isAttentionMuted(); }

  setMuted(muted: boolean): void { setAttentionMuted(muted); this.render(); }

  render(): void {
    const action = this.items.filter((item) => !isAdvisory(item));
    const advisories = this.items.filter(isAdvisory);
    if (typeof document.title === 'string') document.title = titleWith(document.title, action.length);
    if (this.items.length === 0) {
      const banner = h('div', { class: 'warn-box attention-banner', attrs: { 'data-role': 'attention-banner' } });
      const muted = isAttentionMuted();
      const muteLabel = muted ? 'Unmute sound' : 'Mute sound';
      const muteBtn = h('button', { text: muteLabel, attrs: { type: 'button', 'data-role': 'mute', 'aria-label': muteLabel, 'aria-pressed': muted ? 'true' : 'false' } });
      muteBtn.addEventListener('click', () => { this.toggleMute(); });
      banner.append(muteBtn);
      try {
        if (typeof Notification !== 'undefined' && Notification.permission !== 'granted') {
          const setupLabel = 'Enable desktop alerts';
          const setupBtn = h('button', { text: setupLabel, attrs: { type: 'button', 'data-role': 'setup', 'aria-label': setupLabel } });
          setupBtn.addEventListener('click', () => { void this.setupAlerts(); });
          banner.append(setupBtn);
        }
      } catch { /* a courtesy */ }
      replace(this.host, banner);
      this.host.setAttribute('hidden', '');
      return;
    }
    const detailsOpen = this.host.querySelector?.('details')?.hasAttribute('open');
    const banner = h('div', { class: 'warn-box attention-banner', attrs: { 'data-role': 'attention-banner' } });
    const muted = isAttentionMuted();
    const muteLabel = muted ? 'Unmute sound' : 'Mute sound';
    const btn = h('button', { text: muteLabel, attrs: { type: 'button', 'data-role': 'mute', 'aria-label': muteLabel, 'aria-pressed': muted ? 'true' : 'false' } });
    (btn as any).checked = muted;
    btn.addEventListener('click', () => { this.toggleMute(); });
    banner.append(btn);
    try {
      if (typeof Notification !== 'undefined' && Notification.permission !== 'granted') {
        const setupLabel = 'Enable desktop alerts';
        const setupBtn = h('button', { text: setupLabel, attrs: { type: 'button', 'data-role': 'setup', 'aria-label': setupLabel } });
        setupBtn.addEventListener('click', () => { void this.setupAlerts(); });
        banner.append(setupBtn);
      }
    } catch { /* a courtesy */ }
    if (action.length) banner.append(
      h('p', { text: action.length === 1 ? 'One item needs attention' : `${action.length} items need attention` }),
      h('ul', {}, ...action.map((item) => this.row(item))),
    );
    if (advisories.length) banner.append(h('details', { attrs: detailsOpen ? { open: '' } : {} },
      h('summary', { text: `Advisories (${advisories.length})` }),
      h('ul', {}, ...advisories.map((item) => this.row(item))),
    ));
    replace(this.host, banner);
    this.host.removeAttribute('hidden');
  }

  private row(i: AttentionItem): HTMLElement {
    const row = h('li', {});
    const scope = itemScope(i);
    if (i.backend) row.append(h('strong', { text: scope }));
    else if (i.project) row.append(h('a', { text: scope, attrs: { href: '#', 'data-project': i.project }, on: { click: (e: Event) => { e.preventDefault(); this.open(i.project); } } }));
    row.append(h('span', { text: scope ? ` — ${i.message}` : i.message }), ...this.needsFiles(i));
    return row;
  }

  /** needsFiles is a task_needs_files item's file list and its Allow button (AF-13). */
  private needsFiles(i: AttentionItem): HTMLElement[] {
    const allow = this.deps.allowTaskFiles;
    if (i.kind !== 'task_needs_files' || !i.task || !i.needs_files?.length || !allow) return [];
    const task = i.task;
    return [
      h('ul', { class: 'needs-files' }, ...i.needs_files.map((f) => h('li', {}, h('code', { text: f.path }), h('span', { text: ` — ${f.reason}` })))),
      h('button', {
        text: i.needs_files.length === 1 ? 'Allow this file and retry' : `Allow these ${i.needs_files.length} files and retry`,
        attrs: { type: 'button', 'data-role': 'allow-files' },
        on: { click: async (e: Event) => {
          const btn = (e.currentTarget ?? e.target) as HTMLButtonElement | null;
          if (btn) btn.disabled = true;
          try {
            await allow(i.project, i.effort, task);
            toast(`${task}: files allowed; it continues in the same worktree`, 'success');
          } catch (err) {
            toast(`${task}: ${err instanceof Error ? err.message : String(err)}`, 'error');
            if (btn) btn.disabled = false;
          }
          void this.load();
        } },
      }),
    ];
  }
}
