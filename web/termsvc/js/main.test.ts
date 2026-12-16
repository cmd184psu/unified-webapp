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
