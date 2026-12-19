# Mini-FRD: AgentFlow reliability 3, job cancellation, job list and attention fixes

Status: **DRAFT for owner review (2026-12-19).** Trial effort for AF building AF unattended: small, concrete and verifiable.
Scope: `internal/agentflow/engine`, `internal/agentflow/api`.
Builds on: `docs/frd/FRD-af-reliability.md` (read it first; this file uses the same style and conventions).

## 1. Goal

Three small defects in the a-la-carte job service and attention list get a test and a fix:

- cancelling a running verify job works and ends the job as `failed` with `cancelled`;
- a stale `guidance.conflict` event for a finished or unknown task no longer hides the effort's budget attention item;
- `GET /api/jobs` returns an empty array (`[]`) when there are no jobs, not `null`.

Nothing else changes. No settings, budgets, review rules or seat lists are touched.

## 2. Decisions

| # | Decision |
|---|----------|
| D1 | **Workers never run git.** The engine does every git step. These requirements touch no git operation. |
| D2 | **No generated files are committed.** Only the FRD, Go source and Go test files from these tasks are part of the work. |
| D3 | **Tests first.** Each requirement names the failing Go test to write first, before the fix, plus the regression proof line. |
| D4 | **One file per task.** No two tasks in this FRD edit the same non-test file. |
| D5 | **Runtime data stays outside the repository.** Tests build their own fixtures with the existing engine and API test helpers. |

## 3. Requirements

### R1 Cancel a running verify job (`internal/agentflow/engine/job.go`)

**Problem.** `CancelJob` reads a cancel function from `e.jobs.cancel[id]`. `runJob` registers that function, but `runVerifyJob` never does. So a running verify job has an entry in the live map and a synthetic stage id, but no cancel function and no API type. `CancelJob` takes the `!live` branch and returns `job <id> is not running: conflict` while the verify command keeps running.

**What changes.**
- In `runVerifyJob`, create the timeout context with its cancel function and register it in `e.jobs.cancel[st.ID]` before calling `reviewVerify`, the same way `runJob` does. Remove it in the existing cleanup in `beginJob` (already deletes `e.jobs.cancel`, `e.jobs.apiType` and `e.jobs.cancelled`).
- After `reviewVerify` returns, check `e.jobs.cancelled[st.ID]`. If true, finish the job with error `cancelled` instead of the context deadline error.
- Keep `CancelJob`'s existing behaviour for queued jobs and model jobs.

**Test to write first.** `internal/agentflow/engine/job_test.go`, `TestCancelRunningVerifyJob`:
start a verify job on a project whose feedback command sleeps (for example `sleep 60`), wait until its state is `running`, call `CancelJob`, expect no error, then wait for the job and expect `State == "failed"` and `strings.Contains(Error, "cancelled")` within a few seconds. On the base this fails at `CancelJob` with `not running`.

**Acceptance.** AC1: the test above passes and the verify command is stopped (job finishes well before its timeout).

**Proof.** `[regression:go] TestCancelRunningVerifyJob`

### R2 Stale guidance conflict must not hide budget attention (`internal/agentflow/engine/attention.go`)

**Problem.** In `effortAttention`, inside the `guidance.conflict` block, when the event names a task that is not current or is done, the code does `return out, nil`. That returns from the whole effort's attention scan, so every item added after this block is lost. The only item after it is the `budget_cap` item added from `b.NoNewTasks()`. An effort at 90 percent of its budget with an old guidance conflict for a finished task shows no budget warning.

**What changes.**
- Replace the early `return out, nil` with a skip of only the `conflicting_guidance` item for that stale task. The scan must continue to the budget check and return `budget_cap` when the effort is at 90 percent.
- Keep the existing duplicate-removal loop and the `add("conflicting_guidance", ...)` for current tasks only.

