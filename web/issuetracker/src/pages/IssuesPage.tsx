import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api";
import { useData } from "../DataContext";
import { IssueRow } from "../components/IssueRow";
import { IssueModal } from "../components/IssueModal";
import {
  hasActiveFilter,
  issueQuery,
  loadTeamFilter,
  saveTeamFilter,
} from "../issueFilters";
import {
  STATES,
  STATE_LABELS,
  type Issue,
  type State,
} from "../types";

// SEARCH_DELAY_MS waits for a pause in typing before asking the server.
const SEARCH_DELAY_MS = 200;

export function IssuesPage({
  mine = false,
  title = "Issues",
}: {
  mine?: boolean;
  title?: string;
}) {
  const { tags, teams, loading: dataLoading } = useData();
  const [issues, setIssues] = useState<Issue[]>([]);
  const [loading, setLoading] = useState(true);
  const [stateFilter, setStateFilter] = useState<string>("");
  const [tagFilter, setTagFilter] = useState<string>("");
  const [teamFilter, setTeamFilter] = useState<string>("");
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [restored, setRestored] = useState(false);
  const [showModal, setShowModal] = useState(false);
  const latest = useRef(0);

  // The project chosen last time comes back once the teams are known.
  useEffect(() => {
    if (dataLoading || restored) return;
    setTeamFilter(loadTeamFilter(window.localStorage, teams));
    setRestored(true);
  }, [dataLoading, restored, teams]);

  // Typing is sent to the server after a short pause.
  useEffect(() => {
    const t = window.setTimeout(() => setQuery(search), SEARCH_DELAY_MS);
    return () => window.clearTimeout(t);
  }, [search]);

  const load = () => {
    if (!restored) return;
    const mySeq = ++latest.current;
    setLoading(true);
    api
      .listIssues(
        issueQuery({ state: stateFilter, tagId: tagFilter, teamId: teamFilter, q: query, mine }),
      )
      .then((list) => {
        // An older answer arriving late must not replace a newer one.
        if (mySeq === latest.current) setIssues(list);
      })
      .finally(() => {
        if (mySeq === latest.current) setLoading(false);
      });
  };

  useEffect(load, [restored, stateFilter, tagFilter, teamFilter, query, mine]);

  const chooseTeam = (id: string) => {
    setTeamFilter(id);
    saveTeamFilter(window.localStorage, id);
  };
  const searching = query.trim() !== "";
  const filtered = hasActiveFilter({ state: stateFilter, tagId: tagFilter, teamId: teamFilter, q: search, mine });

  const grouped = useMemo(() => {
    const m = new Map<State, Issue[]>();
    STATES.forEach((s) => m.set(s, []));
    for (const i of issues) m.get(i.state)?.push(i);
    return m;
  }, [issues]);

  return (
    <>
      <div className="topbar">
        <h1>{title}</h1>
        <span style={{ color: "var(--color-text-faint)" }}>{issues.length}</span>
        <div className="spacer" />
        <button className="btn primary" onClick={() => setShowModal(true)}>
          + New issue
        </button>
      </div>

      <div className="filterbar">
        <input
          className="search"
          placeholder="Search issues, or type a number like 179…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <select
          aria-label="Project"
          value={teamFilter}
          onChange={(e) => chooseTeam(e.target.value)}
        >
          <option value="">All projects</option>
          {teams.map((t) => (
            <option key={t.id} value={t.id}>
              {t.key} · {t.name}
            </option>
          ))}
        </select>
        <select
          value={stateFilter}
          onChange={(e) => setStateFilter(e.target.value)}
        >
          <option value="">All states</option>
          {STATES.map((s) => (
            <option key={s} value={s}>
              {STATE_LABELS[s]}
            </option>
          ))}
        </select>
        <select value={tagFilter} onChange={(e) => setTagFilter(e.target.value)}>
          <option value="">All tags</option>
          {tags.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
        {filtered && (
          <button
            className="btn ghost"
            onClick={() => {
              setStateFilter("");
              setTagFilter("");
              chooseTeam("");
              setSearch("");
            }}
          >
            Clear
          </button>
        )}
      </div>

      <div className="content">
        {loading ? (
          <div className="loading">Loading…</div>
        ) : issues.length === 0 ? (
          <div className="empty">No issues match these filters.</div>
        ) : searching ? (
          // A search shows the server's order, best match first, not grouped by state.
          <div>
            <div className="issue-group-header">
              Results
              <span className="gcount">{issues.length}</span>
            </div>
            {issues.map((i) => (
              <IssueRow key={i.id} issue={i} />
            ))}
          </div>
        ) : (
          STATES.map((s) => {
            const list = grouped.get(s) ?? [];
            if (list.length === 0) return null;
            return (
              <div key={s}>
                <div className="issue-group-header">
                  {STATE_LABELS[s]}
                  <span className="gcount">{list.length}</span>
                </div>
                {list.map((i) => (
                  <IssueRow key={i.id} issue={i} />
                ))}
              </div>
            );
          })
        )}
      </div>

      {showModal && (
        <IssueModal
          onClose={() => setShowModal(false)}
          onSaved={() => load()}
        />
      )}
    </>
  );
}
