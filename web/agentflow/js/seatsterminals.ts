// seatsterminals.ts — the Seats sub-tab workspace. Metadata tabs are cheap; a
// terminal renderer and WebSocket are created only when a tab is selected, and
// the previous viewer is torn down when another tab is selected. The tmux
// session itself is never touched by that teardown.

import { h, replace } from "./dom.js";
import type { SeatTerminalFactory, SeatTerminalStatus, SeatTerminalView } from "./seatterminal.js";

export interface SeatTerminalTab {
  /** Stable key: local:<callsign> or peer:<node>:<callsign>. */
  key: string;
  node: string;
  callsign: string;
  kind: string;
  provider: string;
  session?: string;
  queueFile?: string;
  /** GUI-only seats keep their existing controls and allocate no renderer. */
  terminal: boolean;
}

export interface SeatTerminalWorkspaceDeps {
  factory?: SeatTerminalFactory;
  /** The same-origin WebSocket URL for this tab. */
  url: (tab: SeatTerminalTab) => string;
  /** B120's nudge/delivery contract for Request update. */
  requestUpdate?: (tab: SeatTerminalTab) => Promise<string | void> | string | void;
  /** Optional terminal metadata (node, session, queue path) loaded on selection. */
  metadata?: (tab: SeatTerminalTab) => Promise<Partial<SeatTerminalTab>> | Partial<SeatTerminalTab>;
}

function setText(node: HTMLElement, text: string): void {
  if (node.textContent !== text) node.textContent = text;
}

function setHidden(node: HTMLElement, hidden: boolean): void {
  if (node.hasAttribute("hidden") === hidden) return;
  if (hidden) node.setAttribute("hidden", "");
  else node.removeAttribute("hidden");
}

export class SeatTerminalWorkspace {
  readonly el: HTMLElement;
  tabs: SeatTerminalTab[] = [];
  activeKey = "";
  status = "";
  private readonly tabBar = h("nav", { class: "seat-terminal-tabs", attrs: { role: "tablist", "data-role": "seat-terminal-tabs" } });
  private readonly meta = h("p", { class: "field-hint", attrs: { "data-role": "seat-terminal-meta" } });
  private readonly notice = h("p", { class: "field-hint", attrs: { "data-role": "seat-terminal-status", hidden: true } });
  private readonly hint = h("p", { class: "field-hint", text: "Select a seat to attach its terminal." });
  private readonly terminalHost = h("div", { class: "seat-terminal-host", attrs: { "data-role": "seat-terminal-host" } });
  private readonly input = h("input", {
    attrs: { type: "text", placeholder: "Send text to the selected seat", "data-role": "seat-terminal-input" },
  }) as HTMLInputElement;
  private readonly send = h("button", {
    text: "Send",
    attrs: { type: "button", "data-role": "seat-terminal-send" },
    on: { click: () => this.sendLine() },
  }) as HTMLButtonElement;
  private readonly request = h("button", {
    text: "Request update",
    attrs: { type: "button", "data-role": "seat-terminal-update" },
    on: { click: () => void this.requestUpdate() },
  }) as HTMLButtonElement;
  private readonly disconnect = h("button", {
    text: "Disconnect",
    attrs: { type: "button", "data-role": "seat-terminal-disconnect" },
    on: { click: () => this.disconnectView() },
  }) as HTMLButtonElement;
  private readonly reattach = h("button", {
    text: "Reattach",
    attrs: { type: "button", "data-role": "seat-terminal-reattach" },
    on: { click: () => this.select(this.activeKey, true) },
  }) as HTMLButtonElement;
  private readonly controls = h("div", { class: "row-actions seat-terminal-controls" }, this.input, this.send, this.request, this.disconnect, this.reattach);
  private view: SeatTerminalView | null = null;
  private connected = false;
  private tabButtons = new Map<string, HTMLElement>();