**Test to write first.** `internal/agentflow/engine/attention_test.go`, `TestAttentionBudgetSurvivesStaleGuidanceConflict`:
create a project and effort with a token budget (for example 10), record 9 tokens on a stage, add a `guidance.conflict` effort event whose detail is `{"task":"T404","note":"stale"}` (use `h.eng.noteEffort`), then call `h.eng.Attention` and expect a `budget_cap` item mentioning the token budget. On the base the item is missing because of the early return.

**Acceptance.** AC2: the test above passes; a current task's `guidance.conflict` still produces its item; a done task's stale conflict produces neither a `conflicting_guidance` item nor hides the budget item.

**Proof.** `[regression:go] TestAttentionBudgetSurvivesStaleGuidanceConflict`

### R3 Empty jobs list returns an array (`internal/agentflow/api/jobs.go`)

**Problem.** `listJobs` writes the result of `jr.ListJobs(r.Context())` directly with `writeJSON`. When there are no jobs, the engine returns a nil slice, which `encoding/json` encodes as `null`. Clients that iterate the list get `null` instead of an empty array.

**What changes.**
- In `listJobs` (`GET /api/jobs`), if the returned slice is nil, use an empty `[]engine.JobStatus{}` before `writeJSON`. Leave the existing non-empty response shape unchanged.

**Test to write first.** `internal/agentflow/api/jobs_test.go`, `TestJobsAPIEmptyListReturnsArray`:
use a `JobRunner` fake whose `ListJobs` returns nil, request `GET /api/jobs`, expect HTTP 200 and the body (after trimming whitespace) to be `[]`. On the base the body is `null`.

**Acceptance.** AC3: the test above passes; a non-empty list still returns the same JSON array as before.

**Proof.** `[regression:go] TestJobsAPIEmptyListReturnsArray`

## 4. Tasks

| Task | Requirement | Non-test file | Test file | Runs after |
|------|-------------|---------------|-----------|------------|
| T1 | R1 | `internal/agentflow/engine/job.go` | `internal/agentflow/engine/job_test.go` | none |
| T2 | R2 | `internal/agentflow/engine/attention.go` | `internal/agentflow/engine/attention_test.go` | none |
| T3 | R3 | `internal/agentflow/api/jobs.go` | `internal/agentflow/api/jobs_test.go` | none |

No two tasks share a non-test file, so all three can run in any order.

## 5. Acceptance

- AC1 `CancelJob` on a running verify job returns nil, stops the command and ends the job as failed with `cancelled` (R1).
- AC2 An effort at 90 percent of its token budget still shows `budget_cap` when a stale `guidance.conflict` event exists for an unknown or done task (R2).
- AC3 `GET /api/jobs` returns `[]` for an empty list (R3).
- AC4 The focused tests below pass, `gofmt` is clean on the edited files, and `go vet ./internal/agentflow/engine ./internal/agentflow/api` passes.

## 6. Verification

Run each requirement's test on its task branch:

```sh
GOMAXPROCS=2 go test -p 1 ./internal/agentflow/engine -run '^TestCancelRunningVerifyJob$'
GOMAXPROCS=2 go test -p 1 ./internal/agentflow/engine -run '^TestAttentionBudgetSurvivesStaleGuidanceConflict$'
GOMAXPROCS=2 go test -p 1 ./internal/agentflow/api -run '^TestJobsAPIEmptyListReturnsArray$'
```

## 7. Out of scope

- No change to budget values, settings, review rules or seat lists.
- No change to verify-job timeout handling or queued-job timeout counting (observed separately, not part of these three tasks).
- No change to backend crash resting: repeated crashes are already counted as task infra strikes and halt the task with a `task_halted` attention item, missing or unavailable models already rest with attention, and an ordinary crash retrying the same model is checked by the existing `TestOrdinaryReviewerCrashStillRetriesSameModel`.
- Budget attention at 90 percent is already implemented and tested (`budget_cap`, `TestBudgetAttentionItem`), so no new requirement is added for it.
