# Mini-FRD: AgentFlow reliability, the fixes that stop the manual nudging and the wasted retries

Status: **DRAFT for owner review (2026-12-17).** Effort 138. These are the items left over from effort 137 after the owner dropped the tmux removal (it stays for another day). **Update 2026-12-18:** R2 (busy seat), R4 (file claimed from a dependent task) and the compiler rename rule were written by hand while effort 138 was stalled on the very bugs they fix, and are merged and deployed (fc78abab, 8ed83e53, 2f3c7c0c, each with its test). The replacement effort (RELIAB2) carries R1, R3 and R5 to R8. A correction to R2: a busy seat was never counted as a strike (infra:cancel counts nothing); the damage was that the engine read the cancel as a stop and abandoned the attempt, starting a fresh one each time, and the fix is the new outcome infra:seat_busy that keeps the attempt. Nothing here removes tmux and nothing here touches the Freebuff account and home redesign (docs/frd/FRD-af-cluster-seats.md FR-17 and FR-18).

## 1. Goal

Every item below is something that cost a person a manual action, or cost tokens for nothing, on 2026-12-17. After this FRD a queue seat that prints its result is read without a human typing a path; a busy seat does not spend a task's retries; a base-refresh conflict does not need `git merge --abort` by hand; a task never deadlocks on a file that a later task of its own chain owns; the UI answers under load; an effort or a backend that stops quietly says so; and the `agy` runner returns structured results.

## 2. Decisions

| # | Decision |
|---|----------|
| D1 | **Workers never run git.** This stays. The engine does every git step, including finishing a merge (R3). |
| D2 | **Runtime data is outside the repository on purpose** (the AgentFlow database, coord.json, seats.json, settings). Never search for or read it. Formats come from the code, tests build their own fixtures, and `internal/agentflow/coord/coord-sample.json` shows the coord.json format. |
| D3 | **Tasks that share a file are ordered** by `depends_on` (the engine adds the dependency when the compiler forgot, `orderSharedFiles` in engine/compile.go). This FRD gives each task its own files wherever it can, and orders the rest (section 4). |
| D4 | Test first, red then green, for every requirement. No generated file is committed. |

## 3. Requirements

**R1 Seat result reliability (UNIFIED-150).**
- R1a (`internal/agentflow/runner/seat/message.go`, `BuildStageMessage`, test `message_test.go`): the stage message states the absolute `RESULT.json` path first and again last, calls it "the result file", and never calls it the queue file. Today the twelve templates in the same file all say "queue file `%[4]s`".
- R1b (`internal/agentflow/runner/seatkit/seatkit.go`, `ParseReport`, field `Blocked`, test `seatkit_test.go`): a result whose `blocked` is a JSON boolean is accepted as a string, false becoming empty and true becoming "true"; any other non-string type is still an error. Today it is rejected for a type error and the stage fails although the seat did the work.
- R1c (`internal/agentflow/runner/seat/queue.go`, `queueTask` and the nudge code, test `queue_test.go`): the nudge text carries the `RESULT.json` path; and when the seat's screen shows a JSON object that parses as the stage's result but no file was written, the attention notice says so and names the exact path (today it says only that the seat wrote no result after three nudges, and a person has to find the path). Uses the existing screen fixtures in `runner/seat/testdata/screens/`.

**R2 A busy or resting seat does not spend retries (UNIFIED-148).**
`queue.go` returns `context.Canceled` at the "resting after a refusal" check and at the "looks busy" check (the two `runner.Result{Incomplete: true}` returns); `engine/classify.go` maps that to `OutcomeInfraCancel`, and `engine/failure.go` (`infraStrikes`, `RecordInfraRetry`, around lines 262 to 292) counts it against `max_infra_retries`, so a task whose only fault is a busy seat halts with "needs attention". Required: a new sentinel error in the seat package (`ErrSeatBusy`) returned at both places; a new outcome `infra:seat_busy` in `classify.go`; the stage is re-picked later and the task's `infra_retries` count is unchanged; the stage's raw output keeps the reason text. Tests: a task whose last N stages were all turned away has an unchanged strike count; a real infra failure still counts. Depends on R1c (same file `queue.go`).

