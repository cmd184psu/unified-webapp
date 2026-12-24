// openinglines.ts — the lines AF starts a job with (H17): add, remove, rewrite, and drag into order.

import { openModal, showToast, type ModalHandle } from '@shared';
import { api } from './api.js';
import { symbolButton } from './bits.js';
import { h, replace } from './dom.js';
import { icon } from './icons.js';
import { actionElement } from './page.js';

const fewest = 3;

export class OpeningLines {
  private readonly list = h('ul', { class: 'ui-queue-list line-list' });
  private lines: string[] = [];
  private dragged = -1;
  private modal: ModalHandle | null = null;

  async open(): Promise<void> {
    this.lines = (await api.settings()).opening_lines as string[];
    const body = h('div', {},
      h('p', { class: 'ui-tile-note', text: 'AF starts each job with one of these, picked at random and never the last one again. The path of the task file follows it, or stands where the line says {queue}.' }),
      this.list,
      h('div', { class: 'ui-modal-actions' }, symbolButton('add', 'Add a line', 'add'), symbolButton('remove', 'Cancel', 'close'), symbolButton('save', 'Save', 'save', { word: 'Save', primary: true })));
    for (const type of ['click', 'input', 'dragstart', 'dragover', 'drop']) body.addEventListener(type, this);
    this.draw();
    this.modal = openModal(body, { title: 'Opening lines', panelClass: 'af-dialog' });
  }

  handleEvent(ev: Event): void {
    const target = ev.target as HTMLElement;
    const row = Number(target.closest('[data-row]')?.getAttribute('data-row') ?? -1);
    if (ev.type === 'input') this.lines[row] = (target as HTMLInputElement).value;
    else if (ev.type === 'click') void this.press(actionElement(target)?.getAttribute('data-do') ?? '', row);
    else this.drag(ev as DragEvent, row);
  }

  private async press(action: string, row: number): Promise<void> {
    if (action === 'close') this.modal?.close();
    else if (action === 'save') await this.save();
    else if (action === 'add') this.change([...this.lines, '']);
    else if (action === 'drop') this.change(withoutLine(this.lines, row));
  }

  private drag(ev: DragEvent, row: number): void {
    if (ev.type === 'dragstart') {
      this.dragged = row;
      ev.dataTransfer?.setData('text/plain', String(row));
      return;
    }
    if (this.dragged < 0 || row < 0) return;
    ev.preventDefault();
    if (ev.type !== 'drop') return;
    this.change(movedLine(this.lines, this.dragged, row));
    this.dragged = -1;
  }

  private change(lines: string[]): void {
    this.lines = lines;
    this.draw();
  }

  private draw(): void {
    replace(this.list);
    for (const [row, line] of this.lines.entries()) this.list.appendChild(lineRow(row, line));
  }

  private async save(): Promise<void> {
    const kept = new Set<string>();
    for (const line of this.lines) if (line.trim()) kept.add(line.trim());
    if (kept.size < fewest) {
      showToast('Keep at least three different lines, so AF never has to repeat one.');
      return;
    }
    await api.putSettings({ opening_lines: [...kept] });
    this.modal?.close();
    showToast('Saved.');
  }
}

/** lineRow is dragged by its grip, so that text in the box can still be selected. */
function lineRow(row: number, line: string): HTMLElement {
  return h('li', { class: 'ui-queue-row', attrs: { 'data-row': row } },
    h('span', { class: 'drag-grip', attrs: { draggable: 'true', title: 'Drag to reorder' } }, icon('grip')),
    h('input', { class: 'ui-modal-input', attrs: { value: line, 'aria-label': 'Opening line' } }),
    symbolButton('trash', 'Remove this line', 'drop'));
}

function withoutLine(lines: string[], row: number): string[] {
  return [...lines.slice(0, row), ...lines.slice(row + 1)];
}

/** movedLine is the list with the line at from put at to. */
export function movedLine(lines: string[], from: number, to: number): string[] {
  const rest = withoutLine(lines, from);
  return [...rest.slice(0, to), lines[from], ...rest.slice(to)];
}
