import "./termsvc.css";
import { ThemeManager, confirmDialog, createCopyButton, promptDialog, showToast, watchSecrets } from "@shared";
import { TerminalSession, reThemeAll } from "./terminal";
import type { SessionStatus } from "../../multissh/js/types";

if (typeof window !== "undefined") {
  watchSecrets();
  const themes = new ThemeManager({
    module: "termsvc",
    default: "dark",
    onChange: () => {
      reThemeAll();
    },
  });
  themes.apply();
}

interface SessionUrl {
  url: string;
  at: string;
}

interface Session {
  name: string;
  urls: SessionUrl[];
  command: string;
  dead: boolean;
  cols: number;
  rows: number;
  started: number;
}

interface ApiResult<T> {
  ok: boolean;
  status: number;
  data: T | null;
}

const SESSIONS_PATH = "/api/termsvc/sessions";

let sessions: Session[] = [];
let selectedName = "";
let terminal: TerminalSession | null = null;

function requireElement<T extends HTMLElement>(id: string): T {
  const node = document.getElementById(id);
  if (!node) {
    throw new Error(`termsvc: missing #${id}`);
  }
  return node as T;
}

function requireControl<T extends HTMLElement>(root: HTMLElement, role: string): T {
  const node = root.querySelector<T>(`[data-role="${role}"]`);
  if (!node) {
    throw new Error(`termsvc: missing control [data-role="${role}"]`);
  }
  return node;
}

function sessionPath(name: string): string {
  return `${SESSIONS_PATH}/${encodeURIComponent(name)}`;
}

async function api<T>(method: string, path: string, body?: unknown): Promise<ApiResult<T>> {
  const headers: Record<string, string> = {};
  const init: RequestInit = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  if (res.status === 401) {
    location.reload();
    throw new Error("session expired — reloading to sign in");
  }
  let data: T | null = null;
  if (res.status !== 204) {
    data = (await res.json().catch(() => null)) as T | null;
  }
  return { ok: res.ok, status: res.status, data };
}

function apiError(res: ApiResult<unknown>, fallback: string): string {
  const body = res.data as Record<string, unknown> | null;
  const message = body && typeof body.error === "string" ? body.error : "";
  return message || fallback;
}

function errorMessage(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback;
}

function readSessionUrls(raw: unknown): SessionUrl[] {
  if (raw === undefined || raw === null) return [];
  if (!Array.isArray(raw)) throw new Error("termsvc: session_urls entry is not an array");
  const out: SessionUrl[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") throw new Error("termsvc: session url is not an object");
    const record = item as Record<string, unknown>;
    const url = record.url;
    const at = record.at;
    if (typeof url !== "string" || url === "") throw new Error("termsvc: session url missing url");
    if (typeof at !== "string") throw new Error("termsvc: session url missing at");
    if (Number.isNaN(new Date(at).getTime())) throw new Error("termsvc: session url has an invalid at");
    out.push({ url, at });
  }
  return out;
}

function readSessionNumber(value: unknown, label: string): number {
  if (value === undefined || value === null) return 0;
  if (typeof value !== "number" || !Number.isFinite(value)) {
    throw new Error(`termsvc: session ${label} is not a number`);
  }
  return value;
}

function readSessionInfo(raw: unknown): Pick<Session, "command" | "dead" | "cols" | "rows" | "started"> {
  if (raw === undefined || raw === null) {
    return { command: "", dead: false, cols: 0, rows: 0, started: 0 };
  }
  if (typeof raw !== "object" || Array.isArray(raw)) {
    throw new Error("termsvc: session_info entry is not an object");
  }
  const record = raw as Record<string, unknown>;
  const argv: string[] = [];
  if (record.command !== undefined && record.command !== null) {
    if (!Array.isArray(record.command)) throw new Error("termsvc: session command is not an array");
    for (const part of record.command) {
      if (typeof part !== "string") throw new Error("termsvc: session command argument is not a string");
      argv.push(part);
    }
  }
  if (record.dead !== undefined && typeof record.dead !== "boolean") {
    throw new Error("termsvc: session dead is not a boolean");
  }
  return {
    command: argv.join(" "),
    dead: record.dead === true,
    cols: readSessionNumber(record.cols, "cols"),
    rows: readSessionNumber(record.rows, "rows"),
    started: readSessionNumber(record.started, "started"),
  };
}

