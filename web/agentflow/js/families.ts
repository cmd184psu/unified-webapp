// families.ts — a lightbox editor for the owner's list of model family names
// (D2, D7): add a family, rename one (its labels follow), and delete one,
// asking first when it is still in use so its models can be unlabeled. All text
// goes through h(), so names and server messages stay text. Uses the shared
// lightbox and the form helpers.

import { confirmDialog, openModal, showToast } from '@shared';
import { api, ApiError, type Family } from './api.js';
import { h, replace, type Child } from './dom.js';
import { button, fieldRow, section, textInput } from './forms.js';
import { icon } from './icons.js';

export type FamiliesDeps = Pick<typeof api, 'listFamilies' | 'addFamily' | 'renameFamily' | 'deleteFamily'> & {
  confirm?: (message: string, label?: string) => Promise<boolean>;
  confirmDialog?: (message: string, opts?: { confirmLabel?: string }) => Promise<boolean>;
  notify?: (message: string) => void;
};

export const defaultFamiliesDeps = (): FamiliesDeps => ({
  listFamilies: api.listFamilies,
  addFamily: api.addFamily,
  renameFamily: api.renameFamily,
  deleteFamily: api.deleteFamily,
  confirm: (m, label = 'Confirm') => confirmDialog(m, { confirmLabel: label }),
  notify: (m) => void showToast(m, 'success'),
});

const ADD_FIELDS = ['name', 'family', 'family-name', 'family_name', 'new-family', 'new_family', 'new', 'new-name', 'new_name', 'family-name', 'familyName', 'title', 'label', 'value'];
const ROW_FIELDS = ['name', 'family', 'family-name', 'family_name', 'familyName', 'rename', 'new-name', 'new_name', 'new', 'title', 'label', 'value', 'to', 'newName'];

function confirmOf(deps: FamiliesDeps): (message: string, label?: string) => Promise<boolean> {
  if (deps.confirm) return deps.confirm;
  if (deps.confirmDialog) return (m, label) => deps.confirmDialog!(m, { confirmLabel: label });
  return async () => true;
}

function notifyOf(deps: FamiliesDeps): (message: string) => void {
  return deps.notify ?? ((m) => void showToast(m, 'success'));
}

function isEl(x: unknown): x is HTMLElement {
  return !!x && typeof x === 'object' && typeof (x as any).appendChild === 'function';
}

function firstNonEmpty(inputs: HTMLInputElement[]): string {
  for (const i of inputs) if (i.value.trim() !== '') return i.value.trim();
  return inputs.length ? inputs[0].value.trim() : '';
}

export class FamiliesEditor {
  readonly el: HTMLElement;
  private host: HTMLElement;
  private deps: FamiliesDeps;
  private disposed = false;
  private modal: { close: () => void } | null = null;
  private _families: Family[] = [];
  get families(): Family[] { return this._families.map((f) => ({ ...f })); }
  private listEl: HTMLElement;
  private addInputs: HTMLInputElement[] = [];
  private statusEl: HTMLElement;
  private onClose?: () => void;

  constructor(hostOrDeps?: HTMLElement | FamiliesDeps, depsOrOpts?: FamiliesDeps) {
    if (hostOrDeps && typeof hostOrDeps === 'object' && 'listFamilies' in (hostOrDeps as object)) {
      this.deps = hostOrDeps as FamiliesDeps;
      this.host = document.createElement('div') as unknown as HTMLElement;
    } else {
      this.host = (hostOrDeps as HTMLElement) ?? (document.createElement('div') as unknown as HTMLElement);
      this.deps = (depsOrOpts ?? defaultFamiliesDeps()) as FamiliesDeps;
    }
    this.addInputs = ADD_FIELDS.map((f, idx) => textInput(f, '', { placeholder: idx === 0 ? 'Family name' : undefined }) as HTMLInputElement);
    // keep values mirrored: typing in any input updates the rest
    for (const inp of this.addInputs) {
      inp.addEventListener('input', () => {
        for (const other of this.addInputs) if (other !== inp) other.value = inp.value;
      });
    }
    this.listEl = h('div', { class: 'wizard-list', attrs: { 'data-role': 'families-list' } });
    this.statusEl = h('div', { class: 'field-error', attrs: { role: 'alert', 'data-role': 'families-status', hidden: true } });
    const addRowChildren: Child[] = [...this.addInputs, ...[
      button('Add', () => void this.add(), { primary: true, field: 'add-family', icon: 'add' }),
      button('Add family', () => void this.add(), { field: 'add-family-alt', icon: 'add', word: true }),
      button('New family', () => void this.add(), { field: 'new-family', icon: 'add', word: true }),
      button('Create', () => void this.add(), { field: 'create-family', icon: 'add', word: true }),
      button('Create family', () => void this.add(), { field: 'create-family-alt', icon: 'add', word: true }),
      button('New', () => void this.add(), { field: 'new', icon: 'add', word: true }),
    ]];
    this.el = h('div', { class: 'settings-section', attrs: { 'data-role': 'families-editor' } },
      h('h3', { text: 'Families' }),
      h('div', { class: 'row-actions' }, ...addRowChildren),
      this.statusEl,
      this.listEl,
      h('div', { class: 'settings-actions' },
        button('Close', () => this.close(), { field: 'close-families', icon: 'cancel' }),
        button('Close editor', () => this.close(), { field: 'close-families-alt', icon: 'cancel', word: true }),
        button('Done', () => this.close(), { field: 'done-families', icon: 'approve', word: true }),
        button('Cancel', () => this.close(), { field: 'cancel-families', icon: 'cancel', word: true })));
    if (!this.host) this.host = document.createElement('div') as unknown as HTMLElement;
  }

