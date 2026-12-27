import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { confirmDialog } from "@shared";
import { api } from "../api";
import { useData } from "../DataContext";
import {
  chartGeometry,
  scalePosition,
  type ChartGeometry,
} from "../burndownChart";
import { BurndownChartForm } from "../components/BurndownChartForm";
import type {
  BurnDownChart,
  BurnDownDayResult,
  BurnDownIssueRef,
  BurnDownPoint,
  Epic,
  Story,
  Tag,
} from "../types";

const BURNDOWN_PAGE_LINE_COLORS: Record<string, string> = {
  open: "#5e6ad2",
  urgentRaw: "#eb5757",
  urgentReal: "#f2994a",
  highRaw: "#f2c94c",
  highReal: "#26a69a",
  bugs: "#bb6bd9",
  mustFix: "#ec4899",
  gateActive: "#5cb85c",
  gateParked: "#95a2b3",
  gateSplit: "#2d9cdb",
  ideal: "#6b7280",
};

const BURNDOWN_PAGE_FALLBACK_COLORS = [
  "#5e6ad2",
  "#eb5757",
  "#f2994a",
  "#f2c94c",
  "#26a69a",
  "#bb6bd9",
  "#ec4899",
  "#5cb85c",
  "#2d9cdb",
];

function burndownPageColor(key: string, index: number): string {
  return (
    BURNDOWN_PAGE_LINE_COLORS[key] ??
    BURNDOWN_PAGE_FALLBACK_COLORS[index % BURNDOWN_PAGE_FALLBACK_COLORS.length]
  );
}

function burndownPageTodayUtc(): string {
  return new Date().toISOString().slice(0, 10);
}

