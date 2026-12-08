// effort-cleanup.ts: the cleanup figures of an effort on its page: bytes freed,
// a leftovers line (path + reason for anything AF could not remove), and disk
// use per effort and in total (FR7, AC6). Reads EffortView.clean_summary,
// disk_use and total_disk_use. Text goes through h().

import { h } from './dom.js';
import type { EffortView } from './api.js';

/** effortCleanup renders the figures; an effort that was not cleaned shows zeros and no leftovers. */
export function effortCleanup(ef: Partial<EffortView>): HTMLElement {
  const summary = ef.clean_summary;
  const leftovers = summary?.leftovers ?? [];
  const leftoverText = leftovers.length === 0
    ? 'leftovers: (none)'
    : `leftovers: ${leftovers.map((l) => `${l.path} — ${l.reason}`).join('; ')}`;
  return h('div', { class: 'effort-cleanup', attrs: { 'data-role': 'cleanup', 'data-component': 'effort-cleanup' } },
    h('div', { attrs: { 'data-role': 'bytes-freed' }, text: `Bytes freed: ${summary?.bytes_freed ?? 0}` }),
    h('div', { attrs: { 'data-role': 'leftovers' }, text: leftoverText }),
    h('div', { attrs: { 'data-role': 'disk-use' }, text: `Disk use: ${ef.disk_use ?? 0}` }),
    h('div', { attrs: { 'data-role': 'total-disk-use' }, text: `Total disk use: ${ef.total_disk_use ?? 0}` }));
}

/** effortCleanupText is the figures as plain text. */
export function effortCleanupText(ef: Partial<EffortView>): string {
  return effortCleanup(ef).textContent;
}
