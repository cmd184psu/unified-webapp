import "./termsvc.css";
import {
  ThemeManager,
  confirmDialog,
  createCopyButton,
  fmtBytes,
  promptDialog,
  showToast,
  watchSecrets,
} from "@shared";
import { TerminalSession, reThemeAll } from "./terminal";
import type { SessionStatus } from "../../multissh/js/types";

watchSecrets();
export const themes = new ThemeManager({
  module: "termsvc",
  default: "dark",
  onChange: () => {
    reThemeAll();
  },
});
themes.apply();

interface SessionSummary {
  name: string;
  command: string;
  state: string;
  size: number;
  age: number;
  urls: string[];
}

interface ApiResult<T> {
  ok: boolean;
  status: number;
  data: T | null;
}

const SESSIONS_PATH = "/api/termsvc/sessions";

let sessions: SessionSummary[] = [];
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

function stringValue(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function numberValue(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value) {
    if (typeof item === "string" && item !== "") out.push(item);
  }
  return out;
}

function commandText(record: Record<string, unknown>): string {
  if (typeof record.command === "string") return record.command;
  if (Array.isArray(record.argv)) {
    const parts: string[] = [];
    for (const part of record.argv) {
      if (typeof part === "string") parts.push(part);
    }
    return parts.join(" ");
  }
  return "";
}

function stateText(record: Record<string, unknown>): string {
  const state = stringValue(record.state) || stringValue(record.status);
  if (state !== "") return state;
  if (record.dead === true) return "dead";
  return "running";
}

function normalizeSession(raw: unknown): SessionSummary | null {
  if (typeof raw === "string") {
    if (raw === "") return null;
    return { name: raw, command: "", state: "unknown", size: 0, age: 0, urls: [] };
  }
  if (!raw || typeof raw !== "object") return null;
  const record = raw as Record<string, unknown>;
  const name = stringValue(record.name);
  if (name === "") return null;
  return {
    name,
    command: commandText(record),
    state: stateText(record),
    size: numberValue(record.size ?? record.bytes),
    age: numberValue(record.age),
    urls: stringList(record.urls),
  };
}

function extractSessions(data: unknown): SessionSummary[] {
  let raw: unknown[] = [];
  if (Array.isArray(data)) {
    raw = data;
  } else if (data && typeof data === "object") {
    const sessionsField = (data as Record<string, unknown>).sessions;
    if (Array.isArray(sessionsField)) raw = sessionsField;
  }
  const out: SessionSummary[] = [];
  for (const item of raw) {
    const session = normalizeSession(item);
    if (session) out.push(session);
  }
  return out;
}

function extractUrls(data: unknown): string[] {
  if (Array.isArray(data)) return stringList(data);
  if (data && typeof data === "object") {
    return stringList((data as Record<string, unknown>).urls);
  }
  return [];
}

function mergeKnownUrls(fetched: SessionSummary[]): SessionSummary[] {
  for (const session of fetched) {
    if (session.urls.length > 0) continue;
    const previous = sessions.find((item) => item.name === session.name);
    if (previous) session.urls = previous.urls.slice();
  }
  return fetched;
}

function formatAge(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "—";
  if (seconds < 60) return `${Math.floor(seconds)}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
}

function buildField(className: string, text: string): HTMLSpanElement {
  const span = document.createElement("span");
  span.className = className;
  span.textContent = text;
  return span;
}

function buildUrlLink(url: string): HTMLElement {
  const row = document.createElement("span");
  row.className = "session-url";
  row.dataset.url = url;
  row.setAttribute("data-role", "session-url");

  const link = document.createElement("a");
  link.className = "session-url-link";
  link.href = url;
  link.textContent = url;
  link.target = "_blank";
  link.rel = "noopener noreferrer";
  link.title = url;

  const copy = createCopyButton({
    text: () => url,
    label: "URL",
    className: "session-url-copy",
  });

  row.append(link, copy);
  return row;
}

function buildUrlList(urls: string[]): HTMLElement {
  const list = document.createElement("div");
  list.className = "session-urls";
  for (const url of urls) list.append(buildUrlLink(url));
  return list;
}

function buildSessionRow(session: SessionSummary): HTMLElement {
  const item = document.createElement("div");
  item.className = "session-item";
  if (session.name === selectedName) item.classList.add("is-selected");
  item.dataset.session = session.name;
  item.setAttribute("data-role", "session-row");

  const button = document.createElement("button");
  button.type = "button";
  button.className = "session-row";
  button.title = `Attach to ${session.name}`;
  button.setAttribute("aria-label", `Attach to session ${session.name}`);
  if (session.name === selectedName) button.setAttribute("aria-current", "true");
  button.append(
    buildField("session-name", session.name),
    buildField("session-command", session.command || "—"),
    buildField("session-state", session.state || "unknown"),
    buildField("session-size", fmtBytes(session.size)),
    buildField("session-age", formatAge(session.age)),
  );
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
    sessions = mergeKnownUrls(extractSessions(res.data));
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

async function loadSessionUrls(name: string): Promise<void> {
  const known = sessions.find((session) => session.name === name);
  if (known && known.urls.length > 0) return;
  try {
    const res = await api<unknown>("GET", `${sessionPath(name)}/urls`);
    if (!res.ok) {
      console.warn(`termsvc: URL list for ${name} failed (${res.status})`);
      return;
    }
    const urls = extractUrls(res.data);
    const session = sessions.find((item) => item.name === name);
    if (!session) return;
    session.urls = urls;
    renderSessions();
  } catch (err) {
    console.warn(`termsvc: URL list for ${name} failed`, err);
  }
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
  await loadSessionUrls(name);
}

function nextSessionName(): string {
  let index = sessions.length + 1;
  let name = `session-${index}`;
  while (sessions.some((session) => session.name === name)) {
    index += 1;
    name = `session-${index}`;
  }
  return name;
}

function parseArgv(command: string): string[] {
  const parts = command.trim().split(/\s+/).filter((part) => part.length > 0);
  if (parts.length === 0) return ["/bin/sh"];
  return parts;
}

async function createSession(): Promise<void> {
  const name = await promptDialog("New session name:", {
    title: "Create session",
    defaultValue: nextSessionName(),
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
    if (!res.ok && res.status !== 404) {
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

bootstrap();
