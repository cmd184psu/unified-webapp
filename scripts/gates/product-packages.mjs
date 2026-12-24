#!/usr/bin/env node
// Compare the Go packages selected by Make with product files in the index. full-test (the CI run) and
// check must each cover every product package; test is the light developer run and may leave the slow
// packages out.
// The index is read directly because this gate must not invoke Git.
import { readFileSync, realpathSync, statSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

function indexPath(root) {
  const dotgit = path.join(root, '.git');
  if (statSync(dotgit).isDirectory()) return path.join(dotgit, 'index');
  const match = /^gitdir: (.+)\s*$/.exec(readFileSync(dotgit, 'utf8').trim());
  if (!match) throw new Error('invalid .git file');
  return path.join(path.resolve(root, match[1]), 'index');
}

export function indexedPaths(index) {
  if (index.toString('ascii', 0, 4) !== 'DIRC') throw new Error('invalid index signature');
  const version = index.readUInt32BE(4);
  if (version !== 2 && version !== 3) throw new Error(`unsupported index version ${version}`);
  const count = index.readUInt32BE(8);
  const result = [];
  let offset = 12;
  for (let i = 0; i < count; i++) {
    const start = offset;
    if (offset + 62 > index.length) throw new Error('truncated index entry');
    const flags = index.readUInt16BE(offset + 60);
    offset += 62;
    if (flags & 0x4000) {
      if (version < 3 || offset + 2 > index.length) throw new Error('invalid extended index entry');
      offset += 2;
    }
    const end = index.indexOf(0, offset);
    if (end < 0) throw new Error('unterminated index path');
    result.push(index.toString('utf8', offset, end));
    offset = start + Math.ceil((end + 1 - start) / 8) * 8;
    if (offset > index.length) throw new Error('truncated index padding');
  }
  // Split indexes omit entries held in sharedindex; never report a false pass.
  for (let pos = offset; pos + 8 <= index.length - 20;) {
    const signature = index.toString('ascii', pos, pos + 4);
    const size = index.readUInt32BE(pos + 4);
    if (pos + 8 + size > index.length - 20) throw new Error('truncated index extension');
    if (signature === 'link') throw new Error('split indexes are not supported');
    pos += 8 + size;
  }
  return result;
}

export function productDirectories(paths) {
  return [...new Set(paths.filter((p) => /^(cmd|internal)\/.+\.go$/.test(p))
    .filter((p) => !p.split('/').some((part) => part === '.agents') && !/(^|\/)agentflow\/(worktrees|workspaces)\//.test(p))
    .filter((p) => !/(^|\/)testdata\/(smoke|stub)\//.test(p))
    .map((p) => path.posix.dirname(p)))].sort();
}

function run(command, args, root) {
  const result = spawnSync(command, args, { cwd: root, encoding: 'utf8' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} ${args.join(' ')} failed: ${result.stderr || result.stdout}`);
  return result.stdout;
}

export function verify(rootArg) {
  // go list prints paths as the inherited $PWD spells them, so a checkout reached
  // through a symlink (such as /tmp on macOS) must be compared by real path on
  // both sides.
  const root = realpathSync(rootArg);
  const tracked = productDirectories(indexedPaths(readFileSync(indexPath(root))));
  if (!tracked.length) throw new Error('index contains no product Go packages');
  const results = {};
  for (const target of ['full-test', 'check']) {
    const recipes = run('make', ['-n', '-o', 'web-gen', target], root).split('\n');
    const tests = recipes.filter((line) => /^\s*go\s+test\s/.test(line));
    if (tests.length !== 1) throw new Error(`${target}: expected exactly one go test recipe, found ${tests.length}`);
    const words = tests[0].trim().split(/\s+/);
    // Reject shell syntax and flags that consume arguments instead of silently
    // interpreting a changed recipe as package patterns.
    if (words.some((word) => /[;&|$`'"\\()<>]/.test(word))) throw new Error(`${target}: unsupported go test recipe`);
    const patterns = words.slice(2).filter((word) => !word.startsWith('-'));
    if (!patterns.length) throw new Error(`${target}: no package patterns`);
    const selected = new Set(run('go', ['list', '-e', '-f', '{{.Dir}}', ...patterns], root)
      .split('\n').filter(Boolean).map((dir) => path.relative(root, realpathSync(dir)).split(path.sep).join('/')));
    const missing = tracked.filter((dir) => !selected.has(dir));
    const generated = [...selected].filter((dir) => /(^|\/)agentflow\/(worktrees|workspaces)\//.test(dir)).sort();
    results[target] = { tracked, selected: [...selected].sort(), missing, generated };
    if (missing.length) throw new Error(`${target}: tracked packages not selected: ${missing.join(', ')}`);
    if (generated.length) throw new Error(`${target}: generated packages selected: ${generated.join(', ')}`);
  }
  return results;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const results = verify(process.cwd());
    for (const [target, result] of Object.entries(results)) console.log(`product-packages: ${target}: ${result.tracked.length} tracked packages covered`);
  } catch (error) {
    console.error(`product-packages: FAIL ${error.message}`);
    process.exitCode = 1;
  }
}
