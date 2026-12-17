# Mini-FRD: remove every tmux path from AgentFlow

Status: **DRAFT. Needs the owner's go on D1 to D3 before any work starts.** Tracker: UNIFIED-144.
Scope: `internal/agentflow` (runner/mux, runner/seat, api, store, engine, dockervm, build), `cmd/agentflow-smoke`, `web/agentflow/js`.
Builds on: effort 130 (the terminal service replaces tmux for seats), `FRD-af-cluster-seats.md` D6 ("one seat method: no tmux seat is created, kept or documented").

## 1. Goal

Seats run on the terminal service only. No code path starts, attaches to, names or documents tmux. Owner, 2026-12-16: if any code still touches tmux, effort 130 is not complete; there must be a red/green test that proves tmux is gone.

## 2. Where tmux is today (counted 2026-12-17)

About 240 lines in 23 source files and 15 test files. The weight:
- `runner/mux/tmux.go` (the multiplexer, 30 lines) and `mux.go` (`New("")` and `"tmux"` select it).
- `api/seat_terminals.go` (13): the real-tmux terminal path (`startSeatTerminal`, the `tmux` binary lookup), used when `seat_mux` is not `termsvc:`.
- `cmd/agentflow-smoke/main.go` (13): the smoke tool drives tmux sessions.
- `runner/seat/queue.go`, `seat.go` (19): the profile field `TmuxSession` (JSON `tmux_session`), error and attach texts ("attach with `tmux attach -t NAME`"), nudge notices.
- `store/settings.go` (7): `seat_mux` defaults to and accepts `tmux`.
- `build.go`, `engine/toolchain.go`, `api/seats_managed.go`, `api/peer_seats.go`, `dockervm/manager.go` (`docker exec ... tmux attach`), `web/agentflow/js/api.ts`, `seats.ts`.
- Stored data: only the `seat_profiles` setting names `tmux_session` (the JSON key of `seat.Profile.TmuxSession`); the four queue profiles set up on 2026-12-16 use it. The coordinator's `coord.json` and `seats.json` do not: the coord code mentions tmux in two comments only (`coord/config.go:59`, `coord/registry.go:77`; the registry's `Where` field is a label). Corrected 2026-12-17: the first draft wrongly said they carry the key.

## 3. Decisions (owner)

| # | Question | Recommendation |
|---|----------|----------------|
| D1 | The stored key `tmux_session` is a session name, not tmux. Rename it? | Rename to `session` in the Go field and the JSON, with one migration that rewrites the `seat_profiles` setting and the coordinator registry on startup. No reading of the old key afterwards (no legacy compat, owner rule). |
| D2 | `seat_mux` values | Only `termsvc:<absolute socket>` is valid. The migration turns an existing `tmux` or empty value into the installed socket path (`<data>/termsvc/termd.sock`). The setting stays so the socket path is configurable. |
| D3 | `dockervm` seats attach with `docker exec ... tmux attach` | Out of scope for this effort if no docker seat exists; delete that code path and say so in the issue, or keep it and exempt it by name in the guard. Owner to say which. |

## 4. Requirements

- **FR-1 Guard first.** A Go test (`internal/agentflow/no_tmux_test.go`) fails on any occurrence of `tmux` (case-insensitive) in Go, TypeScript and script sources under `internal`, `cmd`, `web` and `scripts`, except migration files (historical SQL) and the guard itself. Written red; it lists every remaining hit by file and line.
- **FR-2** Delete `runner/mux/tmux.go` and its tests, the `tmux` branch of `mux.New`, the real-tmux terminal path in `api/seat_terminals.go` (the termd route stays), and the tmux-only tests (`queue_tmux_test.go`, `seats_darwin_test.go` tmux cases, `seat_terminals_real_test.go`).
- **FR-3** Per D1: rename the profile field and JSON key, update every reader, add the migration (next number after 85) with a test that an old `seat_profiles` value comes out renamed (the test builds its own sample JSON; it must not read live data files).
- **FR-4** Per D2: `seat_mux` validation accepts only `termsvc:<abs socket>`; the default for a new database is the installed socket; the migration rewrites old values.
- **FR-5** Notices and attach texts say `termctl attach NAME`, never `tmux attach`. (`termctl` is the one CLI; see FR-14 of the cluster-seats FRD.)
- **FR-6** `cmd/agentflow-smoke` drives termd sessions through the same mux interface, or is retired if nothing uses it; owner to say.
- **FR-7** The web strings (`api.ts`, `seats.ts` and tests) lose their tmux wording.
- **FR-8** Docs: no page describes tmux seats.

## 5. Acceptance

The guard test passes with no exceptions beyond migrations; `go build ./...`, `go vet ./...` and the web tests pass; both nodes redeployed; a seat started from the UI on each node runs a task through to merge (the two-node test project) with the new key; the four existing queue profiles survive the migration renamed. Coordinator files are untouched.

## 6. Order (each its own task, test first)

1. FR-1 guard (red).
2. FR-3 and FR-4: the migration and validation, with the old values in the test fixtures.
3. FR-2: delete the tmux multiplexer and terminal path.
4. FR-5, FR-7, FR-8: texts and docs.
5. FR-6: the smoke tool.
6. Deploy both nodes and run the two-node project.

Task 1 alone leaves the tree red by design, so tasks 1 to 4 land together on one effort branch.
