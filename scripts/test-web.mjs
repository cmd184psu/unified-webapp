#!/usr/bin/env node
// The test driver — the same esbuild JS API driver as build-web.mjs, over a
// small fixed list of test suites (PLAN-ui-unification-phase1.md §3 Step 3,
// driver rule 11).
//
// Two runner modes:
//   "esbuild-cjs"  bundle:true, platform:"node", format:"cjs",
//                  target:"node18", logLevel:"warning" — the four flags
//                  test:web used from the start — piped to `node`, plus
//                  loader {".css":"empty"}: a module that imports a stylesheet
//                  (the xterm terminal) still bundles, and the tests, which run
//                  in node and render nothing, get no styles.
//   "node-test"    spawnSync(process.execPath, ["--test", file],
//                  { cwd: repoRoot }) — for web/grocery/app.test.js, which
//                  uses node:test and import.meta.dirname and cannot run
//                  through the esbuild-cjs pipeline.
//
// Warnings are failures here too (rule 7): both drivers set
// logLevel:"warning" and exit non-zero when result.warnings.length > 0.
//
// This is a fixed list, not scripts/descriptors.mjs's array: that module is
// build-artifact data only (§4's descriptors.mjs edit-trail — test suites
// are not build artifacts, so WEB_ARTIFACTS never needs to know about them).
//
// Usage: node scripts/test-web.mjs

import * as esbuild from "esbuild";
import { spawnSync } from "node:child_process";
import path from "node:path";

const repoRoot = path.resolve(import.meta.dirname, "..");
process.chdir(repoRoot);

function fail(message) {
  process.stderr.write(`test-web: FAIL ${message}\n`);
  process.exit(1);
}

// The four suites test:web ran before C4, plus web/grocery/app.test.js
// (driver rule 11), plus web/shared/ts/modal.test.ts, added here at C4
// (A7.13), plus web/shared/ts/toast.test.ts, added at phase2 C2 (§5 Step 2.5),
// plus web/shared/ts/theme.test.ts, added at phase2 C3 (§5 Step 3.4), plus
// web/shared/ts/menu.test.ts, added at phase2 C4 (§5 Step 4.4).
// plus web/shared/ts/patchlist.test.ts and web/shared/ts/queuepanel.test.ts,
// added at PLAN-utuber-taskmaster-lane.md Phase 4 (D10 shared queue panel).
const suites = [
  { name: "admin-passkeyform", entry: "web/admin/js/passkeyform.test.ts", runner: "esbuild-cjs" },
  { name: "admin-keyscope", entry: "web/admin/js/keyscope.test.ts", runner: "esbuild-cjs" },
  { name: "admin-groups", entry: "web/admin/js/groups.test.ts", runner: "esbuild-cjs" },
  { name: "admin-passkeystate", entry: "web/admin/js/passkeystate.test.ts", runner: "esbuild-cjs" },
  { name: "sshcommand", entry: "web/multissh/js/sshcommand.test.ts", runner: "esbuild-cjs" },
  { name: "certmachine-status", entry: "web/certmachine/js/status.test.ts", runner: "esbuild-cjs" },
  { name: "certmachine-listmodel", entry: "web/certmachine/js/listmodel.test.ts", runner: "esbuild-cjs" },
  { name: "certmachine-ndjson", entry: "web/certmachine/js/ndjson.test.ts", runner: "esbuild-cjs" },
  { name: "certmachine-generate", entry: "web/certmachine/js/generate.test.ts", runner: "esbuild-cjs" },
  { name: "shared-modal", entry: "web/shared/ts/modal.test.ts", runner: "esbuild-cjs" },
  { name: "shared-toast", entry: "web/shared/ts/toast.test.ts", runner: "esbuild-cjs" },
  { name: "shared-theme", entry: "web/shared/ts/theme.test.ts", runner: "esbuild-cjs" },
  { name: "shared-menu", entry: "web/shared/ts/menu.test.ts", runner: "esbuild-cjs" },
  { name: "issuetracker-filters", entry: "web/issuetracker/src/issueFilters.test.ts", runner: "esbuild-cjs" },
  { name: "issuetracker-indexhtml", entry: "web/issuetracker/src/indexhtml.test.ts", runner: "esbuild-cjs" },
  { name: "issuetracker-api", entry: "web/issuetracker/src/api.test.ts", runner: "esbuild-cjs" },
  { name: "issuetracker-projects", entry: "web/issuetracker/src/pages/ProjectsPage.test.tsx", runner: "esbuild-cjs" },
  { name: "issuetracker-board", entry: "web/issuetracker/src/pages/BoardPage.test.tsx", runner: "esbuild-cjs" },
  { name: "issuetracker-burndown", entry: "web/issuetracker/src/burndownChart.test.ts", runner: "esbuild-cjs" },
  { name: "issuetracker-burndownpage", entry: "web/issuetracker/src/pages/BurndownPage.test.tsx", runner: "esbuild-cjs" },
  { name: "shared-patchlist", entry: "web/shared/ts/patchlist.test.ts", runner: "esbuild-cjs" },
  { name: "shared-queuepanel", entry: "web/shared/ts/queuepanel.test.ts", runner: "esbuild-cjs" },
  { name: "shared-filepicker", entry: "web/shared/ts/filepicker.test.ts", runner: "esbuild-cjs" },
  { name: "smbedit-layout", entry: "web/smbedit/src/layout.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-modelform", entry: "web/haproxy/src/modelForm.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-issues", entry: "web/haproxy/src/issues.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-settingsform", entry: "web/haproxy/src/settingsform.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-pending", entry: "web/haproxy/src/pending.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-certview", entry: "web/haproxy/src/certview.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-livefeed", entry: "web/haproxy/src/livefeed.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-statsview", entry: "web/haproxy/src/statsview.test.ts", runner: "esbuild-cjs" },
  { name: "haproxy-sourceguard", entry: "web/haproxy/src/sourceguard.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-pages", entry: "web/agentflow/js/pages.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-projectspage", entry: "web/agentflow/js/projectspage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-homespage", entry: "web/agentflow/js/homespage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-provideraccounts", entry: "web/agentflow/js/provideraccounts.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-signin", entry: "web/agentflow/js/signin.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-lentbuild", entry: "web/agentflow/js/lentbuild.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-nodespage", entry: "web/agentflow/js/nodespage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-backendspage", entry: "web/agentflow/js/backendspage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-rolelist", entry: "web/agentflow/js/rolelist.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-dom", entry: "web/agentflow/js/dom.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-overview", entry: "web/agentflow/js/overview.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-attention", entry: "web/agentflow/js/attention.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-seatspage", entry: "web/agentflow/js/seatspage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-seatbacklog", entry: "web/agentflow/js/seatbacklog.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-seatsterminals", entry: "web/agentflow/js/seatsterminals.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-seatinput", entry: "web/agentflow/js/seatinput.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-seats", entry: "web/agentflow/js/seats.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-activity", entry: "web/agentflow/js/activity.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-autosave", entry: "web/agentflow/js/autosave.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-settingspage", entry: "web/agentflow/js/settingspage.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-limitspanel", entry: "web/agentflow/js/limitspanel.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-cleanpanel", entry: "web/agentflow/js/cleanpanel.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-backends", entry: "web/agentflow/js/backends.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-configfile", entry: "web/agentflow/js/configfile.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-current", entry: "web/agentflow/js/current.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-projecttab", entry: "web/agentflow/js/projecttab.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-installs", entry: "web/agentflow/js/installs.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-stats", entry: "web/agentflow/js/stats.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-projects", entry: "web/agentflow/js/projects.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-researchsetup", entry: "web/agentflow/js/researchsetup.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-frd", entry: "web/agentflow/js/frd-editor.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-wording", entry: "web/agentflow/js/wording.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-plan", entry: "web/agentflow/js/plan-view.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-board", entry: "web/agentflow/js/board.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-queue", entry: "web/agentflow/js/queue.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-yolo", entry: "web/agentflow/js/yolo.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-history", entry: "web/agentflow/js/history.test.ts", runner: "esbuild-cjs" },
  { name: "agentflow-wallofwork", entry: "web/agentflow/js/wallofwork.test.ts", runner: "esbuild-cjs" },
  { name: "termsvc", entry: "web/termsvc/js/main.test.ts", runner: "esbuild-cjs" },
  { name: "utuber", entry: "web/utuber/js/main.test.ts", runner: "node-test" },
  { name: "product-packages", entry: "scripts/gates/product-packages.mjs", runner: "node-test" },
  { name: "product-packages-test", entry: "scripts/gates/product-packages.test.mjs", runner: "node-test" },
  { name: "grocery-drag", entry: "web/grocery/js/drag.test.ts", runner: "node-test" },
  { name: "grocery", entry: "web/grocery/js/main.test.ts", runner: "node-test" },
];

