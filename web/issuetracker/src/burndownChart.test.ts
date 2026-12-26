/// <reference types="node" />
// burndownChart.test.ts: chart geometry from the days route answers. Days after today have
// counts: null; the geometry breaks the count lines there and keeps the ideal line.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  chartGeometry,
  CHART_PADDING,
  CHART_WIDTH,
  CHART_HEIGHT,
  DATE_TICK_MIN_GAP,
  scalePosition,
} from "./burndownChart";
import type { BurnDownPoint } from "./types";

const days: BurnDownPoint[] = [
  { date: "2026-01-05", counts: { open: 8, bugs: 2 }, ideal: 8 },
  { date: "2026-01-06", counts: { open: 5, bugs: 1 }, ideal: 6 },
  { date: "2026-01-07", counts: { open: 3, bugs: 0 }, ideal: 4 },
  { date: "2026-01-08", counts: null, ideal: 2 },
  { date: "2026-01-09", counts: null, ideal: 0 },
];

test("chart geometry covers scales, gaps, null ideal, one day, all zero and unselected lines", () => {
  const geometry = chartGeometry(days);
  const plot = geometry.plot;

  // Scales: zero at the bottom, the highest value (ideal 8) at the top; days spread across the plot.
  assert.equal(geometry.width, CHART_WIDTH);
  assert.equal(geometry.height, CHART_HEIGHT);
  assert.deepEqual(plot, {
    left: CHART_PADDING.left,
    right: CHART_WIDTH - CHART_PADDING.right,
    top: CHART_PADDING.top,
    bottom: CHART_HEIGHT - CHART_PADDING.bottom,
  });
  assert.equal(geometry.scales.y.min, 0);
  assert.equal(geometry.scales.y.max, 8);
  assert.equal(scalePosition(geometry.scales.y, 0), plot.bottom);
  assert.equal(scalePosition(geometry.scales.y, 8), plot.top);
  assert.equal(scalePosition(geometry.scales.x, 0), plot.left + 0.1 * (plot.right - plot.left));
  assert.equal(scalePosition(geometry.scales.x, 2), (plot.left + plot.right) / 2);
  assert.equal(scalePosition(geometry.scales.x, 4), plot.right - 0.1 * (plot.right - plot.left));

  // One line per count key, all keys by default.
  assert.deepEqual(geometry.lines.map((line) => line.key), ["open", "bugs"]);
  assert.equal(geometry.todayIndex, 2);

  // Gaps after today: no point and no segment for days with counts: null.
  const open = geometry.lines[0];
  assert.equal(open.segments.length, 1);
  assert.deepEqual(open.segments[0].map((p) => [p.index, p.value]), [[0, 8], [1, 5], [2, 3]]);
  assert.equal(open.segments[0][0].date, "2026-01-05");
  assert.equal(open.segments[0][0].x, scalePosition(geometry.scales.x, 0));
  assert.equal(open.segments[0][0].y, scalePosition(geometry.scales.y, 8));

  // Ideal line runs through every day that has an ideal value, down to zero at the bottom.
  assert.notEqual(geometry.ideal, null);
  assert.deepEqual(geometry.ideal!.map((p) => [p.index, p.value]), [[0, 8], [1, 6], [2, 4], [3, 2], [4, 0]]);
  assert.equal(geometry.ideal![4].y, plot.bottom);

  // Unselected lines are left out; an empty selection shows all keys again.
  const onlyBugs = chartGeometry(days, ["bugs"]);
  assert.deepEqual(onlyBugs.lines.map((line) => line.key), ["bugs"]);
  assert.equal(onlyBugs.scales.y.max, 8);
  assert.deepEqual(chartGeometry(days, []).lines.map((line) => line.key), ["open", "bugs"]);

  // A null ideal gives no ideal line.
  const noIdeal = chartGeometry(days.map((p) => ({ ...p, ideal: null })));
  assert.equal(noIdeal.ideal, null);

  // One day still draws, centred in the plot.
  const oneDay = chartGeometry([{ date: "2026-01-05", counts: { open: 3 }, ideal: null }]);
  assert.equal(oneDay.todayIndex, 0);
  assert.equal(oneDay.lines.length, 1);
  assert.equal(oneDay.lines[0].segments.length, 1);
  assert.equal(oneDay.lines[0].segments[0].length, 1);
  assert.equal(oneDay.lines[0].segments[0][0].x, (plot.left + plot.right) / 2);
  assert.equal(oneDay.scales.y.max, 3);
  assert.equal(oneDay.lines[0].segments[0][0].y, plot.top);

  // All-zero counts keep a one-unit scale and sit on the bottom axis.
  const allZero = chartGeometry([{ date: "2026-01-05", counts: { open: 0 }, ideal: 0 }]);
  assert.equal(allZero.scales.y.max, 1);
  assert.equal(allZero.lines[0].segments[0][0].y, plot.bottom);
  assert.equal(allZero.ideal![0].y, plot.bottom);

  // Days with counts: null before today break the line into separate segments.
  const gap: BurnDownPoint[] = [
    { date: "2026-01-05", counts: { open: 4 }, ideal: null },
    { date: "2026-01-06", counts: null, ideal: null },
    { date: "2026-01-07", counts: { open: 2 }, ideal: null },
  ];
  const gapGeometry = chartGeometry(gap);
  assert.deepEqual(gapGeometry.lines[0].segments.map((s) => s.map((p) => p.index)), [[0], [2]]);
});

