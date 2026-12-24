// icons.ts — the shared library's inline SVG icons, assembled node by node
// (never innerHTML), sized to the surrounding text (1em). A module's own
// buttons use icon(name); the functions below it belong to the shared components.

const SVG_NS = "http://www.w3.org/2000/svg";

type Shape = [tag: string, attrs: Record<string, string>];

/** A 24×24 stroked icon (or filled, for the grip) from simple shapes. */
function draw(shapes: Shape[], filled = false): SVGElement {
  const svg = document.createElementNS(SVG_NS, "svg");
  const base: Record<string, string> = {
    viewBox: "0 0 24 24",
    width: "1em",
    height: "1em",
    "aria-hidden": "true",
    focusable: "false",
  };
  const paint: Record<string, string> = filled
    ? { fill: "currentColor" }
    : { fill: "none", stroke: "currentColor", "stroke-width": "2", "stroke-linecap": "round", "stroke-linejoin": "round" };
  for (const [k, v] of Object.entries({ ...base, ...paint })) svg.setAttribute(k, v);
  for (const [tag, attrs] of shapes) {
    const node = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
    svg.append(node);
  }
  return svg;
}

export const copyIcon = (): SVGElement =>
  draw([
    ["rect", { x: "9", y: "9", width: "13", height: "13", rx: "2" }],
    ["path", { d: "M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" }],
  ]);

export const checkIcon = (): SVGElement => draw([["polyline", { points: "20 6 9 17 4 12" }]]);

export const chevronIcon = (): SVGElement => draw([["polyline", { points: "9 18 15 12 9 6" }]]);

export const folderIcon = (): SVGElement =>
  draw([["path", { d: "M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" }]]);

export const fileIcon = (): SVGElement =>
  draw([
    ["path", { d: "M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" }],
    ["polyline", { points: "14 2 14 8 20 8" }],
  ]);

export const editIcon = (): SVGElement => draw([["path", { d: "M17 3a2.83 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z" }]]);

export const trashIcon = (): SVGElement =>
  draw([
    ["polyline", { points: "3 6 5 6 21 6" }],
    ["path", { d: "M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" }],
    ["path", { d: "M10 11v6" }],
    ["path", { d: "M14 11v6" }],
    ["path", { d: "M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" }],
  ]);

/** The six-dot drag grip grocery and todo use. */
export const gripIcon = (): SVGElement =>
  draw(
    [
      [7, 5], [17, 5], [7, 12], [17, 12], [7, 19], [17, 19],
    ].map(([cx, cy]): Shape => ["circle", { cx: String(cx), cy: String(cy), r: "2" }]),
    true,
  );

function line(x1: number, y1: number, x2: number, y2: number): Shape {
  return ["line", { x1: String(x1), y1: String(y1), x2: String(x2), y2: String(y2) }];
}

function poly(points: string): Shape {
  return ["polyline", { points }];
}

function path(d: string): Shape {
  return ["path", { d }];
}

function dot(cx: number, cy: number): Shape {
  return ["circle", { cx: String(cx), cy: String(cy), r: "1" }];
}

const SHAPES = {
  save: [path('M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z'), poly('17 21 17 13 7 13 7 21'), poly('7 3 7 8 15 8')],
  add: [line(12, 5, 12, 19), line(5, 12, 19, 12)],
  remove: [line(6, 6, 18, 18), line(18, 6, 6, 18)],
  trash: [poly('3 6 5 6 21 6'), path('M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6'), path('M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2')],
  edit: [path('M17 3a2.83 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z')],
  cancel: [line(6, 6, 18, 18), line(18, 6, 6, 18)],
  approve: [poly('20 6 9 17 4 12')],
  start: [poly('6 4 20 12 6 20 6 4')],
  pause: [line(8, 5, 8, 19), line(16, 5, 16, 19)],
  stop: [['rect', { x: '6', y: '6', width: '12', height: '12', rx: '1' }]],
  retry: [poly('1 4 1 10 7 10'), path('M3.51 15a9 9 0 1 0 2.13-9.36L1 10')],
  refresh: [poly('23 4 23 10 17 10'), poly('1 20 1 14 7 14'), path('M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15')],
  copy: [['rect', { x: '9', y: '9', width: '13', height: '13', rx: '2' }], path('M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1')],
  up: [line(12, 19, 12, 5), poly('5 12 12 5 19 12')],
  down: [line(12, 5, 12, 19), poly('19 12 12 19 5 12')],
  folder: [path('M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z')],
  probe: [['circle', { cx: '11', cy: '11', r: '8' }], line(21, 21, 16.65, 16.65)],
  view: [path('M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z'), ['circle', { cx: '12', cy: '12', r: '3' }]],
  import: [path('M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4'), poly('17 8 12 3 7 8'), line(12, 3, 12, 15)],
  sparkle: [path('M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z'), path('M19 15l.7 1.8 1.8.7-1.8.7L19 20l-.7-1.8-1.8-.7 1.8-.7z')],
  split: [['circle', { cx: '6', cy: '6', r: '3' }], ['circle', { cx: '6', cy: '18', r: '3' }], line(20, 4, 8.12, 15.88), line(14.47, 14.48, 20, 20), line(8.12, 8.12, 12, 12)],
  warn: [path('M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z'), line(12, 9, 12, 13), line(12, 17, 12.01, 17)],
  next: [line(5, 12, 19, 12), poly('12 5 19 12 12 19')],
  gauge: [path('M3.34 19a10 10 0 1 1 17.32 0'), line(12, 14, 16, 10)],
  server: [path('M3 4h18v6H3zM3 14h18v6H3z'), line(7, 7, 7.01, 7), line(7, 17, 7.01, 17)],
  gear: [['circle', { cx: '12', cy: '12', r: '3' }], path('M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z')],
  grip: [dot(9, 5), dot(9, 12), dot(9, 19), dot(15, 5), dot(15, 12), dot(15, 19)],
  board: [path('M3 3h5v18H3zM10 3h5v12h-5zM17 3h4v15h-4z')],
  terminal: [poly('4 17 10 11 4 5'), line(12, 19, 20, 19)],
  signin: [path('M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4'), poly('10 17 15 12 10 7'), line(15, 12, 3, 12)],
  external: [path('M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6'), poly('15 3 21 3 21 9'), line(10, 14, 21, 3)],
  log: [line(8, 6, 21, 6), line(8, 12, 21, 12), line(8, 18, 21, 18), line(3, 6, 3.01, 6), line(3, 12, 3.01, 12), line(3, 18, 3.01, 18)],
  send: [line(22, 2, 11, 13), poly('22 2 15 22 11 13 2 9 22 2')],
  doc: [path('M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z'), poly('14 2 14 8 20 8')],
  power: [path('M18.36 6.64a9 9 0 1 1-12.73 0'), line(12, 2, 12, 12)],
} satisfies Record<string, Shape[]>;

/** The name of a symbol a button can show. */
export type IconName = keyof typeof SHAPES;

/** icon builds the named symbol. It is decoration: the button that holds it carries the label. */
export function icon(name: IconName): SVGElement {
  return draw(SHAPES[name]);
}
