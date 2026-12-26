// settingspage.ts — the "All settings" page (U10): every setting with its default and a way back to it.
// A setting is saved when its field is left; the page has no save button.

import { createToggle, showToast } from '@shared';
import { ApiError } from './api.js';
import { pageHead, symbolButton } from './bits.js';
import { CleanPanel } from './cleanpanel.js';
import { pickDirectory } from './dirpicker.js';
import { h, replace } from './dom.js';
import { LimitsPanel } from './limitspanel.js';
import { Page } from './page.js';
import { PeersPanel } from './peerspanel.js';
import { ServicePanel } from './servicepanel.js';
import { workApi, type Setting } from './workapi.js';

const searchField = 'find-setting';

export class SettingsPage extends Page {
  private settings: Setting[] = [];
  private readonly limits = new LimitsPanel();
  private readonly peers = new PeersPanel();
  private readonly service = new ServicePanel();
  private readonly clean = new CleanPanel();
  private readonly wrong = new Map<string, string>();
  protected readonly hears = ['click', 'input', 'change'];

  handleEvent(ev: Event): void {
    super.handleEvent(ev);
    const field = (ev.target as HTMLElement).getAttribute('data-keep') ?? '';
    if (ev.type === 'input' && field === searchField) this.filter();
    if (ev.type === 'change' && field && field !== searchField) void this.save(field, (ev.target as HTMLInputElement).value);
  }

  protected async load(): Promise<unknown> {
    this.settings = (await workApi.settings()).settings;
    void this.limits.load();
    return this.settings;
  }

  protected draw(host: HTMLElement): void {
    const search = h('input', { class: 'ui-modal-input settings-search', attrs: { type: 'search', placeholder: 'Find a setting', 'aria-label': 'Find a setting', 'data-keep': searchField, value: this.typedIn(searchField) } });
    const groups = h('div', {});
    for (const name of groupsOf(this.settings)) groups.appendChild(this.group(name));
    replace(host, pageHead('All settings'), search, this.limits.host, groups, this.clean.host, this.service.host, this.peers.host);
    void this.peers.load();
    void this.loadService();
    this.filter();
  }

  /** loadService fills the part about the service. It comes later than the settings, so the search is made again. */
  private async loadService(): Promise<void> {
    await Promise.all([this.service.load(), this.clean.load()]);
    this.filter();
  }

  protected async press(action: string, el: HTMLElement): Promise<void> {
    if (await this.service.press(action) || await this.clean.press(action)) return this.filter();
    const setting = this.named(el.getAttribute('data-setting') ?? '');
    if (!setting) return;
    if (action === 'default') return this.save(setting.key, setting.default);
    if (action === 'add-folder') return this.addFolder(setting);
    if (action === 'drop-folder') return this.save(setting.key, JSON.stringify(without(foldersOf(setting), el.getAttribute('data-folder') ?? '')));
  }

  private named(key: string): Setting | undefined {
    for (const s of this.settings) if (s.key === key) return s;
    return undefined;
  }

  private group(name: string): HTMLElement {
    const card = h('section', { class: 'ui-card settings-group' }, h('h2', { text: name }));
    for (const s of this.settings) if (s.group === name && s.kind !== 'slider') card.appendChild(this.row(s));
    return card;
  }

  private row(s: Setting): HTMLElement {
    const changed = s.value !== s.default;
    const text = h('div', { class: 'setting-text' }, h('label', { text: s.label, attrs: { for: `setting-${s.key}` } }), h('p', { class: 'ui-tile-note', text: s.help }));
    if (changed) text.appendChild(h('p', { class: 'setting-default', text: `Default: ${defaultText(s)}` }));
    const why = this.wrong.get(s.key);
    if (why) text.appendChild(h('p', { class: 'setting-wrong', text: why, attrs: { role: 'alert' } }));
    const back = changed ? symbolButton('retry', 'Back to the default', 'default', { data: { setting: s.key } }) : h('span', { class: 'setting-no-way-back' });
    const wide = s.kind === 'long' || s.kind === 'folders' ? ' setting-wide' : '';
    return h('div', { class: `setting${wide}`, attrs: { 'data-setting-row': s.key } }, text, h('div', { class: 'setting-value' }, this.control(s), back));
  }

