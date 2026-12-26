// ProjectsPage tests: the skip weekends box shows the saved value, PATCHes
// skipWeekends through /api/teams/{id}, and shows a failed save.
import { test } from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import * as React from "react";
import { createRoot } from "react-dom/client";
import { DataProvider } from "../DataContext";
import { ProjectsPage } from "./ProjectsPage";

interface TeamJson {
  id: string;
  key: string;
  name: string;
  color: string;
  skipWeekends: boolean;
}

interface PatchCall {
  method: string;
  path: string;
  body: unknown;
}

interface FakeWindow {
  document: Document;
  navigator: Navigator;
  HTMLElement: typeof HTMLElement;
  close: () => void;
}

interface JsdomConstructor {
  new (html: string, options?: { url?: string }): { window: FakeWindow };
}

function jsonResponse(body: unknown): Response {
  return {
    ok: true,
    status: 200,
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

function installDom(): { close: () => void } {
  // Load jsdom at run time: bundling it warns about its optional sync worker.
  const requireFromRoot = createRequire(`${process.cwd()}/package.json`);
  const { JSDOM } = requireFromRoot("jsdom") as { JSDOM: JsdomConstructor };
  const dom = new JSDOM(
    '<!doctype html><html><body><div id="root"></div></body></html>',
    { url: "http://localhost/" }
  );
  Object.defineProperty(globalThis, "window", { value: dom.window, configurable: true });
  Object.defineProperty(globalThis, "document", { value: dom.window.document, configurable: true });
  Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
  Object.defineProperty(globalThis, "HTMLElement", { value: dom.window.HTMLElement, configurable: true });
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
  return { close: () => dom.window.close() };
}

test("skip weekends box sends the change and shows a failure", async () => {
  const dom = installDom();
  const act = React.act;

  let team: TeamJson = {
    id: "team-1",
    key: "ALP",
    name: "Alpha",
    color: "#5e6ad2",
    skipWeekends: false,
  };
  const patches: PatchCall[] = [];
  let failNextPatch = false;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url === "/api/bootstrap") {
      return jsonResponse({ teams: [team], users: [], tags: [], states: [] });
    }
    if (url === "/api/auth/whoami") {
      return jsonResponse({ authenticated: false, method: "", identity: "" });
    }
    if (url === "/api/teams/team-1" && method === "PATCH") {
      const body = JSON.parse(String(init?.body)) as { skipWeekends: boolean };
      patches.push({ method, path: url, body });
      if (failNextPatch) {
        failNextPatch = false;
        return failureResponse(500, "server said no");
      }
      team = { ...team, skipWeekends: body.skipWeekends };
      return jsonResponse(team);
    }
    throw new Error(`unexpected fetch ${method} ${url}`);
  }) as typeof fetch;

  const root = createRoot(document.getElementById("root") as HTMLElement);
  try {
    await act(async () => {
      root.render(
        React.createElement(DataProvider, {
          children: React.createElement(ProjectsPage),
        })
      );
    });

    const boxName = "Skip weekends in burn down for Alpha";
    const findBox = (): HTMLInputElement | null =>
      document.querySelector(`input[type="checkbox"][aria-label="${boxName}"]`);
    for (let i = 0; i < 100 && !findBox(); i++) {
      await act(async () => {
        await new Promise((r) => setTimeout(r, 10));
      });
    }
    const box = findBox();
    if (!box) throw new Error("skip weekends box is shown");
    assert.equal(box.checked, false, "box shows the saved false value");

    await act(async () => {
      box.click();
    });
    for (let i = 0; i < 100 && patches.length < 1; i++) {
      await act(async () => {
        await new Promise((r) => setTimeout(r, 10));
      });
    }
    assert.equal(patches.length, 1, "toggling sends one PATCH");
    assert.deepEqual(patches[0], {
      method: "PATCH",
      path: "/api/teams/team-1",
      body: { skipWeekends: true },
    });
    for (let i = 0; i < 100 && !findBox()?.checked; i++) {
      await act(async () => {
        await new Promise((r) => setTimeout(r, 10));
      });
    }
    assert.equal(findBox()?.checked, true, "box shows the saved true value");

    failNextPatch = true;
    await act(async () => {
      findBox()?.click();
    });
    const findAlert = (): Element | null =>
      document.querySelector(
        '[role="alert"][aria-label="Skip weekends error for Alpha"]'
      );
    for (let i = 0; i < 100 && !findAlert(); i++) {
      await act(async () => {
        await new Promise((r) => setTimeout(r, 10));
      });
    }
    const alert = findAlert();
    if (!alert) throw new Error("a failed save shows an alert");
    assert.match(alert.textContent ?? "", /server said no/, "alert contains the server message");
    assert.equal(patches.length, 2, "the failed toggle sent a second PATCH");
    assert.deepEqual(patches[1]?.body, { skipWeekends: false });
  } finally {
    await act(async () => {
      root.unmount();
    });
    globalThis.fetch = originalFetch;
    dom.close();
  }
});
