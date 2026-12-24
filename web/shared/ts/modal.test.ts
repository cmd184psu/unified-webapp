// modal.test.ts — option normalization/defaults, the textContent-only escaping
// path, and the barrel's export shape.
//
// No jsdom — just enough of a hand-rolled element stub for modal.ts's DOM
// calls to run under `npm run test:web`'s esbuild-cjs/node18 pipeline.
// There is no browser here; a non-zero exit is the whole report.

import { closeAllModals, openModal, confirmDialog, alertDialog, promptDialog } from "./modal";
import * as barrel from "./index";

// --- a hand-rolled element stub, no jsdom ------------------------------------

type FakeListener = (e: { key?: string; target?: unknown; preventDefault: () => void }) => void;

class FakeElement {
  tagName: string;
  className = "";
  textContent: string | null = "";
  value = "";
  placeholder = "";
  children: FakeElement[] = [];
  listeners: Record<string, FakeListener[]> = {};
  constructor(tagName: string) {
    this.tagName = tagName;
  }
  appendChild(child: FakeElement): FakeElement {
    this.children.push(child);
    return child;
  }
  setAttribute(): void {}
  // Real listener storage (not a no-op) so tests can simulate a backdrop
  // mousedown by calling dispatch() directly -- there is no real DOM here to
  // fire an actual event on.
  addEventListener(type: string, fn: FakeListener): void {
    (this.listeners[type] ??= []).push(fn);
  }
  removeEventListener(type: string, fn: FakeListener): void {
    const arr = this.listeners[type];
    if (!arr) return;
    const i = arr.indexOf(fn);
    if (i >= 0) arr.splice(i, 1);
  }
  dispatch(type: string, e: { key?: string; target?: unknown }): void {
    for (const fn of (this.listeners[type] ?? []).slice()) {
      fn({ ...e, preventDefault: () => {} });
    }
  }
  querySelectorAll(): FakeElement[] {
    return [];
  }
  focus(_options?: unknown): void {}
  select(): void {}
  remove(): void {}
}

let lastOverlay: FakeElement | null = null;
const fakeBody = new FakeElement("body");
fakeBody.appendChild = (child: FakeElement): FakeElement => {
  lastOverlay = child;
  return child;
};

// document.addEventListener("keydown", ...) similarly needs to actually
// store the handler (not be a no-op) so a test can simulate an Escape
// keypress by calling dispatchDocumentKeydown() below.
const documentListeners: Record<string, FakeListener[]> = {};
(globalThis as unknown as { document: unknown }).document = {
  body: fakeBody,
  activeElement: null,
  createElement: (tag: string) => new FakeElement(tag),
  addEventListener: (type: string, fn: FakeListener) => {
    (documentListeners[type] ??= []).push(fn);
  },
  removeEventListener: (type: string, fn: FakeListener) => {
    const arr = documentListeners[type];
    if (!arr) return;
    const i = arr.indexOf(fn);
    if (i >= 0) arr.splice(i, 1);
  },
};

// Returns whether any handler called preventDefault, so a test can tell a key the modal kept
// (Tab trapped inside the panel) from one it let through to the page.
function dispatchDocumentKeydown(key: string, opts: { shiftKey?: boolean } = {}): boolean {
  let prevented = false;
  for (const fn of (documentListeners["keydown"] ?? []).slice()) {
    fn({ key, shiftKey: opts.shiftKey, preventDefault: () => { prevented = true; } } as never);
  }
  return prevented;
}

function check(name: string, cond: boolean, detail: string): void {
  if (!cond) throw new Error(`${name}: ${detail}`);
  console.log(`ok - ${name}`);
}

// --- option normalization / defaults ----------------------------------------

{
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, {});
  const panel = handle.panel as unknown as FakeElement;
  const overlay = handle.overlay as unknown as FakeElement;
  check("openModal overlay carries the ui-modal-overlay class", overlay.className === "ui-modal-overlay", `got "${overlay.className}"`);
  check("openModal panel carries the ui-modal-panel class", panel.className === "ui-modal-panel", `got "${panel.className}"`);
  check("openModal with no title appends only the content", panel.children.length === 1, `got ${panel.children.length} children`);
}

