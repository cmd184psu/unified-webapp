# Mini-FRD: AF removes everything an effort made once the effort is merged

Status: **D1, D2, D5, D9 and the task split approved by the owner 2026-12-04. D3, D4 revised and D10-D12 added the same day ("stay fast and light"): waiting for one confirmation.**
Stories: UNIFIED-17 (stage cleanup, orphans, obsolescence), UNIFIED-21 (one disposable branch, no leftovers), UNIFIED-19 (`retry clean`).
Scope: `internal/agentflow/engine`, `internal/agentflow/store`, `internal/agentflow/gitsvc`, `internal/agentflow/api`, `web/agentflow`.

## 1. Goal

When an effort's code is merged, nothing it produced is kept. The owner never deletes a stage folder, a branch or a worktree by hand, and a bare `go build ./...` at the repo root never sees AF data.

## 2. Decisions

| # | Decision |
|---|----------|
| D1 | **Obsolete = merged.** An effort is obsolete when it is done, every task passed, and its release commit is reachable from the project's release branch (and from the remote branch when the project pushes). An abandoned effort is obsolete at the moment it is abandoned. |
| D2 | **Immediate.** AF removes an obsolete effort's artifacts in the same pass that records `release_merged` (`engine.finishRelease`), with no grace window and no age rule. |
| D3 | **What goes:** the effort's stage folders entirely (homes, prompts, events), its task and integration branches and worktrees in the project clone, its queue and result files, its baseline row, its scratch and review files, **and its database rows** (efforts, tasks, attempts, stages, verdicts, task dependencies, events). AF does not keep a history of merged work. |
| D4 | **What is remembered, and where** (instead of the AF database): (a) a summary comment on the linked tracker issue (D10), (b) a release-notes entry committed with the code (D11), (c) the git log. The database keeps only a small rollup (D12), so it stays fast. |
| D5 | **Never touched:** a failed or blocked effort, anything not yet reachable from the release branch, an effort another effort depends on, a stage the owner holds. Merge status is re-checked immediately before each deletion. |
| D6 | **Orphan sweep.** On every pass AF also removes stage folders that have no `stages` row and are not running. `stage_home_keep_days` and disk pressure stay as backstops for efforts that never merge. |
| D7 | **AF data cannot confuse the Go toolchain.** The AF data directory carries a `go.mod` boundary (or equivalent), so `go list ./...` at the repo root sees none of it. |
| D8 | **One integration branch per effort**, named `af/effort-N`, created at the start. Task branches and worktrees are internal. No manual review worktree or rescue branch is ever needed: AF provides a read-only checkout of the candidate on request. |
| D10 | **The tracker issue is the record.** An effort carries the identifier of its issue (read from the FRD header `Story: UNIFIED-N`, or set on the project). On merge AF posts one comment on that issue: what merged (release commit, branch), tasks and attempts, which models did what, cost and time, anything noteworthy (retries, reviewer findings that mattered, repairs), and what was removed. AF moves the issue to done when every task of the story is merged. If the tracker is unreachable the comment is queued in a small outbox and the cleaner waits for it (nothing is deleted before the record is posted). |
| D11 | **Release notes travel with the code.** Before release review, AF adds one short file under `docs/releases/` (named for the effort, e.g. `2026-12-05-af-self-cleanup.md`) to the effort branch: what changed for a user or operator, upgrade notes, the issue id. It merges with the code, so the repo keeps the history in the happy branch. The git log is the rest of the paper trail. |
| D12 | **The database stays small.** After D10 succeeds and the D3 pass finishes, the rows are deleted. A rollup table keeps one row per month and project (efforts merged, tasks, attempts, tokens, cost, wall time) so the stats page still works. Efforts enter the rollup only when cleaned; there is no backfill, because efforts that still have rows are read live and would be counted twice (owner decision 2026-12-07). An effort that is not obsolete (D5) keeps its rows until it is. Old rows of any effort that never merged are removed when the owner abandons it. |
| D13 | **The cleaner is a plan, and dry run writes it as a script.** For each obsolete effort the cleaner builds a **plan**: an ordered list of actions (remove path, remove worktree, delete branch, delete queue file, delete rows, post summary), each with its guard. `cleaner_mode` is `script` (default) or `live`. In `script` mode AF deletes nothing: it writes `cleanup-effort-N.sh` containing exactly that plan, posts the path and the plan to the issue (D10, marked "NOT RUN"), and stops. The owner reads it and runs `bash cleanup-effort-N.sh && rm cleanup-effort-N.sh`. In `live` mode AF executes the same plan itself, with the same guards. One plan, two renderers, so what the owner reviewed is what AF later does. |
| D14 | **The script is safe to run late.** It is plain `sh`, no secrets, `set -eu`. Every destructive step re-checks its guard when it runs (release commit reachable from the release branch via `git merge-base --is-ancestor`, no stage of the effort running via the AF API, path inside the AF data dir or the project clone) and skips with a message if the guard fails. Paths are quoted, absolute and listed, never globbed. Database rows are removed by one call to AF (`POST /api/efforts/N/clean`, idempotent, applies D5 itself), never by editing the SQLite file under a running service. The script prints bytes freed and removes itself only when the owner adds the `rm`. |
| D15 | **Cleanup is an optional last step, not a hard-wired one.** It is the final step of an effort after `release_merged`, and a setting decides whether it runs: `cleanup_after_merge` (`on` default) as a global setting, overridable per project and per effort. When `off`, the effort's artifacts and rows are kept exactly as they are (the issue comment and release notes of D10 and D11 are still written), and the owner can run the step later for that effort with `POST /api/efforts/N/clean` (FR-8). The D6 orphan sweep and the age and disk-pressure backstops stay on regardless, since they only touch folders that no merged-or-kept effort owns. `cleaner_mode` (`script` or `live`, D13) decides how the step runs when it is on. |
| D9 | **`retry clean` rebuilds or refuses.** It recreates the task worktree from the current integration head (base commit recorded, no merge/rebase markers, clean tree) and verifies that state. If the check fails the task goes to `needs repair` with the reason; no seat is run against a half state. |