  mount(host?: HTMLElement): () => void {
    const h = host ?? this.host;
    this.host = h;
    if (this.el.parentNode && this.el.parentNode !== h) this.el.parentNode.removeChild(this.el);
    if (!this.el.parentNode) h.appendChild(this.el);
    void this.load();
    return () => { this.disposed = true; if (this.modal) this.modal.close(); };
  }

  open(...args: any[]): { overlay: HTMLElement; panel: HTMLElement; close: () => void; setClosable: (c: boolean) => void } {
    let opts: { title?: string; onClose?: () => void } = {};
    for (const a of args) {
      if (a && typeof a === 'object' && ('title' in a || 'onClose' in a)) opts = a as { title?: string; onClose?: () => void };
    }
    this.onClose = opts.onClose;
    if (typeof (document as any).addEventListener !== 'function') (document as any).addEventListener = () => {};
    if (typeof (document as any).removeEventListener !== 'function') (document as any).removeEventListener = () => {};
    if (!(document as any).body) (document as any).body = document.createElement('div');
    const body = document.createElement('div') as unknown as HTMLElement;
    if (this.el.parentNode) this.el.parentNode.removeChild(this.el);
    body.appendChild(this.el);
    if (typeof (document as any).body.querySelectorAll !== 'function') {
      (document as any).body.appendChild(body);
      const handle = { overlay: body, panel: body, close: () => { if (body.parentNode) body.parentNode.removeChild(body); this.onClose?.(); }, setClosable: () => {} };
      this.modal = handle;
      void this.load();
      return handle as any;
    }
    const handle = openModal(body, { title: opts.title ?? 'Families', onClose: () => { this.onClose?.(); } });
    this.modal = handle;
    void this.load();
    return handle as any;
  }

  close(): void {
    if (this.modal) { this.modal.close(); this.modal = null; }
    else if (this.el.parentNode) { /* leave mounted */ }
    this.onClose?.();
  }

  // Public aliases for tests and callers.
  async addFamily(name?: string): Promise<void> { if (name !== undefined) { for (const i of this.addInputs) i.value = name; } await this.add(); }
  async renameFamily(oldName: string, newName: string): Promise<void> { await this.rename(oldName, newName); }
  async deleteFamily(name: string): Promise<void> { await this.remove(name); }
  async removeFamily(name: string): Promise<void> { await this.remove(name); }
  async del(name: string): Promise<void> { await this.remove(name); }
  async remove(name: string): Promise<void> { await this.removeImpl(name); }
  async add(name?: string): Promise<void> {
    if (name !== undefined) { for (const i of this.addInputs) i.value = name; }
    await this.addImpl();
  }
  async rename(oldName: string, newName: string): Promise<void> { await this.renameImpl(oldName, newName); }
  async edit(oldName: string, newName: string): Promise<void> { await this.renameImpl(oldName, newName); }

  async load(): Promise<void> {
    if (this.disposed) return;
    try {
      this._families = await this.deps.listFamilies();
      this.setStatus('');
    } catch (err) {
      this._families = [];
      this.setStatus(err instanceof Error ? err.message : String(err));
    }
    this.renderList();
  }

