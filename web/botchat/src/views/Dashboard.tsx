import { useCallback, useEffect, useState } from "react";
import { fetchTasks } from "../api/client";
import type { Task } from "../api/types";
import { formatRelative, formatTimestamp } from "../util/format";

type Column = {
  key: string;
  title: string;
};

const COLUMNS: Column[] = [
  { key: "active", title: "Active" },
  { key: "waiting_for_agent", title: "Waiting for Agent" },
  { key: "waiting_for_coordinator", title: "Waiting for Coordinator" },
  { key: "blocked", title: "Blocked" },
  { key: "done_awaiting_review", title: "Done — Awaiting Review" },
  { key: "deferred", title: "Deferred" },
];

function TaskCard({ task }: { task: Task }) {
  const updatedRel = formatRelative(task.updatedAt);
  const updatedAbs = formatTimestamp(task.updatedAt);
  return (
    <div className="dash-card">
      <div className="dash-card-head">
        <span className="mono">{task.id}</span>
        {task.ackOverdue ? (
          <span className="badge unknown">ack overdue</span>
        ) : null}
        {task.state === "blocked" && task.answer ? (
          <span className="badge info" title={`answered by ${task.answeredBy ?? "?"}`}>
            answer received
          </span>
        ) : null}
      </div>
      <div className="dash-card-title">{task.title}</div>
      <div className="dash-card-meta">
        <span>{task.assignee ? `@${task.assignee}` : "(unassigned)"}</span>
        <span className="muted" title={updatedAbs}>{updatedRel}</span>
      </div>
      {task.state === "blocked" && task.waitingOn ? (
        <div className="dash-card-note">
          {task.answer ? (
            <>answered by {task.answeredBy ?? "?"} — resume &amp; start</>
          ) : (
            <>waiting on {task.waitingOn}</>
          )}
        </div>
      ) : null}
      {task.state === "accepted" ? (
        <div className="dash-card-note">
          waiting for {task.creator ?? "creator"} to close
        </div>
      ) : null}
      {task.state === "done" && task.deploymentTarget ? (
        <div className="dash-card-note">deploy: {task.deploymentTarget}</div>
      ) : null}
      {task.evidenceIds && task.evidenceIds.length > 0 ? (
        <div className="dash-card-note">
          evidence: {task.evidenceIds.join(", ")}
        </div>
      ) : null}
      {task.depsPending && task.depsPending.length > 0 ? (
        <div className="dash-card-note">
          blocked by: {task.depsPending.join(", ")}
        </div>
      ) : null}
    </div>
  );
}

export function Dashboard() {
  const [tasks, setTasks] = useState<Task[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const t = await fetchTasks();
      setTasks(t);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load tasks");
    }
  }, []);

  useEffect(() => {
    void load();
    const id = setInterval(() => void load(), 5000);
    return () => clearInterval(id);
  }, [load]);

  const live = (tasks ?? []).filter((t) => t.column);

  return (
    <section className="dashboard-view">
      <div className="toolbar">
        <h2 className="section-title">Operator dashboard</h2>
        <span className="spacer" />
        <button className="btn ghost" type="button" onClick={() => void load()}>
          Refresh
        </button>
      </div>
      <p className="muted">
        Live tasks grouped by who holds the ball. Closed and cancelled tasks
        drop off the board (their archival summary is retained in the room
        transcript on close).
      </p>

      {error && <div className="error">{error}</div>}

      {tasks === null ? (
        <div className="empty">Loading tasks…</div>
      ) : live.length === 0 ? (
        <div className="empty">No live tasks.</div>
      ) : (
        <div className="dash-board">
          {COLUMNS.map((col) => {
            const items = live.filter((t) => t.column === col.key);
            return (
              <div key={col.key} className="dash-column">
                <div className="dash-column-head">
                  {col.title}
                  <span className="badge count">{items.length}</span>
                </div>
                {items.length === 0 ? (
                  <div className="dash-column-empty">—</div>
                ) : (
                  items.map((t) => <TaskCard key={t.id} task={t} />)
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