**R3 Base-refresh merges without the model touching git.**
`engine/verifyexec.go` (around lines 75 to 120) refreshes a task branch onto the effort tip before verify: it commits pending work ("pending work before base refresh"), calls `PrepareConflictRepair` (`internal/agentflow/gitsvc`), and on a conflict calls `AbortMerge` and returns `OutcomeRepair` with "task base refresh conflict: <files>". The repair attempt then asks the model to resolve it, but workers may not run git, so the audit in `engine/attempt.go` (around lines 690 to 712, `OutcomePolicyViolation`) reverts the attempt, three violations halt the task, and a person has run `git merge --abort`, restored stray files and retried with `clean` three times in one afternoon. Required: (a) when only files the task does not touch changed on the tip, the refresh merges and keeps the attempt (no discard); (b) when a file the task touches changed, the engine leaves the merge in progress with conflict markers in the files, the repair prompt tells the model to edit only those files and remove the markers, and the engine itself checks that no marker is left, stages the files and completes the merge commit (a new `CompleteMerge` next to `PrepareConflictRepair`); (c) the policy audit does not count the engine's own merge state as a violation. Tests use a temporary git repository like the existing tests in `gitsvc`.

**R4 A file owned by a later task of this task's own chain.**
`engine/resolver.go` (the parking at around lines 245 and 342, "the finding is parked on the task that owns the file") and `engine/needfiles.go` (`AllowFiles`, line 86) park a task that needs a file another unfinished task lists, even when that other task depends, directly or through others, on this one and so runs after it anyway: a deadlock (T002 and T003 of effort 137). Required: in that case the file is allowed automatically (no operator action); otherwise parking stays as it is. Also `internal/agentflow/prompts/compiler.md` gets one rule: a rename or a signature change goes in ONE task together with every file that uses it (found by search), even if the task is large, so a rename does not ripple into other tasks' files. Tests: a dependent owner lets the file through; an unrelated owner still parks.

**R5 The UI answers under load.**
(a) `GET /api/attention` (`engine/attention.go` `Attention`, handler in `api/stats.go`) is recomputed on every poll and took 2 to 5 seconds while the machine was busy (262 slow-request log lines in one afternoon); the result is cached for a few seconds (a constant of 3 seconds in `engine/attention.go`, not a stored setting, so no declaring model file is involved), with the cache cleared when an item is resolved. (b) Worker stages get a default environment that caps Go parallelism, `GOFLAGS=-p=2` and `GOMAXPROCS=4`, unless the project's `worker_env` names the same variable (`engine/stages.go`, where `proj.WorkerEnv` is applied, around line 657). Tests: two calls within the window compute once; a project value wins over the default.

**R6 Quiet stops say so.**
(a) When an effort's budget reaches 90 percent (`engine/budget.go` `NoNewTasks`) dispatch stops quietly (it showed only as `budget.state` in `GET /api/projects/{slug}/efforts/{id}`); an attention item says which budget and how to raise it, using the item types in `engine/attention.go`. (b) A backend whose model does not exist (the runner error text "does not exist or you lack access", seen with `muse`) crashed 13 times in a row, each costing a stage: such an error rests the model like the existing "model unavailable" rest (`store/model_rest.go`, `RestModel`; `engine/rest.go` decides rests) and raises one attention item naming the backend. (c) `POST /api/projects/{slug}/run/stop` returned 200 and the run was running again within minutes: the engine tick `AutoStartBacklog` (`engine/backlog.go`, line 143) restarts any effort with `auto_start` set. Required: stopping a run clears that effort's `auto_start` (or records an owner stop that the tick respects) until an explicit start (`engine/runctl.go`, `run.start` at line 224). Tests for each.

**R7 The `agy` runner returns structured results.**
`internal/agentflow/runner/agy/agy.go` `Argv` does not use the CLI's `--json-schema`. Required: pass the role's output schema (a new `schema.JSONSchema(role)` in `internal/agentflow/schema`, built from the structs in `schema/roles.go` and covered by a test that compares it with `Parse` on the existing fixtures) so models cannot end on an empty message; an empty final message gets the corrective follow-up once and then fails cheaply as `infra:unparseable` (one model returned empty final messages and burned 1.25 million tokens). Test: `Argv` contains the flag and a schema for each role.

