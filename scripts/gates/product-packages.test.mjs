import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { indexedPaths, productDirectories, verify } from './product-packages.mjs';

const makefile = readFileSync(fileURLToPath(new URL('../../Makefile', import.meta.url)), 'utf8');

// The coordinator verified the historical recipe and candidate Makefile identity.
// These fixtures exercise those recipes, not full historical checkouts.

// A standalone v2 index with staged paths; no repository or Git process is used.
function index(paths) {
  const header = Buffer.alloc(12);
  header.write('DIRC');
  header.writeUInt32BE(2, 4);
  header.writeUInt32BE(paths.length, 8);
  const entries = paths.map((name) => {
    const bytes = Buffer.from(name);
    const entry = Buffer.alloc(Math.ceil((62 + bytes.length + 1) / 8) * 8);
    entry.writeUInt16BE(Math.min(bytes.length, 0xfff), 60);
    bytes.copy(entry, 62);
    return entry;
  });
  return Buffer.concat([header, ...entries, Buffer.alloc(20)]);
}

function put(root, name, contents) {
  const destination = path.join(root, name);
  mkdirSync(path.dirname(destination), { recursive: true });
  writeFileSync(destination, contents);
}

function fixture(makefileContents) {
  const root = mkdtempSync(path.join(tmpdir(), 'product-packages-'));
  put(root, 'Makefile', makefileContents);
  // make check asks for the web tools' inputs, though this test never installs them.
  for (const f of ['package.json', 'package-lock.json', 'web/botchat/package.json', 'web/botchat/package-lock.json']) put(root, f, '{}\n');
  put(root, 'go.mod', 'module fixture\n\ngo 1.20\n');
  put(root, 'cmd/app/main.go', 'package main\nfunc main() {}\n');
  put(root, 'internal/ready/ready.go', 'package ready\n');
  // A staged but incomplete generated workspace must not poison product tests.
  put(root, 'data/agentflow/worktrees/staged/broken.go', 'package staged\nfunc Broken(\n');
  put(root, 'internal/testdata/smoke/main.go', 'package main\nfunc main() {}\n');
  put(root, 'internal/testdata/stub/main.go', 'package main\nfunc main() {}\n');
  put(root, '.git/index', index([
    'cmd/app/main.go', 'internal/ready/ready.go', 'data/agentflow/worktrees/staged/broken.go',
    'internal/testdata/smoke/main.go', 'internal/testdata/stub/main.go',
    'internal/agentflow/worktrees/generated/cmd/app/main.go',
    'internal/.agents/workspaces/generated/internal/app.go',
  ]));
  return root;
}

function make(root, target) {
  return spawnSync('make', ['-o', 'web-gen', '-o', 'web-verify', '-o', 'test-web', '-o', 'gates', target], {
    cwd: root, encoding: 'utf8',
  });
}

test('index parsing and generated workspace exclusions', () => {
  const paths = ['cmd/app/main.go', 'internal/a/a.go', 'internal/agentflow/workspaces/w/cmd/x.go', 'internal/.agents/worktrees/x/go.go', 'internal/testdata/smoke/main.go', 'cmd/testdata/stub/main.go'];
  assert.deepEqual(productDirectories(indexedPaths(index(paths))), ['cmd/app', 'internal/a']);
  assert.throws(() => indexedPaths(Buffer.from('bad')), /invalid index/);
});

test('disposable staged package: compare both targets and exercise Make', (t) => {
  // The supplied historical evidence identifies 4b13dbf's Go recipe and says
  // the kept Makefile matches ce59156 and fc24ce7. The fixtures reproduce the
  // recipe change; they are not checkouts of the historical commits.
  const baseMakefile = makefile.replace('go test -race -timeout=2h ./cmd/... ./internal/...', 'go test -race -timeout=2h ./...');
  assert.notEqual(baseMakefile, makefile, 'candidate Go recipe must match the supplied evidence');
  t.diagnostic('The coordinator verified commit ancestry and Makefile recipes; runtime results for full historical checkouts are unavailable under the Git restriction.');
  const base = fixture(baseMakefile);
  const candidate = fixture(makefile);
  try {
    assert.throws(() => verify(base), /full-test: generated packages selected:.*data\/agentflow\/worktrees\/staged/);
    for (const target of ['full-test', 'check']) {
      const run = make(base, target);
      assert.equal(run.error, undefined);
      assert.notEqual(run.status, 0, `${target} on the synthetic base must fail`);
      assert.match(run.stdout + run.stderr, /data\/agentflow\/worktrees\/staged|broken\.go/);
      t.diagnostic(`4b13dbf recipe fixture ${target}: reached the staged workspace and failed on broken.go.`);
    }
    const result = verify(candidate);
    for (const target of ['full-test', 'check']) {
      assert.deepEqual(result[target].missing, []);
      assert.deepEqual(result[target].generated, []);
      assert.deepEqual(result[target].tracked, ['cmd/app', 'internal/ready']);
      assert.ok(!result[target].tracked.some((p) => p.includes('worktrees') || p.includes('.agents')));
      const run = make(candidate, target);
      assert.equal(run.error, undefined);
      assert.equal(run.status, 0, `${target} on candidate: ${run.stdout}\n${run.stderr}`);
      assert.doesNotMatch(run.stdout + run.stderr, /broken\.go/);
      t.diagnostic(`Candidate ${target}: covered both tracked product packages and succeeded without the staged workspace.`);
    }
  } finally {
    rmSync(base, { recursive: true, force: true });
    rmSync(candidate, { recursive: true, force: true });
  }
});

test('guard rejects a missing product package', () => {
  const root = fixture(makefile.replace('-timeout=2h ./cmd/... ./internal/...', '-timeout=2h ./cmd/...'));
  try {
    assert.throws(() => verify(root), /tracked packages not selected: internal\/ready/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