## 3. Requirements

- **FR-0** A `plan` type (ordered actions with guards), a script renderer (D13, D14) and an in-process executor; `cleaner_mode` setting (`script` default, `live`). Every deletion path in this FRD is a plan action; nothing deletes outside a plan.
- **FR-1** `engine.cleanEffort(ctx, effort)` removes the D3 set and writes the D4 summary. Called from `finishRelease` and from abandon. Safe to repeat.
- **FR-2** The D5 guards, as one function `effortObsolete(ctx, effort)` that runs git reachability checks and is the only gate for deletion.
- **FR-3** Orphan sweep in the existing prune pass (`pruneStageHomeBatch`), listing folders under `stages/` against the `stages` table.
- **FR-4** Data-dir module boundary created at startup if missing; a test runs `go list ./...` at the repo root and asserts no path under the data dir.
- **FR-5** Branch naming and worktree lifecycle (D8); read-only candidate checkout endpoint.
- **FR-6** Worktree state check and `needs repair` state (D9).
- **FR-7** The effort page shows bytes freed and a "leftovers" line (anything AF could not remove, with the reason). Disk use per effort and in total.
- **FR-9** Effort-to-issue link, tracker comment with outbox and retry, issue state update (D10).
- **FR-10** Release-notes file written into the effort branch before release review and kept by the merge (D11).
- **FR-11** Row deletion for a cleaned effort and the monthly rollup, with a migration that only creates the rollup table, empty; cleanup is the only way efforts enter it (D12, amended 2026-12-07).
- **FR-12** `cleanup_after_merge` setting with global, project and effort levels; the step is skipped and recorded as skipped when off (D15).
- **FR-8** `POST /api/efforts/{id}/clean` forces the same pass for a merged effort (idempotent), for efforts merged before this FRD.

## 4. Out of scope

A global tracker integration for anything besides the effort summary; settings change log (UNIFIED-20), preflight and baseline (UNIFIED-18), peer seat grants (done), the internal terminal service.

## 5. Acceptance

- Merge an effort in the end-to-end test: after `release_merged` no stage folder, branch, worktree, queue file or baseline row of that effort remains; DB history and the summary row do.
- An effort with a failed task, or whose commit is not on the release branch, loses nothing.
- A stage folder with no database row is removed on the next pass; a running one is not.
- `go list ./...` at the repo root lists nothing under the data dir.
- With `cleanup_after_merge` off at any level (effort over project over global) nothing of the effort is removed, the issue comment is still posted, and `POST /api/efforts/N/clean` later produces the same plan.
- Script mode: nothing is deleted; the script exists, passes `sh -n`, lists every path, and each destructive line has its guard; running it on a merged fixture removes exactly the planned items, and running it on an unmerged or running effort removes nothing. Live mode executes the same plan and ends in the same state.
- After a merged effort is cleaned, its rows are gone, the rollup counts it, the stats page still shows totals, and the issue holds the summary; the merge contains the release-notes file.
- `retry clean` after other tasks merged yields a worktree at the current head with the base recorded, or `needs repair`.
- `go vet ./cmd/... ./internal/...` and the full test suite pass.

## 6. Task split (one branch per task)

| Task | Work | Needs |
|---|---|---|
| T1 | FR-2 `effortObsolete` + tests | none |
| T2 | FR-1, FR-8 `cleanEffort`, summary row, API | T1 |
| T3 | FR-3 orphan sweep | none |
| T4 | FR-4 data-dir boundary | none |
| T5 | FR-5 branch naming and read-only checkout | T2 |
| T6 | FR-6 `retry clean` state check | none |
| T7 | FR-7 effort page figures | T2, T3 |
| T8 | FR-12 setting at three levels, FR-0 plan type, script renderer, executor, mode setting | T1 |
| T9 | FR-9 effort-to-issue link, tracker comment, outbox | T1 |
| T10 | FR-10 release-notes file in the effort branch | none |
| T11 | FR-11 row deletion and monthly rollup | T2, T9 |
| T12 | End-to-end acceptance test and full suite | T1-T11 |