async function runEsbuildCjs(suite) {
  if (path.isAbsolute(suite.entry)) fail(`suite "${suite.name}": absolute path ${suite.entry}`);

  const result = await esbuild.build({
    entryPoints: [suite.entry],
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node18",
    logLevel: "warning",
    loader: { ".css": "empty" },
    write: false,
  });
  if (result.warnings.length > 0) {
    fail(`suite "${suite.name}": ${result.warnings.length} esbuild warning(s)`);
  }

  const code = result.outputFiles[0].text;
  const run = spawnSync(process.execPath, ["-"], {
    input: code,
    stdio: ["pipe", "inherit", "inherit"],
    cwd: repoRoot,
  });
  if (run.error) fail(`suite "${suite.name}": could not run node: ${run.error.message}`);
  if (run.status !== 0) fail(`suite "${suite.name}" failed (exit ${run.status})`);
}

function runNodeTest(suite) {
  if (path.isAbsolute(suite.entry)) fail(`suite "${suite.name}": absolute path ${suite.entry}`);

  const run = spawnSync(process.execPath, ["--test", suite.entry], { cwd: repoRoot, stdio: "inherit" });
  if (run.error) fail(`suite "${suite.name}": could not run node --test: ${run.error.message}`);
  if (run.status !== 0) fail(`suite "${suite.name}" failed (exit ${run.status})`);
}

for (const suite of suites) {
  if (suite.runner === "esbuild-cjs") {
    await runEsbuildCjs(suite);
  } else if (suite.runner === "node-test") {
    runNodeTest(suite);
  } else {
    fail(`suite "${suite.name}": unknown runner ${JSON.stringify(suite.runner)}`);
  }
  process.stdout.write(`test-web: ${suite.name} passed (${suite.runner})\n`);
}

process.stdout.write(`test-web: ${suites.length} suite(s) passed\n`);
