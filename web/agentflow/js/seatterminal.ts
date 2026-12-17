// seatterminal.ts — the xterm renderer for a seat terminal. It is deliberately
// separate from the seat view so the view never imports xterm and the browser
// can create a renderer only when a sub-tab is selected. The terminal surface
// (xterm + FitAddon + resize handling) is the same one MultiSSH uses.

import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
// xterm hides its measuring element and input box with this; without it they show above the terminal.
import "@xterm/xterm/css/xterm.css";
import { sendLinePaced } from "./seatinput";

const encoder = new TextEncoder();

export type SeatTerminalStatus = "connecting" | "connected" | "disconnected" | "error";

/** SeatTerminalView is the small surface the seat workspace controls. */
export interface SeatTerminalView {
  sendBytes(data: string): void;
  sendLine(text: string): void;
  resize(): void;
  disconnect(): void;
  dispose(): void;
}

export type SeatTerminalFactory = (
  host: HTMLElement,
  url: string,
  onStatus?: (status: SeatTerminalStatus, message?: string) => void,
) => SeatTerminalView;

/** createSeatTerminal is the production factory used by the Seats page. */
export const createSeatTerminal: SeatTerminalFactory = (host, url, onStatus) =>
  new XtermSeatTerminal(host, url, onStatus);

function theme(): Record<string, string> {
  const s = getComputedStyle(document.documentElement);
  return {
    background: s.getPropertyValue("--color-bg").trim(),
    foreground: s.getPropertyValue("--color-text").trim(),
    cursor: s.getPropertyValue("--color-primary").trim(),
    selectionBackground: s.getPropertyValue("--color-primary-tint").trim(),
  };
}

export class XtermSeatTerminal implements SeatTerminalView {
  private readonly term: Terminal;
  private readonly fit: FitAddon;
  private readonly observer: ResizeObserver;
  private ws: WebSocket | null = null;
  private status: SeatTerminalStatus = "disconnected";
  private disposed = false;

  constructor(
    private readonly host: HTMLElement,
    url: string,
    private readonly onStatus?: (status: SeatTerminalStatus, message?: string) => void,
  ) {
    this.term = new Terminal({
      convertEol: false,
      cursorBlink: true,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
      fontSize: 13,
      scrollback: 5000,
      // The program colours its text for a dark terminal; this raises any colour that would be hard
      // to read on the page's own background (the light theme) to a readable contrast.
      minimumContrastRatio: 4.5,
      theme: theme(),
    });
    this.fit = new FitAddon();
    this.term.loadAddon(this.fit);
    this.term.open(host);
    this.safeFit();
    this.observer = new ResizeObserver(() => this.resize());
    this.observer.observe(host);
    this.term.onData((data) => {
      if (this.status === "connected") this.sendBytes(data);
    });
    this.connect(url);
  }

  private connect(url: string): void {
    this.setStatus("connecting");
    let socket: WebSocket;
    try {
      socket = new WebSocket(url);
    } catch {
      this.setStatus("error", "unable to open the seat terminal");
      return;
    }
    socket.binaryType = "arraybuffer";
    this.ws = socket;
    socket.onopen = () => {
      this.safeFit();
      this.resize();
    };
    socket.onmessage = (ev: MessageEvent) => {
      if (typeof ev.data === "string") this.handleControl(ev.data);
      else this.term.write(new Uint8Array(ev.data as ArrayBuffer));
    };
    socket.onerror = () => {
      if (this.status !== "connected") this.setStatus("error", "terminal socket error");
    };
    socket.onclose = () => {
      if (this.ws === socket) this.ws = null;
      if (this.status !== "error") this.setStatus("disconnected");
    };
  }

  sendBytes(data: string): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) this.ws.send(encoder.encode(data));
  }

  sendLine(text: string): void {
    sendLinePaced((data) => this.sendBytes(data), text);
    this.term.focus();
  }

  resize(): void {
    if (this.disposed) return;
    this.safeFit();
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: "resize", cols: this.term.cols, rows: this.term.rows }));
    }
  }

  disconnect(): void {
    const socket = this.ws;
    this.ws = null;
    try {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "disconnect" }));
      socket?.close();
    } catch {
      // A close race is harmless: the server disposes the attach client.
    }
    this.setStatus("disconnected");
  }

  dispose(): void {
    this.disposed = true;
    this.observer.disconnect();
    if (this.ws) {
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
    }
    this.disconnect();
    this.term.dispose();
  }

  private handleControl(raw: string): void {
    let msg: { type?: string; state?: string; message?: string };
    try {
      msg = JSON.parse(raw) as typeof msg;
    } catch {
      return;
    }
    if (msg.type === "error") {
      this.setStatus("error", msg.message ?? "terminal error");
      if (msg.message) this.term.writeln(`\r\n\x1b[31m${msg.message}\x1b[0m`);
      return;
    }
    if (msg.type === "status" && (msg.state === "connected" || msg.state === "disconnected")) {
      this.setStatus(msg.state);
    }
  }

  private setStatus(status: SeatTerminalStatus, message?: string): void {
    this.status = status;
    this.onStatus?.(status, message);
  }

  private safeFit(): void {
    try {
      this.fit.fit();
    } catch {
      // The host is not laid out yet; ResizeObserver will retry.
    }
  }
}
