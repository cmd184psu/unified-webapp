// Run with `npm run test:web`.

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
