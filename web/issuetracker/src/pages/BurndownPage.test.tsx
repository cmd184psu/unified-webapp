// BurndownPage tests: the burn down page, its chart form, the SVG chart, the
// day route and every control, rendered in jsdom with a stubbed global fetch.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import * as React from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, useLocation } from "react-router-dom";
import App from "../App";
import { DATE_TICK_MIN_GAP } from "../burndownChart";
import { DataProvider } from "../DataContext";
import { BurndownPage } from "./BurndownPage";
import type {
  BurnDownChart,
  BurnDownDayResult,
  BurnDownPoint,
  Epic,
  Story,
  Tag,
  Team,
} from "../types";

// --- jsdom setup -----------------------------------------------------------

let act: typeof React.act;

interface FakeWindow {
  document: Document;
  navigator: Navigator;
  HTMLElement: typeof HTMLElement;
  Event: typeof Event;
  MouseEvent: typeof MouseEvent;
  KeyboardEvent: typeof KeyboardEvent;
  FocusEvent: typeof FocusEvent;
  close: () => void;
}

interface JsdomConstructor {
  new (html: string, options?: { url?: string }): { window: FakeWindow };
}

function installDom(): { close: () => void; window: FakeWindow } {
  // Load jsdom at run time: bundling it warns about its optional sync worker.
  const requireFromRoot = createRequire(`${process.cwd()}/package.json`);
  const { JSDOM } = requireFromRoot("jsdom") as { JSDOM: JsdomConstructor };
  const dom = new JSDOM(
    '<!doctype html><html><body><div id="root"></div></body></html>',
    { url: "http://localhost/" }
  );
  const win = dom.window;
  Object.defineProperty(globalThis, "window", { value: win, configurable: true });
  Object.defineProperty(globalThis, "document", { value: win.document, configurable: true });
  Object.defineProperty(globalThis, "navigator", { value: win.navigator, configurable: true });
  Object.defineProperty(globalThis, "HTMLElement", { value: win.HTMLElement, configurable: true });
  Object.defineProperty(globalThis, "IS_REACT_ACT_ENVIRONMENT", { value: true, configurable: true });
  // React.act falls back to MessageChannel in a bundle; Node's ports keep
  // the process alive, so use setImmediate-based ports for act's task queue.
  class ImmediateMessageChannel {
    port1 = { onmessage: null as ((event: { data: unknown }) => void) | null };
    port2 = {
      postMessage: (data: unknown) => {
        setImmediate(() => this.port1.onmessage?.({ data }));
      },
    };
  }
  Object.defineProperty(globalThis, "MessageChannel", {
    value: ImmediateMessageChannel,
    configurable: true,
  });
  act = React.act;
  return { close: () => win.close(), window: win };
}

// --- fixture data ----------------------------------------------------------

function utcDate(offsetDays = 0): string {
  const date = new Date();
  date.setUTCHours(0, 0, 0, 0);
  date.setUTCDate(date.getUTCDate() + offsetDays);
  return date.toISOString().slice(0, 10);
}

const today = utcDate(0);
const d0 = utcDate(-2);
const d1 = utcDate(-1);
const d2 = utcDate(1);

const teamAlpha: Team = { id: "team-1", key: "ALP", name: "Alpha", color: "#5e6ad2", skipWeekends: false };
const teamBeta: Team = { id: "team-2", key: "BET", name: "Beta", color: "#eb5757", skipWeekends: false };
const tagA: Tag = { id: "tag-a", name: "Tag A", color: "#5cb85c" };
const tagB: Tag = { id: "tag-b", name: "Tag B", color: "#f2c94c" };
const tagC: Tag = { id: "tag-c", name: "Tag C", color: "#eb5757" };

function makeStory(id: string, team: Team, number: number, title: string): Story {
  return {
    id,
    identifier: `${team.key}-S${number}`,
    teamId: team.id,
    teamKey: team.key,
    epicId: null,
    number,
    title,
    description: "",
    state: "todo",
    issueCount: 0,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

function makeEpic(id: string, team: Team, number: number, title: string): Epic {
  return {
    id,
    identifier: `${team.key}-E${number}`,
    teamId: team.id,
    teamKey: team.key,
    number,
    title,
    description: "",
    state: "todo",
    storyCount: 0,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

const storyOne = makeStory("story-1", teamAlpha, 1, "Story One");
const storyTwo = makeStory("story-2", teamBeta, 2, "Story Two");
const epicOne = makeEpic("epic-1", teamAlpha, 1, "Epic One");
const epicTwo = makeEpic("epic-2", teamBeta, 2, "Epic Two");

function makeChart(over: Partial<BurnDownChart>): BurnDownChart {
  return {
    id: 1,
    name: "Sprint A",
    teamId: "team-1",
    includeTagIds: [],
    includeMode: "all",
    excludeTagIds: [],
    storyId: null,
    epicId: null,
    seedDate: "",
    startDate: utcDate(-4),
    dueDate: utcDate(2),
    parkTagIds: [],
    gateTagId: "",
    gateSplitTagId: "",
    gateHoldTagId: "",
    churn: [],
    lines: [],
    ...over,
  };
}

function makeDayResult(
  chartId: number,
  asof: string,
  over: Partial<BurnDownDayResult> = {}
): BurnDownDayResult {
  return {
    chartId,
    asof,
    counts: {},
    ideal: null,
    churn: [],
    created: [],
    closed: [],
    reopened: [],
    ...over,
  };
}

// --- fake server -----------------------------------------------------------

interface HttpCall {
  method: string;
  path: string;
  body: unknown;
}

interface BackendOptions {
  teams?: Team[];
  tags?: Tag[];
  stories?: Story[];
  epics?: Epic[];
  charts?: BurnDownChart[];
  days?: Record<string, BurnDownPoint[]>;
  dayResults?: Record<string, BurnDownDayResult>;
  handle?: (call: HttpCall) => Response | undefined | Promise<Response | undefined>;
}

interface Backend {
  calls: HttpCall[];
  charts: BurnDownChart[];
  days: Record<string, BurnDownPoint[]>;
  dayResults: Record<string, BurnDownDayResult>;
}

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: true,
    status,
    text: async () => JSON.stringify(body),
    json: async () => body,
  } as unknown as Response;
}

function failureResponse(status: number, text: string): Response {
  return {
    ok: false,
    status,
    text: async () => text,
    json: async () => ({}),
  } as unknown as Response;
}

function noContentResponse(): Response {
  return {
    ok: true,
    status: 204,
    text: async () => "",
    json: async () => undefined,
  } as unknown as Response;
}

function normalizeChart(input: Partial<BurnDownChart>, id: number): BurnDownChart {
  return {
    id,
    name: input.name ?? "",
    teamId: input.teamId ?? "",
    includeTagIds: input.includeTagIds ?? [],
    includeMode: input.includeMode || "all",
    excludeTagIds: input.excludeTagIds ?? [],
    storyId: input.storyId || null,
    epicId: input.epicId || null,
    seedDate: input.seedDate ?? "",
    startDate: input.startDate ?? "",
    dueDate: input.dueDate ?? "",
    parkTagIds: input.parkTagIds ?? [],
    gateTagId: input.gateTagId ?? "",
    gateSplitTagId: input.gateSplitTagId ?? "",
    gateHoldTagId: input.gateHoldTagId ?? "",
    churn: input.churn ?? [],
    lines: input.lines ?? [],
  };
}

function defaultResponse(backend: Backend, options: BackendOptions, call: HttpCall): Response {
  const url = call.path;
  if (url === "/api/bootstrap") {
    return jsonResponse({
      teams: options.teams ?? [teamAlpha, teamBeta],
      users: [],
      tags: options.tags ?? [tagA, tagB, tagC],
      states: [],
    });
  }
  if (url === "/api/auth/whoami") {
    return jsonResponse({ authenticated: false, method: "", identity: "" });
  }
  if (url.startsWith("/api/issues") && call.method === "GET") {
    return jsonResponse([]);
  }
  if (url.startsWith("/api/stories") && call.method === "GET") {
    return jsonResponse(options.stories ?? [storyOne, storyTwo]);
  }
  if (url === "/api/epics" && call.method === "GET") {
    return jsonResponse(options.epics ?? [epicOne, epicTwo]);
  }
  if (url === "/api/burndown/charts" && call.method === "GET") {
    return jsonResponse(backend.charts);
  }
  if (url === "/api/burndown/charts" && call.method === "POST") {
    const nextId = Math.max(0, ...backend.charts.map((chart) => chart.id)) + 1;
    const chart = normalizeChart(call.body as Partial<BurnDownChart>, nextId);
    backend.charts.push(chart);
    return jsonResponse(chart, 201);
  }
  const chartMatch = /^\/api\/burndown\/charts\/(\d+)$/.exec(url);
  if (chartMatch && call.method === "PUT") {
    const id = Number(chartMatch[1]);
    const chart = normalizeChart(call.body as Partial<BurnDownChart>, id);
    const index = backend.charts.findIndex((item) => item.id === id);
    if (index >= 0) backend.charts[index] = chart;
    else backend.charts.push(chart);
    return jsonResponse(chart);
  }
  if (chartMatch && call.method === "DELETE") {
    const id = Number(chartMatch[1]);
    backend.charts = backend.charts.filter((item) => item.id !== id);
    return noContentResponse();
  }
  if (url.startsWith("/api/burndown/days")) {
    const chartId = new URLSearchParams(url.split("?")[1] ?? "").get("chart") ?? "";
    return jsonResponse(backend.days[chartId] ?? []);
  }
  if (url.startsWith("/api/burndown?")) {
    const params = new URLSearchParams(url.split("?")[1] ?? "");
    const key = `${params.get("chart")}:${params.get("asof")}`;
    const result = backend.dayResults[key] ?? makeDayResult(Number(params.get("chart")), params.get("asof") ?? "");
    return jsonResponse(result);
  }
  throw new Error(`unexpected fetch ${call.method} ${url}`);
}

function createBackend(options: BackendOptions = {}): Backend {
  const backend: Backend = {
    calls: [],
    charts: (options.charts ?? []).map((chart) => ({ ...chart })),
    days: options.days ?? {},
    dayResults: options.dayResults ?? {},
  };
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    const call: HttpCall = { method, path: url, body };
    backend.calls.push(call);
    if (options.handle) {
      const handled = await options.handle(call);
      if (handled) return handled;
    }
    return defaultResponse(backend, options, call);
  }) as typeof fetch;
  return backend;
}

