// candidates.ts — the ordered model-candidate list of one role, shared by the
// global editor (Backends tab) and a project's override (project form). A paid
// candidate (paid backend or paid model) shows the paid badge and can only be
// saved after its opt-in box is ticked (MB5): paid models are used only when
// explicitly listed, and listing one here is that act.

import type { AppendCandidatesInput, AppendCandidatesResult, Backend, CandidateInput } from './api.js';
import { autosave } from './autosave.js';
import { h, replace } from './dom.js';
import { FormErrors, badge, button, checkbox, selectInput } from './forms.js';

export const ROLES = ['worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger', 'coordinator', 'critique'];

/** CandRow is one candidate being edited; optIn is the explicit consent a paid one needs. */
export interface CandRow {
  backend: string;
  model: string;
  optIn: boolean;
}

/** isPaid is true when the backend or the model is paid. */
export function isPaid(backends: Backend[], backend: string, model: string): boolean {
  const b = backends.find((x) => x.name === backend);
  return !!b && (b.paid || b.models.some((m) => m.model === model && m.paid));
}

/** unconsented lists the paid candidates whose opt-in box is not ticked. */
export function unconsented(backends: Backend[], rows: CandRow[]): CandRow[] {
  return rows.filter((r) => isPaid(backends, r.backend, r.model) && !r.optIn);
}

/** moveItem returns list with the item at from moved to index to (clamped); the input is not changed. */
export function moveItem<T>(list: T[], from: number, to: number): T[] {
  const out = list.slice();
  if (from < 0 || from >= out.length) return out;
  const [it] = out.splice(from, 1);
  out.splice(Math.max(0, Math.min(out.length, to)), 0, it);
  return out;
}

/** dropIndex is where a dragged row lands: the number of other rows whose midpoint is above y. */
export function dropIndex(mids: number[], from: number, y: number): number {
  return mids.filter((m, i) => i !== from && m < y).length;
}

export interface RoleEditorOpts {
  role: string;
  /** Update saved rows and eligible choices in place when the surrounding view receives new data. */
  onRefresh?(refresh: (backends: Backend[], catalogChanged: boolean) => void): void;
  backends: Backend[];
  /** The rows to show: the unsaved draft if there is one, else what the server has. */
  rows(): CandRow[];
  hasDraft(): boolean;
  /** Keeps (or with null drops) the unsaved rows across redraws of the surrounding view. */
  setDraft(rows: CandRow[] | null): void;
  /** Persists the list; a throw is shown beside the editor. */
  save(body: CandidateInput[]): Promise<void>;
  emptyNote: string;
  /** Extra buttons next to Discard and Save. */
  extra?: HTMLElement[];
}

/**
 * attachDrag lets a handle drag its row among its siblings (mouse and touch, as
 * the grocery group list does): on release the row is moved to where the pointer
 * is. getMove returns the move function of the current draw.
 */
function attachDrag(handle: HTMLElement, row: HTMLElement, getMove: () => (to: number) => void): void {
  const release = (y: number): void => {
    if (!Number.isFinite(y)) return;
    row.classList.remove('dragging');
    const rows = Array.from(row.parentElement?.children ?? []);
    const mids = rows.map((r) => { const b = r.getBoundingClientRect(); return b.top + b.height / 2; });
    getMove()(dropIndex(mids, rows.indexOf(row), y));
  };
  handle.addEventListener('mousedown', (e) => {
    e.preventDefault();
    row.classList.add('dragging');
    const onUp = (ev: MouseEvent): void => {
      document.removeEventListener('mouseup', onUp);
      release(ev.clientY);
    };
    document.addEventListener('mouseup', onUp);
  });
  handle.addEventListener('touchstart', () => {
    row.classList.add('dragging');
    let y = NaN;
    const onMove = (ev: TouchEvent): void => { y = ev.touches[0].clientY; ev.preventDefault(); };
    const onEnd = (): void => {
      handle.removeEventListener('touchmove', onMove);
      handle.removeEventListener('touchend', onEnd);
      release(y);
    };
    handle.addEventListener('touchmove', onMove, { passive: false });
    handle.addEventListener('touchend', onEnd);
  }, { passive: true });
}

