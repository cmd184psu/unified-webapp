// api.test.ts: the state canceled is known to the page, and the burndown
// methods send the right method, path and body to the server.
import { test } from "node:test";
import assert from "node:assert/strict";
import { STATES, STATE_COLORS, STATE_LABELS } from "./types";
import { api } from "./api";

test("canceled is a state after completed, labelled Canceled with a color", () => {
  const completedAt = STATES.indexOf("completed");
  assert.notEqual(completedAt, -1, "completed is in STATES");
  assert.equal(STATES[completedAt + 1], "canceled");
  assert.equal(STATE_LABELS.canceled, "Canceled");
  assert.equal(typeof STATE_COLORS.canceled, "string");
  assert.ok(STATE_COLORS.canceled.length > 0);
});

interface Call {
  method: string;
  path: string;
  body: unknown;
}

function recordCall(calls: Call[], input: string, init?: RequestInit): Response {
  calls.push({
    method: init?.method ?? "GET",
    path: String(input),
    body: init?.body ? JSON.parse(String(init.body)) : undefined,
  });
  return {
    ok: true,
    status: 200,
    text: async () => "",
    json: async () => ({}),
  } as unknown as Response;
}

test("burndown api methods call the burndown routes", async () => {
  const calls: Call[] = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: string, init?: RequestInit) =>
    recordCall(calls, input, init)) as unknown as typeof fetch;

  const body = { name: "Sprint 1" };
  try {
    await api.listBurnDownCharts();
    await api.createBurnDownChart(body);
    await api.updateBurnDownChart(7, body);
    await api.deleteBurnDownChart(7);
    await api.getBurnDown(7, "2026-12-25");
    await api.getBurnDownDays(7);
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.deepEqual(calls[0], {
    method: "GET",
    path: "/api/burndown/charts",
    body: undefined,
  });
  assert.deepEqual(calls[1], {
    method: "POST",
    path: "/api/burndown/charts",
    body,
  });
  assert.deepEqual(calls[2], {
    method: "PUT",
    path: "/api/burndown/charts/7",
    body,
  });
  assert.deepEqual(calls[3], {
    method: "DELETE",
    path: "/api/burndown/charts/7",
    body: undefined,
  });
  assert.deepEqual(calls[4], {
    method: "GET",
    path: "/api/burndown?chart=7&asof=2026-12-25",
    body: undefined,
  });
  assert.deepEqual(calls[5], {
    method: "GET",
    path: "/api/burndown/days?chart=7",
    body: undefined,
  });
});