function callsTo(backend: Backend, method: string, path: string): HttpCall[] {
  return backend.calls.filter((call) => call.method === method && call.path === path);
}

function callsStarting(backend: Backend, method: string, prefix: string): HttpCall[] {
  return backend.calls.filter((call) => call.method === method && call.path.startsWith(prefix));
}

// --- DOM helpers -----------------------------------------------------------

function normalize(text: string | null | undefined): string {
  return (text ?? "").replace(/\s+/g, " ").trim();
}

function labelText(label: Element): string {
  const aria = normalize(label.getAttribute("aria-label"));
  if (aria !== "") return aria;
  const clone = label.cloneNode(true) as Element;
  for (const child of Array.from(clone.querySelectorAll("input, select, textarea, button"))) {
    child.remove();
  }
  return normalize(clone.textContent);
}

function controlNearLabel(label: Element): HTMLElement | null {
  const inner = label.querySelector<HTMLElement>("input, select, textarea");
  if (inner) return inner;
  const id = label.getAttribute("for");
  if (id) {
    const el = label.ownerDocument.getElementById(id);
    if (el && /^(INPUT|SELECT|TEXTAREA)$/.test(el.tagName)) return el as HTMLElement;
  }
  let sibling = label.nextElementSibling;
  while (sibling && !/^(INPUT|SELECT|TEXTAREA)$/.test(sibling.tagName)) {
    sibling = sibling.nextElementSibling;
  }
  if (sibling) return sibling as HTMLElement;
  const parent = label.parentElement;
  if (parent) {
    const ctl = parent.querySelector<HTMLElement>("input, select, textarea");
    if (ctl) return ctl;
  }
  return null;
}

function controlName(el: Element): string {
  const aria = el.getAttribute("aria-label");
  if (aria !== null && normalize(aria) !== "") return normalize(aria);
  const id = el.getAttribute("id");
  if (id) {
    const label = el.ownerDocument.querySelector(`label[for="${id}"]`);
    if (label) return labelText(label);
  }
  const ancestor = el.closest("label");
  if (ancestor) return labelText(ancestor);
  return "";
}

function findControls(name: string): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (const el of Array.from(document.querySelectorAll<HTMLElement>("input, select, textarea"))) {
    if (controlName(el) === name) out.push(el);
  }
  if (out.length > 0) return out;
  for (const label of Array.from(document.querySelectorAll("label"))) {
    if (labelText(label) !== name) continue;
    const ctl = controlNearLabel(label);
    if (ctl && !out.includes(ctl)) out.push(ctl);
  }
  return out;
}

function findControl(name: string): HTMLElement | null {
  const all = findControls(name);
  return all.length > 0 ? all[0] : null;
}

function findButtons(name: string): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (const el of Array.from(document.querySelectorAll<HTMLElement>('button, [role="button"]'))) {
    if (normalize(el.getAttribute("aria-label")) === name || normalize(el.textContent) === name) {
      out.push(el);
    }
  }
  return out;
}

function findButton(name: string): HTMLElement | null {
  const all = findButtons(name);
  return all.length > 0 ? all[0] : null;
}

function findGroup(name: string): Element | null {
  const byAria = document.querySelector(`[role="group"][aria-label="${name}"]`);
  if (byAria) return byAria;
  for (const fieldset of Array.from(document.querySelectorAll("fieldset"))) {
    const legend = fieldset.querySelector("legend");
    if (normalize(legend?.textContent) === name) return fieldset;
  }
  return null;
}

function findGroupInput(group: Element, name: string): HTMLInputElement | null {
  for (const el of Array.from(group.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
    if (controlName(el) === name) return el;
  }
  for (const label of Array.from(group.querySelectorAll("label"))) {
    if (labelText(label) !== name) continue;
    const ctl = controlNearLabel(label);
    if (ctl && ctl.tagName === "INPUT") return ctl as HTMLInputElement;
  }
  return null;
}

function findRegion(name: string): Element | null {
  const byAria = document.querySelector(`[role="region"][aria-label="${name}"]`);
  if (byAria) return byAria;
  return document.querySelector(`section[aria-label="${name}"]`);
}

function findList(name: string): Element | null {
  return document.querySelector(`ul[aria-label="${name}"], [role="list"][aria-label="${name}"]`);
}

function byRole(role: string, label: string): Element | null {
  return document.querySelector(`[role="${role}"][aria-label="${label}"]`);
}

function findLinkByText(name: string): HTMLAnchorElement | null {
  for (const link of Array.from(document.querySelectorAll<HTMLAnchorElement>("a"))) {
    if (normalize(link.textContent).includes(name) || normalize(link.getAttribute("aria-label")) === name) {
      return link;
    }
  }
  return null;
}

function optionList(select: Element): { text: string; value: string }[] {
  return Array.from(select.querySelectorAll("option")).map((option) => ({
    text: normalize(option.textContent),
    value: option.value,
  }));
}

function inputValue(el: Element): string {
  return (el as HTMLInputElement | HTMLSelectElement).value;
}

// --- render and interaction helpers ---------------------------------------

function LocationProbe() {
  const location = useLocation();
  return React.createElement("div", { id: "probe" }, location.pathname + location.search);
}

interface Mounted {
  root: Root;
  container: HTMLElement;
}

async function mountPage(initialPath: string, page: React.ReactElement): Promise<Mounted> {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      React.createElement(
        MemoryRouter,
        { initialEntries: [initialPath] },
        React.createElement(
          DataProvider,
          null,
          React.createElement(React.Fragment, null, page, React.createElement(LocationProbe))
        )
      )
    );
  });
  return { root, container };
}

async function unmount(handle: Mounted): Promise<void> {
  await act(async () => {
    handle.root.unmount();
  });
  handle.container.remove();
}

function readAddress(): { path: string; params: URLSearchParams } {
  const text = document.getElementById("probe")?.textContent ?? "";
  const at = text.indexOf("?");
  if (at < 0) return { path: text, params: new URLSearchParams("") };
  return { path: text.slice(0, at), params: new URLSearchParams(text.slice(at + 1)) };
}

async function waitFor<T>(find: () => T | null | undefined | false, message: string): Promise<T> {
  for (let i = 0; i < 400; i++) {
    const value = find();
    if (value) return value;
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
  }
  throw new Error(`timed out waiting for ${message}`);
}