/** buildRoleEditor returns a card that edits one role's candidate list. */
export function buildRoleEditor(o: RoleEditorOpts): HTMLElement {
  const { role } = o;
  const host = h('div', { class: 'profile-card', attrs: { 'data-role-editor': role } });
  const errors = new FormErrors();
  let focusIdx = -1;
  const edit = (fn: (r: CandRow[]) => CandRow[]): void => {
    o.setDraft(fn(o.rows().map((r) => ({ ...r }))));
    draw();
    auto.touch();
  };
  let active = o.backends.filter((b) => !b.retired);
  const pickBackend = selectInput('backend', active.map((b) => [b.name, b.name] as [string, string]), active[0]?.name ?? '');
  const pickModel = selectInput('model', [], '');
  const fillModels = (keep = ''): void => {
    const b = active.find((x) => x.name === pickBackend.value);
    replace(pickModel, ...(b?.models ?? []).map((m) => h('option', { text: m.model + (m.paid ? ' (paid)' : ''), attrs: { value: m.model } })));
    pickModel.value = b?.models.some((m) => m.model === keep) ? keep : b?.models[0]?.model ?? '';
  };
  pickBackend.addEventListener('change', () => fillModels());
  fillModels();

  const save = async (): Promise<boolean> => {
    errors.clear();
    if (o.rows().length === 0) {
      errors.show(new Error('A role needs at least one candidate: pick a backend and model and press Add candidate'));
      return false;
    }
    const missing = unconsented(o.backends, o.rows());
    if (missing.length > 0) {
      draw();
      errors.show(new Error(`Tick the paid opt-in for: ${missing.map((m) => `${m.backend}/${m.model}`).join(', ')}`));
      return false;
    }
    const submitted = o.rows();
    try {
      await o.save(submitted.map((r) => ({ backend: r.backend, model: r.model })));
    } catch (err) {
      errors.show(err);
      return false;
    }
    // Edits made while the request was in flight have their own pending save.
    if (JSON.stringify(o.rows()) === JSON.stringify(submitted)) o.setDraft(null);
    draw();
    return true;
  };
  // The order saves itself after a pause; Discard drops a pending change.
  const auto = autosave({ snapshot: () => JSON.stringify(o.rows()), save, startDirty: o.hasDraft() });
  if (o.hasDraft()) auto.touch();

  const handles: HTMLElement[] = [];

  const headerAndRows = h('div');
  const actions = h('div', { class: 'settings-actions' });
  const draw = (): void => {
    const list = o.rows();
    handles.length = 0;
    replace(headerAndRows,
      h('div', { class: 'profile-header' }, h('strong', { text: role }), o.hasDraft() ? badge('unsaved', 'warn') : null),
      h('div', { class: 'wizard-list' }, ...(list.length === 0
        ? [h('p', { class: 'field-hint', text: o.emptyNote })]
        : list.map((r, i) => {
          const paid = isPaid(o.backends, r.backend, r.model);
          const optIn = checkbox('opt_in', r.optIn);
          optIn.addEventListener('change', () => edit((all) => { all[i].optIn = optIn.checked; return all; }));
          const row = h('div', { class: 'inline-row', attrs: { 'data-candidate': `${role}:${i}` } });
          const handle = h('span', {
            class: 'drag-handle',
            text: '\u283F',
            attrs: { role: 'button', tabindex: 0, 'data-action': 'reorder', 'aria-label': `Reorder ${r.backend} / ${r.model}: drag, or press the up and down arrow keys`, title: 'Drag to reorder (or use the up and down arrow keys)' },
          });
          handles.push(handle);
          const moveTo = (to: number): void => {
            if (to < 0 || to >= list.length || to === i) return;
            focusIdx = to;
            edit((all) => moveItem(all, i, to));
          };
          handle.addEventListener('keydown', (ev) => {
            const key = (ev as KeyboardEvent).key;
            if (key !== 'ArrowUp' && key !== 'ArrowDown') return;
            ev.preventDefault();
            moveTo(i + (key === 'ArrowUp' ? -1 : 1));
          });
          attachDrag(handle, row, () => moveTo);
          replace(row,
            handle,
            h('span', { text: `${i + 1}. ${r.backend} / ${r.model}` }),
            paid ? badge('paid') : null,
            paid ? h('span', { class: 'inline-check' }, optIn, 'I opt in to paid use') : null,
            button('Remove', () => edit((all) => all.filter((_, j) => j !== i)), { field: 'remove', icon: 'remove' }));
          return row;
        }))));
    replace(actions,
        ...(o.extra ?? []),
        auto.status,
        o.hasDraft() ? button('Discard', () => { auto.stop(); o.setDraft(null); draw(); }, { field: 'discard', icon: 'cancel' }) : null);
    // A keyboard move redraws the list; keep the focus on the handle that moved.
    if (focusIdx >= 0) handles[focusIdx]?.focus();
    focusIdx = -1;
  };
  replace(host, headerAndRows,
    h('div', { class: 'inline-row' }, pickBackend, pickModel,
      button('Add candidate', () => {
        if (pickBackend.value && pickModel.value) {
          edit((all) => [...all, { backend: pickBackend.value, model: pickModel.value, optIn: !isPaid(o.backends, pickBackend.value, pickModel.value) }]);
        }
      }, { field: 'add-candidate', icon: 'add' })),
    errors.general, actions);
  o.onRefresh?.((backends, catalogChanged) => {
    if (catalogChanged) {
      o.backends = backends;
      active = backends.filter((b) => !b.retired);
      const previousBackend = pickBackend.value;
      const previousModel = pickModel.value;
      replace(pickBackend, ...active.map((b) => h('option', { text: b.name, attrs: { value: b.name } })));
      pickBackend.value = active.some((b) => b.name === previousBackend) ? previousBackend : active[0]?.name ?? '';
      fillModels(pickBackend.value === previousBackend ? previousModel : '');
    }
    if (!o.hasDraft()) draw();
  });
  draw();
  return host;
}

