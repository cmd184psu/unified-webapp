// @ts-nocheck
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createDragController } from './drag.ts';

// A small synthetic tree lets pointer events keep reaching the document even
// when rendering replaces the handle that started the gesture.
class Element extends EventTarget {
  constructor(kind, data = {}, parent = null) {
    super(); this.kind = kind; this.dataset = data; this.parent = parent;
    this.classes = new Set();
    this.classList = {
      add: (...names) => names.forEach(name => this.classes.add(name)),
      remove: (...names) => names.forEach(name => this.classes.delete(name)),
      contains: name => this.classes.has(name),
    };
  }
  closest(selector) {
    for (let el = this; el; el = el.parent) if (selector === `.${el.kind}`) return el;
    return null;
  }
  getBoundingClientRect() { return { top: 0, height: 100 }; }
}
class Document extends EventTarget {
  listeners = new Map();
  addEventListener(type, listener, options) {
    super.addEventListener(type, listener, options);
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(listener);
  }
  removeEventListener(type, listener, options) {
    super.removeEventListener(type, listener, options);
    this.listeners.get(type)?.delete(listener);
  }
  elementFromPoint() { return this.target; }
  listenerCount() { return [...this.listeners.values()].reduce((n, set) => n + set.size, 0); }
}
function pointer(target, type, pointerType, id = 1, y = 25) {
  const event = new Event(type, { cancelable: true });
  Object.assign(event, { pointerId: id, pointerType, isPrimary: true, button: 0, clientX: 10, clientY: y });
  target.dispatchEvent(event);
}
function fixture() {
  const document = new Document();
  const container = {
    elements: [],
    querySelectorAll(selector) {
      if (selector === '.item-row') return this.elements.filter(el => el.kind === 'item-row');
      if (selector === '.group-section') return this.elements.filter(el => el.kind === 'group-section');
      if (selector === '.item-row.dragging') return this.elements.filter(el => el.kind === 'item-row' && el.classes.has('dragging'));
      if (selector === '.drag-target') return this.elements.filter(el => el.classes.has('drag-target'));
      return this.elements.filter(el => el.classes.has('drag-over-above') || el.classes.has('drag-over-below'));
    },
  };
  const collapsedGroups = { B: true };
  const calls = [];
  let source, other, destination, handle;
  const render = () => {
    const a = new Element('group-section', { group: 'A' });
    destination = new Element('group-section', { group: 'B' });
    source = new Element('item-row', { id: 'one', group: 'A' }, a);
    other = new Element('item-row', { id: 'two', group: 'A' }, a);
    handle = new Element('handle', {}, source);
    container.elements = [a, destination, source, other];
  };
  render();
  const controller = createDragController({
    container, document, collapsedGroups, render,
    itemsForGroup: group => (group === 'A' ? [{ id: 'one' }, { id: 'two' }] : [{ id: 'three' }]),
    moveItem: (...args) => calls.push(['move', ...args]),
    reorderWithinGroup: (...args) => calls.push(['reorder', ...args]),
  });
  return { document, container, collapsedGroups, calls, controller, render,
    get source() { return source; }, get other() { return other; },
    get destination() { return destination; }, get handle() { return handle; } };
}
function assertClean(f) {
  assert.equal(f.document.listenerCount(), 0);
  assert.deepEqual(f.controller.state, { active: false, id: null, srcGroup: null });
  for (const el of f.container.elements) {
    for (const name of ['dragging', 'drag-target', 'drag-over-above', 'drag-over-below']) assert.equal(el.classes.has(name), false);
  }
}

describe('grocery pointer lifecycle', () => {
  for (const pointerType of ['mouse', 'touch']) {
    it(`${pointerType} completes a reorder exactly once`, () => {
      const f = fixture();
      f.controller.attachDragToHandle(f.source, f.handle);
      pointer(f.handle, 'pointerdown', pointerType);
      f.document.target = f.other;
      pointer(f.document, 'pointermove', pointerType, 1, 75);
      assert.equal(f.other.classes.has('drag-over-below'), true);
      pointer(f.document, 'pointerup', pointerType, 1, 75);
      pointer(f.document, 'pointerup', pointerType, 1, 75);
      assert.deepEqual(f.calls, [['reorder', 'A', ['two', 'one']]]);
      assertClean(f);
    });
    it(`${pointerType} cancels after expansion and the next drag completes once`, () => {
      const f = fixture();
      const originalSource = f.source;
      f.controller.attachDragToHandle(f.source, f.handle);
      pointer(f.handle, 'pointerdown', pointerType);
      f.document.target = f.destination;
      pointer(f.document, 'pointermove', pointerType);
      assert.equal(f.collapsedGroups.B, false);
      assert.equal(f.destination.classes.has('drag-target'), true);
      assert.equal(f.source.classes.has('dragging'), true);
      pointer(f.document, 'pointercancel', pointerType);
      assert.deepEqual(f.calls, []);
      assert.equal(originalSource.classes.has('dragging'), false);
      assertClean(f);
      f.controller.attachDragToHandle(f.source, f.handle);
      pointer(f.handle, 'pointerdown', pointerType, 2);
      f.document.target = f.destination;
      pointer(f.document, 'pointermove', pointerType, 1); // A different pointer cannot finish or move this drag.
      pointer(f.document, 'pointerup', pointerType, 1);
      assert.equal(f.controller.state.active, true);
      pointer(f.document, 'pointerup', pointerType, 2);
      pointer(f.document, 'pointerup', pointerType, 2);
      assert.deepEqual(f.calls, [['move', 'one', 'B', ['three', 'one']]]);
      assertClean(f);
    });
  }
});
