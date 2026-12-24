// issueFilters.ts: the Issues page's filters. What it asks the server for, and the project filter it
// remembers. A "project" here is a team: UNIFIED, FS3, GHIDRA.
import type { IssueQuery } from "./api";

export interface FilterState {
  state: string;
  tagId: string;
  teamId: string;
  q: string;
  mine: boolean;
}

export const TEAM_FILTER_KEY = "issuetracker.project";

type KeyValueStore = Pick<Storage, "getItem" | "setItem" | "removeItem">;

/** issueQuery turns the filters into the query the server takes. Empty filters are left out. */
export function issueQuery(f: FilterState): IssueQuery {
  const q = f.q.trim();
  const out: IssueQuery = {};
  if (f.state) out.state = f.state;
  if (f.tagId) out.tagId = f.tagId;
  if (f.teamId) out.teamId = f.teamId;
  if (q) out.q = q;
  if (f.mine) out.assignee = "me";
  return out;
}

/** hasActiveFilter says whether anything narrows the list, so the page can offer Clear. */
export function hasActiveFilter(f: FilterState): boolean {
  return Boolean(f.state || f.tagId || f.teamId || f.q.trim());
}

/** loadTeamFilter returns the project chosen last time, if it still exists, else "". */
export function loadTeamFilter(storage: KeyValueStore, teams: { id: string }[]): string {
  try {
    const id = storage.getItem(TEAM_FILTER_KEY) ?? "";
    return id && teams.some((t) => t.id === id) ? id : "";
  } catch {
    return "";
  }
}

/** saveTeamFilter remembers the chosen project; choosing all projects forgets it. */
export function saveTeamFilter(storage: KeyValueStore, teamId: string): void {
  try {
    if (teamId) storage.setItem(TEAM_FILTER_KEY, teamId);
    else storage.removeItem(TEAM_FILTER_KEY);
  } catch {
    /* a blocked storage only means the choice is not remembered */
  }
}
