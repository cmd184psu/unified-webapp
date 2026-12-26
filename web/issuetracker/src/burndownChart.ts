// burndownChart.ts: pure geometry for the burndown SVG line chart. It turns the days route's
// points into pixel coordinates: scales, one line per count key, the ideal line and todayIndex.
import type { BurnDownPoint } from "./types";

export const CHART_WIDTH = 720;
export const CHART_HEIGHT = 280;
export const CHART_PADDING = { top: 16, right: 24, bottom: 36, left: 48 };

export interface ChartScale {
  min: number;
  max: number;
  start: number; // pixel at min
  end: number; // pixel at max
}

export interface ChartPlot {
  left: number;
  right: number;
  top: number;
  bottom: number;
}

export interface ChartPoint {
  date: string;
  index: number; // day index in the points array
  value: number;
  x: number;
  y: number;
}

export interface ChartLine {
  key: string;
  segments: ChartPoint[][]; // runs of drawn days; a null count breaks the line
}

export interface ChartTick {
  label: string;
  position: number; // pixel coordinate on its axis
}

export interface ChartGeometry {
  width: number;
  height: number;
  plot: ChartPlot;
  scales: { x: ChartScale; y: ChartScale };
  lines: ChartLine[];
  ideal: ChartPoint[] | null;
  todayIndex: number; // last drawn day, or -1 when no day has counts
  yTicks: ChartTick[];
  dateTicks: ChartTick[];
}

export const Y_TICK_MAX_INTERVALS = 5;
export const DATE_TICK_MIN_GAP = 64;

/** scalePosition maps a value on a scale to its pixel coordinate. */
export function scalePosition(scale: ChartScale, value: number): number {
  return scale.start + ((value - scale.min) / (scale.max - scale.min)) * (scale.end - scale.start);
}

/** chartGeometry turns the days points into everything the chart needs to draw. */
export function chartGeometry(points: BurnDownPoint[], selectedLines?: string[]): ChartGeometry {
  const width = CHART_WIDTH;
  const height = CHART_HEIGHT;
  const plot: ChartPlot = {
    left: CHART_PADDING.left,
    right: width - CHART_PADDING.right,
    top: CHART_PADDING.top,
    bottom: height - CHART_PADDING.bottom,
  };
  const dayCount = Math.max(points.length, 1);
  const keys = chosenKeys(points, selectedLines);
  const yMax = Math.max(1, Math.ceil(highestValue(points, keys)));
  const scales = {
    // Half a day of space at each end puts one day in the middle of the plot.
    x: { min: -0.5, max: dayCount - 0.5, start: plot.left, end: plot.right },
    y: { min: 0, max: yMax, start: plot.bottom, end: plot.top },
  };
  const lines: ChartLine[] = [];
  for (let k = 0; k < keys.length; k++) {
    lines.push(buildLine(keys[k], points, scales));
  }
  return {
    width,
    height,
    plot,
    scales,
    lines,
    ideal: buildIdeal(points, scales),
    todayIndex: lastDrawnIndex(points),
    yTicks: yAxisTicks(scales.y),
    dateTicks: dateAxisTicks(points, scales.x),
  };
}

/** yAxisTicks returns integer count ticks from zero to the scale max, thinned so labels do not crowd. */
export function yAxisTicks(scale: ChartScale): ChartTick[] {
  const max = Math.max(1, Math.floor(scale.max));
  const step = Math.max(1, Math.ceil(max / Y_TICK_MAX_INTERVALS));
  const ticks: ChartTick[] = [];
  for (let value = 0; value <= max; value += step) {
    ticks.push({ label: String(value), position: scalePosition(scale, value) });
  }
  const lastLabel = ticks[ticks.length - 1].label;
  if (lastLabel !== String(max)) {
    ticks.push({ label: String(max), position: scalePosition(scale, max) });
  }
  return ticks;
}