export function readSessions(data: unknown): Session[] {
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    throw new Error("termsvc: list reply is not an object");
  }
  const record = data as Record<string, unknown>;
  const sessionsField = record.sessions;
  if (!Array.isArray(sessionsField)) throw new Error("termsvc: list reply missing sessions");
  const urlsField = record.session_urls;
  let urlsMap: Record<string, unknown> = {};
  if (urlsField !== undefined && urlsField !== null) {
    if (typeof urlsField !== "object" || Array.isArray(urlsField)) {
      throw new Error("termsvc: session_urls is not an object");
    }
    urlsMap = urlsField as Record<string, unknown>;
  }
  const infoField = record.session_info;
  let infoMap: Record<string, unknown> = {};
  if (infoField !== undefined && infoField !== null) {
    if (typeof infoField !== "object" || Array.isArray(infoField)) {
      throw new Error("termsvc: session_info is not an object");
    }
    infoMap = infoField as Record<string, unknown>;
  }
  const out: Session[] = [];
  for (const item of sessionsField) {
    if (typeof item !== "string" || item === "") throw new Error("termsvc: session name is not a string");
    out.push({ name: item, urls: readSessionUrls(urlsMap[item]), ...readSessionInfo(infoMap[item]) });
  }
  return out;
}

function buildField(className: string, text: string): HTMLSpanElement {
  const span = document.createElement("span");
  span.className = className;
  span.textContent = text;
  span.setAttribute("data-role", className);
  return span;
}

function buildUrlLink(entry: SessionUrl): HTMLElement {
  const row = document.createElement("span");
  row.className = "session-url";
  row.dataset.url = entry.url;
  row.setAttribute("data-role", "session-url");

  const link = document.createElement("a");
  link.className = "session-url-link";
  link.href = entry.url;
  link.textContent = entry.url;
  link.target = "_blank";
  link.rel = "noopener noreferrer";
  link.title = entry.url;

  const copy = createCopyButton({
    text: () => entry.url,
    label: "URL",
    className: "session-url-copy",
  });

  const time = document.createElement("span");
  time.className = "session-url-time";
  time.textContent = new Date(entry.at).toLocaleString();

  row.append(link, copy, time);
  return row;
}

function buildUrlList(urls: SessionUrl[]): HTMLElement {
  const list = document.createElement("div");
  list.className = "session-urls";
  for (const entry of urls) list.append(buildUrlLink(entry));
  return list;
}

