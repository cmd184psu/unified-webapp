// limitspanel.ts — the part of the "All settings" page that says how much of this computer AF may use: a slider for
// the processors, the memory and the disks, each with what all programs together use at the moment (N26).
// The page saves a slider like every other setting; this part shows them and keeps the readings fresh.

import { symbolButton } from './bits.js';
import { h, replace } from './dom.js';
import { workApi, type ComputerLimit, type ComputerUse, type ComputerView } from './workapi.js';

/** Slider is one limit on the page, with the parts of it that change. */
interface Slider {
  row: HTMLElement;
  input: HTMLInputElement;
  value: HTMLElement;
  now: HTMLElement;
  back: HTMLElement;
}

export class LimitsPanel {
  readonly host = h('section', { class: 'ui-card settings-group' });
  private readonly busy = h('p', { class: 'ui-tile-note' });
  private readonly sliders = new Map<string, Slider>();

  constructor() {
    this.host.addEventListener('input', this);
  }

  async load(): Promise<void> {
    let view: ComputerView;
    try {
      view = await workApi.computer();
    } catch {
      return; // the service does not answer: what is shown stays
    }
    if (this.sliders.size === 0) this.draw(view.limits);
    this.busy.textContent = view.busy ? `AF starts nothing new right now. ${view.busy}` : 'A lower limit leaves more for your own programs. A change counts from the next task on.';
    for (const limit of view.limits) this.show(limit, view.in_use);
  }

  /** handleEvent shows the value of a slider while it is moved. */
  handleEvent(ev: Event): void {
    for (const slider of this.sliders.values()) if (ev.target === slider.input) slider.value.textContent = `${slider.input.value} ${slider.input.getAttribute('data-unit') ?? ''}`;
  }

  private draw(limits: ComputerLimit[]): void {
    for (const limit of limits) this.sliders.set(limit.key, sliderFor(limit));
    replace(this.host, h('h2', { text: 'How much of this computer AF may use' }), this.busy);
    for (const slider of this.sliders.values()) this.host.appendChild(slider.row);
  }

  private show(limit: ComputerLimit, use: ComputerUse): void {
    const slider = this.sliders.get(limit.key);
    if (!slider) return;
    slider.now.textContent = nowText(limit.key, use);
    slider.back.hidden = limit.value === limit.default;
    if (document.activeElement === slider.input) return; // the owner has it in hand
    slider.input.value = String(limit.value);
    slider.value.textContent = `${limit.value} ${limit.unit}`;
  }
}

function sliderFor(limit: ComputerLimit): Slider {
  const id = `setting-${limit.key}`;
  const input = h('input', { class: 'limit-slider', attrs: { id, type: 'range', min: limit.min, max: limit.max, step: 1, value: limit.value, 'data-keep': limit.key, 'data-unit': limit.unit } }) as HTMLInputElement;
  const value = h('output', { class: 'limit-value', attrs: { for: id } });
  const now = h('p', { class: 'limit-now' });
  const back = h('span', { class: 'limit-back' }, symbolButton('retry', 'Back to the default', 'default', { data: { setting: limit.key } }));
  const text = h('div', { class: 'setting-text' }, h('label', { text: limit.label, attrs: { for: id } }), h('p', { class: 'ui-tile-note', text: limit.help }), now);
  return { row: h('div', { class: 'setting' }, text, h('div', { class: 'setting-value' }, input, value, back)), input, value, now, back };
}

/** nowText says how much is in use at the moment. */
export function nowText(key: string, use: ComputerUse): string {
  if (key === 'min_free_mem_gb') return use.memory_total ? `Free now: ${gigabytes(use.memory_free)} of ${gigabytes(use.memory_total)} GB` : unmeasured;
  if (key === 'processors_most') return use.processors < 0 ? unmeasured : `In use now: ${Math.round(use.processors)} %`;
  return use.disk < 0 ? unmeasured : `Busy now: ${Math.round(use.disk)} %`;
}

const unmeasured = 'Not measured yet';

function gigabytes(bytes: number): string {
  return (bytes / 2 ** 30).toFixed(1).replace('.0', '');
}
