# AgentFlow known issues for v0.1

Written 2026-12-20. Scope of v0.1 is bug fixes only. Everything here is something AF does today that an operator should know about. Each entry says what happens, why, the workaround, and where it is tracked. Issue ids are in the UNIFIED team of the issue tracker.

## Releases

- **An effort with overridden tasks does not release:** the operator can accept them with `POST /api/projects/<slug>/efforts/<id>/release/accept-overrides` and a reason.
- **A release into a checked-out branch needs a clean checkout.** AF advances a checked-out release branch like a pull would. If that working copy has edited tracked files the release stays blocked and says which path. The release resumes by itself within one reconcile tick (60 seconds by default) of the checkout being cleaned. The AF clone of a project is a normal working copy; anything that edits tracked files there (including a seat started in it) can block releases. Fixed so far: sync of a checked-out branch (commit 869496a4).

## Seats

- **A seat whose login is in use elsewhere stalls its stage** (Freebuff prompt "Your paid session is in use elsewhere"). AF never presses Enter, which is correct, but today the stage waits until a person clears it. UNIFIED-162 fixes it (effort 141). The part of 162 that lets AF end any stalled stage by itself is not done.
- **A seat's model family is a label, not a reading.** The model behind a Freebuff seat can change in its own `/model` menu. UNIFIED-164 (post v0.1).
- **Beam is several separate backends** (one per API key, plus the Freebuff fb-2 login) rather than one provider. UNIFIED-165 (post v0.1).
- **A login can run at most one node's seats.** The guard refuses a start if the same login is live on any other enabled node, and refuses when a peer cannot be reached. This is the safe default. Cross-node claim of a seat (FR-17/18) is not built.

## Jobs

- **Jobs have no UI.** They are visible only through the API. Post v0.1.
- **Two jobs that edit the same file at the same time will conflict.** Send them one after the other. UNIFIED-160 (post v0.1).
- **Builds run on the node that runs the job.** The limit is 2 builds per node. Farming builds to other nodes is not built. There is no job kind that merges.

## Reliability seen in the second unattended trial (effort 141)

- **The compile stage can need many attempts.** With a long FRD the free compiler backends returned unparseable JSON or ran out of context; AF retried on other backends and passed on attempt 7 with no hand step. A shorter FRD helps.
- **A Freebuff seat can finish on screen without writing its result file.** It happened twice (a review on fb-2, a critique on fb-3). AF nudges it (an idle seat with no result gets one nudge, then the idle limit applies; the "nudged 3 times" count in the message is the cap, not three messages), raises `seat_blocked`, and reroutes the stage by itself after about 14 minutes. It costs time, not a hand step. Ending such a stage sooner is the second half of UNIFIED-162 and is not done.
- **A Freebuff strike is handled per seat, not per home, and an error box looks like the seat taking the task.** Freebuff can refuse a message as "Driven by another agent" and count a strike (seen once, effort 148). AF read the error box as a screen change after the nudge, marked the seat engaged, and only raised `seat_blocked` five minutes later; it rerouted the stage by itself after 15 minutes. Nothing stops AF from sending the same kind of wording to another seat of the same home. What trips the policy is not known. UNIFIED-208.
- **Two rate-limited release reviews in a row block the release.** The release reviewer must not be an author of the effort's tasks, so the eligible pool can be one free backend. When it is rate limited twice (`releaseStrikes` is 2) the release blocks with "Release review did not pass" even though no verdict was given. The block clears when the candidate changes (for example when `dev` moves), which restarts verification and review. A better pick (skip a backend that is resting) is not done.
- **Publishing a release to the main checkout fails if the effort committed regenerated web bundles.** The merge step regenerates and commits the tracked bundles (bundle.js, shared.css, shared.mjs) when web source changes, and the main checkout hides those files with skip-worktree, so it refuses the update. A refused publish now blocks the release with the remote's message (commit 312d30c5) instead of looping silently. The root fix is to stop tracking generated bundles in git, which is waiting for the owner.

## Operations

- **Generated web bundles are tracked in git** in this repository (bundle.js, shared.css and similar). The rule is never to commit generated files; deploy hides three of them with skip-worktree in the install checkout. Untracking them is not done.
- **Debug mode keeps everything.** The global setting `debug_mode` (off by default) suspends every automatic removal: the post-merge worktree, branch and baseline cleanup, abandon teardown, stage-home pruning and the disk-pressure pass, the log sweep and the effort purge. It also makes every queue-seat stage write `seat-trace.jsonl` (what was typed, what was shown, and why AF acted) in its stage folder. Turn it off and clear what it kept (safedelete) when the problem is understood. A full disk is the cost of leaving it on.
- **`make test` is the light run** (`-short`, about two minutes; the engine and gitsvc packages are left to `make full-test`). The two multi-node peer-transfer tests are skipped with a reason until after v0.1 (UNIFIED-206).
- **Some files are not gofmt-clean** from before v0.1 (engine/clean.go, seats.go, store/seat_rest.go and test). They were left alone to keep diffs small.
- **The full engine test package takes about 20 minutes.** One test, TestMergeExecutorDroppedLinesEngine, takes about 7 seconds alone but can exceed its 20-second wait during a full run on a busy machine (seen once, passes alone every time); treat a single failure of it as a flake and re-run it alone.

## Fixed during the v0.1 work (for the record)

Job concurrency and limits; the N-node account guard; the release sync of a checked-out branch; the clean summary moved into SQLite (migration 89); `run/stop` that stays stopped; lifting a service hold no longer resumes projects the operator paused or stopped; eleven failing tests (stale or uncovered) fixed. UNIFIED-162 (a seat whose login is in use elsewhere ends the stage and rests); a queued job's timeout counts its wait in the queue; the budget attention item names the effort, the use and the setting; a refused publish blocks with the remote's message.