async function settle(ms = 20): Promise<void> {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

async function click(el: Element): Promise<void> {
  await act(async () => {
    if (typeof (el as HTMLElement).click === "function") (el as HTMLElement).click();
    else {
      const view = el.ownerDocument.defaultView as Window & typeof globalThis;
      el.dispatchEvent(new view.MouseEvent("click", { bubbles: true, cancelable: true }));
    }
  });
}

async function change(el: Element, value: string): Promise<void> {
  await act(async () => {
    const view = el.ownerDocument.defaultView as Window & typeof globalThis;
    const proto =
      el.tagName === "SELECT"
        ? view.HTMLSelectElement.prototype
        : el.tagName === "TEXTAREA"
          ? view.HTMLTextAreaElement.prototype
          : view.HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
    if (setter) setter.call(el, value);
    else (el as HTMLInputElement).value = value;
    el.dispatchEvent(new view.Event("input", { bubbles: true }));
    el.dispatchEvent(new view.Event("change", { bubbles: true }));
  });
}

async function pressEnter(el: Element): Promise<void> {
  await act(async () => {
    const view = el.ownerDocument.defaultView as Window & typeof globalThis;
    el.dispatchEvent(new view.KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  });
}

async function hover(el: Element): Promise<void> {
  await act(async () => {
    const view = el.ownerDocument.defaultView as Window & typeof globalThis;
    el.dispatchEvent(new view.MouseEvent("mouseover", { bubbles: true }));
  });
}

async function focusElement(el: Element): Promise<void> {
  await act(async () => {
    const view = el.ownerDocument.defaultView as Window & typeof globalThis;
    if (typeof (el as HTMLElement).focus === "function") (el as HTMLElement).focus();
    el.dispatchEvent(new view.FocusEvent("focusin", { bubbles: true }));
  });
}

function svgDrawingCount(svg: Element): number {
  return svg.querySelectorAll("polyline, path, line").length;
}

function chartSvg(): SVGSVGElement | null {
  return document.querySelector('svg[role="img"][aria-label="Burn down chart"]');
}

function legendKeys(): string[] {
  const legend = findList("Legend");
  if (!legend) return [];
  return Array.from(legend.querySelectorAll("li")).map((item) => normalize(item.textContent));
}

function hasDash(svg: Element): boolean {
  if (svg.querySelector("[stroke-dasharray]")) return true;
  return Array.from(svg.querySelectorAll("[style]")).some((el) =>
    /dasharray/i.test(el.getAttribute("style") ?? "")
  );
}

// --- tests -----------------------------------------------------------------

test("burn down entry opens /burndown and the address carries chart and day", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    createBackend({ charts: [] });

    // 1. The Workspace side menu link opens /burndown and the empty state offers New chart.
    const app = await mountPage("/issues", React.createElement(App));
    const link = await waitFor(
      () => {
        const candidate = findLinkByText("Burn down");
        return candidate && candidate.getAttribute("href") === "/burndown" ? candidate : null;
      },
      "Burn down link in the side menu"
    );
    assert.equal(link.getAttribute("href"), "/burndown");
    assert.match(document.querySelector("nav")?.textContent ?? "", /Workspace/);
    await click(link);
    await waitFor(() => readAddress().path === "/burndown", "address /burndown");
    await waitFor(
      () => (document.body.textContent ?? "").includes("No burn down charts saved yet."),
      "empty charts message"
    );
    assert.ok(findButton("New chart"), "New chart button is offered");
    await unmount(app);

    // 2. A reload reads chart and day from the address.
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1" });
    const chartTwo = makeChart({ id: 2, name: "Sprint B", teamId: "team-1" });
    const backendWithCharts = createBackend({
      charts: [chartOne, chartTwo],
      days: {
        "1": [{ date: d0, counts: { open: 4 }, ideal: 4 }],
        "2": [{ date: d0, counts: { open: 6 }, ideal: 6 }],
      },
      dayResults: {
        [`2:${d1}`]: makeDayResult(2, d1, { counts: { open: 6 } }),
        [`1:${d1}`]: makeDayResult(1, d1, { counts: { open: 4 } }),
      },
    });
    const page = await mountPage(
      `/burndown?chart=2&day=${d1}`,
      React.createElement(BurndownPage)
    );
    const picker = await waitFor(
      () => {
        const ctl = findControl("Chart");
        return ctl && inputValue(ctl) === "2" ? ctl : null;
      },
      "Chart picker reading chart=2"
    );
    const dayInput = findControl("Day");
    assert.ok(dayInput, "Day input exists");
    assert.equal(inputValue(dayInput!), d1, "Day input reads day from the address");
    assert.equal(readAddress().path, "/burndown");
    assert.equal(readAddress().params.get("chart"), "2");
    assert.equal(readAddress().params.get("day"), d1);
    await waitFor(
      () => callsStarting(backendWithCharts, "GET", `/api/burndown?chart=2&asof=${d1}`).length === 1,
      "day route read for chart 2 and day"
    );
    await waitFor(
      () => callsStarting(backendWithCharts, "GET", "/api/burndown/days?chart=2").length === 1,
      "days route read for chart 2"
    );

    // 3. Changing the chart writes the address and keeps the day.
    await change(picker, "1");
    await waitFor(() => readAddress().params.get("chart") === "1", "address chart=1");
    assert.equal(readAddress().params.get("day"), d1, "address keeps the chosen day");
    await waitFor(
      () => callsStarting(backendWithCharts, "GET", `/api/burndown?chart=1&asof=${d1}`).length === 1,
      "day route read for chart 1"
    );
    await unmount(page);

    // 4. With no chart in the address the first chart and today are written there.
    const defaulted = await mountPage("/burndown", React.createElement(BurndownPage));
    await waitFor(
      () => readAddress().params.get("chart") === "1" && readAddress().params.get("day") === today,
      "address carries default chart and today"
    );
    const defaultPicker = findControl("Chart");
    assert.ok(defaultPicker);
    assert.equal(inputValue(defaultPicker!), "1");
    await unmount(defaulted);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("chart list pick, new, edit, copy and delete with confirm dialog", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    let refuseNextSave = false;
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1" });
    const chartTwo = makeChart({
      id: 2,
      name: "Sprint B",
      teamId: "team-1",
      includeTagIds: ["tag-a"],
      includeMode: "any",
      startDate: utcDate(-3),
      dueDate: utcDate(4),
      lines: ["open", "ideal"],
    });
    const backend = createBackend({
      charts: [chartOne, chartTwo],
      handle: (call) => {
        if (refuseNextSave && call.method === "PUT") {
          refuseNextSave = false;
          return failureResponse(400, "chart refused");
        }
        return undefined;
      },
    });
    const page = await mountPage("/burndown", React.createElement(BurndownPage));
    const picker = await waitFor(() => {
      const ctl = findControl("Chart");
      return ctl && inputValue(ctl) === "1" ? ctl : null;
    }, "Chart picker");

    // Chart options are named "<chart name> (<project name>)" with String(id) values.
    assert.deepEqual(optionList(picker), [
      { text: "Sprint A (Alpha)", value: "1" },
      { text: "Sprint B (Alpha)", value: "2" },
    ]);

    // Pick chart 2.
    await change(picker, "2");
    await waitFor(() => readAddress().params.get("chart") === "2", "address chart=2");

    // New chart creates a chart with the typed values and selects it.
    await click(await waitFor(() => findButton("New chart"), "New chart button"));
    const nameInput = await waitFor(() => findControl("Name"), "Name input");
    assert.equal(inputValue(nameInput), "", "new chart form starts with an empty name");
    await change(nameInput, "Fresh chart");
    await click(await waitFor(() => findButton("Save chart"), "Save chart button"));
    const createCall = await waitFor(
      () => callsTo(backend, "POST", "/api/burndown/charts")[0],
      "POST for the new chart"
    );
    const createBody = createCall.body as Record<string, unknown>;
    assert.equal(createBody.name, "Fresh chart");
    assert.ok(!("id" in createBody), "the form sends the field values without an id");
    await waitFor(
      () => optionList(findControl("Chart")!).some((opt) => opt.text === "Fresh chart (Alpha)"),
      "new chart in the list"
    );

    // Edit chart 2, save and see the list update; the PUT body has no id.
    const pickerAgain = findControl("Chart")!;
    await change(pickerAgain, "2");
    await waitFor(() => readAddress().params.get("chart") === "2", "address chart=2 again");
    await click(await waitFor(() => findButton("Edit chart"), "Edit chart button"));
    const editName = await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Sprint B" ? ctl : null;
    }, "edit form prefilled");
    await change(editName, "Sprint B edited");
    await click(await waitFor(() => findButton("Save chart"), "Save chart on edit"));
    const putCall = await waitFor(
      () => callsTo(backend, "PUT", "/api/burndown/charts/2")[0],
      "PUT for edited chart"
    );
    const putBody = putCall.body as Record<string, unknown>;
    assert.equal(putBody.name, "Sprint B edited");
    assert.ok(!("id" in putBody), "the PUT body has no id");
    await waitFor(
      () => optionList(findControl("Chart")!).some((opt) => opt.text === "Sprint B edited (Alpha)"),
      "chart list shows the new name"
    );

    // A server refusal keeps the typed values and shows the server message.
    await click(await waitFor(() => findButton("Edit chart"), "Edit chart again"));
    const refusedName = await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Sprint B edited" ? ctl : null;
    }, "edit form prefilled again");
    await change(refusedName, "Keep typed");
    refuseNextSave = true;
    await click(await waitFor(() => findButton("Save chart"), "Save chart before refusal"));
    const formError = await waitFor(
      () => byRole("alert", "Form error"),
      "form error alert"
    );
    assert.match(formError.textContent ?? "", /chart refused/, "alert carries the server message");
    assert.equal(inputValue(findControl("Name")!), "Keep typed", "typed name is kept after refusal");
    assert.ok(findButton("Save chart"), "form stays mounted after refusal");
    await click(findButton("Cancel")!);
    await waitFor(() => !findButton("Save chart"), "form closes on Cancel");
    assert.equal(callsTo(backend, "PUT", "/api/burndown/charts/2").length, 2, "Cancel sent no PUT");

    // Copy chart passes the definition without id and with a new name.
    const pickerBeforeCopy = findControl("Chart")!;
    if (inputValue(pickerBeforeCopy) !== "2") {
      await change(pickerBeforeCopy, "2");
      await waitFor(() => readAddress().params.get("chart") === "2", "chart 2 for copy");
      await settle();
    }
    await click(await waitFor(() => findButton("Copy chart"), "Copy chart button"));
    const copyName = await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) !== "" && inputValue(ctl) !== "Sprint B edited" ? ctl : null;
    }, "copy form with a new name");
    assert.notEqual(inputValue(copyName), "Sprint B edited", "copy has a new name");
    assert.equal(inputValue(findControl("Start date")!), chartTwo.startDate, "copy keeps the definition");
    await change(copyName, "Sprint B copy");
    await click(findButton("Save chart")!);
    const copyCall = await waitFor(
      () => callsTo(backend, "POST", "/api/burndown/charts")[1],
      "POST for copied chart"
    );
    const copyBody = copyCall.body as Record<string, unknown>;
    assert.equal(copyBody.name, "Sprint B copy");
    assert.ok(!("id" in copyBody), "copy body has no id");
    assert.equal(copyBody.teamId, "team-1");
    assert.deepEqual(copyBody.includeTagIds, ["tag-a"]);
    assert.equal(copyBody.includeMode, "any");
    assert.equal(copyBody.startDate, chartTwo.startDate);
    assert.equal(copyBody.dueDate, chartTwo.dueDate);
    assert.deepEqual(copyBody.lines, ["open", "ideal"]);
    await waitFor(
      () => optionList(findControl("Chart")!).some((opt) => opt.text === "Sprint B copy (Alpha)"),
      "copied chart in the list"
    );

    // Delete asks first with the shared confirm dialog and deletes the selected chart.
    const pickerForDelete = findControl("Chart")!;
    await change(pickerForDelete, "2");
    await waitFor(() => readAddress().params.get("chart") === "2", "chart 2 selected for delete");
    await settle();
    await click(await waitFor(() => findButton("Delete chart"), "Delete chart button"));
    const dialog = await waitFor(() => document.querySelector('[role="dialog"]'), "confirm dialog");
    assert.ok(dialog);
    const cancelDialog = findButtons("Cancel").find((el) => dialog.contains(el));
    const deleteDialog = findButtons("Delete").find((el) => dialog.contains(el));
    assert.ok(cancelDialog, "confirm dialog has Cancel");
    assert.ok(deleteDialog, "confirm dialog has Delete");
    await click(cancelDialog!);
    await waitFor(() => !document.querySelector('[role="dialog"]'), "dialog closed on Cancel");
    assert.equal(callsTo(backend, "DELETE", "/api/burndown/charts/2").length, 0, "Cancel sent no DELETE");
    await click(findButton("Delete chart")!);
    const dialogAgain = await waitFor(() => document.querySelector('[role="dialog"]'), "confirm dialog again");
    const deleteAgain = findButtons("Delete").find((el) => dialogAgain.contains(el));
    assert.ok(deleteAgain, "confirm dialog Delete button");
    await click(deleteAgain!);
    await waitFor(
      () => callsTo(backend, "DELETE", "/api/burndown/charts/2").length === 1,
      "DELETE for selected chart"
    );
    await waitFor(
      () => !optionList(findControl("Chart")!).some((opt) => opt.value === "2"),
      "deleted chart removed from the list"
    );
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("chart form edits every field and sends it in the request body", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartFull = makeChart({
      id: 5,
      name: "Full chart",
      teamId: "team-1",
      includeTagIds: ["tag-b"],
      includeMode: "all",
      excludeTagIds: [],
      storyId: null,
      epicId: null,
      seedDate: utcDate(-5),
      startDate: utcDate(-4),
      dueDate: utcDate(2),
      parkTagIds: [],
      gateTagId: "tag-a",
      gateSplitTagId: "tag-b",
      gateHoldTagId: "tag-c",
      churn: [{ tagId: "tag-a", nature: "added" }],
      lines: ["open", "bugs", "ideal"],
    });
    const chartMissingTagStory = makeChart({
      id: 6,
      name: "Missing refs",
      teamId: "team-1",
      includeTagIds: ["tag-missing"],
      storyId: "story-missing",
    });
    const chartMissingEpic = makeChart({
      id: 7,
      name: "Missing epic",
      teamId: "team-1",
      epicId: "epic-missing",
    });
    const backend = createBackend({
      charts: [chartFull, chartMissingTagStory, chartMissingEpic],
    });
    const page = await mountPage(
      `/burndown?chart=5&day=${today}`,
      React.createElement(BurndownPage)
    );

    await waitFor(() => {
      const ctl = findControl("Chart");
      return ctl && inputValue(ctl) === "5" && findButton("Edit chart");
    }, "chart 5 loaded");
    await click(findButton("Edit chart")!);
    const nameInput = await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Full chart" ? ctl : null;
    }, "edit form for chart 5");

    // Story and epic options come from the chosen project.
    const storySelect = findControl("Story")!;
    const epicSelect = findControl("Epic")!;
    assert.deepEqual(optionList(storySelect), [
      { text: "None", value: "" },
      { text: "Story One", value: "story-1" },
    ]);
    assert.deepEqual(optionList(epicSelect), [
      { text: "None", value: "" },
      { text: "Epic One", value: "epic-1" },
    ]);

    // Switching project offers only that project's stories and epics.
    await change(findControl("Project")!, "team-2");
    await waitFor(
      () => optionList(findControl("Story")!).some((opt) => opt.value === "story-2"),
      "story options for Beta"
    );
    assert.deepEqual(optionList(findControl("Story")!), [
      { text: "None", value: "" },
      { text: "Story Two", value: "story-2" },
    ]);
    assert.deepEqual(optionList(findControl("Epic")!), [
      { text: "None", value: "" },
      { text: "Epic Two", value: "epic-2" },
    ]);

    // Choosing a story clears the epic.
    await change(findControl("Epic")!, "epic-2");
    assert.equal(inputValue(findControl("Epic")!), "epic-2", "epic is chosen");
    await change(findControl("Story")!, "story-2");
    assert.equal(inputValue(findControl("Story")!), "story-2", "story is chosen");
    assert.equal(inputValue(findControl("Epic")!), "", "choosing a story clears the epic");

    // Include mode, tag groups and dates.
    await change(findControl("Include mode")!, "any");
    const includeGroup = await waitFor(() => findGroup("Include tags"), "Include tags group");
    const includeB = findGroupInput(includeGroup, "Tag B")!;
    assert.equal(includeB.checked, true, "Tag B starts checked");
    await click(includeB);
    await click(findGroupInput(includeGroup, "Tag A")!);
    const excludeGroup = findGroup("Exclude tags")!;
    await click(findGroupInput(excludeGroup, "Tag C")!);
    const parkGroup = findGroup("Park tags")!;
    await click(findGroupInput(parkGroup, "Tag B")!);

    const newSeed = utcDate(-6);
    const newStart = utcDate(-3);
    const newDue = utcDate(4);
    await change(findControl("Seed date")!, newSeed);
    await change(findControl("Start date")!, newStart);
    await change(findControl("Due date")!, newDue);

    // Gate selects.
    const gateTag = findControl("Gate tag")!;
    const gateSplit = findControl("Gate split tag")!;
    const gateHold = findControl("Gate hold tag")!;
    assert.deepEqual(optionList(gateTag), [
      { text: "None", value: "" },
      { text: "Tag A", value: "tag-a" },
      { text: "Tag B", value: "tag-b" },
      { text: "Tag C", value: "tag-c" },
    ]);
    await change(gateTag, "tag-b");
    await change(gateSplit, "tag-c");
    await change(gateHold, "");
    assert.equal(inputValue(gateHold), "", "gate hold tag is cleared to None");

    // Churn rows: add a row, fill it, remove the first row.
    assert.equal(findControls("Churn tag").length, 1, "chart starts with one churn row");
    assert.equal(inputValue(findControls("Churn tag")[0]), "tag-a");
    assert.equal(inputValue(findControls("Churn label")[0]), "added");
    await click(await waitFor(() => findButton("Add churn row"), "Add churn row"));
    await waitFor(() => findControls("Churn tag").length === 2, "two churn rows");
    await change(findControls("Churn tag")[1], "tag-b");
    await change(findControls("Churn label")[1], "new work");
    const removeButtons = findButtons("Remove churn row");
    assert.equal(removeButtons.length, 2, "one remove button per churn row");
    await click(removeButtons[0]);
    await waitFor(() => findControls("Churn tag").length === 1, "one churn row after remove");
    assert.equal(inputValue(findControls("Churn tag")[0]), "tag-b");
    assert.equal(inputValue(findControls("Churn label")[0]), "new work");

    // Lines to draw: keep bugs, drop open and ideal, add gateActive.
    const linesGroup = await waitFor(() => findGroup("Lines to draw"), "Lines to draw group");
    await click(findGroupInput(linesGroup, "open")!);
    await click(findGroupInput(linesGroup, "ideal")!);
    await click(findGroupInput(linesGroup, "gateActive")!);
    assert.equal(findGroupInput(linesGroup, "bugs")!.checked, true);

    await change(findControl("Name")!, "Renamed chart");
    await click(findButton("Save chart")!);
    const putCall = await waitFor(
      () => callsTo(backend, "PUT", "/api/burndown/charts/5")[0],
      "PUT for chart 5"
    );
    const body = putCall.body as Record<string, unknown>;
    assert.deepEqual(
      { ...body, epicId: undefined },
      {
        name: "Renamed chart",
        teamId: "team-2",
        includeTagIds: ["tag-a"],
        includeMode: "any",
        excludeTagIds: ["tag-c"],
        storyId: "story-2",
        epicId: undefined,
        seedDate: newSeed,
        startDate: newStart,
        dueDate: newDue,
        parkTagIds: ["tag-b"],
        gateTagId: "tag-b",
        gateSplitTagId: "tag-c",
        gateHoldTagId: "",
        churn: [{ tagId: "tag-b", nature: "new work" }],
        lines: ["bugs", "gateActive"],
      }
    );
    assert.ok(
      body.epicId === null || body.epicId === "" || body.epicId === undefined,
      "cleared epic is sent as null or empty"
    );

    // Deleted saved references: a tag and a story.
    await waitFor(() => !findButton("Save chart"), "form closed after chart 5 save");
    await waitFor(() => findButton("Edit chart"), "Edit chart for chart 6");
    await change(findControl("Chart")!, "6");
    await waitFor(() => readAddress().params.get("chart") === "6", "address chart=6");
    await settle();
    await click(await waitFor(() => findButton("Edit chart"), "Edit chart chart 6"));
    await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Missing refs";
    }, "chart 6 edit form");
    const deletedTagGroup = await waitFor(() => findGroup("Deleted tag tag-missing"), "deleted tag group");
    assert.match(deletedTagGroup.textContent ?? "", /deleted/i);
    const deletedStoryGroup = await waitFor(
      () => findGroup("Deleted story story-missing"),
      "deleted story group"
    );
    assert.match(deletedStoryGroup.textContent ?? "", /deleted/i);
    await click(await waitFor(() => findButton("Remove deleted tag tag-missing"), "remove deleted tag"));
    await waitFor(() => !findGroup("Deleted tag tag-missing"), "deleted tag group removed");
    await click(await waitFor(() => findButton("Remove deleted story story-missing"), "remove deleted story"));
    await waitFor(() => !findGroup("Deleted story story-missing"), "deleted story group removed");
    await click(findButton("Save chart")!);
    const putSix = await waitFor(
      () => callsTo(backend, "PUT", "/api/burndown/charts/6")[0],
      "PUT for chart 6"
    );
    const bodySix = putSix.body as Record<string, unknown>;
    assert.deepEqual(bodySix.includeTagIds, [], "deleted tag is removed from the body");
    assert.ok(
      bodySix.storyId === null || bodySix.storyId === "" || bodySix.storyId === undefined,
      "deleted story is removed from the body"
    );
    assert.ok(!JSON.stringify(bodySix).includes("tag-missing"));
    assert.ok(!JSON.stringify(bodySix).includes("story-missing"));

    // Deleted saved reference: an epic.
    await waitFor(() => !findButton("Save chart"), "form closed after chart 6 save");
    await change(findControl("Chart")!, "7");
    await waitFor(() => readAddress().params.get("chart") === "7", "address chart=7");
    await settle();
    await click(await waitFor(() => findButton("Edit chart"), "Edit chart chart 7"));
    await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Missing epic";
    }, "chart 7 edit form");
    const deletedEpicGroup = await waitFor(
      () => findGroup("Deleted epic epic-missing"),
      "deleted epic group"
    );
    assert.match(deletedEpicGroup.textContent ?? "", /deleted/i);
    await click(await waitFor(() => findButton("Remove deleted epic epic-missing"), "remove deleted epic"));
    await waitFor(() => !findGroup("Deleted epic epic-missing"), "deleted epic group removed");
    await click(findButton("Save chart")!);
    const putSeven = await waitFor(
      () => callsTo(backend, "PUT", "/api/burndown/charts/7")[0],
      "PUT for chart 7"
    );
    const bodySeven = putSeven.body as Record<string, unknown>;
    assert.ok(
      bodySeven.epicId === null || bodySeven.epicId === "" || bodySeven.epicId === undefined,
      "deleted epic is removed from the body"
    );
    assert.ok(!JSON.stringify(bodySeven).includes("epic-missing"));
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("svg chart draws lines, legend and day values", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const future = utcDate(1);
    const points: BurnDownPoint[] = [
      { date: d0, counts: { open: 83, bugs: 27, urgentRaw: 71 }, ideal: 81 },
      { date: d1, counts: { open: 53, bugs: 17, urgentRaw: 79 }, ideal: 61 },
      { date: today, counts: { open: 31, bugs: 0, urgentRaw: 44 }, ideal: 43 },
      { date: future, counts: null, ideal: 21 },
    ];
    const chartOne = makeChart({ id: 1, lines: ["open", "bugs", "ideal"] });
    const chartTwo = makeChart({ id: 2, name: "Sprint B", lines: ["open", "ideal"] });
    createBackend({
      charts: [chartOne, chartTwo],
      days: { "1": points, "2": points },
      dayResults: {
        [`1:${today}`]: makeDayResult(1, today, { counts: { open: 31, bugs: 0, urgentRaw: 44 } }),
        [`2:${today}`]: makeDayResult(2, today, { counts: { open: 31, bugs: 0, urgentRaw: 44 } }),
      },
    });

    const page = await mountPage(
      `/burndown?chart=1&day=${today}`,
      React.createElement(BurndownPage)
    );
    const svg = await waitFor(() => chartSvg(), "burn down chart svg");

    // Days up to today are selectable buttons with tabIndex 0; no day after today.
    for (const date of [d0, d1, today]) {
      const button = await waitFor(() => findButton(`Day ${date}`), `day button ${date}`);
      assert.ok(
        button.tagName === "BUTTON" || button.getAttribute("role") === "button",
        `day ${date} has role button`
      );
      assert.ok(
        (button as HTMLElement).tabIndex === 0 || button.getAttribute("tabindex") === "0",
        `day ${date} has tabIndex 0`
      );
    }
    assert.equal(findButton(`Day ${future}`), null, "no day button after today");

    // Legend names each drawn line by key; unselected keys are not named.
    const legend = await waitFor(() => findList("Legend"), "Legend list");
    const keys = Array.from(legend.querySelectorAll("li")).map((item) => normalize(item.textContent));
    assert.ok(keys.some((key) => key.includes("open")), "legend names open");
    assert.ok(keys.some((key) => key.includes("bugs")), "legend names bugs");
    assert.ok(keys.some((key) => key.includes("ideal")), "legend names ideal");
    assert.ok(!keys.some((key) => key.includes("urgentRaw")), "legend omits unselected urgentRaw");

    // Lines are drawn and the ideal line is dashed.
    assert.ok(svgDrawingCount(svg) >= 3, "chart draws a line per selected key and the ideal line");
    assert.equal(hasDash(svg), true, "the ideal line is dashed");

    // Count scale up the side and dates across the bottom are labelled in the theme colour.
    const svgTexts = Array.from(svg.querySelectorAll("text"));
    const labels = svgTexts.map((node) => normalize(node.textContent));
    assert.ok(labels.includes("0"), "count tick 0 is labelled");
    assert.ok(labels.includes("83"), "count tick at the max is labelled");
    assert.ok(labels.includes(d0), "first date is labelled");
    assert.ok(labels.includes(future), "last date is labelled");
    assert.ok(
      svgTexts.every((node) => node.getAttribute("fill") === "var(--color-text-muted)"),
      "labels use the theme text colour"
    );

    // Day values show on hover.
    const hoverDay = findButton(`Day ${d1}`)!;
    await hover(hoverDay);
    const dayValues = await waitFor(() => {
      const status = byRole("status", "Day values");
      return status && (status.textContent ?? "").includes(d1) ? status : null;
    }, "Day values on hover");
    const hoverText = dayValues.textContent ?? "";
    assert.ok(hoverText.includes("open") && hoverText.includes("53"), "hover shows open 53");
    assert.ok(hoverText.includes("bugs") && hoverText.includes("17"), "hover shows bugs 17");
    assert.ok(hoverText.includes("ideal") && hoverText.includes("61"), "hover shows ideal 61");

    // Day values show on focus.
    const focusDay = findButton(`Day ${today}`)!;
    await focusElement(focusDay);
    const focusValues = await waitFor(() => {
      const status = byRole("status", "Day values");
      return status && (status.textContent ?? "").includes(today) ? status : null;
    }, "Day values on focus");
    const focusText = focusValues.textContent ?? "";
    assert.ok(focusText.includes("open") && focusText.includes("31"), "focus shows open 31");
    assert.ok(focusText.includes("bugs") && focusText.includes("0"), "focus shows bugs 0");
    assert.ok(focusText.includes("ideal") && focusText.includes("43"), "focus shows ideal 43");

    const firstCount = svgDrawingCount(svg);
    await unmount(page);

    // A chart with fewer selected keys draws fewer lines.
    const second = await mountPage(
      `/burndown?chart=2&day=${today}`,
      React.createElement(BurndownPage)
    );
    const svgTwo = await waitFor(() => chartSvg(), "burn down chart svg for chart 2");
    const secondCount = svgDrawingCount(svgTwo);
    assert.ok(secondCount < firstCount, "fewer selected keys draw fewer lines");
    const legendTwo = await waitFor(() => findList("Legend"), "Legend list for chart 2");
    const keysTwo = Array.from(legendTwo.querySelectorAll("li")).map((item) => normalize(item.textContent));
    assert.ok(!keysTwo.some((key) => key.includes("bugs")), "unselected bugs line is not in legend");
    await unmount(second);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("chart labels and ticks stay readable at a narrow width", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    // A narrow window of 320px. jsdom has no layout, so the check reads the
    // chart's own pixel size and the chart's wrapper rule in styles.css.
    Object.defineProperty(window, "innerWidth", { value: 320, configurable: true });
    const points: BurnDownPoint[] = [];
    for (let offset = -40; offset <= 0; offset++) {
      points.push({ date: utcDate(offset), counts: { open: 90 + offset }, ideal: 90 + offset });
    }
    createBackend({
      charts: [makeChart({ id: 1, lines: ["open", "ideal"] })],
      days: { "1": points },
    });

    const page = await mountPage(
      `/burndown?chart=1&day=${today}`,
      React.createElement(BurndownPage)
    );
    const svg = await waitFor(() => chartSvg(), "burn down chart svg");

    // The svg keeps its own pixel size, so one viewBox unit is one pixel and the
    // labels do not shrink with a narrow container.
    const viewBox = (svg.getAttribute("viewBox") ?? "").split(/\s+/).map(Number);
    assert.equal(Number(svg.getAttribute("width")), viewBox[2], "svg pixel width matches its viewBox width");
    assert.equal(Number(svg.getAttribute("height")), viewBox[3], "svg pixel height matches its viewBox height");
    const svgTexts = Array.from(svg.querySelectorAll("text"));
    assert.ok(svgTexts.length > 0, "the chart labels its axes");
    for (const text of svgTexts) {
      assert.equal(text.getAttribute("font-size"), "11", "every label keeps the 11px font size");
    }

    // Date ticks keep at least the minimum pixel gap between them.
    const dateLabels = new Set(points.map((point) => point.date));
    const tickPositions = svgTexts
      .filter((text) => dateLabels.has(normalize(text.textContent)))
      .map((text) => Number(text.getAttribute("x")))
      .sort((a, b) => a - b);
    assert.ok(tickPositions.length >= 2, "dates are ticked across the bottom");
    for (let i = 1; i < tickPositions.length; i++) {
      assert.ok(
        tickPositions[i] - tickPositions[i - 1] >= DATE_TICK_MIN_GAP,
        "date ticks keep at least the minimum pixel gap"
      );
    }

    // A narrow window scrolls the chart sideways instead of shrinking it.
    const wrapper = svg.closest(".burndown-chart-scroll");
    assert.ok(wrapper, "the chart sits in a scrollable wrapper");
    const canvas = wrapper!.firstElementChild;
    assert.ok(canvas && canvas.className === "burndown-chart-canvas", "the chart has a fixed-width canvas");
    assert.equal(
      findButton(`Day ${today}`)?.parentElement,
      canvas,
      "the day buttons line up with the chart's pixel width"
    );
    const styles = readFileSync("web/issuetracker/src/styles.css", "utf8");
    assert.match(
      styles,
      /\.burndown-chart-scroll\s*{[^}]*overflow-x:\s*auto/,
      "the chart wrapper scrolls sideways"
    );
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("day route shows counts, churn and moved lists", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, lines: [] });
    const days: BurnDownPoint[] = [
      { date: d0, counts: { open: 47, bugs: 13 }, ideal: 51 },
      { date: d1, counts: { open: 41, bugs: 11 }, ideal: 39 },
      { date: today, counts: { open: 22, bugs: 0 }, ideal: 27 },
      { date: d2, counts: null, ideal: 15 },
    ];
    const backend = createBackend({
      charts: [chartOne],
      days: { "1": days },
      dayResults: {
        [`1:${d1}`]: makeDayResult(1, d1, {
          counts: { open: 41, bugs: 11 },
          ideal: 39,
          churn: [{ tagId: "tag-a", nature: "Feature work", count: 37 }],
          created: [{ id: "i1", identifier: "ALP-1", title: "Created issue" }],
          closed: [],
          reopened: [],
        }),
        [`1:${today}`]: makeDayResult(1, today, {
          counts: { open: 22, bugs: 0 },
          ideal: 27,
          churn: [],
          created: [],
          closed: [{ id: "i2", identifier: "ALP-2", title: "Closed issue" }],
          reopened: [{ id: "i3", identifier: "ALP-3", title: "Reopened issue" }],
        }),
      },
    });
    const page = await mountPage(
      `/burndown?chart=1&day=${d1}`,
      React.createElement(BurndownPage)
    );
    await waitFor(() => findControl("Day"), "Day input");

    // The day field is capped at today (UTC), and the chosen day is shown.
    const dayInput = findControl("Day")!;
    assert.equal(dayInput.getAttribute("type"), "date");
    assert.equal(dayInput.getAttribute("max"), today, "Day max is today UTC");
    assert.equal(inputValue(dayInput), d1);
    const chosen = await waitFor(() => {
      const el = document.querySelector('[aria-label="Chosen day"]');
      return el && normalize(el.textContent) === d1 ? el : null;
    }, "Chosen day showing d1");

    // Counts table.
    const counts = await waitFor(() => document.querySelector('table[aria-label="Counts"]'), "Counts table");
    await waitFor(() => {
      const text = counts.textContent ?? "";
      return /open/i.test(text) && text.includes("41") && /bugs/i.test(text) && text.includes("11");
    }, "counts for d1");

    // Churn by label with tag name.
    const churn = await waitFor(() => findRegion("Churn by label"), "Churn by label region");
    const churnText = churn.textContent ?? "";
    assert.ok(churnText.includes("Tag A"), "churn shows the tag name");
    assert.ok(churnText.includes("Feature work"), "churn shows the label");
    assert.ok(churnText.includes("37"), "churn shows the count");

    // Moved lists: created has a link, closed and reopened state they are empty.
    const created = await waitFor(() => findList("Created"), "Created list");
    const createdLink = created.querySelector("a");
    assert.ok(createdLink, "created list has an issue link");
    assert.ok(normalize(createdLink!.textContent).includes("ALP-1"));
    assert.ok(normalize(createdLink!.textContent).includes("Created issue"));
    assert.equal(createdLink!.getAttribute("href"), "/issue/ALP-1");
    assert.equal(
      normalize(findList("Closed")?.textContent),
      "No issues closed this day.",
      "empty closed list says so"
    );
    assert.equal(
      normalize(findList("Reopened")?.textContent),
      "No issues reopened this day.",
      "empty reopened list says so"
    );

    // Clicking a day chooses it and loads that day's route.
    const todayButton = await waitFor(() => findButton(`Day ${today}`), "day button for today");
    await click(todayButton);
    await waitFor(() => normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent) === today, "Chosen day today");
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${today}`).length === 1,
      "day route loaded for today"
    );
    const countsToday = await waitFor(() => {
      const table = document.querySelector('table[aria-label="Counts"]');
      const text = table?.textContent ?? "";
      return /open/i.test(text) && text.includes("22") ? table : null;
    }, "counts for today");
    void countsToday;
    const churnEmpty = await waitFor(() => {
      const region = findRegion("Churn by label");
      return region && normalize(region.textContent) === "No churn." ? region : null;
    }, "empty churn message");
    assert.equal(normalize(churnEmpty.textContent), "No churn.");
    assert.equal(
      normalize(findList("Created")?.textContent),
      "No issues created this day.",
      "empty created list says so"
    );
    const closed = await waitFor(() => {
      const listEl = findList("Closed");
      return listEl && listEl.querySelector("a") ? listEl : null;
    }, "closed link for today");
    const closedLink = closed.querySelector("a")!;
    assert.ok(normalize(closedLink.textContent).includes("ALP-2"));
    assert.ok(normalize(closedLink.textContent).includes("Closed issue"));
    assert.equal(closedLink.getAttribute("href"), "/issue/ALP-2");
    const reopened = await waitFor(() => {
      const listEl = findList("Reopened");
      return listEl && listEl.querySelector("a") ? listEl : null;
    }, "reopened link for today");
    const reopenedLink = reopened.querySelector("a")!;
    assert.ok(normalize(reopenedLink.textContent).includes("ALP-3"));
    assert.ok(normalize(reopenedLink.textContent).includes("Reopened issue"));
    assert.equal(reopenedLink.getAttribute("href"), "/issue/ALP-3");

    // Pressing Enter on a day button chooses that day too.
    const d1Button = findButton(`Day ${d1}`)!;
    await pressEnter(d1Button);
    await waitFor(
      () => normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent) === d1,
      "Chosen day d1 after Enter"
    );
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${d1}`).length === 2,
      "day route loaded for d1 by Enter"
    );

    // No day after today is offered.
    assert.equal(findButton(`Day ${d2}`), null, "no future day button");
    assert.equal(dayInput.getAttribute("max"), today);
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("reload, loading, failure, retry and ignored late answer", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, lines: [] });
    const chartTwo = makeChart({ id: 2, name: "Sprint B", lines: [] });
    const daysOne: BurnDownPoint[] = [
      { date: d0, counts: { lateOnly: 99 }, ideal: null },
      { date: d1, counts: { lateOnly: 99 }, ideal: null },
    ];
    const daysTwo: BurnDownPoint[] = [
      { date: d0, counts: { rightKey: 5 }, ideal: null },
      { date: d1, counts: { rightKey: 5 }, ideal: null },
    ];
    const lateChartDays: BurnDownPoint[] = [
      { date: d0, counts: { lateOnly: 99 }, ideal: null },
      { date: d1, counts: { lateOnly: 99 }, ideal: null },
    ];
    let holdInitialDays = true;
    let releaseInitialDays: (() => void) | null = null;
    let failChartTwoDays = false;
    let deferChartOneDays = false;
    let releaseLateChartDays: ((response: Response) => void) | null = null;
    let deferDayD0 = false;
    let releaseLateDay: ((response: Response) => void) | null = null;

    const backend = createBackend({
      charts: [chartOne, chartTwo],
      days: { "1": daysOne, "2": daysTwo },
      dayResults: {
        [`1:${d1}`]: makeDayResult(1, d1, { counts: { lateOnly: 99 } }),
        [`2:${d1}`]: makeDayResult(2, d1, { counts: { rightKey: 5 } }),
        [`2:${d0}`]: makeDayResult(2, d0, { counts: { rightKey: 5 } }),
      },
      handle: (call) => {
        if (holdInitialDays && call.path.startsWith("/api/burndown/days") && call.path.includes("chart=1")) {
          holdInitialDays = false;
          return new Promise<Response>((resolve) => {
            releaseInitialDays = () => resolve(jsonResponse(daysOne));
          });
        }
        if (failChartTwoDays && call.path.startsWith("/api/burndown/days") && call.path.includes("chart=2")) {
          failChartTwoDays = false;
          return failureResponse(500, "charts broke badly");
        }
        if (deferChartOneDays && call.path.startsWith("/api/burndown/days") && call.path.includes("chart=1")) {
          deferChartOneDays = false;
          return new Promise<Response>((resolve) => {
            releaseLateChartDays = resolve;
          });
        }
        if (
          deferDayD0 &&
          call.path.startsWith("/api/burndown?") &&
          call.path.includes("chart=2") &&
          call.path.includes(`asof=${d0}`)
        ) {
          deferDayD0 = false;
          return new Promise<Response>((resolve) => {
            releaseLateDay = resolve;
          });
        }
        return undefined;
      },
    });

    const page = await mountPage(
      `/burndown?chart=1&day=${d1}`,
      React.createElement(BurndownPage)
    );

    // Loading status is shown while the days request is pending.
    await waitFor(() => releaseInitialDays, "initial days request started");
    const loading = byRole("status", "Loading");
    assert.ok(loading, "Loading status is shown");
    await act(async () => {
      releaseInitialDays!();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    await waitFor(() => chartSvg(), "chart after loading");
    await waitFor(() => !byRole("status", "Loading"), "Loading status cleared");

    // A data failure shows the server message and Retry; Retry reads the data again.
    failChartTwoDays = true;
    await change(findControl("Chart")!, "2");
    const errorAlert = await waitFor(() => byRole("alert", "Burn down error"), "data error alert");
    assert.match(errorAlert.textContent ?? "", /charts broke badly/, "alert has the server message");
    const retry = await waitFor(() => findButton("Retry"), "Retry button");
    const chartTwoDayCallsBefore = callsStarting(backend, "GET", "/api/burndown/days?chart=2").length;
    await click(retry);
    await waitFor(() => legendKeys().some((key) => key.includes("rightKey")), "chart 2 data after Retry");
    await waitFor(() => !byRole("alert", "Burn down error"), "error alert cleared after Retry");
    assert.ok(
      callsStarting(backend, "GET", "/api/burndown/days?chart=2").length > chartTwoDayCallsBefore,
      "Retry read the days again"
    );

    // Changing the day re-reads the day route and writes the address.
    await change(findControl("Day")!, d0);
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=2&asof=${d0}`).length === 1,
      "day route for d0"
    );
    assert.equal(readAddress().params.get("day"), d0);
    await change(findControl("Day")!, d1);
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=2&asof=${d1}`).length >= 2,
      "day route for d1"
    );

    // Saving an edited definition re-reads the data.
    const daysCallsBeforeSave = callsStarting(backend, "GET", "/api/burndown/days?chart=2").length;
    await click(await waitFor(() => findButton("Edit chart"), "Edit chart button"));
    const nameInput = await waitFor(() => {
      const ctl = findControl("Name");
      return ctl && inputValue(ctl) === "Sprint B" ? ctl : null;
    }, "edit form for chart 2");
    await change(nameInput, "Sprint B renamed");
    await click(findButton("Save chart")!);
    await waitFor(() => callsTo(backend, "PUT", "/api/burndown/charts/2").length === 1, "PUT chart 2");
    await waitFor(
      () => callsStarting(backend, "GET", "/api/burndown/days?chart=2").length > daysCallsBeforeSave,
      "days re-read after definition save"
    );

    // A late answer for a chart no longer chosen is ignored.
    deferChartOneDays = true;
    await change(findControl("Chart")!, "1");
    await waitFor(() => releaseLateChartDays, "chart 1 days request started");
    await change(findControl("Chart")!, "2");
    await waitFor(() => legendKeys().some((key) => key.includes("rightKey")), "chart 2 shown again");
    await act(async () => {
      releaseLateChartDays!(jsonResponse(lateChartDays));
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await settle(30);
    const lateChartLegend = legendKeys();
    assert.ok(lateChartLegend.some((key) => key.includes("rightKey")), "chart 2 data stays shown");
    assert.ok(!lateChartLegend.some((key) => key.includes("lateOnly")), "late chart answer is ignored");
    assert.equal(readAddress().params.get("chart"), "2", "address still names chart 2");

    // A late answer for a day no longer chosen is ignored.
    deferDayD0 = true;
    const d0Button = await waitFor(() => findButton(`Day ${d0}`), "day button for d0");
    await click(d0Button);
    await waitFor(() => releaseLateDay, "late day request started");
    const d1Button = await waitFor(() => findButton(`Day ${d1}`), "day button for d1");
    await click(d1Button);
    await waitFor(
      () => normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent) === d1,
      "Chosen day d1"
    );
    await waitFor(() => {
      const table = document.querySelector('table[aria-label="Counts"]');
      const text = table?.textContent ?? "";
      return text.includes("5") && /rightKey/i.test(text);
    }, "counts for d1");
    await act(async () => {
      releaseLateDay!(jsonResponse(makeDayResult(2, d0, { counts: { staleDayKey: 77 } })));
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await settle(30);
    assert.equal(
      normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent),
      d1,
      "chosen day stays d1"
    );
    const countsAfterLateDay = document.querySelector('table[aria-label="Counts"]')?.textContent ?? "";
    assert.ok(/rightKey/i.test(countsAfterLateDay), "counts show the chosen day");
    assert.ok(!countsAfterLateDay.includes("77"), "late day answer is ignored");
    assert.ok(!countsAfterLateDay.includes("staleDayKey"), "late day keys are ignored");
    assert.equal(readAddress().params.get("day"), d1, "address still names day d1");
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("page controls exercise fetch and the address", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, lines: [] });
    const days: BurnDownPoint[] = [
      { date: d0, counts: { open: 18, bugs: 4 }, ideal: 20 },
      { date: d1, counts: { open: 14, bugs: 2 }, ideal: 15 },
      { date: today, counts: { open: 9, bugs: 1 }, ideal: 10 },
      { date: d2, counts: null, ideal: 5 },
    ];
    const backend = createBackend({
      charts: [chartOne],
      days: { "1": days },
      dayResults: {
        [`1:${d0}`]: makeDayResult(1, d0, { counts: { open: 18, bugs: 4 } }),
        [`1:${d1}`]: makeDayResult(1, d1, { counts: { open: 14, bugs: 2 } }),
        [`1:${today}`]: makeDayResult(1, today, { counts: { open: 9, bugs: 1 } }),
      },
    });
    const page = await mountPage("/burndown", React.createElement(BurndownPage));
    await waitFor(() => chartSvg(), "chart on page open");

    // The address is written with the chosen chart and today's date.
    await waitFor(
      () => readAddress().params.get("chart") === "1" && readAddress().params.get("day") === today,
      "address carries chart=1 and today"
    );
    const picker = findControl("Chart")!;
    assert.deepEqual(optionList(picker), [{ text: "Sprint A (Alpha)", value: "1" }]);

    // The Day field is a date input capped at today.
    const dayInput = findControl("Day")!;
    assert.equal(dayInput.tagName, "INPUT");
    assert.equal(dayInput.getAttribute("type"), "date");
    assert.equal(inputValue(dayInput), today);
    assert.equal(dayInput.getAttribute("max"), today);
    assert.equal(normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent), today);
    assert.ok(byRole("img", "Burn down chart") || chartSvg(), "chart renders");
    assert.ok(document.querySelector('svg[role="img"][aria-label="Burn down chart"]'));

    // Changing the Day field updates the address and reads the day route.
    await change(dayInput, d0);
    await waitFor(() => readAddress().params.get("day") === d0, "address day=d0");
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${d0}`).length === 1,
      "day route for d0 from the Day field"
    );

    // Choosing a day by click updates the address and reads the day route.
    await click(await waitFor(() => findButton(`Day ${d1}`), "day button d1"));
    await waitFor(() => readAddress().params.get("day") === d1, "address day=d1");
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${d1}`).length === 1,
      "day route for d1 from a click"
    );

    // Choosing a day by Enter updates the address and reads the day route.
    await pressEnter(await waitFor(() => findButton(`Day ${today}`), "day button today"));
    await waitFor(() => readAddress().params.get("day") === today, "address day=today");
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${today}`).length >= 2,
      "day route for today from Enter"
    );
    assert.equal(normalize(document.querySelector('[aria-label="Chosen day"]')?.textContent), today);

    // Open the new chart form and check every field and control name.
    await click(await waitFor(() => findButton("New chart"), "New chart button"));
    await waitFor(() => findButton("Save chart"), "Save chart button");

    const nameInput = findControl("Name")!;
    const projectSelect = findControl("Project")!;
    const includeMode = findControl("Include mode")!;
    const storySelect = findControl("Story")!;
    const epicSelect = findControl("Epic")!;
    const seedDate = findControl("Seed date")!;
    const startDate = findControl("Start date")!;
    const dueDate = findControl("Due date")!;
    const gateTag = findControl("Gate tag")!;
    const gateSplit = findControl("Gate split tag")!;
    const gateHold = findControl("Gate hold tag")!;
    assert.ok(nameInput && projectSelect && includeMode && storySelect && epicSelect);
    assert.ok(seedDate && startDate && dueDate && gateTag && gateSplit && gateHold);
    assert.equal(projectSelect.tagName, "SELECT");
    assert.equal(includeMode.tagName, "SELECT");
    assert.deepEqual(optionList(includeMode), [
      { text: "All", value: "all" },
      { text: "Any", value: "any" },
    ]);
    assert.ok(optionList(projectSelect).some((opt) => opt.value === "team-1"));
    assert.ok(optionList(projectSelect).some((opt) => opt.value === "team-2"));
    for (const field of [seedDate, startDate, dueDate]) {
      assert.equal(field.getAttribute("type"), "date");
    }
    assert.ok(findGroup("Include tags"), "Include tags group exists");
    assert.ok(findGroup("Exclude tags"), "Exclude tags group exists");
    assert.ok(findGroup("Park tags"), "Park tags group exists");
    assert.ok(findGroup("Lines to draw"), "Lines to draw group exists");
    assert.deepEqual(optionList(storySelect), [
      { text: "None", value: "" },
      { text: "Story One", value: "story-1" },
    ]);
    assert.deepEqual(optionList(epicSelect), [
      { text: "None", value: "" },
      { text: "Epic One", value: "epic-1" },
    ]);
    assert.deepEqual(optionList(gateTag), [
      { text: "None", value: "" },
      { text: "Tag A", value: "tag-a" },
      { text: "Tag B", value: "tag-b" },
      { text: "Tag C", value: "tag-c" },
    ]);
    assert.deepEqual(optionList(gateSplit), optionList(gateTag));
    assert.deepEqual(optionList(gateHold), optionList(gateTag));

    // Fill every field.
    await change(nameInput, "Form check");
    await change(projectSelect, "team-2");
    await waitFor(
      () => optionList(findControl("Story")!).some((opt) => opt.value === "story-2"),
      "Beta stories offered"
    );
    await change(findControl("Project")!, "team-1");
    await waitFor(
      () => optionList(findControl("Story")!).some((opt) => opt.value === "story-1"),
      "Alpha stories offered again"
    );
    await change(findControl("Include mode")!, "any");
    await click(findGroupInput(findGroup("Include tags")!, "Tag A")!);
    await click(findGroupInput(findGroup("Exclude tags")!, "Tag B")!);
    await change(findControl("Epic")!, "epic-1");
    await change(findControl("Story")!, "story-1");
    assert.equal(inputValue(findControl("Epic")!), "", "story choice cleared the epic");
    const newSeed = utcDate(-5);
    const newStart = utcDate(-4);
    const newDue = utcDate(2);
    await change(findControl("Seed date")!, newSeed);
    await change(findControl("Start date")!, newStart);
    await change(findControl("Due date")!, newDue);
    await click(findGroupInput(findGroup("Park tags")!, "Tag B")!);
    await change(findControl("Gate tag")!, "tag-a");
    await change(findControl("Gate split tag")!, "tag-b");
    await change(findControl("Gate hold tag")!, "");

    // Churn rows: add two, set both, remove the first.
    await click(await waitFor(() => findButton("Add churn row"), "Add churn row"));
    await waitFor(() => findControls("Churn tag").length === 1, "first churn row");
    assert.ok(optionList(findControls("Churn tag")[0]).some((opt) => opt.text === "Tag A"));
    assert.ok(optionList(findControls("Churn tag")[0]).some((opt) => opt.text === "Tag B"));
    await change(findControls("Churn tag")[0], "tag-a");
    await change(findControls("Churn label")[0], "first work");
    await click(findButton("Add churn row")!);
    await waitFor(() => findControls("Churn tag").length === 2, "second churn row");
    await change(findControls("Churn tag")[1], "tag-b");
    await change(findControls("Churn label")[1], "removed work");
    const removeButtons = findButtons("Remove churn row");
    assert.equal(removeButtons.length, 2, "remove button per churn row");
    await click(removeButtons[0]);
    await waitFor(() => findControls("Churn tag").length === 1, "churn row removed");
    assert.equal(inputValue(findControls("Churn tag")[0]), "tag-b");
    assert.equal(inputValue(findControls("Churn label")[0]), "removed work");

    // Lines to draw: every agreed key is a checkbox and the ticked ones are sent.
    const linesGroup = findGroup("Lines to draw")!;
    const lineKeys = [
      "open",
      "urgentRaw",
      "urgentReal",
      "highRaw",
      "highReal",
      "bugs",
      "mustFix",
      "gateActive",
      "gateParked",
      "gateSplit",
      "ideal",
    ];
    for (const key of lineKeys) {
      assert.ok(findGroupInput(linesGroup, key), `Lines to draw has ${key}`);
    }
    await click(findGroupInput(linesGroup, "open")!);
    await click(findGroupInput(linesGroup, "ideal")!);

    // Save sends every field in the request body without an id.
    await click(findButton("Save chart")!);
    const createCall = await waitFor(
      () => callsTo(backend, "POST", "/api/burndown/charts")[0],
      "POST for the new chart"
    );
    const body = createCall.body as Record<string, unknown>;
    assert.deepEqual(
      { ...body, epicId: undefined },
      {
        name: "Form check",
        teamId: "team-1",
        includeTagIds: ["tag-a"],
        includeMode: "any",
        excludeTagIds: ["tag-b"],
        storyId: "story-1",
        epicId: undefined,
        seedDate: newSeed,
        startDate: newStart,
        dueDate: newDue,
        parkTagIds: ["tag-b"],
        gateTagId: "tag-a",
        gateSplitTagId: "tag-b",
        gateHoldTagId: "",
        churn: [{ tagId: "tag-b", nature: "removed work" }],
        lines: ["open", "ideal"],
      }
    );
    assert.ok(
      body.epicId === null || body.epicId === "" || body.epicId === undefined,
      "cleared epic is sent as null or empty"
    );

    // Cancel closes the form without sending a request.
    await waitFor(() => !findButton("Save chart"), "form closed after save");
    await click(await waitFor(() => findButton("New chart"), "New chart again"));
    await waitFor(() => findButton("Save chart"), "form open again");
    await click(findButton("Cancel")!);
    await waitFor(() => !findButton("Save chart"), "form closed by Cancel");
    await settle();
    assert.equal(callsTo(backend, "POST", "/api/burndown/charts").length, 1, "Cancel sent no POST");
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("refused delete shows a delete alert, keeps the chart and Retry repeats the delete", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1", lines: ["open"] });
    let refuseDelete = true;
    const backend = createBackend({
      charts: [chartOne],
      days: { "1": [{ date: d0, counts: { open: 4 }, ideal: 4 }] },
      handle: (call) => {
        if (refuseDelete && call.method === "DELETE" && call.path === "/api/burndown/charts/1") {
          return failureResponse(409, "chart is in use");
        }
        return undefined;
      },
    });
    const page = await mountPage("/burndown?chart=1", React.createElement(BurndownPage));
    await waitFor(() => chartSvg(), "chart displayed");
    await click(await waitFor(() => findButton("Delete chart"), "Delete chart button"));
    const dialog = await waitFor(() => document.querySelector('[role="dialog"]'), "confirm dialog");
    const deleteButton = findButtons("Delete").find((el) => dialog.contains(el));
    assert.ok(deleteButton, "confirm dialog Delete button");
    await click(deleteButton!);
    const deleteAlert = await waitFor(
      () => byRole("alert", "Delete chart error"),
      "delete error alert"
    );
    assert.match(deleteAlert.textContent ?? "", /chart is in use/, "alert carries the server message");
    assert.match(deleteAlert.textContent ?? "", /Delete chart/, "alert names the delete");
    assert.ok(chartSvg(), "chart stays displayed after refused delete");
    assert.ok(findControl("Day"), "day controls stay displayed after refused delete");
    assert.ok(!byRole("alert", "Burn down error"), "refused delete is not shown as a data-load failure");
    assert.equal(callsTo(backend, "DELETE", "/api/burndown/charts/1").length, 1);
    refuseDelete = false;
    await click(await waitFor(() => findButton("Retry delete"), "Retry delete button"));
    await waitFor(
      () => callsTo(backend, "DELETE", "/api/burndown/charts/1").length === 2,
      "Retry repeats the delete"
    );
    await waitFor(() => !byRole("alert", "Delete chart error"), "delete alert cleared after Retry");
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("Retry delete repeats the delete of the chart that was refused, not the picked chart", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1", lines: ["open"] });
    const chartTwo = makeChart({ id: 2, name: "Sprint B", teamId: "team-1", lines: ["open"] });
    let refuseDelete = true;
    const backend = createBackend({
      charts: [chartOne, chartTwo],
      days: {
        "1": [{ date: d0, counts: { open: 4 }, ideal: 4 }],
        "2": [{ date: d0, counts: { open: 6 }, ideal: 6 }],
      },
      handle: (call) => {
        if (refuseDelete && call.method === "DELETE" && call.path === "/api/burndown/charts/1") {
          return failureResponse(409, "chart is in use");
        }
        return undefined;
      },
    });
    const page = await mountPage("/burndown?chart=1", React.createElement(BurndownPage));
    await waitFor(() => chartSvg(), "chart displayed");
    await click(await waitFor(() => findButton("Delete chart"), "Delete chart button"));
    const dialog = await waitFor(() => document.querySelector('[role="dialog"]'), "confirm dialog");
    const deleteButton = findButtons("Delete").find((el) => dialog.contains(el));
    assert.ok(deleteButton, "confirm dialog Delete button");
    await click(deleteButton!);
    await waitFor(() => byRole("alert", "Delete chart error"), "delete error alert");
    await change(findControl("Chart")!, "2");
    await waitFor(
      () => callsStarting(backend, "GET", "/api/burndown/days?chart=2").length === 1,
      "chart 2 data requested"
    );
    const alert = await waitFor(() => byRole("alert", "Delete chart error"), "delete alert kept");
    assert.match(alert.textContent ?? "", /Sprint A/, "alert names the chart whose delete failed");
    refuseDelete = false;
    await click(await waitFor(() => findButton("Retry delete"), "Retry delete button"));
    await waitFor(
      () => callsTo(backend, "DELETE", "/api/burndown/charts/1").length === 2,
      "Retry repeated the failed chart's delete"
    );
    assert.equal(
      callsTo(backend, "DELETE", "/api/burndown/charts/2").length,
      0,
      "Retry did not delete the newly picked chart"
    );
    await waitFor(() => !byRole("alert", "Delete chart error"), "delete alert cleared after Retry");
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("failed chart list shows the server message, no empty state and Retry reads the list again", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1" });
    let failChartList = true;
    const backend = createBackend({
      charts: [chartOne],
      handle: (call) => {
        if (failChartList && call.method === "GET" && call.path === "/api/burndown/charts") {
          failChartList = false;
          return failureResponse(500, "chart list broke");
        }
        return undefined;
      },
    });

    const page = await mountPage("/burndown", React.createElement(BurndownPage));
    const errorAlert = await waitFor(
      () => byRole("alert", "Burn down error"),
      "chart list error alert"
    );
    assert.match(errorAlert.textContent ?? "", /chart list broke/, "alert carries the server message");
    assert.ok(
      !(document.body.textContent ?? "").includes("No burn down charts saved yet."),
      "empty state is not shown on a failed chart list"
    );
    const retry = await waitFor(() => findButton("Retry"), "Retry button on chart list failure");
    const listCallsBefore = callsTo(backend, "GET", "/api/burndown/charts").length;
    await click(retry);
    await waitFor(
      () => callsTo(backend, "GET", "/api/burndown/charts").length > listCallsBefore,
      "Retry reads the chart list again"
    );
    await waitFor(() => !byRole("alert", "Burn down error"), "error alert cleared after Retry");
    await waitFor(() => findControl("Chart"), "Chart picker after Retry");
    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});

test("future day param in the address falls back to today", async () => {
  const dom = installDom();
  const originalFetch = globalThis.fetch;
  try {
    const chartOne = makeChart({ id: 1, name: "Sprint A", teamId: "team-1" });
    const backend = createBackend({
      charts: [chartOne],
      days: { "1": [{ date: d0, counts: { open: 4 }, ideal: 4 }] },
      dayResults: { [`1:${today}`]: makeDayResult(1, today, { counts: { open: 4 } }) },
    });

    const page = await mountPage(
      `/burndown?chart=1&day=${d2}`,
      React.createElement(BurndownPage)
    );

    await waitFor(() => readAddress().params.get("day") === today, "address day rewritten to today");
    assert.equal(readAddress().params.get("chart"), "1");
    const dayInput = await waitFor(() => findControl("Day"), "Day input");
    assert.equal(inputValue(dayInput!), today, "Day field shows today");
    await waitFor(
      () => callsStarting(backend, "GET", `/api/burndown?chart=1&asof=${today}`).length === 1,
      "request uses asof=today"
    );

    await unmount(page);
  } finally {
    globalThis.fetch = originalFetch;
    dom.close();
  }
});