function burndownPageError(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function burndownPageLineKeys(geometry: ChartGeometry): string[] {
  const keys = geometry.lines.map((line) => line.key);
  if (geometry.ideal !== null) keys.push("ideal");
  return keys;
}

function burndownPagePolyline(points: { x: number; y: number }[]): string {
  return points.map((point) => `${point.x},${point.y}`).join(" ");
}

function burndownPageDayValuesText(
  geometry: ChartGeometry,
  points: BurnDownPoint[],
  day: string
): string {
  const point = points.find((item) => item.date === day);
  if (!point) return day;
  const parts: string[] = [day];
  for (const line of geometry.lines) {
    const value = point.counts === null ? undefined : point.counts[line.key];
    if (value !== undefined) parts.push(`${line.key} ${value}`);
  }
  if (point.ideal !== null) parts.push(`ideal ${point.ideal}`);
  return parts.join(" ");
}

function BurndownPageChart({
  geometry,
  points,
  today,
  shownDay,
  onHover,
  onChoose,
}: {
  geometry: ChartGeometry;
  points: BurnDownPoint[];
  today: string;
  shownDay: string;
  onHover: (day: string | null) => void;
  onChoose: (day: string) => void;
}) {
  const lineKeys = burndownPageLineKeys(geometry);
  const dayCount = Math.max(points.length, 1);
  const columnWidth =
    ((geometry.plot.right - geometry.plot.left) / dayCount / geometry.width) *
    100;

  return (
    <div>
      <div className="burndown-chart-scroll" style={{ overflowX: "auto", marginTop: 12 }}>
        <div
          className="burndown-chart-canvas"
          style={{ width: geometry.width, minWidth: geometry.width, position: "relative" }}
        >
          <svg
            viewBox={`0 0 ${geometry.width} ${geometry.height}`}
            width={geometry.width}
            height={geometry.height}
            style={{ minWidth: geometry.width, display: "block" }}
            role="img"
            aria-label="Burn down chart"
          >
            {geometry.lines.map((line, lineIndex) =>
              line.segments.map((segment, segmentIndex) => (
                <g key={`${line.key}-${segmentIndex}`}>
                  <polyline
                    points={burndownPagePolyline(segment)}
                    fill="none"
                    stroke={burndownPageColor(line.key, lineIndex)}
                    strokeWidth={2}
                  />
                  {segment.length === 1 && (
                    <circle
                      cx={segment[0].x}
                      cy={segment[0].y}
                      r={3}
                      fill={burndownPageColor(line.key, lineIndex)}
                    />
                  )}
                </g>
              ))
            )}
            {geometry.ideal !== null && (
              <polyline
                points={burndownPagePolyline(geometry.ideal)}
                fill="none"
                stroke={burndownPageColor("ideal", 0)}
                strokeWidth={2}
                strokeDasharray="5 4"
              />
            )}
            <line
              x1={geometry.plot.left}
              y1={geometry.plot.bottom}
              x2={geometry.plot.right}
              y2={geometry.plot.bottom}
              stroke="var(--color-text-muted)"
              strokeWidth={1}
            />
            {geometry.yTicks.map((tick) => (
              <g key={`y-${tick.label}`}>
                <line
                  x1={geometry.plot.left - 4}
                  y1={tick.position}
                  x2={geometry.plot.left}
                  y2={tick.position}
                  stroke="var(--color-text-muted)"
                  strokeWidth={1}
                />
                <text
                  x={geometry.plot.left - 6}
                  y={tick.position}
                  textAnchor="end"
                  dominantBaseline="middle"
                  fontSize={11}
                  fill="var(--color-text-muted)"
                >
                  {tick.label}
                </text>
              </g>
            ))}
            {geometry.dateTicks.map((tick) => (
              <g key={`date-${tick.label}`}>
                <line
                  x1={tick.position}
                  y1={geometry.plot.bottom}
                  x2={tick.position}
                  y2={geometry.plot.bottom + 4}
                  stroke="var(--color-text-muted)"
                  strokeWidth={1}
                />
                <text
                  x={tick.position}
                  y={geometry.plot.bottom + 18}
                  textAnchor="middle"
                  fontSize={11}
                  fill="var(--color-text-muted)"
                >
                  {tick.label}
                </text>
              </g>
            ))}
          </svg>
          {points.map((point, index) => {
            if (point.counts === null || point.date > today) return null;
            const x = scalePosition(geometry.scales.x, index);
            const left = (x / geometry.width) * 100;
            return (
              <button
                key={point.date}
                type="button"
                tabIndex={0}
                aria-label={`Day ${point.date}`}
                title={point.date}
                style={{
                  position: "absolute",
                  left: `${left}%`,
                  top: 0,
                  bottom: 0,
                  width: `${columnWidth}%`,
                  transform: "translateX(-50%)",
                  background: "transparent",
                  border: "none",
                  padding: 0,
                  cursor: "pointer",
                }}
                onMouseOver={() => onHover(point.date)}
                onMouseOut={() => onHover(null)}
                onFocus={() => onHover(point.date)}
                onBlur={() => onHover(null)}
                onClick={() => onChoose(point.date)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    onChoose(point.date);
                  }
                }}
              />
            );
          })}
        </div>
      </div>
      <ul
        aria-label="Legend"
        style={{
          display: "flex",
          flexWrap: "wrap",
          gap: 12,
          listStyle: "none",
          padding: 0,
          margin: "10px 0 0",
        }}
      >
        {lineKeys.map((key, index) => (
          <li
            key={key}
            style={{ display: "flex", alignItems: "center", gap: 6 }}
          >
            <span
              style={{
                display: "inline-block",
                width: 10,
                height: 10,
                borderRadius: 2,
                background: burndownPageColor(key, index),
              }}
            />
            {key}
          </li>
        ))}
      </ul>
      <div
        role="status"
        aria-label="Day values"
        style={{
          marginTop: 8,
          minHeight: 18,
          color: "var(--color-text-muted)",
        }}
      >
        {burndownPageDayValuesText(geometry, points, shownDay)}
      </div>
    </div>
  );
}

function BurndownPageMovedList({
  title,
  issues,
  emptyText,
}: {
  title: string;
  issues: BurnDownIssueRef[];
  emptyText: string;
}) {
  return (
    <section style={{ marginTop: 18 }}>
      <h3>{title}</h3>
      <ul
        aria-label={title}
        style={{ listStyle: "none", padding: 0, margin: 0 }}
      >
        {issues.length === 0 ? (
          <li style={{ color: "var(--color-text-muted)" }}>{emptyText}</li>
        ) : (
          issues.map((issue) => (
            <li key={issue.id} style={{ padding: "3px 0" }}>
              <Link to={`/issue/${issue.identifier}`}>
                {issue.identifier} {issue.title}
              </Link>
            </li>
          ))
        )}
      </ul>
    </section>
  );
}