test("axis ticks cover one day, all zero and many days", () => {
  // One day: a single date tick at the day centre and integer y ticks from zero to max.
  const oneDay = chartGeometry([{ date: "2026-01-05", counts: { open: 3 }, ideal: null }]);
  assert.deepEqual(oneDay.dateTicks, [
    { label: "2026-01-05", position: (oneDay.plot.left + oneDay.plot.right) / 2 },
  ]);
  assert.deepEqual(oneDay.yTicks.map((t) => t.label), ["0", "1", "2", "3"]);
  assert.equal(oneDay.yTicks[0].position, oneDay.plot.bottom);
  assert.equal(oneDay.yTicks[3].position, oneDay.plot.top);

  // All zero: the one-unit scale still labels zero and one as integers.
  const allZero = chartGeometry([{ date: "2026-01-05", counts: { open: 0 }, ideal: 0 }]);
  assert.deepEqual(allZero.yTicks.map((t) => t.label), ["0", "1"]);
  assert.equal(allZero.yTicks[0].position, allZero.plot.bottom);
  assert.equal(allZero.yTicks[1].position, allZero.plot.top);
  assert.equal(allZero.dateTicks.length, 1);

  // Many days: date ticks thin out so labels keep the minimum gap, first and last included.
  const many: BurnDownPoint[] = [];
  for (let day = 0; day < 30; day++) {
    many.push({ date: `2026-02-${String(day + 1).padStart(2, "0")}`, counts: { open: 100 - day }, ideal: 100 - day });
  }
  const long = chartGeometry(many);
  assert.ok(long.dateTicks.length < many.length, "date ticks are thinned");
  assert.equal(long.dateTicks[0].label, many[0].date);
  assert.equal(long.dateTicks[long.dateTicks.length - 1].label, many[many.length - 1].date);
  for (let i = 1; i < long.dateTicks.length; i++) {
    assert.ok(
      long.dateTicks[i].position - long.dateTicks[i - 1].position >= DATE_TICK_MIN_GAP,
      "date tick labels keep their minimum gap"
    );
  }
  assert.deepEqual(long.yTicks.map((t) => t.label), ["0", "20", "40", "60", "80", "100"]);
  assert.equal(long.yTicks[0].position, long.plot.bottom);
  assert.equal(long.yTicks[long.yTicks.length - 1].position, long.plot.top);
});
