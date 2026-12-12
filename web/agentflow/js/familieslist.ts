// familieslist.ts — the lightbox editor for the owner's list of model family
// names (FRD-af-model-families). It shows the names; one field adds a name, and
// each name has a field to rename it and a button to delete it. Deleting a
// family still in use asks first and the server then returns its models to
// self. Built on the shared modal and form helpers, following the browse-roots
// list pattern in settings.ts and the modal pattern in dirpicker.ts.

import { confirmDialog, openModal, type ModalHandle } from '@shared';
import { api, ApiError, type Family } from './api.js';
import { h, replace } from './dom.js';
import { button, textInput } from './forms.js';

export interface FamiliesDeps {
  listFamilies(): Promise<Family[]>;
  addFamily(name: string): Promise<Family>;
  renameFamily(oldName: string, newName: string): Promise<Family>;
  deleteFamily(name: string, confirm?: boolean): Promise<void>;
  confirm(message: string, confirmLabel?: string): Promise<boolean>;
}

export const defaultFamiliesDeps = (): FamiliesDeps => ({
  listFamilies: () => api.listFamilies({ quiet: true }),
  addFamily: (name) => api.addFamily(name, { quiet: true }),
  renameFamily: (oldName, newName) => api.renameFamily(oldName, newName, { quiet: true }),
  deleteFamily: (name, confirm = false) => api.deleteFamily(name, confirm, { quiet: true }),
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
});

export class FamiliesList {
  readonly el: HTMLElement;
  private items: Family[] = [];
  private list = h('div', { class: 'wizard-list', attrs: { 'data-role': 'families' } });
  private err = h('div', { class: 'field-error', attrs: { role: 'alert', hidden: true } });

  constructor(private deps: FamiliesDeps) {
    const name = textInput('name', '', { placeholder: 'new family name' });
    this.el = h('div', { class: 'families-list', attrs: { 'data-role': 'families-list' } },
      this.err,
      h('div', { class: 'inline-row' }, name,
        button('Add', () => void this.add(name), { field: 'add-family', icon: 'add' })),
      this.list);
  }

  async load(): Promise<void> {
    try {
      this.items = await this.deps.listFamilies();
    } catch (err) {
      this.showError(err);
      return;
    }
    this.render();
  }

  private render(): void {
    replace(this.list, ...this.items.map((f) => this.row(f)));
  }

  private row(f: Family): HTMLElement {
    const rename = textInput('rename', f.name);
    return h('div', { class: 'inline-row', attrs: { 'data-family': f.name } },
      h('code', { text: f.name }),
      rename,
      button('Rename', () => void this.rename(f.name, rename), { field: 'rename-family', icon: 'edit' }),
      button('Delete', () => void this.remove(f.name), { field: 'delete-family', icon: 'remove' }));
  }

  private async add(input: HTMLInputElement): Promise<void> {
    const name = input.value.trim();
    if (!name) return;
    this.clearError();
    try {
      await this.deps.addFamily(name);
    } catch (err) {
      this.showError(err);
      return;
    }
    input.value = '';
    await this.load();
  }

  private async rename(oldName: string, input: HTMLInputElement): Promise<void> {
    const newName = input.value.trim();
    if (!newName || newName === oldName) return;
    this.clearError();
    try {
      await this.deps.renameFamily(oldName, newName);
    } catch (err) {
      this.showError(err);
      return;
    }
    await this.load();
  }

  private async remove(name: string): Promise<void> {
    this.clearError();
    try {
      await this.deps.deleteFamily(name, false);
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 409)) {
        this.showError(err);
        return;
      }
      const ask = `Delete family "${name}"? It is in use; its models return to self.`;
      if (!(await this.deps.confirm(ask, 'Delete'))) return;
      try {
        await this.deps.deleteFamily(name, true);
      } catch (failed) {
        this.showError(failed);
        return;
      }
    }
    await this.load();
  }

  private showError(err: unknown): void {
    this.err.textContent = err instanceof Error ? err.message : String(err);
    this.err.removeAttribute('hidden');
  }

  private clearError(): void {
    this.err.textContent = '';
    this.err.setAttribute('hidden', '');
  }
}

/** openFamiliesList opens the editor in the shared modal and returns its handle. */
export function openFamiliesList(deps: FamiliesDeps = defaultFamiliesDeps()): ModalHandle {
  const view = new FamiliesList(deps);
  const modal = openModal(view.el, { title: 'Families' });
  void view.load();
  return modal;
}