**R8 A Freebuff seat is not started on an account that already has a live seat (guard only).**
Freebuff refuses a second login of the same account ("your paid account is in use elsewhere"), and today the collision is found after the seat has started and halted. Until the shared-home redesign (docs/frd/FRD-af-cluster-seats.md D8 to D10, FR-17, FR-18) exists, a seat's account is the email in its own home's login file (`seatAccount` in `internal/agentflow/api/seat_account.go`, shown as `account_email` on a `ManagedSeat`). Required: `SeatManager.Start` (`api/seats_managed.go`, line 564) refuses to start a seat when another seat with the same account email is alive on this node (a running terminal session) or on a paired peer, and the refusal names the seat and the node that holds the account; nothing is started, no session is created. The peer side reads the peer's seat list (`GET /api/peer/seats`, `peerSeatList` and `peerSeatView` in `api/peer_seats.go`), which gains the seat's `account_email` (text-safe like the other fields); if the peer cannot be reached the start is refused with that reason unless the owner passes `force`. A seat with no known account (no login yet) is not refused. The guard never stops or takes over a running seat. Tests: a second seat of one account refused locally with the holder named; a peer seat with the same account refuses the start (stub peer as in `peer_seats_test.go`); an unreachable peer refuses and `force` allows; different accounts both start. Effort 136 (landed 2026-12-17) already creates the seat's queue profile at creation.

## 4. Tasks and who owns which file

| Task | Requirement | Files (non-test) | Runs after |
|------|-------------|------------------|------------|
| T1 | R1a | runner/seat/message.go | none |
| T2 | R1b | runner/seatkit/seatkit.go | none |
| T3 | R1c | runner/seat/queue.go | none |
| T4 | R2 | runner/seat/queue.go, engine/classify.go, engine/failure.go | T3 |
| T5 | R3 | engine/verifyexec.go, engine/attempt.go, gitsvc/merge.go | none |
| T6 | R4 | engine/resolver.go, engine/needfiles.go, prompts/compiler.md | none |
| T7 | R5a, R6a | engine/attention.go, engine/budget.go, api/stats.go | none |
| T8 | R6b, R6c | engine/rest.go, engine/backlog.go, engine/runctl.go | T4 |
| T9 | R5b | engine/stages.go | none |
| T10 | R7 | runner/agy/agy.go, schema/jsonschema.go (new) | none |
| T11 | R8 | api/seats_managed.go, api/seat_account.go, api/peer_seats.go | none |

Test files go with their code files. The compiler keeps one task per row; a row is not split across tasks and no two tasks without an order share a file.

## 5. Acceptance criteria

- AC1 The stage message has the result path first and last, and no "queue file" wording (R1a). AC2 a boolean `blocked` is accepted (R1b). AC3 a seat that prints a valid result without writing the file produces a notice naming the exact `RESULT.json` path (R1c).
- AC4 A stage turned away from a busy or resting seat leaves the task's infra retry count unchanged and keeps the reason in raw output (R2).
- AC5 A base refresh with a conflict on a touched file ends with the engine completing the merge after the model edited only files, and no policy violation (R3). AC6 a refresh where only other files changed keeps the attempt (R3).
- AC7 A file owned by a dependent later task is allowed with no operator call; an unrelated owner still parks (R4). AC8 compiler.md contains the rename rule (R4).
- AC9 `/api/attention` computes once inside the cache window (R5a); AC10 worker stages see the default Go caps and a project value wins (R5b).
- AC11 A budget at 90 percent raises an attention item (R6a); AC12 a repeated "model does not exist" error rests the model and raises one item (R6b); AC13 after `run/stop` the run stays stopped across engine ticks until an explicit start (R6c).
- AC14 `agy` is started with `--json-schema` for each role, and an empty final message fails cheaply (R7).
- AC16 A seat of an account that already has a live seat, here or on a peer, is refused before anything starts, naming the holder (R8).
- AC15 `go build ./...`, `go vet ./...` and the tests of the touched packages pass; the failing tests that already failed before this effort (for example `TestH2_ReviewerPrefersAnotherFamily`, `TestQueueSeatReportsWorkingState`) are not made worse and are not in scope.

## 6. Order and effort settings

Run T1, T2, T3, T5, T6, T7, T9, T10 and T11 first (all different files), then T4, then T8. Effort budget 14 hours (`budget_seconds` 50400). Plan on Sonnet through `agy` when its quota allows, otherwise on Beam; the plan critic is Beam. Deploy only between efforts, because a restart cancels every open stage; these changes touch the engine that runs the effort, so the effort's own results are reviewed by the owner before anything is merged.

## 7. Out of scope

Removing tmux (another day). The Freebuff accounts, shared homes, the claim between nodes and seat release (FR-17 and FR-18 in FRD-af-cluster-seats.md). Automatic choice of the node (UNIFIED-153). Anything beyond the R8 guard for Freebuff accounts: the shared home, the claim between nodes, the per-seat model and seat release are effort 139, after the owner's Freebuff research (clean exit input; whether killing it leaves the cloud session alive). Fixing the engine tests that already fail.
