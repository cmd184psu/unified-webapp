# AgentFlow known issues for v0.1

Written 2026-12-20. Scope of v0.1 is bug fixes only. Everything here is something AF does today that an operator should know about. Each entry says what happens, why, the workaround, and where it is tracked. Issue ids are in the UNIFIED team of the issue tracker.

## Releases

- **An effort with overridden tasks does not release.** `completeRelease` (engine/release.go) refuses any effort with a task the operator overrode or skipped, because that task has no passing attempt. Marking the task with the `deliver` action avoids the block. There is no way yet for the operator to confirm and release anyway. A design for one (a recorded confirmation) was written up but not built. Not tracked as a fix; a design decision for the owner.
- **A release into a checked-out branch needs a clean checkout.** AF advances a checked-out release branch like a pull would. If that working copy has edited tracked files the release stays blocked and says which path. The release resumes by itself within one reconcile tick (60 seconds by default) of the checkout being cleaned. The AF clone of a project is a normal working copy; anything that edits tracked files there (including a seat started in it) can block releases. Fixed so far: sync of a checked-out branch (commit 869496a4).

## Seats

- **A seat whose login is in use elsewhere stalls its stage** (Freebuff prompt "Your paid session is in use elsewhere"). AF never presses Enter, which is correct, but today the stage waits until a person clears it. UNIFIED-162 fixes it (effort 141). The part of 162 that lets AF end any stalled stage by itself is not done.
- **A seat's model family is a label, not a reading.** The model behind a Freebuff seat can change in its own `/model` menu. UNIFIED-164 (post v0.1).
- **Beam is several separate backends** (one per API key, plus the Freebuff fb-2 login) rather than one provider. UNIFIED-165 (post v0.1).
- **A login can run at most one node's seats.** The guard refuses a start if the same login is live on any other enabled node, and refuses when a peer cannot be reached. This is the safe default. Cross-node claim of a seat (FR-17/18) is not built.

## Jobs

- **Jobs have no UI.** They are visible only through the API. Post v0.1.
- **A queued job's timeout starts when it runs, not when it is queued.**
- **Two jobs that edit the same file at the same time will conflict.** Send them one after the other. UNIFIED-160 (post v0.1).
- **Builds run on the node that runs the job.** The limit is 2 builds per node. Farming builds to other nodes is not built. There is no job kind that merges.

## Reliability seen in the second unattended trial (effort 141)

- **The compile stage can need many attempts.** With a long FRD the free compiler backends returned unparseable JSON or ran out of context; AF retried on other backends and passed on attempt 7 with no hand step. A shorter FRD helps.
- **A Freebuff seat can finish on screen without writing its result file.** It happened twice (a review on fb-2, a critique on fb-3). AF nudges three times, raises `seat_blocked`, and reroutes the stage by itself after about 14 minutes. It costs time, not a hand step. Ending such a stage sooner is the second half of UNIFIED-162 and is not done.
- **Two rate-limited release reviews in a row block the release.** The release reviewer must not be an author of the effort's tasks, so the eligible pool can be one free backend. When it is rate limited twice (`releaseStrikes` is 2) the release blocks with "Release review did not pass" even though no verdict was given. The block clears when the candidate changes (for example when `dev` moves), which restarts verification and review. A better pick (skip a backend that is resting) is not done.

## Operations

- **Generated web bundles are tracked in git** in this repository (bundle.js, shared.css and similar). The rule is never to commit generated files; deploy hides three of them with skip-worktree in the install checkout. Untracking them is not done.
- **Some files are not gofmt-clean** from before v0.1 (engine/clean.go, seats.go, store/seat_rest.go and test). They were left alone to keep diffs small.
- **The full engine test package takes about 20 minutes.**

## Fixed during the v0.1 work (for the record)

Job concurrency and limits; the N-node account guard; the release sync of a checked-out branch; the clean summary moved into SQLite (migration 89); `run/stop` that stays stopped; lifting a service hold no longer resumes projects the operator paused or stopped; eleven failing tests (stale or uncovered) fixed.
