declare const require: (id: string) => { readFileSync(path: string, enc: string): string };
const { readFileSync } = require("fs");
import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll, flush } from "./testkit";
import { SeatTerminalWorkspace, type SeatTerminalTab } from "./seatsterminals";
import type { SeatTerminalStatus, SeatTerminalView } from "./seatterminal";

installFakeDom();

class FakeView implements SeatTerminalView {
  lines: string[] = [];
  bytes: string[] = [];
  resized = 0;
  disconnected = 0;
  disposed = 0;
  constructor(readonly host: HTMLElement, readonly url: string, readonly status?: (s: SeatTerminalStatus, m?: string) => void) {}
  sendBytes(data: string): void { this.bytes.push(data); }
  sendLine(text: string): void { this.lines.push(text); }
  resize(): void { this.resized++; }
  disconnect(): void { this.disconnected++; }
  dispose(): void { this.disposed++; }
}

const tab = (over: Partial<SeatTerminalTab> = {}): SeatTerminalTab => ({
  key: "local:solar",
  node: "local",
  callsign: "solar",
  kind: "freebuff",
  provider: "freebuff",
  session: "freebuff3",
  queueFile: "/tmp/queue/solar.md",
  terminal: true,
  ...over,
});

function setup(metadata?: (t: SeatTerminalTab) => Partial<SeatTerminalTab> | Promise<Partial<SeatTerminalTab>>) {
  const views: FakeView[] = [];
  const urls: string[] = [];
  const factory = (host: HTMLElement, url: string, status?: (s: SeatTerminalStatus, m?: string) => void): SeatTerminalView => {
    const view = new FakeView(host, url, status);
    views.push(view);
    urls.push(url);
    status?.("connected");
    return view;
  };
  const ws = new SeatTerminalWorkspace({
    factory,
    url: (t) => `ws://local/api/${t.node}/${t.callsign}`,
    metadata,
  });
  return { ws, views, urls };
}

const els = (root: FakeEl, role: string): FakeEl[] => findAll(root, (e) => e.getAttribute("data-role") === role);

test("matching callsigns show their node and become compact again when the duplicate leaves", () => {
  const { ws } = setup();
  const local = tab();
  const remote = tab({ key: "peer:builder:solar", node: "builder" });
  const unique = tab({ key: "peer:builder:unique", node: "builder", callsign: "unique" });
  const buttons = () => els(ws.el as unknown as FakeEl, "seat-terminal-tab");
  ws.sync([local, unique]);
  const first = buttons()[0];
  eq(first.textContent, "solar");
  ws.sync([local, remote, unique]);
  ok(buttons()[0] === first, "retains the existing tab button");
  eq(buttons().map(b => b.textContent).join("|"), "solar (this node)|solar (builder)|unique");
  ws.sync([local, unique]);
  ok(buttons()[0] === first, "retains the existing tab button");
  eq(first.textContent, "solar");
});

test("many metadata tabs allocate no renderer until a seat is selected", () => {
  const { ws, views } = setup();
  const many = Array.from({ length: 20 }, (_, i) => tab({
    key: `peer:node-${i}:seat-${i}`,
    node: `node-${i}`,
    callsign: `seat-${i}`,
    session: `seat-${i}`,
    queueFile: `/q/seat-${i}.md`,
  }));
  ws.sync([
    ...many,
    tab(),
    tab({ key: "local:opus-gui", callsign: "opus-gui", kind: "gui", session: "freemilk", terminal: false }),
  ]);
  eq(els(ws.el as unknown as FakeEl, "seat-terminal-tab").length, 22, "one tab per seat");
  eq(views.length, 0, "opening Seats allocates no renderer");
  ok((ws.el as unknown as FakeEl).textContent.includes("Select a seat"), (ws.el as unknown as FakeEl).textContent);

  ws.select("local:solar");
  eq(views.length, 1, "the selected seat gets one renderer");
  ok(views[0].url.includes("/local/solar"), views[0].url);
  ok((ws.el as unknown as FakeEl).textContent.includes("session freebuff3"), (ws.el as unknown as FakeEl).textContent);
  ok(!(ws.el as unknown as FakeEl).textContent.includes("tmux"), "seat terminals no longer name tmux: " + (ws.el as unknown as FakeEl).textContent);
  ok((ws.el as unknown as FakeEl).textContent.includes("/tmp/queue/solar.md"), (ws.el as unknown as FakeEl).textContent);
});