export function formatAge(startedMs: number, nowMs: number): string {
  if (!startedMs) return "";
  const seconds = Math.max(0, Math.floor((nowMs - startedMs) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
}

export function buildSessionRow(session: Session, now = Date.now()): HTMLElement {
  const item = document.createElement("div");
  item.className = "session-item";
  if (session.name === selectedName) item.classList.add("is-selected");
  if (session.dead) item.classList.add("is-dead");
  item.dataset.session = session.name;
  item.setAttribute("data-role", "session-row");

  const button = document.createElement("button");
  button.type = "button";
  button.className = "session-row";
  button.title = `Attach to ${session.name}`;
  button.setAttribute("aria-label", `Attach to session ${session.name}`);
  if (session.name === selectedName) button.setAttribute("aria-current", "true");
  button.append(buildField("session-name", session.name));
  button.append(buildField("session-command", session.command));
  button.append(buildField("session-state", session.dead ? "dead" : "alive"));
  button.append(buildField("session-size", `${session.cols}x${session.rows}`));
  button.append(buildField("session-age", formatAge(session.started, now)));
  button.addEventListener("click", () => void openSession(session.name));
  item.append(button);

  if (session.urls.length > 0) item.append(buildUrlList(session.urls));
  return item;
}

function renderSessions(): void {
  const list = requireElement("session-list");
  list.replaceChildren();
  if (sessions.length === 0) {
    const empty = document.createElement("p");
    empty.className = "session-empty";
    empty.textContent = "No sessions.";
    list.append(empty);
    return;
  }
  for (const session of sessions) list.append(buildSessionRow(session));
}

async function refreshSessions(): Promise<void> {
  try {
    const res = await api<unknown>("GET", SESSIONS_PATH);
    if (!res.ok) {
      showToast(apiError(res, "Unable to list sessions."), "error");
      return;
    }
    if (res.data === null) {
      showToast("Unable to list sessions.", "error");
      return;
    }
    sessions = readSessions(res.data);
    renderSessions();
  } catch (err) {
    showToast(errorMessage(err, "Unable to list sessions."), "error");
  }
}

function handleTerminalStatus(status: SessionStatus, message?: string): void {
  const pane = document.getElementById("terminal-pane");
  if (pane) pane.dataset.status = status;
  if (message) showToast(message, "error");
}

async function openSession(name: string): Promise<void> {
  selectedName = name;
  renderSessions();
  const host = requireElement("terminal-host");
  if (!terminal) {
    terminal = new TerminalSession(host);
    terminal.onStatus = handleTerminalStatus;
  }
  terminal.attach(name);
  terminal.focus();
}

function parseArgv(command: string): string[] {
  const parts: string[] = [];
  let cur = "";
  let quote: string | null = null;
  let token = false;
  for (const ch of command) {
    if (quote) {
      if (ch === quote) quote = null;
      else cur += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      token = true;
    } else if (/\s/.test(ch)) {
      if (token) {
        parts.push(cur);
        cur = "";
        token = false;
      }
    } else {
      cur += ch;
      token = true;
    }
  }
  if (quote) throw new Error("unterminated quote");
  if (token) parts.push(cur);
  if (parts.length === 0) throw new Error("empty command");
  return parts;
}

async function createSession(): Promise<void> {
  const name = await promptDialog("New session name:", {
    title: "Create session",
    defaultValue: `session-${sessions.length + 1}`,
    confirmLabel: "Next",
  });
  if (name === null) return;
  const trimmed = name.trim();
  if (trimmed === "") {
    showToast("Enter a session name.", "notice");
    return;
  }
  const command = await promptDialog("Command to run:", {
    title: "Create session",
    defaultValue: "/bin/sh",
    confirmLabel: "Create",
  });
  if (command === null) return;
  if (command.trim() === "") {
    showToast("Enter a command.", "notice");
    return;
  }
  try {
    const res = await api<unknown>("POST", SESSIONS_PATH, {
      name: trimmed,
      argv: parseArgv(command),
    });
    if (!res.ok) {
      showToast(apiError(res, "Unable to create session."), "error");
      return;
    }
    await refreshSessions();
    await openSession(trimmed);
    showToast(`Created ${trimmed}.`, "success");
  } catch (err) {
    showToast(errorMessage(err, "Unable to create session."), "error");
  }
}

function detachViewer(): void {
  if (terminal) terminal.disconnect();
  selectedName = "";
  const pane = document.getElementById("terminal-pane");
  if (pane) pane.dataset.status = "disconnected";
  renderSessions();
}

async function killSelected(): Promise<void> {
  if (selectedName === "") {
    showToast("Select a session to kill.", "notice");
    return;
  }
  const name = selectedName;
  const confirmed = await confirmDialog(`Kill session "${name}"?`, {
    title: "Kill session",
    confirmLabel: "Kill",
  });
  if (!confirmed) return;
  try {
    const res = await api<unknown>("DELETE", sessionPath(name));
    if (!res.ok) {
      showToast(apiError(res, "Unable to kill session."), "error");
      return;
    }
    if (terminal && selectedName === name) terminal.disconnect();
    selectedName = "";
    renderSessions();
    await refreshSessions();
    showToast(`Killed ${name}.`, "success");
  } catch (err) {
    showToast(errorMessage(err, "Unable to kill session."), "error");
  }
}

function detachOnUnload(): void {
  if (terminal) terminal.disconnect();
}

function refreshOnFocus(): void {
  void refreshSessions();
}

function bindToolbar(root: HTMLElement): void {
  requireControl<HTMLButtonElement>(root, "session-create").addEventListener("click", () => {
    void createSession();
  });
  requireControl<HTMLButtonElement>(root, "session-kill").addEventListener("click", () => {
    void killSelected();
  });
  requireControl<HTMLButtonElement>(root, "session-detach").addEventListener("click", detachViewer);
}

function bootstrap(): void {
  const root = requireElement("termsvc-app");
  requireElement("session-list");
  requireElement("terminal-pane");
  requireElement("terminal-host");
  bindToolbar(root);
  window.addEventListener("beforeunload", detachOnUnload);
  window.addEventListener("pagehide", detachOnUnload);
  window.addEventListener("focus", refreshOnFocus);
  renderSessions();
  void refreshSessions();
}

if (typeof window !== "undefined") bootstrap();
