// cleanpanel.ts — the "Clean" part of the "All settings" page: what takes space on this computer and may go.

import { showToast } from '@shared';
import { api, type GoCacheView } from './api.js';
import { counted, symbolButton } from './bits.js';
import { h, replace } from './dom.js';
import { settingRow } from './servicepanel.js';

export type CleanCalls = Pick<typeof api, 'goCache' | 'clearGoCache' | 'pruneStageHomes'>;

export class CleanPanel {
  readonly host = h('section', { class: 'ui-card settings-group', attrs: { 'data-role': 'clean' } });
  private cache: GoCacheView | null = null;

  constructor(private readonly calls: CleanCalls = api) {}

  async load(): Promise<void> {
    try {
      this.cache = await this.calls.goCache({ quiet: true });
    } catch {
      this.cache = null; // no Go here, or no answer: the row says so
    }
    this.draw();
  }

  /** press does what a button of this panel says, and tells whether it was one of them. */
  async press(action: string): Promise<boolean> {
    switch (action) {
      case 'clean-go-cache':
        this.cache = await this.calls.clearGoCache();
        showToast('The Go build cache is cleared.', 'success');
        this.draw();
        return true;
      case 'clean-folders':
        showToast(`${counted((await this.calls.pruneStageHomes()).pruned, 'work folder')} cleared away.`, 'success');
        return true;
      default: return false;
    }
  }

  private draw(): void {
    replace(this.host, h('h2', { text: 'Clean' }),
      settingRow('Go build cache', cacheText(this.cache), symbolButton('trash', 'Clear the Go build cache', 'clean-go-cache', { word: 'Clear', disabled: !this.cache })),
      settingRow('Old work folders', 'Clears them away now instead of when their days are over.', symbolButton('trash', 'Clear old work folders', 'clean-folders', { word: 'Clear away' })));
  }
}

function cacheText(cache: GoCacheView | null): string {
  if (!cache) return 'Its size could not be read.';
  return `It takes ${(cache.bytes / 2 ** 30).toFixed(1)} GB on this computer. The first builds after clearing are slower.`;
}