/** dateAxisTicks returns date ticks thinned to a minimum pixel gap, always including the first and last day. */
export function dateAxisTicks(points: BurnDownPoint[], scale: ChartScale): ChartTick[] {
  const count = points.length;
  if (count === 0) return [];
  const daySpan = scale.max - scale.min;
  const pixelsPerDay = (scale.end - scale.start) / (daySpan > 0 ? daySpan : 1);
  const step = Math.max(1, Math.ceil(DATE_TICK_MIN_GAP / pixelsPerDay));
  const indices: number[] = [];
  for (let index = 0; index < count; index += step) {
    indices.push(index);
  }
  const lastIndex = count - 1;
  if (indices[indices.length - 1] !== lastIndex) {
    const previous = indices[indices.length - 1];
    if (indices.length > 1 && (lastIndex - previous) * pixelsPerDay < DATE_TICK_MIN_GAP) {
      indices.pop();
    }
    indices.push(lastIndex);
  }
  const ticks: ChartTick[] = [];
  for (let i = 0; i < indices.length; i++) {
    const index = indices[i];
    ticks.push({ label: points[index].date, position: scalePosition(scale, index) });
  }
  return ticks;
}

/** countKeys lists the count keys that appear in any drawn day, in first-seen order. */
function countKeys(points: BurnDownPoint[]): string[] {
  const keys: string[] = [];
  for (let i = 0; i < points.length; i++) {
    const counts = points[i].counts;
    if (counts === null) continue;
    for (const key of Object.keys(counts)) {
      if (!keys.includes(key)) keys.push(key);
    }
  }
  return keys;
}

/** chosenKeys returns the selected keys that exist in the points, or all keys when none are selected. */
function chosenKeys(points: BurnDownPoint[], selectedLines: string[] | undefined): string[] {
  const present = countKeys(points);
  if (selectedLines === undefined || selectedLines.length === 0) return present;
  const chosen: string[] = [];
  for (let i = 0; i < selectedLines.length; i++) {
    if (present.includes(selectedLines[i]) && !chosen.includes(selectedLines[i])) {
      chosen.push(selectedLines[i]);
    }
  }
  return chosen;
}

/** highestValue returns the largest count or ideal value on the drawn lines. */
function highestValue(points: BurnDownPoint[], keys: string[]): number {
  let max = 0;
  for (let i = 0; i < points.length; i++) {
    const point = points[i];
    if (point.counts !== null) {
      for (let k = 0; k < keys.length; k++) {
        const value = point.counts[keys[k]];
        if (value !== undefined && value > max) max = value;
      }
    }
    if (point.ideal !== null && point.ideal > max) max = point.ideal;
  }
  return max;
}

/** lastDrawnIndex returns the index of the last day with counts, or -1. */
function lastDrawnIndex(points: BurnDownPoint[]): number {
  let last = -1;
  for (let i = 0; i < points.length; i++) {
    if (points[i].counts !== null) last = i;
  }
  return last;
}

function makePoint(
  date: string,
  index: number,
  value: number,
  scales: { x: ChartScale; y: ChartScale }
): ChartPoint {
  return {
    date,
    index,
    value,
    x: scalePosition(scales.x, index),
    y: scalePosition(scales.y, value),
  };
}

/** buildLine makes the segments for one count key; a day without counts or key breaks it. */
function buildLine(
  key: string,
  points: BurnDownPoint[],
  scales: { x: ChartScale; y: ChartScale }
): ChartLine {
  const segments: ChartPoint[][] = [];
  let current: ChartPoint[] = [];
  for (let i = 0; i < points.length; i++) {
    const point = points[i];
    const value = point.counts === null ? undefined : point.counts[key];
    if (value === undefined) {
      if (current.length > 0) {
        segments.push(current);
        current = [];
      }
      continue;
    }
    current.push(makePoint(point.date, i, value, scales));
  }
  if (current.length > 0) segments.push(current);
  return { key, segments };
}

/** buildIdeal makes the ideal line's points, or null when no day has an ideal value. */
function buildIdeal(
  points: BurnDownPoint[],
  scales: { x: ChartScale; y: ChartScale }
): ChartPoint[] | null {
  const ideal: ChartPoint[] = [];
  for (let i = 0; i < points.length; i++) {
    const point = points[i];
    if (point.ideal === null) continue;
    ideal.push(makePoint(point.date, i, point.ideal, scales));
  }
  return ideal.length === 0 ? null : ideal;
}