{
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, { title: "Details" });
  const panel = handle.panel as unknown as FakeElement;
  check("openModal with a title adds a title element", panel.children.length === 2, `got ${panel.children.length} children`);
  const titleEl = panel.children[0];
  check("title element carries the ui-modal-title class", titleEl.className === "ui-modal-title", `got "${titleEl.className}"`);
  check("title element's text arrives via textContent", titleEl.textContent === "Details", `got "${titleEl.textContent}"`);
}

// --- confirmDialog: defaults + textContent-only escaping --------------------

{
  const raw = "<b>evil</b> & <script>alert(1)</script>";
  void confirmDialog(raw);
  const overlay = lastOverlay as unknown as FakeElement;
  const panel = overlay.children[0];
  const content = panel.children[0];
  const msg = content.children[0];
  const actions = content.children[1];
  const cancelBtn = actions.children[0];
  const okBtn = actions.children[1];

  check("confirmDialog message carries the ui-modal-message class", msg.className === "ui-modal-message", `got "${msg.className}"`);
  check("confirmDialog message goes through textContent verbatim, unescaped", msg.textContent === raw, `got "${msg.textContent}"`);
  check("confirmDialog default cancel label is Cancel", cancelBtn.textContent === "Cancel", `got "${cancelBtn.textContent}"`);
  check("confirmDialog default confirm label is OK", okBtn.textContent === "OK", `got "${okBtn.textContent}"`);
  check("confirmDialog primary button carries both btn classes", okBtn.className === "ui-modal-btn ui-modal-btn-primary", `got "${okBtn.className}"`);
}

// --- alertDialog: single-button default ------------------------------------

{
  void alertDialog("hi");
  const overlay = lastOverlay as unknown as FakeElement;
  const panel = overlay.children[0];
  const content = panel.children[0];
  const actions = content.children[1];
  check("alertDialog has exactly one action button", actions.children.length === 1, `got ${actions.children.length}`);
  check("alertDialog default confirm label is OK", actions.children[0].textContent === "OK", `got "${actions.children[0].textContent}"`);
}

// --- promptDialog: defaultValue is assigned, not injected as markup --------

{
  void promptDialog("name?", { defaultValue: "<i>x</i>" });
  const overlay = lastOverlay as unknown as FakeElement;
  const panel = overlay.children[0];
  const content = panel.children[0];
  const input = content.children[1];
  check("promptDialog carries the ui-modal-input class", input.className === "ui-modal-input", `got "${input.className}"`);
  check("promptDialog defaultValue is assigned verbatim via .value", input.value === "<i>x</i>", `got "${input.value}"`);
}

// --- setClosable restores the modal's own original options, rather than -----
// forcing both true (certmachine's Replace-CA dialog toggles this while a
// streamed request is in flight; a modal opened with closeOnEscape:false
// must stay closed-to-Esc once the request settles, not become closable by
// Esc just because setClosable(true) ran).

{
  let closedCount = 0;
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, {
    closeOnEscape: false,
    onClose: () => {
      closedCount++;
    },
  });
  handle.setClosable(false);
  handle.setClosable(true);
  dispatchDocumentKeydown("Escape");
  check(
    "setClosable(true) restores closeOnEscape:false -- Esc still does not close",
    closedCount === 0,
    `closedCount=${closedCount}`,
  );
}

{
  let closedCount = 0;
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, {
    onClose: () => {
      closedCount++;
    },
  });
  handle.setClosable(false);
  dispatchDocumentKeydown("Escape");
  check("default options: setClosable(false) blocks Esc", closedCount === 0, `closedCount=${closedCount}`);

  handle.setClosable(true);
  dispatchDocumentKeydown("Escape");
  check("default options: setClosable(true) re-enables Esc", closedCount === 1, `closedCount=${closedCount}`);
}