  constructor(private readonly deps: SeatTerminalWorkspaceDeps) {
    const terminalPane = h("div", { class: "seat-terminal-pane" }, this.hint, this.terminalHost);
    this.el = h("section", { class: "seat-terminal-workspace", attrs: { "data-role": "seat-terminal-workspace" } },
      h("h3", { text: "Seat terminals" }),
      this.tabBar,
      this.meta,
      this.controls,
      this.notice,
      terminalPane,
    );
    this.input.addEventListener("keydown", (ev) => {
      if ((ev as KeyboardEvent).key === "Enter") {
        ev.preventDefault();
        this.sendLine();
      }
    });
    this.updateControls();
  }

  /** isTerminal treats a managed seat's string attach command the same as a boolean flag. */
  private isTerminal(tab: SeatTerminalTab): boolean {
    const t = tab.terminal as unknown;
    if (typeof t === "boolean") return t;
    if (typeof t === "string") return t.trim().length > 0;
    return !!t;
  }

  /** open adds a terminal tab for a seat if missing and selects it, creating its renderer. */
  open(tab: SeatTerminalTab): void {
    if (!this.tabs.some((t) => t.key === tab.key)) this.tabs = [...this.tabs, tab];
    this.sync(this.tabs);
    this.select(tab.key, true);
  }
  /** Aliases used by callers and tests. */
  openTab(tab: SeatTerminalTab): void { this.open(tab); }
  openTerminal(tab: SeatTerminalTab): void { this.open(tab); }
  addTab(tab: SeatTerminalTab): void { this.open(tab); }

  /** sync updates tabs from lightweight metadata only. It never creates a renderer. */
  sync(tabs: SeatTerminalTab[]): void {
    this.tabs = tabs;
    const present = new Set(tabs.map((t) => t.key));
    if (this.activeKey && !present.has(this.activeKey)) {
      this.disposeView();
      this.activeKey = "";
    }
    this.renderTabs();
    if (this.activeKey) {
      const tab = this.activeTab();
      if (tab) this.showTab(tab, false);
      else this.showNone();
    } else {
      this.showNone();
    }
  }

  activeTab(): SeatTerminalTab | undefined {
    return this.tabs.find((t) => t.key === this.activeKey);
  }

  select(key: string, force = false): void {
    if (!key || (!force && key === this.activeKey)) return;
    const tab = this.tabs.find((t) => t.key === key);
    if (!tab) return;
    this.disposeView();
    this.activeKey = key;
    this.status = "";
    this.showStatus("");
    this.showTab(tab, true);
    void this.loadMetadata(tab);
  }

  /** loadMetadata enriches a tab after selection without delaying the attach. */
  private async loadMetadata(tab: SeatTerminalTab): Promise<void> {
    if (!this.deps.metadata) return;
    try {
      const patch = await this.deps.metadata(tab);
      if (this.activeKey !== tab.key) return;
      const live = this.activeTab();
      if (!live) return;
      Object.assign(live, patch);
      this.showTab(live, false);
    } catch {
      // The inventory metadata is still enough to attach; ignore enrichment errors.
    }
  }

  private showNone(): void {
    this.activeKey = "";
    this.disposeView();
    setText(this.meta, "");
    setHidden(this.hint, false);
    setHidden(this.terminalHost, true);
    this.status = "";
    this.showStatus("");
    this.updateControls();
    this.renderTabs();
  }

  private showTab(tab: SeatTerminalTab, attach: boolean): void {
    this.activeKey = tab.key;
    const where = tab.session ? ` · tmux ${tab.session}` : "";
    const queue = tab.queueFile ? ` · queue ${tab.queueFile}` : "";
    setText(this.meta, `${tab.node} · ${tab.provider ? `Provider ${tab.provider}` : 'Provider not configured'} · ${tab.kind}${where} · seat ${tab.callsign}${queue}`);
    this.renderTabs();
    if (!this.isTerminal(tab)) {
      this.disposeView();
      setHidden(this.hint, false);
      setText(this.hint, "This is a GUI-only seat or has no tmux session: use its existing controls below.");
      setHidden(this.terminalHost, true);
      this.updateControls();
      return;
    }
    if (!this.deps.factory) {
      this.disposeView();
      setHidden(this.hint, false);
      setText(this.hint, "The terminal renderer is not available on this page.");
      setHidden(this.terminalHost, true);
      this.updateControls();
      return;
    }
    setHidden(this.hint, true);
    setHidden(this.terminalHost, false);
    if (attach || !this.view) {
      replace(this.terminalHost);
      this.view = this.deps.factory(this.terminalHost, this.deps.url(tab), (status, message) => this.onStatus(status, message));
    }
    this.updateControls();
  }