interface BulkEditorOpts {
  backends: Backend[];
  project?: string;
  editors: HTMLElement;
  onCatalogUpdate?(update: (backends: Backend[]) => void): void;
  hasDraft(role: string): boolean;
  append(body: AppendCandidatesInput): Promise<AppendCandidatesResult>;
  refresh(roles: string[]): Promise<void>;
}

/** Append a fallback to many role lists in one server transaction. */
export function buildBulkEditor(o: BulkEditorOpts): HTMLElement {
  const choices = (backends: Backend[]) => backends.filter((b) => !b.retired).flatMap((b) =>
    b.models.filter((m) => m.tools !== 'no' && !m.too_big).map((m) => ({
      backend: b.name, model: m.model, paid: b.paid || m.paid,
    })));
  let models = choices(o.backends);
  const modelOptions = (): Array<[string, string]> => [
    ['', 'Choose provider / model'],
    ...models.map((m, i): [string, string] => [String(i), `${m.backend} / ${m.model}${m.paid ? ' (paid)' : ''}`]),
  ];
  const picker = selectInput('bulk-model', modelOptions(), '');
  picker.setAttribute('aria-label', 'Provider and model for multiple roles');
  const consent = checkbox('bulk-paid', false);
  consent.appendChild(h('span', { text: 'Allow paid use for these roles' }));
  const paidLabel = h('span', { attrs: { hidden: true } }, consent);
  const roleBoxes = ROLES.map((role) => ({ role, box: checkbox(`bulk-${role}`, true) }));
  const options = h('details', {},
    h('summary', { text: 'Choose roles' }),
    h('div', { class: 'inline-row' }, ...roleBoxes.map(({ role, box }) => {
      box.appendChild(h('span', { text: role }));
      return box;
    })));
  const status = h('span', { attrs: { role: 'status', 'aria-live': 'polite' } });
  const errors = new FormErrors();
  let busy = false;
  function update(): void {
    const selected = models[Number(picker.value)];
    const valid = picker.value !== '' && selected && (!selected.paid || consent.checked);
    const count = roleBoxes.filter(({ box }) => box.checked).length;
    add.textContent = count === ROLES.length ? 'Add to all roles' : 'Add to selected roles';
    if (valid && count && !busy) add.removeAttribute('disabled');
    else add.setAttribute('disabled', '');
  }
  const add = button('Add to all roles', () => void submit(), { field: 'bulk-add', primary: true });
  picker.addEventListener('change', () => {
    consent.checked = false;
    if (picker.value !== '' && models[Number(picker.value)]?.paid) paidLabel.removeAttribute('hidden');
    else paidLabel.setAttribute('hidden', '');
    errors.clear();
    status.textContent = '';
    update();
  });
  consent.addEventListener('change', update);
  for (const { box } of roleBoxes) box.addEventListener('change', update);
  update();

  async function submit(): Promise<void> {
    const model = models[Number(picker.value)];
    const roles = roleBoxes.filter(({ box }) => box.checked).map(({ role }) => role);
    if (busy || picker.value === '' || !model || !roles.length || (model.paid && !consent.checked)) return;
    status.textContent = '';
    errors.clear();
    if (roles.some((role) => o.hasDraft(role))) {
      errors.show(new Error('Finish saving or discard the selected roles’ pending edits first.'));
      return;
    }
    busy = true;
    update();
    o.editors.setAttribute('inert', '');
    controls.setAttribute('disabled', '');
    try {
      const result = await o.append({ backend: model.backend, model: model.model, roles, paid_opt_in: model.paid && consent.checked });
      const parts = [];
      if (result.added.length) parts.push('Added to ' + result.added.join(', ') + '.');
      if (result.present.length) parts.push('Already listed for ' + result.present.join(', ') + '.');
      if (result.skipped.length) parts.push('Ineligible for ' + result.skipped.join(', ') + '.');
      status.textContent = parts.join(' ');
      await o.refresh(roles);
    } catch (err) {
      errors.show(err);
    } finally {
      controls.removeAttribute('disabled');
      o.editors.removeAttribute('inert');
      busy = false;
      update();
    }
  }
  const controls = h('fieldset', { class: 'profile-card', attrs: { 'data-role': 'bulk-candidates' } },
    h('legend', { text: 'Add a fallback model to role lists' }),
    o.project ? h('p', { class: 'field-hint', text: `New overrides for ${o.project} start with the inherited order.` }) : null,
    h('div', { class: 'inline-row' }, picker, paidLabel, add), options, errors.general, status);
  o.onCatalogUpdate?.((backends) => {
    const next = choices(backends);
    if (JSON.stringify(next) === JSON.stringify(models)) return;
    const selected = picker.value === '' ? undefined : models[Number(picker.value)];
    models = next;
    const index = models.findIndex(m => m.backend === selected?.backend && m.model === selected.model);
    replace(picker, ...modelOptions().map(([value, text]) => h('option', { text, attrs: { value } })));
    picker.value = index < 0 ? '' : String(index);
    if (index < 0 || selected?.paid !== models[index].paid) consent.checked = false;
    if (index >= 0 && models[index].paid) paidLabel.removeAttribute('hidden');
    else paidLabel.setAttribute('hidden', '');
    update();
  });
  return controls;
}
