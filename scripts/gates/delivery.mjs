#!/usr/bin/env node
// `make verify` — the last step before a delivery. Runs ten ordered checks in
// the current worktree (the branch being delivered) against BASE (default
// af/stable-1, diffed at `git merge-base HEAD BASE`) and prints
// `PASS <name>: <detail>` / `FAIL <name>: <detail>` for each, then
// `VERIFY: PASS` (exit 0) or `VERIFY: FAIL (n)` (exit 1). Every check runs
// even after a failure. With JSON=1 it prints one JSON object on stdout and
// nothing else. It never modifies the working tree or the repo: the only
// writes are throwaway worktrees under mktemp, deleted afterwards.
//
// Usage: make verify [BASE=ref] [TEST=Name] [MAX_LINES=200] [JSON=1]
//   (TASK_FILES=a/b,c/d as env narrows check 6 to those path prefixes.)

import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

const root = process.cwd();
const BASE_REF = process.env.BASE || "af/stable-1";
const TEST = process.env.TEST || "";
const MAX_LINES = parseInt(process.env.MAX_LINES || "200", 10);
const JSON_MODE = process.env.JSON === "1";
const TASK_FILES = (process.env.TASK_FILES || "").split(",").map((s) => s.trim()).filter(Boolean);
const MIGRATE = "internal/agentflow/store/migrate.go";
const STORE_PKG = "./internal/agentflow/store/";

// One process per child, no shell (same rule as scripts/gates/*.mjs: a make
// recipe must not substitute or swallow the gate's exit status).
function run(cmd, args, cwd = root) {
  const r = spawnSync(cmd, args, { cwd, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 });
  if (r.error) return { code: 127, out: "", err: r.error.message };
  return { code: r.status, out: r.stdout || "", err: r.stderr || "" };
}
const git = (...args) => run("git", args);
const lines = (s) => s.split("\n").filter((l) => l !== "");
const tmpDirs = [];
const say = (s) => (JSON_MODE ? process.stderr.write(s + "\n") : process.stdout.write(s + "\n"));
function cleanup() {
  for (const d of tmpDirs) {
    git("worktree", "remove", "--force", d);
    rmSync(d, { recursive: true, force: true });
  }
  git("worktree", "prune");
}
// Throwaway worktree at a ref; caller must not write the delivery tree.
function scratchWorktree(ref) {
  const d = mkdtempSync(path.join(tmpdir(), "verify-"));
  tmpDirs.push(d);
  const r = git("worktree", "add", "--detach", d, ref);
  if (r.code !== 0) { tmpDirs.splice(tmpDirs.indexOf(d), 1); return null; }
  return d;
}
const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const versionsOf = (text) => [...text.matchAll(/\{(\d+),\s*migration\d+SQL\}/g)].map((m) => +m[1]);

const checks = [];
const add = (name, pass, details) => checks.push({ name, pass, details });