{
  let closedCount = 0;
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, {
    onClose: () => {
      closedCount++;
    },
  });
  const overlay = handle.overlay as unknown as FakeElement;

  handle.setClosable(false);
  overlay.dispatch("mousedown", { target: handle.overlay });
  check("default options: setClosable(false) blocks backdrop click", closedCount === 0, `closedCount=${closedCount}`);

  handle.setClosable(true);
  overlay.dispatch("mousedown", { target: handle.overlay });
  check(
    "default options: setClosable(true) re-enables backdrop click",
    closedCount === 1,
    `closedCount=${closedCount}`,
  );
}

// --- panelClass and trapFocus: a terminal needs its own size and its Tab key ---------

{
  const content = new FakeElement("div") as unknown as HTMLElement;
  const handle = openModal(content, { panelClass: "seat-terminal-lightbox" });
  const panel = handle.panel as unknown as FakeElement;
  check(
    "panelClass adds a class to the panel and keeps ui-modal-panel",
    panel.className === "ui-modal-panel seat-terminal-lightbox",
    `got "${panel.className}"`,
  );
  handle.close();
}

{
  const content = new FakeElement("div") as unknown as HTMLElement;
  const focused: unknown[] = [];
  const plain = FakeElement.prototype.focus;
  FakeElement.prototype.focus = (options?: unknown) => { focused.push(options); };
  const handle = openModal(content);
  FakeElement.prototype.focus = plain;
  check("a long dialog opens at its top: taking the focus does not scroll", JSON.stringify(focused) === '[{"preventScroll":true}]', JSON.stringify(focused));
  handle.close();
}

// The trap pulls focus back onto the panel; count that on this modal's own panel, because other
// modals opened earlier in this file are still listening for keys.
function tabFocusCalls(opts: Parameters<typeof openModal>[1]): number {
  const handle = openModal(new FakeElement("div") as unknown as HTMLElement, opts);
  const panel = handle.panel as unknown as FakeElement;
  let calls = 0;
  panel.focus = () => { calls++; };
  dispatchDocumentKeydown("Tab");
  handle.close();
  return calls;
}

check("default options: Tab is held inside the panel", tabFocusCalls({}) === 1, "the trap did not act on Tab");
check("trapFocus:false lets Tab through to the page", tabFocusCalls({ trapFocus: false }) === 0, "the trap still acted on Tab");

{
  let closed = 0;
  const handle = openModal(new FakeElement("div") as unknown as HTMLElement, { trapFocus: false, onClose: () => { closed++; } });
  dispatchDocumentKeydown("Escape");
  check("trapFocus:false does not change closing on Escape", closed === 1, `closed ${closed} time(s)`);
  handle.close();
}

// --- the barrel's export shape (A5.2) ---------------------------------------

check("barrel exposes openModal", typeof barrel.openModal === "function", "");
check("barrel exposes confirmDialog", typeof barrel.confirmDialog === "function", "");
check("barrel exposes alertDialog", typeof barrel.alertDialog === "function", "");
check("barrel exposes promptDialog", typeof barrel.promptDialog === "function", "");
check("barrel exposes setTheme", typeof barrel.setTheme === "function", "");
{
  const closed: string[] = [];
  openModal(new FakeElement("div") as unknown as HTMLElement, { onClose: () => closed.push("first") });
  openModal(new FakeElement("div") as unknown as HTMLElement, { onClose: () => closed.push("second") });
  closeAllModals();
  check("leaving a page closes every dialog on it, the newest first", closed.join() === "second,first", closed.join());
  closeAllModals();
  check("a closed dialog is not closed again", closed.length === 2, closed.join());
}

check(
  "barrel exposes THEMES as the canonical 8-name array",
  Array.isArray(barrel.THEMES) && barrel.THEMES.length === 8,
  `got ${JSON.stringify(barrel.THEMES)}`,
);
