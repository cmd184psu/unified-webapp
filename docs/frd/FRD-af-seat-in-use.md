# Mini-FRD: AgentFlow seat in use elsewhere (UNIFIED-162)

Status: **DRAFT (2026-12-20).** Second trial effort for AF building AF unattended.
Scope: `internal/agentflow/runner`, `internal/agentflow/runner/seat`, `internal/agentflow/engine`.
Builds on: `docs/frd/FRD-af-reliability-3.md` (same conventions).

## 1. Goal

When a Freebuff seat shows the prompt 'Your paid session is in use elsewhere ... Enter: take over', AF must end that stage immediately without a retry strike, rest the seat, tell the owner which login collided, and let the task be picked up by another seat in the same run. It must never press Enter (taking over would stop another live session). Observed in effort 140: the stage sat stalled for 18 minutes until a person cleared it (UNIFIED-162).

## 2. Context

A seat's halt texts (HaltTexts: 'in use elsewhere', 'Take over to move it here', 'Press ENTER to login') live in internal/agentflow/runner/seat/seat.go (default profile, halted()) and api/seat_profile_default.go. Today a halted seat only waits for the owner (seat.go wait loop, the haltedNow handling; queue.go lines using halted()) and raises a seat_question attention item. The runner error classes are in runner/runner.go (ErrSeatBusy exists: a seat turned the stage away; classified to OutcomeInfraSeatBusy in engine/classify.go, no strike, re-picked, see engine/plan.go and engine/failure.go for how infra outcomes are accounted). A resting mechanism for a refused seat already exists in queue.go (refusalRest) and backends can be rested by the engine (rests, see engine/rest*.go and the resting_models digest). The seat's login is readable as the account email of its home (api/seats_managed.go seatAccount). This is a bug fix: no new settings page, no UI change beyond the existing attention item.

## 3. Requirements

### R1 (must)
Recognize the screen. When the seat's screen matches the in-use-elsewhere halt text (the 'in use elsewhere' or 'Take over to move it here' text, the same single-screen match the other seat classifiers use), the seat adapter ends the stage at once with a new runner error class ErrSeatInUse (runner/runner.go), classified to a new outcome OutcomeInfraSeatInUse = "infra:seat_in_use" (engine/classify.go). It is accounted exactly like infra:seat_busy: no retry strike, the task is re-picked (engine/plan.go and engine/failure.go places that already list OutcomeInfraSeatBusy). The 'Press ENTER to login' text is NOT this case and keeps its present behavior.

### R2 (must)
Never take over. In every path (managed seat wait loop in runner/seat/seat.go, queue seat in runner/seat/queue.go, nudges) nothing is typed and Enter is never sent while the in-use-elsewhere text is on screen.

### R3 (must)
Rest the seat. After R1 the seat's backend/model is rested for a configurable time so the next pick skips it. Use the existing resting mechanism the engine already applies for refusals (read engine/rest*.go and how ErrSeatBusy/refusals reach it); add the rest duration as a setting job-style with default 10 minutes only if no suitable existing setting exists, with the usual settings migration and test. Resting must not rest the seats of other logins.

### R4 (must)
Tell the owner which login collided. An attention item (kind seat_in_use, in engine/attention.go) names the seat callsign and the login (account email, shown as the account label if the email is unreadable), and clears when the seat starts a stage normally or the rest ends. The existing seat_question item for the same screen is not duplicated.

### R5 (should)
The re-pick prefers seats on other logins: when the rested seat's login has other seats, the picker does not choose them first for the same task (reuse the account label and the per-account preference if the picker has one; do not add new picker rules if the rest on R3 already moves the task to another seat; say in the notes which it was).

## 4. Acceptance criteria

- **AC1** A fake seat whose screen contains 'Your paid session is in use elsewhere ... Enter: take over' makes the stage end at once with outcome infra:seat_in_use and no retry strike; the stage does not wait for the owner. [regression:go] TestSeatInUseEndsTheStageAtOnce
- **AC2** While that screen is shown the fake multiplexer records no typed text and no Enter key from the adapter. [regression:go] TestSeatInUseNeverTakesOver
- **AC3** After the stage ends, the seat's backend is resting and the next pick returns a different seat; the rest ends after the configured time. TestSeatInUseRestsTheSeat
- **AC4** An attention item of kind seat_in_use names the seat and the login and is gone once the seat works again or the rest ends; no seat_question duplicate is raised for that screen. TestSeatInUseAttentionNamesTheLogin
- **AC5** Engine level: with two seats on different logins and one showing the in-use screen, one task runs to completion in the same run with no human step (the stage on the first seat ends infra:seat_in_use, the task finishes on the second). TestSeatInUseTaskFinishesOnAnotherSeat
- **AC6** gofmt is clean on the edited files; go vet passes for the touched packages; the named tests pass; TestNoStateFiles and the existing seat tests (runner/seat) still pass.

## 5. Constraints

- Tests first for every requirement; no generated file is committed.
- No two tasks edit the same non-test file.
- No change to review rules, budgets, seat lists, backends or existing settings values; a new setting only under R3's condition, with its migration and test.
- Workers never run git; runtime data stays outside the repository.
- Keep CPU light: GOMAXPROCS=2 go test -p 1 on the named tests only, never ./... and never the whole engine package.
- Never type into a seat showing the in-use text (R2); tests use fake multiplexers only, never a real terminal or a real seat.

