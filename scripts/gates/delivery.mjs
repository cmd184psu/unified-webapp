#!/usr/bin/env node
// Delivery gate for the current commit. Tests and dependency installation run
// in isolated worktrees, and both sides of the diff are pinned to commit IDs.
import { spawnSync } from "node:child_process";
import { copyFileSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = process.cwd();
const baseRef = process.env.BASE || "af/stable-1";
const test = process.env.TEST || "";
const maxLines = Number(process.env.MAX_LINES || "200");
const taskFiles = (process.env.TASK_FILES || "").split(",").map((name) => name.trim()).filter(Boolean);
const migrationFile = "internal/agentflow/store/migrate.go";
const names = ["base", "gofmt", "vet", "tests", "size", "scope", "migrations", "secrets", "named-test", "web"];
const checks = new Map();
const scratchDirs = [];
const formatCheck = (name, pass, ...details) => ({ name, pass, details });
const record = (name, pass, ...details) => checks.set(name, formatCheck(name, pass, ...details));

function run(cmd, args, cwd = root, input) {
  const result = spawnSync(cmd, args, {
    cwd, input, encoding: "utf8", maxBuffer: 64 * 1024 * 1024,
    env: { ...process.env, GIT_OPTIONAL_LOCKS: "0" },
  });
  return { code: result.status, out: result.stdout || "", err: result.stderr || "", error: result.error || result.signal };
}

function requireSuccess(result, label) {
  if (result.code !== 0) throw new Error(`${label}: ${result.error || result.err.trim() || `exit ${result.code}`}`);
  return result.out;
}

const git = (...args) => run("git", args);
const gitOut = (label, ...args) => requireSuccess(git(...args), label);
const short = (sha) => sha.slice(0, 12);
const unique = (items) => [...new Set(items)];
const goPackage = (dir) => dir === "." ? "." : `./${dir}`;
const testFile = (name) => name?.endsWith("_test.go");
const secret = /(\bsk-[A-Za-z0-9_-]{8,}|\bBearer\s+[A-Za-z0-9\-._~+/=]{16,}|\bapi[_-]?key["'\s:=]{1,4}["']?[A-Za-z0-9\-_.]{16,}|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----)/i;
const absolutePath = /\/(?:Users|home)\//;

function diagnostic(result) {
  if (result.error) return String(result.error);
  const lines = (result.out + result.err).trim().split("\n");
  const failures = lines.filter((line) => /^\s*--- FAIL:/.test(line));
  return unique([...failures.slice(0, 10), ...lines.slice(-12)])
    .map((line) => secret.test(line) ? "[secret-like text omitted]" : line).join("\n");
}

function scratchWorktree(ref) {
  const dir = mkdtempSync(path.join(realpathSync(tmpdir()), "verify-"));
  scratchDirs.push(dir);
  gitOut(`cannot create scratch worktree at ${short(ref)}`, "-c", "core.hooksPath=/dev/null",
    "worktree", "add", "--quiet", "--detach", dir, ref);
  return dir;
}

function cleanup() {
  const errors = [];
  for (const dir of scratchDirs) {
    try {
      if (git("worktree", "remove", "--force", dir).code !== 0) {
        const worktrees = gitOut("cannot list scratch worktrees", "worktree", "list", "--porcelain", "-z");
        if (worktrees.split("\0").includes(`worktree ${dir}`)) throw new Error(`cannot remove scratch worktree ${dir}`);
        rmSync(dir, { recursive: true, force: true });
      }
    } catch (error) {
      errors.push(error.message);
    }
  }
  return errors;
}

function changesBetween(mergeBase, head) {
  const diff = gitOut("cannot read delivery diff", "diff", "--raw", "--numstat", "--patch", "-z", "--find-renames",
    "--no-color", "--no-ext-diff", "--no-textconv", "--no-relative", "--ignore-submodules=none",
    "--inter-hunk-context=0", "-U0", mergeBase, head, "--");
  if (!diff) return [];
  const separator = diff.indexOf("\0\0");
  if (separator < 0) throw new Error("missing Git diff metadata");
  const fields = diff.slice(0, separator).split("\0");
  const patches = diff.slice(separator + 2).split(/^diff --git /m).slice(1);
  const changes = [];
  let index = 0;
  while (fields[index]?.startsWith(":")) {
    const [, newMode, , , status] = fields[index++].slice(1).split(" ");
    const oldPath = fields[index++];
    const newPath = /^[RC]/.test(status) ? fields[index++] : oldPath;
    changes.push({ oldPath: status === "A" ? null : oldPath, newPath: status === "D" ? null : newPath, newMode, status });
  }
  for (const [number, change] of changes.entries()) {
    const entry = /^(\d+|-)\t(\d+|-)\t([\s\S]*)$/.exec(fields[index++]);
    if (!entry) throw new Error("invalid Git line counts");
    const [, added, deleted, name] = entry;
    const [oldName, newName] = name === "" ? [fields[index++], fields[index++]] : [name, name];
    if ((change.oldPath && change.oldPath !== oldName) || (change.newPath && change.newPath !== newName)) {
      throw new Error("Git file list and line counts disagree");
    }
    change.count = added === "-" ? null : Number(added) + Number(deleted);
    change.patch = patches[number];
  }
  if (index !== fields.length || changes.length !== patches.length) throw new Error("incomplete Git diff");
  return changes;
}

function scanPatch(patch, visit) {
  let lineNumber = 0;
  let inHunk = false;
  for (const line of patch.split("\n")) {
    const hunk = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@/.exec(line);
    if (hunk) {
      inHunk = true;
      lineNumber = Number(hunk[1]);
      visit({ start: lineNumber, count: Number(hunk[2] ?? 1) });
    } else if (inHunk && line.startsWith("+")) {
      visit({ lineNumber: lineNumber++, text: line.slice(1) });
    }
  }
}

function scratchPath(cwd, file) {
  let parent = cwd;
  for (const part of path.posix.dirname(file).split("/").filter((part) => part !== ".")) {
    parent = path.join(parent, part);
    const stat = lstatSync(parent, { throwIfNoEntry: false });
    if (!stat) break;
    if (!stat.isDirectory()) throw new Error(`scratch path crosses a non-directory: ${file}`);
  }
  return path.join(cwd, file);
}

function checkGo(changes, cwd) {
  const goFiles = changes.filter(({ newMode, newPath }) => newMode.startsWith("100") && newPath?.endsWith(".go"))
    .map(({ newPath }) => newPath);
  const formatting = [];
  for (const file of goFiles) {
    const result = run("gofmt", ["-l", `./${file}`], cwd);
    if (result.code !== 0) formatting.push(`${file}: ${diagnostic(result)}`);
    else if (result.out) formatting.push(`unformatted: ${file}`);
  }
  record("gofmt", !formatting.length, ...(formatting.length ? formatting : [`${goFiles.length} changed Go file(s) formatted`]));

  const dirs = new Set();
  for (const file of changes.flatMap(({ oldPath, newPath }) => [oldPath, newPath]).filter(Boolean)) {
    dirs.add(path.posix.dirname(file));
  }
  const pkgs = [];
  for (const dir of dirs) {
    let entries;
    try {
      const packageDir = scratchPath(cwd, dir);
      if (lstatSync(packageDir, { throwIfNoEntry: false })?.isSymbolicLink()) continue;
      entries = readdirSync(packageDir, { withFileTypes: true });
    } catch (error) {
      if (["ENOENT", "ENOTDIR"].includes(error.code)) continue;
      throw error;
    }
    if (!entries.some((entry) => entry.isFile() && entry.name.endsWith(".go"))) continue;
    const pkg = goPackage(dir);
    const result = run("go", ["list", "-e", "-json", pkg], cwd);
    if (result.code === 0) {
      const info = JSON.parse(result.out);
      if (/^(?:no Go files in |build constraints exclude all Go files in )/.test(info.Error?.Err || "")) continue;
    }
    pkgs.push(pkg);
  }

  for (const [check, args] of [["vet", ["vet"]], ["tests", ["test", "-count=1"]]]) {
    if (!pkgs.length) record(check, true, "no buildable packages changed");
    else {
      const result = run("go", [...args, ...pkgs], cwd);
      record(check, result.code === 0, result.code === 0 ? pkgs.join(", ") : diagnostic(result));
    }
  }
}

function checkSize(changes) {
  const total = changes.reduce((sum, change) => sum + change.count, 0);
  const binaries = changes.filter(({ count }) => count === null).map(({ newPath, oldPath }) => newPath || oldPath);
  const valid = /^\d+$/.test(process.env.MAX_LINES || "200") && Number.isSafeInteger(maxLines);
  const details = [valid ? `${total} changed text line(s), limit ${maxLines}` : "MAX_LINES must be a nonnegative integer"];
  if (binaries.length) details.push(`cannot count changed lines in binary files: ${binaries.join(", ")}`);
  record("size", valid && !binaries.length && total <= maxLines, ...details);
}

function migrationVersions(ref) {
  const source = gitOut(`cannot read migration ladder at ${short(ref)}`, "show", `${ref}:${migrationFile}`);
  const table = /^var migrations = \[\]migration\{\s*\n([\s\S]*?)^\}/m.exec(source);
  if (!table) throw new Error(`missing migration ladder at ${short(ref)}`);
  const rows = table[1].trim().split("\n").filter((line) => line.trim() && !line.trimStart().startsWith("//"));
  const versions = rows.map((line) => /^\s*\{(\d+),\s*migration\1SQL\},\s*(?:\/\/.*)?$/.exec(line)?.[1]);
  if (!rows.length || versions.some((version) => version === undefined)) {
    throw new Error(`invalid migration ladder entry at ${short(ref)}`);
  }
  return versions.map(Number);
}

function checkMigrations(mergeBase, base, head, changed) {
  const current = migrationVersions(head);
  const issues = [];
  if (current.some((version, index) => version !== index + 1)) {
    issues.push(`ladder broken: versions must be sorted, unique and consecutive from 1 (${current.join(", ")})`);
  }
  if (changed.includes(migrationFile)) {
    const previous = migrationVersions(mergeBase);
    const baseVersions = new Set(migrationVersions(base));
    const collisions = current.filter((version) => !previous.includes(version) && baseVersions.has(version));
    if (current.length < previous.length) issues.push("migration ladder shrank");
    if (collisions.length) issues.push(`version(s) reused from ${baseRef}: ${unique(collisions).join(", ")}`);
  }
  record("migrations", !issues.length, ...(issues.length ? issues : [`ladder 1..${current.length} ok`]));
}

function namedEvents(result) {
  return result.out.split("\n").filter((line) => line.startsWith("{")).map((line) => JSON.parse(line));
}

function runNamedTest(cwd, pkg) {
  const escaped = test.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return run("go", ["test", "-json", "-count=1", `-run=^${escaped}$`, pkg], cwd);
}

function checkNamedTest(changes, cwd, mergeBase) {
  if (!test) {
    record("named-test", true, "no named test given");
    return;
  }
  const testChanges = changes.filter(({ newPath, newMode }) => testFile(newPath) && newMode.startsWith("100"));
  if (!testChanges.length) {
    record("named-test", false, `${test} not added or modified in the diff`);
    return;
  }
  const locations = JSON.parse(requireSuccess(run("go", [
    "run", fileURLToPath(new URL("./delivery-test-range.go", import.meta.url)), test,
  ], cwd, JSON.stringify(testChanges.map(({ newPath }) => newPath))), "cannot locate named test"));
  const matches = testChanges.filter(({ newPath, patch }) => {
    const location = locations[newPath];
    if (!location) return false;
    let changed = false;
    scanPatch(patch, ({ start, count }) => {
      if (start === undefined) return;
      if (count ? start <= location.end && start + count > location.start : start >= location.start && start < location.end) {
        changed = true;
      }
    });
    return changed;
  });

  if (matches.length !== 1) {
    record("named-test", false, matches.length ? `${test} is ambiguous in the diff` : `${test} not added or modified in the diff`);
    return;
  }
  const file = matches[0].newPath;
  const pkg = goPackage(path.posix.dirname(file));
  const onHead = runNamedTest(cwd, pkg);
  if (onHead.code !== 0 || !namedEvents(onHead).some((event) => event.Action === "pass" && event.Test === test)) {
    record("named-test", false, `${test} did not run and pass on HEAD`);
    return;
  }
  const baseDir = scratchWorktree(mergeBase);
  for (const { oldPath, newPath, status } of testChanges) {
    if (status.startsWith("R") && testFile(oldPath) && oldPath !== newPath) {
      rmSync(scratchPath(baseDir, oldPath), { force: true });
    }
  }
  for (const { newPath } of testChanges) {
    const destination = scratchPath(baseDir, newPath);
    mkdirSync(path.dirname(destination), { recursive: true });
    rmSync(destination, { force: true });
    copyFileSync(path.join(cwd, newPath), destination);
  }
  const onBase = runNamedTest(baseDir, pkg);
  const events = namedEvents(onBase);
  const failedTest = events.some((event) => event.Action === "fail" && event.Test === test);
  const { start, end } = locations[file];
  const compilerErrors = (events.filter((event) => event.Action === "build-output").map((event) => event.Output).join("") +
    onBase.err).split("\n").filter((line) => line.trim() && !line.startsWith("#"));
  const rejectedTest = compilerErrors.length > 0 && compilerErrors.every((line) => {
    const at = /^(.+?):(\d+):\d+:/.exec(line);
    return at && path.resolve(baseDir, at[1]) === path.join(baseDir, file) && Number(at[2]) >= start && Number(at[2]) <= end;
  });
  const failed = onBase.code === 1 && (failedTest || rejectedTest);
  record("named-test", failed, `${test} passes on HEAD`, failed
    ? `${test} fails on BASE as required${rejectedTest ? " (compiler rejected the copied test)" : ""}`
    : `${test} did not demonstrate a failure on BASE`);
}

function checkWeb(cwd) {
  const install = run("npm", ["ci", "--ignore-scripts", "--no-audit", "--no-fund"], cwd);
  if (install.code !== 0) {
    record("web", false, `npm ci failed:\n${diagnostic(install)}`);
    return;
  }
  const typecheck = run("npm", ["run", "typecheck"], cwd);
  const tests = run(process.execPath, ["scripts/test-web.mjs"], cwd);
  record("web", typecheck.code === 0 && tests.code === 0,
    typecheck.code === 0 ? "typecheck ok" : `typecheck failed:\n${diagnostic(typecheck)}`,
    tests.code === 0 ? "test-web ok" : `test-web failed:\n${diagnostic(tests)}`);
}

function perform(checksToRun, fn) {
  try {
    fn();
  } catch (error) {
    for (const name of checksToRun) {
      if (!checks.has(name)) record(name, false, error.message);
    }
  }
}

let head = "";
let mergeBase = "";
try {
  head = gitOut("cannot resolve HEAD", "rev-parse", "--verify", "HEAD^{commit}").trim();
  const base = gitOut("cannot resolve BASE", "rev-parse", "--verify", "--end-of-options", `${baseRef}^{commit}`).trim();
  mergeBase = gitOut(`no merge-base for HEAD and ${baseRef}`, "merge-base", head, base).trim();
  const status = gitOut("cannot check worktree status", "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none");
  record("base", !status, status ? `uncommitted changes:\n${status.trimEnd()}` : `tree clean at ${short(head)} on base ${short(mergeBase)}`);
  const changes = changesBetween(mergeBase, head);
  const changed = unique(changes.flatMap(({ oldPath, newPath }) => [oldPath, newPath]).filter(Boolean));
  const extras = taskFiles.length ? changed.filter((file) => !taskFiles.some((allowed) =>
    file === allowed || file.startsWith(allowed.endsWith("/") ? allowed : allowed + "/"))) : [];
  record("scope", !extras.length, extras.length ? `outside TASK_FILES: ${extras.join(", ")}`
    : taskFiles.length ? `${changed.length} file path(s) inside TASK_FILES` : "no file list given");

  checkSize(changes);
  perform(["migrations"], () => checkMigrations(mergeBase, base, head, changed));
  const findings = [];
  for (const { newPath, patch } of changes) {
    scanPatch(patch, ({ lineNumber, text }) => {
      if (text === undefined) return;
      if (secret.test(text)) findings.push(`${newPath}:${lineNumber} secret-like string`);
      if (absolutePath.test(text)) findings.push(`${newPath}:${lineNumber} absolute path`);
    });
  }
  const findingsSummary = findings.slice(0, 20);
  if (findings.length > findingsSummary.length) findingsSummary.push(`${findings.length} total findings`);
  record("secrets", !findings.length, ...(findings.length ? findingsSummary : ["no key-like strings or absolute paths in added lines"]));

  const webChanged = changed.some((file) => file.startsWith("web/"));
  const cwd = changes.length ? scratchWorktree(head) : root;
  perform(["gofmt", "vet", "tests"], () => checkGo(changes, cwd));
  perform(["named-test"], () => checkNamedTest(changes, cwd, mergeBase));
  perform(["web"], () => webChanged ? checkWeb(cwd) : record("web", true, "no web/ files changed"));
} catch (error) {
  for (const name of names) {
    if (!checks.has(name)) record(name, false, error.message);
  }
} finally {
  const errors = cleanup();
  if (errors.length) record("base", false, ...checks.get("base").details, ...errors);
}

const ordered = names.map((name) => checks.get(name));
const failed = ordered.filter((check) => !check.pass).length;
if (process.env.JSON === "1") {
  process.stdout.write(JSON.stringify({ verify: failed ? "fail" : "pass", base: mergeBase, head, checks: ordered }) + "\n");
} else {
  for (const { name, pass, details } of ordered) {
    process.stdout.write(`${pass ? "PASS" : "FAIL"} ${name}: ${details.join("\n  ")}\n`);
  }
  process.stdout.write(`VERIFY: ${failed ? `FAIL (${failed})` : "PASS"}\n`);
}
process.exitCode = failed ? 1 : 0;
