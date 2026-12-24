// TerminalSession owns one xterm.js terminal and its WebSocket attach to the
// termsvc bridge. Each session gets its own socket to the named termd session.

import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

import type { ServerControl, SessionStatus } from "../../multissh/js/types";

function attachURL(): string {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}/api/termsvc/ws`;
}

const encoder = new TextEncoder();

export function resolveXtermTheme(): Record<string, string> {
  const s = getComputedStyle(document.documentElement);
  return {
    background: s.getPropertyValue("--color-bg").trim(),
    foreground: s.getPropertyValue("--color-text").trim(),
    cursor: s.getPropertyValue("--color-primary").trim(),
    selectionBackground: s.getPropertyValue("--color-primary-tint").trim(),
  };
}

const sessions: TerminalSession[] = [];

export function reThemeAll(): void {
  const t = resolveXtermTheme();
  for (const s of sessions) s.applyTheme(t);
}

export class TerminalSession {
  private readonly term: Terminal;
  private readonly fit: FitAddon;
  private ws: WebSocket | null = null;
  private statusValue: SessionStatus = "disconnected";
  private readonly resizeObserver: ResizeObserver;
  private resizePending = false;

  /** Notified on every status transition (for the indicator + buttons). */
  onStatus: (status: SessionStatus, message?: string) => void = () => {};

  constructor(container: HTMLElement) {
    this.term = new Terminal({
      convertEol: false,
      cursorBlink: true,
      fontFamily:
        'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
      fontSize: 13,
      theme: resolveXtermTheme(),
    });
    this.fit = new FitAddon();
    this.term.loadAddon(this.fit);
    this.term.open(container);
    this.safeFit();
    this.resizeObserver = new ResizeObserver(this.requestResize.bind(this));
    this.resizeObserver.observe(container);
    sessions.push(this);
    this.term.onData(this.sendBytes.bind(this));
  }

  get status(): SessionStatus {
    return this.statusValue;
  }

  /** Attach this terminal to the named termd session. */
  attach(name: string): void {
    this.disconnect();
    this.setStatus("connecting");
    this.term.clear();

    let socket: WebSocket;
    try {
      socket = new WebSocket(attachURL());
    } catch {
      this.setStatus("error", "unable to open socket");
      return;
    }
    socket.binaryType = "arraybuffer";
    this.ws = socket;
    socket.onopen = () => this.socketOpened(socket, name);
    socket.onmessage = (ev: MessageEvent) => this.socketMessage(ev);
    socket.onerror = () => this.socketError();
    socket.onclose = () => this.socketClosed(socket);
  }

  focus(): void {
    this.term.focus();
  }

  disconnect(): void {
    const socket = this.ws;
    if (!socket) {
      return;
    }
    this.ws = null;
    socket.onopen = null;
    socket.onmessage = null;
    socket.onerror = null;
    socket.onclose = null;
    try {
      socket.close();
    } catch {
      // ignore close races
    }
    this.setStatus("disconnected");
  }

  /** Close the connection and release the terminal; the session is unusable after. */
  dispose(): void {
    this.onStatus = () => {};
    if (this.ws) {
      this.ws.onopen = null;
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
    }
    this.disconnect();
    this.resizeObserver.disconnect();
    const i = sessions.indexOf(this);
    if (i >= 0) sessions.splice(i, 1);
    this.term.dispose();
  }

  /** Re-fit the terminal to its container and inform the remote PTY. */
  resize(): void {
    this.safeFit();
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(
        JSON.stringify({
          type: "resize",
          cols: this.term.cols,
          rows: this.term.rows,
        }),
      );
    }
  }

  applyTheme(t: Record<string, string>): void {
    this.term.options.theme = t;
  }

  private socketOpened(socket: WebSocket, name: string): void {
    this.safeFit();
    socket.send(
      JSON.stringify({
        type: "attach",
        name,
        cols: this.term.cols,
        rows: this.term.rows,
      }),
    );
  }

  private socketMessage(ev: MessageEvent): void {
    if (typeof ev.data === "string") {
      this.handleControl(ev.data);
    } else {
      this.term.write(new Uint8Array(ev.data as ArrayBuffer));
    }
  }

  private socketError(): void {
    if (this.statusValue !== "connected") {
      this.setStatus("error", "socket error");
    }
  }

  private socketClosed(socket: WebSocket): void {
    if (this.ws !== socket) {
      return;
    }
    this.ws = null;
    if (this.statusValue !== "error") {
      this.setStatus("disconnected");
    }
  }

  private requestResize(): void {
    if (this.resizePending) return;
    this.resizePending = true;
    requestAnimationFrame(this.flushResize.bind(this));
  }

  private flushResize(): void {
    this.resizePending = false;
    this.resize();
  }

  private sendBytes(data: string): void {
    if (this.statusValue !== "connected") {
      return;
    }
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(encoder.encode(data));
    }
  }

  private handleControl(raw: string): void {
    let msg: ServerControl;
    try {
      msg = JSON.parse(raw) as ServerControl;
    } catch {
      return;
    }
    if (msg.type === "error") {
      this.setStatus("error", msg.message ?? "connection error");
      if (msg.message) {
        this.term.writeln(`\r\n\x1b[31m${msg.message}\x1b[0m`);
      }
      return;
    }
    if (msg.type === "status") {
      if (msg.state === "connected") {
        this.setStatus("connected");
      } else if (msg.state === "disconnected") {
        this.setStatus("disconnected");
      }
    }
  }

  private setStatus(status: SessionStatus, message?: string): void {
    this.statusValue = status;
    this.onStatus(status, message);
  }

  private safeFit(): void {
    try {
      this.fit.fit();
    } catch {
      // container not laid out yet; ignore
    }
  }
}