test("switching tabs tears down the previous viewer and attaches the next on demand", () => {
  const { ws, views } = setup();
  ws.sync([tab(), tab({ key: "peer:builder:deepseek4", node: "builder", callsign: "deepseek4", session: "deepseek4", queueFile: "/q/deepseek4.md" })]);
  ws.select("local:solar");
  ws.select("peer:builder:deepseek4");
  eq(views.length, 2, "only one new renderer per selected tab");
  eq(views[0].disposed, 1, "the previous viewer was disposed");
  ok(views[1].url.includes("/builder/deepseek4"), views[1].url);
  ws.select("local:solar");
  eq(views.length, 3, "switching back reattaches to the seat session");
  eq(views[1].disposed, 1, "the remote viewer was disposed");
});

test("the info line names the account the seat is signed in as", () => {
  const { ws } = setup();
  ws.sync([tab({ account: "one@example.com" }), tab({ key: "local:other", callsign: "other", account: "" })]);
  ws.select("local:solar");
  const meta = (ws.el as unknown as FakeEl);
  const line = findAll(meta, (e) => e.getAttribute("data-role") === "seat-terminal-meta")[0].textContent;
  ok(line.includes("account one@example.com"), line);
  ws.select("local:other");
  const line2 = findAll(meta, (e) => e.getAttribute("data-role") === "seat-terminal-meta")[0].textContent;
  ok(/not signed in/i.test(line2) && !line2.includes("@"), line2);
});

test("Send submits text with Enter, and the panel offers no control that has no effect", () => {
  const { ws, views } = setup();
  ws.sync([tab()]);
  ws.select("local:solar");
  const input = els(ws.el as unknown as FakeEl, "seat-terminal-input")[0];
  input.value = "status please";
  els(ws.el as unknown as FakeEl, "seat-terminal-send")[0].click();
  eq(views[0].lines, ["status please"], "Send typed the line; the renderer appends Enter");
  eq(input.value, "", "Send clears the input");

  // A nudge needs the coordinator and a queue-file seat; the Seats list has that button. Here it was a
  // button with no handler wired, so a click did nothing.
  eq(els(ws.el as unknown as FakeEl, "seat-terminal-update").length, 0, "no Request update button");
  ok(!(ws.el as unknown as FakeEl).textContent.includes("Request update"), "no Request update label");
});

test("Disconnect leaves the workspace reattachable and the GUI tab allocates nothing", () => {
  const { ws, views } = setup();
  ws.sync([tab(), tab({ key: "local:opus-gui", callsign: "opus-gui", kind: "gui", session: "freemilk", terminal: false })]);
  ws.select("local:solar");
  els(ws.el as unknown as FakeEl, "seat-terminal-disconnect")[0].click();
  eq(views[0].disconnected, 1, "Disconnect closes the viewer");
  els(ws.el as unknown as FakeEl, "seat-terminal-reattach")[0].click();
  eq(views.length, 2, "Reattach makes a fresh viewer");
  eq(views[0].disposed, 1, "the disconnected viewer was disposed before reattach");

  ws.select("local:opus-gui");
  eq(views.length, 2, "a GUI-only seat allocates no renderer");
  ok((ws.el as unknown as FakeEl).textContent.includes("GUI-only seat"), (ws.el as unknown as FakeEl).textContent);
});

test("the header names the selected seat and shows its connection state", () => {
  const { ws } = setup();
  const root = ws.el as unknown as FakeEl;
  ws.sync([tab()]);
  eq(els(root, "seat-terminal-title")[0].textContent, "Seat terminals", "no seat selected yet");
  ws.select("local:solar");
  eq(els(root, "seat-terminal-title")[0].textContent, "solar", "the title is the selected seat");
  eq(els(root, "seat-terminal-state")[0].textContent, "connected", "the state is shown beside the title");
  eq(root.getAttribute("data-status"), "connected", "the panel carries the status the shared terminal styles read");
});

test("the tab strip appears only when more than one seat is open", () => {
  const { ws } = setup();
  const strip = () => els(ws.el as unknown as FakeEl, "seat-terminal-tabs")[0];
  ws.sync([tab()]);
  ok(strip().hasAttribute("hidden"), "one seat needs no tabs");
  ws.sync([tab(), tab({ key: "local:other", callsign: "other" })]);
  ok(!strip().hasAttribute("hidden"), "two seats show the tabs");
});