  private control(s: Setting): HTMLElement {
    const attrs = { id: `setting-${s.key}`, 'data-keep': s.key };
    const value = this.typedOr(s.key, s.value);
    switch (s.kind) {
      case 'switch': return createToggle({ id: attrs.id, checked: s.value === 'on', onChange: this.flip.bind(this, s.key) });
      case 'choice': return choiceField(s, attrs);
      case 'long': return h('textarea', { class: 'ui-modal-input', attrs: { ...attrs, rows: 18, spellcheck: 'false' }, text: value });
      case 'folders': return folderList(s);
      case 'number': return h('input', { class: 'ui-modal-input', attrs: { ...attrs, value, inputmode: 'numeric' } });
      default: return h('input', { class: 'ui-modal-input', attrs: { ...attrs, value } });
    }
  }

  private flip(key: string, on: boolean): Promise<void> {
    return this.save(key, on ? 'on' : 'off');
  }

  private async addFolder(s: Setting): Promise<void> {
    const folders = foldersOf(s);
    const chosen = await pickDirectory(folders[folders.length - 1] ?? '');
    if (chosen && !folders.includes(chosen)) await this.save(s.key, JSON.stringify([...folders, chosen]));
  }

  /** save stores one setting. When it is refused, the reason is shown beside it and what was typed stays. */
  private async save(key: string, value: string): Promise<void> {
    this.wrong.delete(key);
    try {
      await workApi.saveSetting(key, value);
    } catch (err) {
      if (!(err instanceof ApiError)) throw err;
      this.wrong.set(key, err.message);
      this.redraw();
      return;
    }
    this.forget(key);
    showToast('Saved.', 'success');
    await this.refresh();
    this.redraw();
  }

  /** filter leaves the settings whose name or explanation holds the words that were typed. */
  private filter(): void {
    const words = this.typedIn(searchField).trim().toLowerCase();
    for (const group of this.host?.querySelectorAll<HTMLElement>('.settings-group') ?? []) {
      let left = 0;
      for (const row of group.querySelectorAll<HTMLElement>('.setting')) {
        row.hidden = !(row.textContent ?? '').toLowerCase().includes(words);
        if (!row.hidden) left++;
      }
      group.hidden = left === 0;
    }
  }
}

function groupsOf(settings: Setting[]): string[] {
  const names = new Set<string>();
  for (const s of settings) names.add(s.group);
  return [...names];
}

function defaultText(s: Setting): string {
  if (s.kind === 'long') return 'the built-in text';
  if (s.kind === 'folders') return foldersOf({ ...s, value: s.default }).join(', ');
  return s.default || 'empty';
}

function choiceField(s: Setting, attrs: Record<string, string>): HTMLElement {
  const field = h('select', { class: 'ui-modal-input', attrs });
  for (const choice of s.choices ?? []) field.appendChild(h('option', { text: choice, attrs: { value: choice, selected: choice === s.value } }));
  return field;
}

function foldersOf(s: Setting): string[] {
  return JSON.parse(s.value) as string[];
}

function folderList(s: Setting): HTMLElement {
  const list = h('ul', { class: 'ui-queue-list' });
  for (const folder of foldersOf(s)) {
    list.appendChild(h('li', { class: 'ui-queue-row' }, h('code', { class: 'ui-queue-name', text: folder }), symbolButton('trash', 'Take this folder off', 'drop-folder', { data: { setting: s.key, folder } })));
  }
  return h('div', {}, list, symbolButton('add', 'Add a folder', 'add-folder', { data: { setting: s.key } }));
}

function without(list: string[], gone: string): string[] {
  const kept: string[] = [];
  for (const item of list) if (item !== gone) kept.push(item);
  return kept;
}