  private onStatus(status: SeatTerminalStatus, message?: string): void {
    this.connected = status === "connected";
    this.status = message ? `${status}: ${message}` : status;
    this.showStatus(this.status);
    this.updateControls();
  }

  private showStatus(text: string): void {
    setText(this.notice, text);
    setHidden(this.notice, !text);
  }

  private renderTabs(): void {
    const live = new Set(this.tabs.map((t) => t.key));
    for (const [key, node] of this.tabButtons) {
      if (live.has(key)) continue;
      this.tabBar.removeChild(node);
      this.tabButtons.delete(key);
    }
    const counts = new Map<string, number>();
    for (const tab of this.tabs) counts.set(tab.callsign, (counts.get(tab.callsign) ?? 0) + 1);
    const nodes = this.tabs.map((tab) => {
      let node = this.tabButtons.get(tab.key);
      if (!node) {
        node = h("button", {
          attrs: {
            type: "button",
            role: "tab",
            "data-role": "seat-terminal-tab",
            "data-seat": tab.key,
            title: `${tab.node}: ${tab.session ?? tab.kind}`,
          },
          on: { click: () => this.select(tab.key) },
        });
        this.tabButtons.set(tab.key, node);
      }
      const nodeLabel = tab.key.startsWith("local:") ? "this node" : tab.node;
      setText(node, counts.get(tab.callsign) === 1 ? tab.callsign : `${tab.callsign} (${nodeLabel})`);
      const active = tab.key === this.activeKey;
      node.setAttribute("aria-selected", active ? "true" : "false");
      node.className = "seat-terminal-tab" + (active ? " active" : "");
      return node;
    });
    replace(this.tabBar, ...nodes);
  }

  private sendLine(): void {
    const text = this.input.value;
    if (!this.view || !this.connected || !this.isTerminal(this.activeTab() as SeatTerminalTab)) return;
    if (!text.trim()) return;
    this.view.sendLine(text);
    this.input.value = "";
  }

  private async requestUpdate(): Promise<void> {
    const tab = this.activeTab();
    if (!tab || !this.deps.requestUpdate) return;
    try {
      const result = await this.deps.requestUpdate(tab);
      this.showStatus(typeof result === "string" && result ? result : `update requested for ${tab.callsign}`);
    } catch (err) {
      this.showStatus(err instanceof Error ? err.message : String(err));
    }
  }

  private disconnectView(): void {
    if (this.view && typeof this.view.disconnect === 'function') this.view.disconnect();
    this.connected = false;
    this.updateControls();
    this.showStatus("disconnected; the seat session keeps running");
  }

  private updateControls(): void {
    const tab = this.activeTab();
    const term = tab ? this.isTerminal(tab) : false;
    const live = term && !!this.view && this.connected;
    this.input.disabled = !live;
    this.send.disabled = !live;
    this.request.disabled = !term;
    this.disconnect.disabled = !live;
    this.reattach.disabled = !term;
  }

  private disposeView(): void {
    this.view?.dispose();
    this.view = null;
    this.connected = false;
  }

  /** close detaches the current viewer without killing the underlying session. */
  close(): void { this.disconnectView(); }
  /** closeTab is an alias used by callers that think in tabs. */
  closeTab(): void { this.disconnectView(); }
  /** detach leaves the session running and drops only the viewer. */
  detach(): void { this.disconnectView(); }

  destroy(): void {
    this.disposeView();
    this.el.remove();
  }
}
