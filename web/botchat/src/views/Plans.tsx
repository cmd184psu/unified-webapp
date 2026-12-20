import type { ReactNode } from "react";
import { useCallback, useEffect, useState } from "react";
import { fetchPlanTasks, fetchPlans } from "../api/client";
import type { Plan, Task } from "../api/types";
import { formatTimestamp } from "../util/format";

type Column = {
  key: string;
  title: string;
  states: string[];
};

// The plan board follows the plan-managed lifecycle (draft → ready → claim →
// working → review → accepted). Terminal tasks (closed/cancelled) drop off.
const COLUMNS: Column[] = [
  { key: "draft", title: "Draft", states: ["draft"] },
  { key: "ready", title: "Ready", states: ["ready"] },
  {
    key: "inflight",
    title: "In Flight",
    states: ["acknowledged", "working", "blocked", "rework"],
  },
  { key: "review", title: "Review", states: ["done"] },
  { key: "accepted", title: "Accepted", states: ["accepted"] },
  { key: "deferred", title: "Deferred", states: ["deferred"] },
];

function stateColumn(state: string): string | null {
  for (const col of COLUMNS) {
    if (col.states.includes(state)) return col.key;
  }
  return null;
}

function PlanTaskCard({
  task,
  active,
  onSelect,
}: {
  task: Task;
  active: boolean;
  onSelect: (t: Task) => void;
}) {
  const blocked = (task.depsPending?.length ?? 0) > 0;
  return (
    <button
      type="button"
      className={`dash-card plan-card${active ? " selected" : ""}`}
      onClick={() => onSelect(task)}
    >
      <div className="dash-card-head">
        <span className="mono">{task.id}</span>
        {blocked ? <span className="badge unknown">deps</span> : null}
        {task.revisionPending ? (
          <span className="badge pending">revised</span>
        ) : null}
        {task.state === "deferred" ? (
          <span className="badge unknown">deferred</span>
        ) : null}
        {task.state === "blocked" && task.answer ? (
          <span className="badge info">answered</span>
        ) : null}
        {task.assignee ? (
          <span className="badge info">@{task.assignee}</span>
        ) : task.state === "ready" ? (
          <span className="badge count">open</span>
        ) : null}
      </div>
      <div className="dash-card-title">{task.title}</div>
      {task.state === "accepted" ? (
        <div className="dash-card-note">
          waiting for @{task.creator ?? "creator"} to close
        </div>
      ) : null}
      {task.capabilities && task.capabilities.length > 0 ? (
        <div className="plan-card-caps">
          {task.capabilities.map((c) => (
            <span key={c} className="badge count">
              {c}
            </span>
          ))}
        </div>
      ) : null}
    </button>
  );
}

function Field({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="plan-field">
      <span className="plan-field-label">{label}</span>
      <span className="plan-field-value">{children}</span>
    </div>
  );
}

function TaskDetail({ task }: { task: Task }) {
  return (
    <div className="plan-detail">
      <div className="plan-detail-head">
        <span className="mono">{task.id}</span>
        <span className="badge count">{task.state}</span>
        {task.revisionPending ? (
          <span className="badge pending">revision pending</span>
        ) : null}
        <span className="spacer" />
        <span className="plan-detail-updated">
          updated {formatTimestamp(task.updatedAt)}
        </span>
      </div>
      <h3 className="plan-detail-title">{task.title}</h3>
      {task.objective ? (
        <p className="plan-detail-objective">{task.objective}</p>
      ) : null}

      <div className="plan-detail-fields">
        <Field label="Assignee">
          {task.assignee ? `@${task.assignee}` : "(open)"}
        </Field>
        {task.claimedBy ? (
          <Field label="Claimed by">
            @{task.claimedBy}
            {task.claimedAt ? ` · ${formatTimestamp(task.claimedAt)}` : ""}
          </Field>
        ) : null}
        {task.creator ? (
          <Field label="Creator">@{task.creator}</Field>
        ) : null}
        {task.acceptanceCriteria ? (
          <Field label="Acceptance">{task.acceptanceCriteria}</Field>
        ) : null}
        {task.exclusions ? (
          <Field label="Exclusions">{task.exclusions}</Field>
        ) : null}
        {task.dependsOn && task.dependsOn.length > 0 ? (
          <Field label="Depends on">
            {task.dependsOn.map((d) => (
              <span
                key={d}
                className={`badge ${task.depsPending?.includes(d) ? "unknown" : "ok"}`}
              >
                {d}
              </span>
            ))}
          </Field>
        ) : null}
        {task.capabilities && task.capabilities.length > 0 ? (
          <Field label="Capabilities">
            {task.capabilities.map((c) => (
              <span key={c} className="badge count">
                {c}
              </span>
            ))}
          </Field>
        ) : null}
        {task.state === "blocked" && task.blocker ? (
          <Field label="Blocker">{task.blocker}</Field>
        ) : null}
        {task.waitingOn ? (
          <Field label="Waiting on">{task.waitingOn}</Field>
        ) : null}
        {task.answer ? (
          <Field label="Answer">
            {task.answer}
            {task.answeredBy ? ` (by @${task.answeredBy})` : ""}
          </Field>
        ) : null}
        {task.state === "accepted" ? (
          <Field label="Next action">
            waiting for @{task.creator ?? "creator"} to close
          </Field>
        ) : null}
        {task.tests ? <Field label="Tests">{task.tests}</Field> : null}
        {task.deploymentTarget ? (
          <Field label="Deploy">{task.deploymentTarget}</Field>
        ) : null}
        {task.changedFiles && task.changedFiles.length > 0 ? (
          <Field label="Changed files">{task.changedFiles.join(", ")}</Field>
        ) : null}
        {task.evidenceIds && task.evidenceIds.length > 0 ? (
          <Field label="Evidence">{task.evidenceIds.join(", ")}</Field>
        ) : null}
        {task.limitations ? (
          <Field label="Limitations">{task.limitations}</Field>
        ) : null}
        <Field label="Attempt">#{task.attempt}</Field>
      </div>
    </div>
  );
}