test("a closer adds a Close button that calls it, and clearing it removes the button", () => {
  const { ws } = setup();
  const root = ws.el as unknown as FakeEl;
  let closed = 0;
  eq(els(root, "seat-terminal-close").length, 0, "no Close button without a closer");
  ws.setCloser(() => { closed++; });
  els(root, "seat-terminal-close")[0].click();
  eq(closed, 1, "Close calls the closer");
  ws.setCloser(null);
  eq(els(root, "seat-terminal-close").length, 0, "the button leaves with the closer");
});

test("selecting a remote tab fills in its session and queue path without another renderer", async () => {
  const { ws, views } = setup(async (t) => t.node === "builder"
    ? { session: "deepseek4", queueFile: "/q/deepseek4.md", provider: "freebuff" }
    : {});
  ws.sync([tab({ key: "peer:builder:deepseek4", node: "builder", callsign: "deepseek4", session: undefined, queueFile: "deepseek4.md" })]);
  ws.select("peer:builder:deepseek4");
  await flush();
  eq(views.length, 1, "metadata enrichment does not attach twice");
  ok((ws.el as unknown as FakeEl).textContent.includes("session deepseek4"), (ws.el as unknown as FakeEl).textContent);
  ok((ws.el as unknown as FakeEl).textContent.includes("/q/deepseek4.md"), (ws.el as unknown as FakeEl).textContent);
});

// xterm hides its character-measuring element and its input box with its own stylesheet. Without it
// they render in the page as a row of stray characters above the terminal, so the page has to load it:
// the terminal file imports it, the build emits it, and the page links it.
test("the page loads xterm's stylesheet, so its hidden helper elements stay hidden", () => {
  const terminalSrc = readFileSync("web/agentflow/js/seatterminal.ts", "utf8");
  ok(/sendLinePaced\(/.test(terminalSrc) && !/sendBytes\(text \+ /.test(terminalSrc), "the send bar types the line and presses Enter separately");
  // Freebuff colours its text for a dark terminal (pale greens, dim greys); on the light theme they
  // vanish. xterm raises any text colour to a readable contrast against the real background.
  ok(/minimumContrastRatio:\s*4\.5/.test(terminalSrc), "the terminal keeps its text readable on the light theme");
  ok(/import\s+["']@xterm\/xterm\/css\/xterm\.css["']/.test(terminalSrc), "seatterminal.ts imports xterm's stylesheet");
  const descriptors = readFileSync("scripts/descriptors.mjs", "utf8");
  const start = descriptors.indexOf('name: "agentflow"');
  const block = descriptors.slice(start, descriptors.indexOf("\n  },", start));
  ok(/emitsCss:\s*true/.test(block), "the agentflow build emits a stylesheet");
  const html = readFileSync("web/agentflow/index.html", "utf8");
  ok(/<link[^>]+href="\/js\/bundle\.css(\?v=\d+)?"/.test(html), "index.html links the bundle's stylesheet");
});

// xterm's own stylesheet paints its viewport black, and the viewport covers the terminal's padding,
// so a black ring shows round the rows. The shared terminal panel gives the viewport the theme background.
test("the shared terminal panel paints the xterm viewport with the theme background", () => {
  const css = readFileSync("web/shared/css/components.css", "utf8");
  const rule = css.match(/\.ui-term-body \.xterm \.xterm-viewport\s*\{([^}]*)\}/);
  ok(!!rule, "components.css styles .ui-term-body .xterm .xterm-viewport, more specific than xterm's own rule");
  ok(/background(-color)?:\s*var\(--color-bg\)/.test(rule ? rule[1] : ""), "the viewport follows the theme background");
});

test("a seat removed from metadata disposes its viewer", () => {
  const { ws, views } = setup();
  ws.sync([tab()]);
  ws.select("local:solar");
  ws.sync([]);
  eq(views[0].disposed, 1, "the removed active seat was disposed");
  eq(ws.activeKey, "", "no stale active tab remains");
});

test("a tab whose terminal flag is a non-empty string allocates a renderer", () => {
  const { ws, views } = setup();
  ws.sync([tab({ terminal: "tmux attach -t qsess" as unknown as boolean })]);
  ws.select("local:solar");
  eq(views.length, 1, "a managed seat's attach command counts as a terminal");
});

test("close detaches the viewer without disposing the session", () => {
  const { ws, views } = setup();
  ws.sync([tab()]);
  ws.select("local:solar");
  ws.close();
  eq(views[0].disconnected, 1, "close closes only the viewer");
  eq(views[0].disposed, 0, "close does not dispose the renderer's tmux session");
});

run("seatsterminals");