function BurndownPageDayDetails({
  result,
  tags,
}: {
  result: BurnDownDayResult;
  tags: Tag[];
}) {
  const countRows = Object.entries(result.counts);
  return (
    <>
      <section style={{ marginTop: 18 }}>
        <h3>Counts</h3>
        <table aria-label="Counts" className="counts-table">
          <tbody>
            {countRows.map(([key, value]) => (
              <tr key={key}>
                <th style={{ textAlign: "left", fontWeight: 500 }}>{key}</th>
                <td style={{ textAlign: "right" }}>{value}</td>
              </tr>
            ))}
            {result.ideal !== null && (
              <tr>
                <th style={{ textAlign: "left", fontWeight: 500 }}>ideal</th>
                <td style={{ textAlign: "right" }}>{result.ideal}</td>
              </tr>
            )}
          </tbody>
        </table>
      </section>
      <section style={{ marginTop: 18 }}>
        <h3>Churn by label</h3>
        <section aria-label="Churn by label">
          {result.churn.length === 0 ? (
            <div style={{ color: "var(--color-text-muted)" }}>No churn.</div>
          ) : (
            <table>
              <tbody>
                {result.churn.map((item) => {
                  const tag = tags.find((t) => t.id === item.tagId);
                  return (
                    <tr key={`${item.tagId}-${item.nature}`}>
                      <td>{tag ? tag.name : item.tagId}</td>
                      <td>{item.nature}</td>
                      <td style={{ textAlign: "right" }}>{item.count}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </section>
      </section>
      <BurndownPageMovedList
        title="Created"
        issues={result.created}
        emptyText="No issues created this day."
      />
      <BurndownPageMovedList
        title="Closed"
        issues={result.closed}
        emptyText="No issues closed this day."
      />
      <BurndownPageMovedList
        title="Reopened"
        issues={result.reopened}
        emptyText="No issues reopened this day."
      />
    </>
  );
}

type BurndownPageFormState = {
  mode: "new" | "edit" | "copy";
  chart?: BurnDownChart;
};

export function BurndownPage(_props?: {}) {
  const { teams, tags, loading: dataLoading } = useData();
  const [searchParams, setSearchParams] = useSearchParams();
  const todayUtc = burndownPageTodayUtc();

  const [charts, setCharts] = useState<BurnDownChart[]>([]);
  const [chartsLoaded, setChartsLoaded] = useState(false);
  const [stories, setStories] = useState<Story[]>([]);
  const [epics, setEpics] = useState<Epic[]>([]);
  const [referenceLoaded, setReferenceLoaded] = useState(false);
  const [days, setDays] = useState<BurnDownPoint[]>([]);
  const [dayResult, setDayResult] = useState<BurnDownDayResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [deleteError, setDeleteError] = useState<{
    chart: BurnDownChart;
    message: string;
  } | null>(null);
  const [retryCount, setRetryCount] = useState(0);
  const [hoveredDay, setHoveredDay] = useState<string | null>(null);
  const [form, setForm] = useState<BurndownPageFormState | null>(null);
  const [formKey, setFormKey] = useState(0);
  const [formError, setFormError] = useState("");

  const chartParam = searchParams.get("chart");
  const dayParam = searchParams.get("day");
  const chosenDay = dayParam && dayParam !== "" ? dayParam : todayUtc;
  const selectedChart =
    charts.find((chart) => String(chart.id) === chartParam) ?? charts[0];

  useEffect(() => {
    let active = true;
    api
      .listBurnDownCharts()
      .then((list) => {
        if (!active) return;
        setCharts(list);
        setChartsLoaded(true);
      })
      .catch((e) => {
        if (!active) return;
        setError(burndownPageError(e));
        setChartsLoaded(true);
      });
    return () => {
      active = false;
    };
  }, [retryCount]);

  useEffect(() => {
    let active = true;
    Promise.allSettled([api.listStories(), api.listEpics()]).then(
      ([storyResult, epicResult]) => {
        if (!active) return;
        if (storyResult.status === "fulfilled") {
          setStories(storyResult.value);
        } else {
          setError(burndownPageError(storyResult.reason));
        }
        if (epicResult.status === "fulfilled") {
          setEpics(epicResult.value);
        } else {
          setError(burndownPageError(epicResult.reason));
        }
        setReferenceLoaded(true);
      }
    );
    return () => {
      active = false;
    };
  }, [retryCount]);

  useEffect(() => {
    if (!chartsLoaded) return;
    const next = new URLSearchParams(searchParams);
    let changed = false;
    const current = next.get("chart");
    if (charts.length === 0) {
      if (current !== null) {
        next.delete("chart");
        changed = true;
      }
    } else if (current === null || !charts.some((c) => String(c.id) === current)) {
      next.set("chart", String(charts[0].id));
      changed = true;
    }
    if (charts.length > 0 && !next.get("day")) {
      next.set("day", todayUtc);
      changed = true;
    }
    if (changed) setSearchParams(next, { replace: true });
  }, [chartsLoaded, charts, searchParams, todayUtc, setSearchParams]);

  const selectedChartId = selectedChart ? selectedChart.id : null;
  const definitionKey = selectedChart ? JSON.stringify(selectedChart) : "";

  useEffect(() => {
    if (selectedChartId === null) return;
    let active = true;
    setLoading(true);
    setError("");
    Promise.all([
      api.getBurnDownDays(selectedChartId),
      api.getBurnDown(selectedChartId, chosenDay),
    ])
      .then(([points, result]) => {
        if (!active) return;
        setDays(points);
        setDayResult(result);
        setLoading(false);
      })
      .catch((e) => {
        if (!active) return;
        setError(burndownPageError(e));
        setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [selectedChartId, definitionKey, chosenDay, retryCount]);

  const reloadCharts = async () => {
    const list = await api.listBurnDownCharts();
    setCharts(list);
    return list;
  };

  const chooseDay = (date: string) => {
    if (!date || date > todayUtc) return;
    const next = new URLSearchParams(searchParams);
    next.set("day", date);
    setSearchParams(next, { replace: true });
  };

  const pickChart = (value: string) => {
    const next = new URLSearchParams(searchParams);
    if (value) next.set("chart", value);
    if (!next.get("day")) next.set("day", todayUtc);
    setSearchParams(next, { replace: true });
  };

  const openForm = (mode: "new" | "edit" | "copy") => {
    if (mode !== "new" && !selectedChart) return;
    setFormError("");
    setFormKey((key) => key + 1);
    if (mode === "new") {
      setForm({ mode });
    } else if (mode === "copy" && selectedChart) {
      setForm({
        mode,
        chart: { ...selectedChart, name: `${selectedChart.name} (copy)` },
      });
    } else if (selectedChart) {
      setForm({ mode, chart: selectedChart });
    }
  };

  const closeForm = () => {
    setForm(null);
    setFormError("");
  };

  const saveChart = async (body: Partial<BurnDownChart>) => {
    if (!form) return;
    setFormError("");
    let savedId = form.chart ? form.chart.id : undefined;
    try {
      if (form.mode === "edit" && form.chart) {
        await api.updateBurnDownChart(form.chart.id, body);
      } else {
        const created = await api.createBurnDownChart(body);
        savedId = created.id;
      }
    } catch (e) {
      setFormError(burndownPageError(e));
      return;
    }
    const wasEdit = form.mode === "edit";
    try {
      await reloadCharts();
    } catch (e) {
      setError(burndownPageError(e));
    }
    setForm(null);
    if (!wasEdit && savedId !== undefined) {
      const next = new URLSearchParams(searchParams);
      next.set("chart", String(savedId));
      if (!next.get("day")) next.set("day", todayUtc);
      setSearchParams(next, { replace: true });
    }
  };

  const deleteChart = async (chart: BurnDownChart) => {
    setDeleteError(null);
    try {
      await api.deleteBurnDownChart(chart.id);
      await reloadCharts();
    } catch (e) {
      setDeleteError({ chart, message: burndownPageError(e) });
    }
  };

  const confirmDeleteChart = async () => {
    if (!selectedChart) return;
    const chart = selectedChart;
    const ok = await confirmDialog(
      `Delete chart "${chart.name}"? This cannot be undone.`,
      { confirmLabel: "Delete", cancelLabel: "Cancel" }
    );
    if (!ok) return;
    await deleteChart(chart);
  };

  const geometry = selectedChart
    ? chartGeometry(days, selectedChart.lines)
    : null;
  const shownDay = hoveredDay ?? chosenDay;

  return (
    <>
      <div className="topbar">
        <h1>Burn down</h1>
      </div>
      <div className="content" style={{ padding: 18, maxWidth: 960 }}>
        {form && (
          <div style={{ marginBottom: 18 }}>
            <BurndownChartForm
              key={formKey}
              chart={form.chart}
              teams={teams}
              tags={tags}
              stories={stories}
              epics={epics}
              onSave={saveChart}
              onCancel={closeForm}
              error={formError || undefined}
            />
          </div>
        )}

        {chartsLoaded && charts.length === 0 && !error && (
          <div style={{ display: "flex", alignItems: "center", gap: 12 }}>
            <div className="empty">No burn down charts saved yet.</div>
            <button
              type="button"
              className="btn primary"
              aria-label="New chart"
              title="New chart"
              onClick={() => openForm("new")}
            >
              ＋ New chart
            </button>
          </div>
        )}

        {error && (
          <div
            role="alert"
            aria-label="Burn down error"
            className="login-error"
            style={{
              display: "flex",
              alignItems: "center",
              gap: 8,
              marginBottom: 12,
            }}
          >
            <span style={{ flex: 1 }}>{error}</span>
            <button
              type="button"
              className="btn ghost"
              aria-label="Retry"
              title="Retry"
              onClick={() => setRetryCount((n) => n + 1)}
            >
              ↻ Retry
            </button>
          </div>
        )}

        {charts.length > 0 && (
          <>
            {!dataLoading && referenceLoaded && (
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: 8,
                  flexWrap: "wrap",
                  marginBottom: 12,
                }}
              >
                <select
                  aria-label="Chart"
                  value={selectedChart ? String(selectedChart.id) : ""}
                  onChange={(e) => pickChart(e.target.value)}
                >
                  {charts.map((chart) => {
                    const team = teams.find((t) => t.id === chart.teamId);
                    return (
                      <option key={chart.id} value={String(chart.id)}>
                        {chart.name} ({team ? team.name : chart.teamId})
                      </option>
                    );
                  })}
                </select>
                <button
                  type="button"
                  className="btn"
                  aria-label="New chart"
                  title="New chart"
                  onClick={() => openForm("new")}
                >
                  ＋ New chart
                </button>
                {selectedChart && (
                  <>
                    <button
                      type="button"
                      className="btn ghost"
                      aria-label="Edit chart"
                      title="Edit chart"
                      onClick={() => openForm("edit")}
                    >
                      ✎ Edit chart
                    </button>
                    <button
                      type="button"
                      className="btn ghost"
                      aria-label="Copy chart"
                      title="Copy chart"
                      onClick={() => openForm("copy")}
                    >
                      ⧉ Copy chart
                    </button>
                    <button
                      type="button"
                      className="btn ghost danger"
                      aria-label="Delete chart"
                      title="Delete chart"
                      onClick={confirmDeleteChart}
                    >
                      🗑 Delete chart
                    </button>
                  </>
                )}
              </div>
            )}

            {deleteError && (
              <div
                role="alert"
                aria-label="Delete chart error"
                className="login-error"
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: 8,
                  marginBottom: 12,
                }}
              >
                <span style={{ flex: 1 }}>
                  Delete chart "{deleteError.chart.name}" failed: {deleteError.message}
                </span>
                <button
                  type="button"
                  className="btn ghost"
                  aria-label="Retry delete"
                  title="Retry delete"
                  onClick={() => deleteChart(deleteError.chart)}
                >
                  ↻ Retry
                </button>
              </div>
            )}

            {loading && (
              <div role="status" aria-label="Loading" className="empty">
                Loading…
              </div>
            )}

            {!error && geometry && (days.length > 0 || !loading) && (
              <BurndownPageChart
                geometry={geometry}
                points={days}
                today={todayUtc}
                shownDay={shownDay}
                onHover={setHoveredDay}
                onChoose={chooseDay}
              />
            )}

            <div
              style={{
                display: "flex",
                alignItems: "center",
                gap: 12,
                margin: "14px 0",
              }}
            >
              <label style={{ display: "flex", alignItems: "center", gap: 6 }}>
                Day
                <input
                  type="date"
                  aria-label="Day"
                  max={todayUtc}
                  value={chosenDay}
                  onInput={(e) => chooseDay(e.currentTarget.value)}
                />
              </label>
              <span aria-label="Chosen day" style={{ fontWeight: 600 }}>
                {chosenDay}
              </span>
            </div>

            {!loading && !error && dayResult && (
              <BurndownPageDayDetails result={dayResult} tags={tags} />
            )}
          </>
        )}
      </div>
    </>
  );
}