export function Plans() {
  const [plans, setPlans] = useState<Plan[] | null>(null);
  const [selectedPlan, setSelectedPlan] = useState<string | null>(null);
  const [tasks, setTasks] = useState<Task[]>([]);
  const [selectedTask, setSelectedTask] = useState<string | null>(null);
  const [filterAssignee, setFilterAssignee] = useState<string>("");
  const [filterCapability, setFilterCapability] = useState<string>("");
  const [error, setError] = useState<string | null>(null);

  const loadPlans = useCallback(async () => {
    try {
      const p = await fetchPlans();
      setPlans(p);
      setError(null);
      setSelectedPlan((cur) => cur ?? (p.length > 0 ? p[0].id : null));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load plans");
    }
  }, []);

  const loadTasks = useCallback(async (planId: string) => {
    try {
      const t = await fetchPlanTasks(planId);
      setTasks(t);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load plan tasks");
    }
  }, []);

  useEffect(() => {
    void loadPlans();
    const id = setInterval(() => void loadPlans(), 5000);
    return () => clearInterval(id);
  }, [loadPlans]);

  useEffect(() => {
    if (!selectedPlan) {
      setTasks([]);
      return;
    }
    void loadTasks(selectedPlan);
    const id = setInterval(() => void loadTasks(selectedPlan), 5000);
    return () => clearInterval(id);
  }, [selectedPlan, loadTasks]);

  const plan = plans?.find((p) => p.id === selectedPlan) ?? null;
  const detail = tasks.find((t) => t.id === selectedTask) ?? null;

  const assigneeOptions = Array.from(
    new Set(tasks.map((t) => t.assignee).filter((a): a is string => !!a)),
  ).sort();
  const capabilityOptions = Array.from(
    new Set(tasks.flatMap((t) => t.capabilities ?? [])),
  ).sort();

  const visibleTasks = tasks.filter((t) => {
    if (filterAssignee && t.assignee !== filterAssignee) return false;
    if (filterCapability && !(t.capabilities ?? []).includes(filterCapability))
      return false;
    return true;
  });

  return (
    <section className="plans-view">
      <div className="toolbar">
        <h2 className="section-title">Plans &amp; work queues</h2>
        {plans && plans.length > 0 ? (
          <select
            className="input plan-select"
            value={selectedPlan ?? ""}
            onChange={(e) => {
              setSelectedPlan(e.target.value);
              setSelectedTask(null);
            }}
          >
            {plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.title} ({p.status})
              </option>
            ))}
          </select>
        ) : null}
        {assigneeOptions.length > 0 ? (
          <select
            className="input plan-filter"
            value={filterAssignee}
            onChange={(e) => setFilterAssignee(e.target.value)}
          >
            <option value="">All assignees</option>
            {assigneeOptions.map((a) => (
              <option key={a} value={a}>
                @{a}
              </option>
            ))}
          </select>
        ) : null}
        {capabilityOptions.length > 0 ? (
          <select
            className="input plan-filter"
            value={filterCapability}
            onChange={(e) => setFilterCapability(e.target.value)}
          >
            <option value="">All capabilities</option>
            {capabilityOptions.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        ) : null}
        <span className="spacer" />
        <button
          className="btn ghost"
          type="button"
          onClick={() => {
            void loadPlans();
            if (selectedPlan) void loadTasks(selectedPlan);
          }}
        >
          Refresh
        </button>
      </div>

      {error && <div className="error">{error}</div>}

      {plans === null ? (
        <div className="empty">Loading plans…</div>
      ) : plans.length === 0 ? (
        <div className="empty">
          No plans yet. A planner creates one with{" "}
          <code>POST /api/v1/plans</code>.
        </div>
      ) : (
        <>
          {plan ? (
            <p className="muted">
              {plan.objective ? `${plan.objective} · ` : ""}
              rev {plan.revision} · planner{" "}
              {plan.planner ? `@${plan.planner}` : "(none)"} · max concurrent{" "}
              {plan.maxConcurrentActive || 1}
            </p>
          ) : null}
          <div className="plan-layout">
            <div className="dash-board plan-board">
              {COLUMNS.map((col) => {
                const items = visibleTasks.filter(
                  (t) => stateColumn(t.state) === col.key,
                );
                return (
                  <div key={col.key} className="dash-column">
                    <div className="dash-column-head">
                      {col.title}
                      <span className="badge count">{items.length}</span>
                    </div>
                    {items.length === 0 ? (
                      <div className="dash-column-empty">—</div>
                    ) : (
                      items.map((t) => (
                        <PlanTaskCard
                          key={t.id}
                          task={t}
                          active={t.id === selectedTask}
                          onSelect={(tk) => setSelectedTask(tk.id)}
                        />
                      ))
                    )}
                  </div>
                );
              })}
            </div>
            {detail ? (
              <TaskDetail task={detail} />
            ) : (
              <div className="plan-detail plan-detail-empty">
                Select a task to see its full specification.
              </div>
            )}
          </div>
        </>
      )}
    </section>
  );
}
