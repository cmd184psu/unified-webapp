// issueFilters.test.ts: what the Issues page asks the server for, and how it remembers the project
// filter. A number or an identifier in the search box is sent as typed; the server ranks it first.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  hasActiveFilter,
  issueQuery,
  loadTeamFilter,
  saveTeamFilter,
  TEAM_FILTER_KEY,
  type FilterState,
} from "./issueFilters";

const none: FilterState = { state: "", tagId: "", teamId: "", q: "", mine: false };

class MemoryStorage {
  private m = new Map<string, string>();
  getItem(k: string) { return this.m.has(k) ? this.m.get(k)! : null; }
  setItem(k: string, v: string) { this.m.set(k, v); }
  removeItem(k: string) { this.m.delete(k); }
}

test("an empty filter asks for everything", () => {
  assert.deepEqual(issueQuery(none), {});
});

test("the project filter is sent as teamId, with the other filters", () => {
  const q = issueQuery({ ...none, state: "backlog", tagId: "t1", teamId: "team-unified", q: "179" });
  assert.deepEqual(q, { state: "backlog", tagId: "t1", teamId: "team-unified", q: "179" });
});

test("search text is trimmed and an empty search is left out", () => {
  assert.equal(issueQuery({ ...none, q: "  unified-179  " }).q, "unified-179");
  assert.equal("q" in issueQuery({ ...none, q: "   " }), false);
});

test("My issues asks for the signed-in user's", () => {
  assert.equal(issueQuery({ ...none, mine: true }).assignee, "me");
});

test("the project filter counts as an active filter, so Clear shows", () => {
  assert.equal(hasActiveFilter(none), false);
  assert.equal(hasActiveFilter({ ...none, teamId: "x" }), true);
  assert.equal(hasActiveFilter({ ...none, q: "x" }), true);
  assert.equal(hasActiveFilter({ ...none, state: "done" }), true);
  assert.equal(hasActiveFilter({ ...none, tagId: "t" }), true);
});

test("the chosen project is remembered between visits", () => {
  const s = new MemoryStorage();
  const teams = [{ id: "a" }, { id: "b" }];
  assert.equal(loadTeamFilter(s, teams), "", "nothing chosen yet");
  saveTeamFilter(s, "b");
  assert.equal(s.getItem(TEAM_FILTER_KEY), "b");
  assert.equal(loadTeamFilter(s, teams), "b");
});

test("a remembered project that no longer exists is forgotten", () => {
  const s = new MemoryStorage();
  saveTeamFilter(s, "gone");
  assert.equal(loadTeamFilter(s, [{ id: "a" }]), "");
});

test("choosing all projects clears the memory", () => {
  const s = new MemoryStorage();
  saveTeamFilter(s, "a");
  saveTeamFilter(s, "");
  assert.equal(s.getItem(TEAM_FILTER_KEY), null);
});

test("a storage that throws never breaks the page", () => {
  const broken = { getItem() { throw new Error("denied"); }, setItem() { throw new Error("denied"); }, removeItem() { throw new Error("denied"); } };
  assert.equal(loadTeamFilter(broken, [{ id: "a" }]), "");
  assert.doesNotThrow(() => saveTeamFilter(broken, "a"));
});