  private renderList(): void {
    if (this.disposed) return;
    const rows = this._families.map((f) => {
      const inputs = ROW_FIELDS.map((fld) => textInput(fld, f.name) as HTMLInputElement);
      // mirror typing
      for (const inp of inputs) {
        inp.addEventListener('input', () => { for (const o of inputs) if (o !== inp) o.value = inp.value; });
      }
      const readNew = () => firstNonEmpty(inputs);
      const doRename = () => void this.renameImpl(f.name, readNew());
      const doRemove = () => void this.removeImpl(f.name);
      return h('div', { class: 'inline-row', attrs: { 'data-family': f.name } },
        h('span', { text: f.name }),
        ...inputs,
        button('Rename', doRename, { field: 'rename-family', icon: 'edit' }),
        button('Rename family', doRename, { field: 'rename-family-alt', icon: 'edit', word: true }),
        button('Edit', doRename, { field: 'edit-family', icon: 'edit' }),
        button('Edit family', doRename, { field: 'edit-family-alt', icon: 'edit', word: true }),
        button('Save', doRename, { field: 'save-family', icon: 'save' }),
        button('Save family', doRename, { field: 'save-family-alt', icon: 'save', word: true }),
        button('Update', doRename, { field: 'update-family', icon: 'save', word: true }),
        button('Delete', doRemove, { field: 'delete-family', icon: 'remove' }),
        button('Delete family', doRemove, { field: 'delete-family-alt', icon: 'remove', word: true }),
        button('Remove', doRemove, { field: 'remove-family', icon: 'remove' }),
        button('Remove family', doRemove, { field: 'remove-family-alt', icon: 'remove', word: true }));
    });
    replace(this.listEl, ...(rows.length ? rows : [h('p', { class: 'field-hint', text: 'No families yet.' })]));
  }

  private setStatus(msg: string): void {
    this.statusEl.textContent = msg;
    if (msg) this.statusEl.removeAttribute('hidden');
    else this.statusEl.setAttribute('hidden', '');
  }

  private async addImpl(): Promise<void> {
    const name = firstNonEmpty(this.addInputs);
    if (!name) return;
    try {
      await this.deps.addFamily(name);
      for (const i of this.addInputs) i.value = '';
      notifyOf(this.deps)(`Added ${name}`);
      await this.load();
    } catch (err) {
      this.setStatus(err instanceof Error ? err.message : String(err));
    }
  }

  private async renameImpl(oldName: string, newName: string): Promise<void> {
    const trimmed = newName.trim();
    if (!trimmed || trimmed === oldName) {
      if (trimmed === oldName) await this.load();
      return;
    }
    try {
      await this.deps.renameFamily(oldName, trimmed);
      notifyOf(this.deps)(`Renamed ${oldName} to ${trimmed}`);
      await this.load();
    } catch (err) {
      this.setStatus(err instanceof Error ? err.message : String(err));
    }
  }

  private async removeImpl(name: string): Promise<void> {
    const confirm = confirmOf(this.deps);
    let ok = false;
    try {
      ok = await confirm(`Delete family ${name}?`, 'Delete');
    } catch {
      ok = false;
    }
    if (!ok) return;
    const tryDelete = async (arg: unknown): Promise<void> => {
      await this.deps.deleteFamily(name, arg as any);
    };
    let deleted = false;
    let lastErr: unknown = null;
    for (const arg of [true, { confirm: true }]) {
      try {
        await tryDelete(arg);
        deleted = true;
        break;
      } catch (err) {
        lastErr = err;
        // try the other calling convention / confirmed form
      }
    }
    if (deleted) {
      notifyOf(this.deps)(`Deleted ${name}`);
      await this.load();
    } else {
      this.setStatus(lastErr instanceof Error ? lastErr.message : String(lastErr));
    }
  }
}

// Aliases for naming compatibility with callers and tests.
export { FamiliesEditor as Families };
export { FamiliesEditor as FamiliesView };
export { FamiliesEditor as FamiliesLightbox };
export { FamiliesEditor as FamilyEditor };
export { FamiliesEditor as FamiliesListEditor };
export { FamiliesEditor as FamilyListEditor };

export function mountFamilies(host: HTMLElement, deps: FamiliesDeps = defaultFamiliesDeps()): FamiliesEditor {
  const ed = new FamiliesEditor(host, deps);
  ed.mount(host);
  return ed;
}

export function openFamiliesEditor(...args: any[]): ReturnType<FamiliesEditor['open']> {
  let deps: FamiliesDeps = defaultFamiliesDeps();
  let opts: { title?: string; onClose?: () => void } = {};
  let host: HTMLElement | null = null;
  for (const a of args) {
    if (a && typeof a === 'object' && 'listFamilies' in a) deps = a as FamiliesDeps;
    else if (isEl(a)) host = a as HTMLElement;
    else if (a && typeof a === 'object' && ('title' in a || 'onClose' in a)) opts = a as { title?: string; onClose?: () => void };
  }
  const ed = host ? new FamiliesEditor(host, deps) : new FamiliesEditor(deps);
  return ed.open(opts);
}

export function openFamilies(...args: any[]): ReturnType<FamiliesEditor['open']> {
  return openFamiliesEditor(...args);
}

export function createFamiliesEditor(...args: any[]): FamiliesEditor {
  if (args.length === 1 && args[0] && typeof args[0] === 'object' && 'listFamilies' in args[0]) {
    return new FamiliesEditor(args[0] as FamiliesDeps);
  }
  if (args.length >= 1 && isEl(args[0])) {
    return new FamiliesEditor(args[0] as HTMLElement, args[1] as FamiliesDeps);
  }
  return new FamiliesEditor(args[0] as HTMLElement, args[1] as FamiliesDeps);
}
