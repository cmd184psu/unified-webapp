// Run with `npm run test:web`.

import { buildSessionRow, formatAge, readSessions } from "./main";

declare const require: (id: string) => { readFileSync(path: string, enc: string): string };
const { readFileSync } = require("fs");

function check(name: string, cond: boolean, detail: string): void {
  if (!cond) throw new Error(`${name}: ${detail}`);
  console.log(`ok - ${name}`);
}

const html = readFileSync("web/termsvc/index.html", "utf8");

check("session list exists", /id="session-list"/.test(html), "web/termsvc: #session-list missing");
check(
  "session list is rendered with its role",
  /id="session-list"/.test(html) && /data-role="session-list"/.test(html),
  "web/termsvc: #session-list data-role wrong",
);

check("terminal pane exists", /id="terminal-pane"/.test(html), "web/termsvc: #terminal-pane missing");
check(
  "terminal pane is rendered with its role",
  /id="terminal-pane"/.test(html) && /data-role="terminal-pane"/.test(html),
  "web/termsvc: #terminal-pane data-role wrong",
);

console.log("web/termsvc: rendered DOM exposes the list and terminal pane");

// The page's own stylesheet must define the classes its markup and script use,
// and rely on the shared theme tokens instead of literal colours. It once
// shipped as the comment "/* termsvc */", which left native buttons and no layout.
const css = readFileSync("web/termsvc/js/termsvc.css", "utf8");
const mainSrc = readFileSync("web/termsvc/js/main.ts", "utf8");
const terminalSrc = readFileSync("web/termsvc/js/terminal.ts", "utf8");

for (const cls of [
  "termsvc-toolbar",
  "btn",
  "btn-primary",
  "btn-danger",
  "btn-ghost",
  "session-row",
  "is-selected",
  "session-url",
  "session-url-link",
  "is-dead",
]) {
  check(`stylesheet defines .${cls}`, new RegExp(`\\.${cls}\\b`).test(css), `web/termsvc/js/termsvc.css: .${cls} missing`);
}
check(
  "stylesheet themes the page from shared tokens",
  /var\(--color-bg\)/.test(css) && /var\(--color-text\)/.test(css) && /var\(--font-body\)/.test(css),
  "web/termsvc/js/termsvc.css: body is not themed from --color-bg, --color-text and --font-body",
);
check(
  "stylesheet has no literal colours",
  !/#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(/.test(css),
  "web/termsvc/js/termsvc.css: use theme tokens, not literal colours",
);

check(
  "terminal session can take keyboard focus",
  /\bfocus\(\): void\s*\{[^}]*this\.term\.focus\(\)/.test(terminalSrc),
  "web/termsvc/js/terminal.ts: TerminalSession.focus() missing",
);
check(
  "opening a session focuses the terminal",
  /terminal\.attach\(name\);\s*terminal\.focus\(\);/.test(mainSrc),
  "web/termsvc/js/main.ts: openSession must focus the terminal after attach",
);

console.log("web/termsvc: stylesheet and focus checks passed");

class FakeElement {
  className = "";
  textContent = "";
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  children: FakeElement[] = [];

  constructor(public tagName: string) {}

  get classList() {
    const self = this;
    return {
      add(name: string): void {
        if (!self.className.split(" ").includes(name)) {
          self.className = `${self.className} ${name}`.trim();
        }
      },
      contains(name: string): boolean {
        return self.className.split(" ").includes(name);
      },
    };
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, value);
  }

  getAttribute(name: string): string | null {
    return this.attrs.has(name) ? (this.attrs.get(name) as string) : null;
  }

  append(...nodes: FakeElement[]): void {
    this.children.push(...nodes);
  }

  addEventListener(): void {}
}

(globalThis as unknown as { document: unknown }).document = {
  createElement: (tag: string) => new FakeElement(tag),
};

function findRole(root: FakeElement, role: string): FakeElement | null {
  for (const child of root.children) {
    if (child.getAttribute("data-role") === role) return child;
    const nested = findRole(child, role);
    if (nested) return nested;
  }
  return null;
}

const fixedNow = 1_700_000_180_000;

check("formatAge returns empty for an unset started time", formatAge(0, fixedNow) === "", "expected empty");
check("formatAge returns seconds under a minute", formatAge(fixedNow - 5_000, fixedNow) === "5s", `got ${formatAge(fixedNow - 5_000, fixedNow)}`);
check("formatAge returns minutes under an hour", formatAge(fixedNow - 3 * 60_000, fixedNow) === "3m", `got ${formatAge(fixedNow - 3 * 60_000, fixedNow)}`);
check("formatAge returns hours under a day", formatAge(fixedNow - 2 * 3_600_000, fixedNow) === "2h", `got ${formatAge(fixedNow - 2 * 3_600_000, fixedNow)}`);
check("formatAge returns days at a day or more", formatAge(fixedNow - 4 * 86_400_000, fixedNow) === "4d", `got ${formatAge(fixedNow - 4 * 86_400_000, fixedNow)}`);

const listed = readSessions({
  sessions: ["dev"],
  session_info: {
    dev: {
      command: ["/bin/sh", "-c", "sleep 30"],
      dead: true,
      cols: 120,
      rows: 40,
      started: fixedNow - 180_000,
    },
  },
});
check(
  "readSessions fills command, state, size and started from session_info",
  listed.length === 1 &&
    listed[0].command === "/bin/sh -c sleep 30" &&
    listed[0].dead === true &&
    listed[0].cols === 120 &&
    listed[0].rows === 40 &&
    listed[0].started === fixedNow - 180_000,
  JSON.stringify(listed),
);

const bare = readSessions({ sessions: ["plain"] });
check(
  "readSessions tolerates a reply without session_info",
  bare.length === 1 &&
    bare[0].command === "" &&
    bare[0].dead === false &&
    bare[0].cols === 0 &&
    bare[0].rows === 0 &&
    bare[0].started === 0,
  JSON.stringify(bare),
);
const partial = readSessions({
  sessions: ["plain"],
  session_info: { other: { command: ["x"], dead: false, cols: 80, rows: 24, started: fixedNow } },
});
check(
  "a session with no session_info entry keeps defaults",
  partial[0].command === "" && partial[0].dead === false && partial[0].cols === 0 && partial[0].rows === 0 && partial[0].started === 0,
  JSON.stringify(partial),
);

const row = buildSessionRow(listed[0], fixedNow) as unknown as FakeElement;
check("row shows the command", findRole(row, "session-command")?.textContent === "/bin/sh -c sleep 30", JSON.stringify(findRole(row, "session-command")?.textContent));
check("row shows dead state", findRole(row, "session-state")?.textContent === "dead", JSON.stringify(findRole(row, "session-state")?.textContent));
check("row shows the size", findRole(row, "session-size")?.textContent === "120x40", JSON.stringify(findRole(row, "session-size")?.textContent));
check("row shows the age for the fixed now", findRole(row, "session-age")?.textContent === "3m", JSON.stringify(findRole(row, "session-age")?.textContent));
check("dead row carries the is-dead class", row.classList.contains("is-dead"), `className=${row.className}`);

const plainRow = buildSessionRow(bare[0], fixedNow) as unknown as FakeElement;
check("a reply without session_info still renders the name", findRole(plainRow, "session-name")?.textContent === "plain", JSON.stringify(findRole(plainRow, "session-name")?.textContent));
check("alive row shows alive state", findRole(plainRow, "session-state")?.textContent === "alive", JSON.stringify(findRole(plainRow, "session-state")?.textContent));

console.log("web/termsvc: session row and age checks passed");
