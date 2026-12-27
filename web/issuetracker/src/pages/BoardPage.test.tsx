// BoardPage tests: a canceled issue is labelled Canceled and sits in the
// Canceled column, which comes after Completed.
import { test } from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import type { Issue } from "../types";
import { DataProvider } from "../DataContext";
import { BoardPage } from "./BoardPage";

function issue(over: Partial<Issue>): Issue {
  return {
    id: "i1",
    identifier: "WEB-1",
    teamId: "team-1",
    teamKey: "WEB",
    storyId: null,
    number: 1,
    title: "Done work",
    description: "",
    kind: "feature",
    state: "completed",
    priority: 0,
    assigneeId: null,
    assignee: null,
    reporterId: null,
    reporter: null,
    sortOrder: 0,
    tags: [],
    relations: [],
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...over,
  };
}

function jsonResponse(body: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify(body),
    json: async () => body,
  } as unknown as Response;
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

test("canceled issue is labelled Canceled and sits in the Canceled column", async () => {
  const dom = installDom();
  const act = React.act;

  const completed = issue({ id: "i1", identifier: "WEB-1", number: 1, title: "Done work", state: "completed" });
  const canceled = issue({ id: "i2", identifier: "WEB-2", number: 2, title: "Dropped work", state: "canceled" });
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url === "/api/bootstrap") {
      return jsonResponse({
        teams: [{ id: "team-1", key: "WEB", name: "Web", color: "#5e6ad2", skipWeekends: false }],
        users: [],
        tags: [],
        states: [],
      });
    }
    if (url === "/api/auth/whoami") {
      return jsonResponse({ authenticated: false, method: "", identity: "" });
    }
    if (url.startsWith("/api/issues") && method === "GET") {
      return jsonResponse([completed, canceled]);
    }
    throw new Error(`unexpected fetch ${method} ${url}`);
  }) as typeof fetch;

  const root = createRoot(document.getElementById("root") as HTMLElement);
  try {
    await act(async () => {
      root.render(
        React.createElement(MemoryRouter, {
          initialEntries: ["/board"],
          children: React.createElement(DataProvider, {
            children: React.createElement(BoardPage),
          }),
        })
      );
    });

    for (let i = 0; i < 100 && document.querySelectorAll(".board-col").length === 0; i++) {
      await act(async () => {
        await new Promise((r) => setTimeout(r, 10));
      });
    }
    const columns = Array.from(document.querySelectorAll(".board-col"));
    const headers = columns.map((col) => {
      const header = col.querySelector(".board-col-header");
      const count = header?.querySelector(".gcount");
      const text = header?.textContent ?? "";
      return text.replace(count?.textContent ?? "", "").trim();
    });
    const completedAt = headers.indexOf("Completed");
    const canceledAt = headers.indexOf("Canceled");
    assert.notEqual(completedAt, -1, "there is a Completed column");
    assert.equal(canceledAt, completedAt + 1, "Canceled column comes after Completed");
    assert.equal(headers.filter((h) => h === "Canceled").length, 1, "there is one Canceled column");

    const canceledCol = columns[canceledAt];
    const completedCol = columns[completedAt];
    assert.match(canceledCol.textContent ?? "", /WEB-2/, "canceled issue is in the Canceled column");
    assert.match(canceledCol.textContent ?? "", /Dropped work/, "canceled issue title is in the Canceled column");
    assert.match(completedCol.textContent ?? "", /WEB-1/, "completed issue is in the Completed column");
    assert.doesNotMatch(completedCol.textContent ?? "", /WEB-2/, "canceled issue is not in Completed");
    columns.forEach((col, index) => {
      if (index === canceledAt) return;
      assert.doesNotMatch(col.textContent ?? "", /WEB-2/, "canceled issue appears only in the Canceled column");
    });
  } finally {
    await act(async () => {
      root.unmount();
    });
    globalThis.fetch = originalFetch;
    dom.close();
  }
});
