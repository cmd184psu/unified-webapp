export interface DragState {
  active: boolean;
  id: string | null;
  srcGroup: string | null;
}

export interface DragOptions {
  container: HTMLElement;
  document: Document;
  collapsedGroups: Record<string, boolean>;
  render: () => void;
  itemsForGroup: (group: string) => { id: string }[];
  moveItem: (id: string, group: string, ids: string[]) => void;
  reorderWithinGroup: (group: string, ids: string[]) => void;
}

/** One controller is shared by all item handles, including handles recreated by render. */
export function createDragController(options: DragOptions) {
  const { container, document, collapsedGroups, render, itemsForGroup, moveItem, reorderWithinGroup } = options;
  const state: DragState = { active: false, id: null, srcGroup: null };
  let pointerId: number | null = null;
  let sourceRow: HTMLElement | null = null;

  function clearStyling() {
    sourceRow?.classList.remove('dragging');
    container.querySelectorAll('.item-row.dragging').forEach(el => el.classList.remove('dragging'));
    container.querySelectorAll('.drag-over-above,.drag-over-below').forEach(el => el.classList.remove('drag-over-above', 'drag-over-below'));
    container.querySelectorAll('.drag-target').forEach(el => el.classList.remove('drag-target'));
  }

  function onMove(event: PointerEvent) {
    if (!state.active || event.pointerId !== pointerId) return;
    event.preventDefault();
    clearStyling();
    sourceRow?.classList.add('dragging');
    const currentRow = Array.from(container.querySelectorAll<HTMLElement>('.item-row')).find(row => row.dataset.id === state.id);
    currentRow?.classList.add('dragging');
    const element = document.elementFromPoint(event.clientX, event.clientY);
    if (!element) return;
    const section = element.closest<HTMLElement>('.group-section');
    const group = section?.dataset.group;
    if (group && group !== state.srcGroup) {
      if (collapsedGroups[group]) {
        collapsedGroups[group] = false;
        render();
        Array.from(container.querySelectorAll<HTMLElement>('.item-row')).find(row => row.dataset.id === state.id)?.classList.add('dragging');
        Array.from(container.querySelectorAll<HTMLElement>('.group-section')).find(el => el.dataset.group === group)?.classList.add('drag-target');
      } else {
        section?.classList.add('drag-target');
      }
      return;
    }
    const row = element.closest<HTMLElement>('.item-row');
    if (row && row.dataset.id !== state.id) {
      const rect = row.getBoundingClientRect();
      row.classList.add(event.clientY < rect.top + rect.height / 2 ? 'drag-over-above' : 'drag-over-below');
    }
  }

  function finish(event: PointerEvent, cancelled: boolean) {
    if (!state.active || event.pointerId !== pointerId) return;
    const id = state.id!;
    const srcGroup = state.srcGroup!;
    const element = cancelled ? null : document.elementFromPoint(event.clientX, event.clientY);
    document.removeEventListener('pointermove', onMove);
    document.removeEventListener('pointerup', onUp);
    document.removeEventListener('pointercancel', onCancel);
    clearStyling();
    state.active = false;
    state.id = null;
    state.srcGroup = null;
    pointerId = null;
    sourceRow = null;
    if (cancelled || !element) return;
    const group = element.closest<HTMLElement>('.group-section')?.dataset.group;
    const row = element.closest<HTMLElement>('.item-row');
    if (group && group !== srcGroup) {
      moveItem(id, group, [...itemsForGroup(group).map(item => item.id), id]);
    } else if (row && row.dataset.id !== id && row.dataset.group === srcGroup) {
      const ids = itemsForGroup(srcGroup).map(item => item.id);
      const from = ids.indexOf(id);
      const rect = row.getBoundingClientRect();
      let to = ids.indexOf(row.dataset.id!);
      if (event.clientY >= rect.top + rect.height / 2) to++;
      ids.splice(from, 1);
      ids.splice(Math.max(0, from < to ? to - 1 : to), 0, id);
      reorderWithinGroup(srcGroup, ids);
    } else {
      render();
    }
  }
  function onUp(event: PointerEvent) { finish(event, false); }
  function onCancel(event: PointerEvent) { finish(event, true); }

  function attachDragToHandle(row: HTMLElement, handle: HTMLElement) {
    handle.addEventListener('pointerdown', event => {
      if (state.active || !event.isPrimary || (event.pointerType === 'mouse' && event.button !== 0)) return;
      const { id, group } = row.dataset;
      if (!id || !group) return;
      event.preventDefault();
      state.active = true;
      state.id = id;
      state.srcGroup = group;
      pointerId = event.pointerId;
      sourceRow = row;
      row.classList.add('dragging');
      document.addEventListener('pointermove', onMove, { passive: false });
      document.addEventListener('pointerup', onUp);
      document.addEventListener('pointercancel', onCancel);
    });
  }
  return { state, attachDragToHandle };
}