const head = lines(git("rev-parse", "HEAD").out)[0] || "";
const mbR = git("merge-base", "HEAD", BASE_REF);
const mb = lines(mbR.out)[0] || "";
if (mbR.code !== 0 || !mb) {
  for (const n of ["base", "gofmt", "vet", "tests", "size", "scope", "migrations", "secrets", "named-test", "web"])
    add(n, false, [`no diff base: cannot merge-base HEAD with ${BASE_REF}`]);
} else {
  // 1 base: HEAD contains the merge-base and the tree is a clean commit.
  {
    const anc = git("merge-base", "--is-ancestor", mb, "HEAD").code === 0;
    const dirty = git("status", "--porcelain").out.trim();
    add("base", anc && !dirty, anc
      ? [dirty ? `uncommitted changes:\n${dirty}` : `tree clean at ${head.slice(0, 12)} on base ${mb.slice(0, 12)}`]
      : [`${mb.slice(0, 12)} is not an ancestor of HEAD`]);
  }
  const changed = lines(git("diff", "--name-only", mb, "HEAD", "--").out);
  const goFiles = lines(git("diff", "--name-only", "--diff-filter=ACMR", mb, "HEAD", "--", "*.go").out);
  // 2 gofmt on changed .go files only.
  {
    const r = goFiles.length ? run("gofmt", ["-l", ...goFiles]) : null;
    const bad = r ? lines(r.out) : [];
    const det = !goFiles.length ? ["no changed .go files"]
      : r.code !== 0 ? [`gofmt error: ${(r.err || r.out).trim().split("\n")[0]}`]
      : bad.length ? [`unformatted: ${bad.join(", ")}`] : [`${goFiles.length} file(s) formatted`];
    add("gofmt", !r || (r.code === 0 && !bad.length), det);
  }
  // Packages owning the changed .go files, via go list (not the whole repo).
  const dirs = [...new Set(goFiles.map((f) => path.posix.dirname(f)))].filter((d) => d !== ".");
  const pkgs = [];
  for (const d of dirs) {
    const r = run("go", ["list", `./${d}`]);
    if (r.code === 0 && lines(r.out)[0]) pkgs.push(`./${d}`);
  }
  // 3 vet on those packages.
  {
    const r = pkgs.length ? run("go", ["vet", ...pkgs]) : null;
    add("vet", !r || r.code === 0, !pkgs.length ? ["no packages changed"]
      : r.code === 0 ? [`${pkgs.join(", ")} clean`] : [`vet failed:\n${(r.out + r.err).trim()}`]);
  }
  // 4 tests on those packages (+ store when migrate.go or settings change).
  {
    const testPkgs = [...pkgs];
    if ((changed.includes(MIGRATE) || changed.some((f) => f.includes("settings"))) && !testPkgs.includes(STORE_PKG))
      testPkgs.push(STORE_PKG);
    if (!testPkgs.length) add("tests", true, ["no packages changed"]);
    else {
      const r = run("go", ["test", "-count=1", ...testPkgs]);
      const fails = [...new Set([...(r.out + r.err).matchAll(/^\s*--- FAIL: (\S+)/gm)].map((m) => m[1]))];
      add("tests", r.code === 0, r.code === 0 ? [`${testPkgs.join(", ")} ok`] : [`failing: ${fails.join(", ") || "see output"}`]);
    }
  }
  // 5 size: changed lines in non-generated files <= MAX_LINES.
  {
    const GEN = /(\.pb\.go$|_generated\.go$|\.gen\.go$|zz_generated|\/bundle\.js$|\.min\.js$)/;
    const counts = [];
    let total = 0;
    for (const l of lines(git("diff", "--numstat", mb, "HEAD", "--").out)) {
      const [a, d, ...fp] = l.split("\t");
      const f = fp.join("\t");
      if (GEN.test(f)) continue;
      total += +a + +d;
      counts.push(`${f} +${a}/-${d}`);
    }
    add("size", total <= MAX_LINES, [`${total} changed line(s), limit ${MAX_LINES}`, ...counts]);
  }
  // 6 scope against TASK_FILES prefixes.
  {
    const extras = TASK_FILES.length ? changed.filter((f) => !TASK_FILES.some((p) => f.startsWith(p))) : [];
    add("scope", !extras.length, !TASK_FILES.length ? ["no file list given"]
      : extras.length ? [`outside TASK_FILES: ${extras.join(", ")}`] : [`${changed.length} file(s) inside TASK_FILES`]);
  }
  // 7 migrations ladder + no version reuse against BASE tip.
  {
    if (!changed.includes(MIGRATE)) add("migrations", true, ["migrate.go unchanged"]);
    else {
      const det = [];
      const headVers = versionsOf(git("show", `HEAD:${MIGRATE}`).out);
      const mbVers = versionsOf(git("show", `${mb}:${MIGRATE}`).out);
      const ladder = headVers.every((v, i) => v === i + 1);
      if (!ladder) det.push(`ladder broken: versions not sorted/consecutive from 1 (${headVers.join(",")})`);
      const fresh = headVers.filter((v) => !mbVers.includes(v));
      const baseVers = versionsOf(git("show", `${BASE_REF}:${MIGRATE}`).out);
      const clash = fresh.filter((v) => baseVers.includes(v));
      if (clash.length) det.push(`version(s) reused from ${BASE_REF}: ${clash.join(", ")}`);
      add("migrations", ladder && !clash.length, det.length ? det : [`ladder 1..${headVers.length} ok, new: ${fresh.join(", ") || "none"}`]);
    }
  }
  // 8 secrets and absolute paths in added lines (git diff -U0 for line numbers).
  {
    const SECRET = /(sk-[A-Za-z0-9_-]{8,}|Bearer\s+[A-Za-z0-9\-._~+/=]{16,}|api[_-]?key["'\s:=]{1,4}["']?[A-Za-z0-9\-_.]{16,}|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----)/i;
    const ABSPATH = /(\/Users\/|\/home\/)[^\s"'`]+/;
    const det = [];
    let file = "", nl = 0;
    for (const l of git("diff", "-U0", mb, "HEAD", "--").out.split("\n")) {
      if (l.startsWith("+++ ")) file = l.slice(6).replace(/^b\//, "");
      else if (l.startsWith("@@ ")) nl = +l.split("+")[1].split(",")[0];
      else if (l.startsWith("+") && !l.startsWith("+++")) {
        const body = l.slice(1);
        if (SECRET.test(body)) det.push(`${file}:${nl} secret-like string`);
        else if (!file.endsWith("_test.go") && ABSPATH.test(body)) det.push(`${file}:${nl} absolute path`);
        nl++;
      } else if (l.startsWith("-") && !l.startsWith("---")) { /* deleted: no new line */ }
    }
    add("secrets", !det.length, det.length ? det : ["no key-like strings or absolute paths in added lines"]);
  }
  // 9 named test exists in diff, passes on HEAD, fails on BASE.
  {
    if (!TEST) add("named-test", true, ["no named test given"]);
    else {
      const patch = git("diff", "-U0", mb, "HEAD", "--").out;
      const inDiff = new RegExp("^\\+.*func " + esc(TEST) + "\\(", "m").test(patch);
      const holders = goFiles.filter((f) => f.endsWith("_test.go") && new RegExp(`func ${esc(TEST)}\\(`).test(git("show", `HEAD:${f}`).out));
      const det = [];
      let ok = true;
      if (!inDiff || !holders.length) { ok = false; det.push(`${TEST} not added or modified in the diff`); }
      else {
        const hdir = [...new Set(holders.map((f) => `./${path.posix.dirname(f)}`))];
        const hr = run("go", ["test", "-count=1", `-run=^${TEST}$`, ...hdir]);
        if (hr.code !== 0) { ok = false; det.push(`${TEST} does not pass on HEAD`); }
        else det.push(`${TEST} passes on HEAD`);
        const wt = scratchWorktree(mb);
        if (!wt) { ok = false; det.push(`cannot make BASE worktree`); }
        else {
          for (const f of holders) { mkdirSync(path.join(wt, path.posix.dirname(f)), { recursive: true }); }
          let copied = false;
          for (const f of holders) {
            const c = git("show", `HEAD:${f}`);
            if (c.code === 0) { writeFileSync(path.join(wt, f), c.out); copied = true; }
          }
          const br = copied ? run("go", ["test", "-count=1", `-run=^${TEST}$`, ...hdir], wt) : { code: 1 };
          if (br.code === 0) { ok = false; det.push(`${TEST} passes on BASE too (must fail)`); }
          else det.push(`${TEST} fails on BASE as required`);
        }
      }
      add("named-test", ok, det);
    }
  }
  // 10 web typecheck + test-web when web/ changed (node_modules via temp link).
  {
    const webFiles = changed.filter((f) => f.startsWith("web/"));
    if (!webFiles.length) add("web", true, ["no web/ files changed"]);
    else {
      let cwd = root, linked = false;
      if (!existsSync(path.join(root, "node_modules"))) {
        const wt = scratchWorktree("HEAD");
        cwd = wt || root;
        const src = path.join(process.env.HOME || "", "work/uw-af14/node_modules");
        if (wt && existsSync(src)) { symlinkSync(src, path.join(wt, "node_modules")); linked = true; }
      }
      const det = [];
      let ok = true;
      const t = run("npm", ["run", "typecheck"], cwd);
      if (t.code !== 0) { ok = false; det.push(`typecheck failed:\n${(t.out + t.err).trim().split("\n").slice(-15).join("\n")}`); }
      else det.push("typecheck ok");
      const w = run(process.execPath, ["scripts/test-web.mjs"], cwd);
      if (w.code !== 0) { ok = false; det.push(`test-web failed:\n${(w.out + w.err).trim().split("\n").slice(-15).join("\n")}`); }
      else det.push("test-web ok");
      if (linked) rmSync(path.join(cwd, "node_modules"));
      add("web", ok, det);
    }
  }
}

for (const c of checks) say(`${c.pass ? "PASS" : "FAIL"} ${c.name}: ${c.details[0] ?? ""}${c.details.length > 1 ? ` (+${c.details.length - 1} more)` : ""}`);
const fails = checks.filter((c) => !c.pass).length;
if (JSON_MODE) process.stdout.write(JSON.stringify({ verify: fails ? "fail" : "pass", base: mb, head, checks }) + "\n");
else say(`VERIFY: ${fails ? `FAIL (${fails})` : "PASS"}`);
cleanup();
process.exit(fails ? 1 : 0);
