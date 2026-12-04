# Mini-FRD: peer seat grants, project-confined seat stages, directional receipts

Status: **DRAFT for owner review (2026-12-04). Nothing is built until this is approved.**
Story: UNIFIED-4. Acceptance test: `internal/agentflow/api/peer_seats_test.go` on branch `feature/af-seat-grants-rescue` (recovered from the 2026-11-26 bundles; it is the RED test and does not compile on `dev`).
Scope: `internal/agentflow/api`, `internal/agentflow/coord`, `internal/agentflow/store`.

## 1. Goal

A paired peer can already operate this node's seats (list, edit, pause, queue, nudge, answer/cancel stages). Today any enabled pairing may do all of it. This FRD makes that power **explicit and narrow**:

1. The owner grants seat management to a specific pairing, not to a name.
2. A peer sees and acts on seat stages only for projects the owner shared with it.
3. A peer can only point a seat at queue files the owner keeps in the owner queue directory.
4. Retried nudges are answered from a receipt that cannot be confused between directions or pairings.

Why: seat control types into terminals. A re-paired peer that reuses an old name, or a peer that was shared one project, must not inherit control of everything.

## 2. Decisions (proposed; owner to confirm or change)

| # | Decision |
|---|----------|
| D1 | **A grant names a pairing, not a peer name.** `coord.Config.PeerSeatManagers` maps peer name to a *seat pairing id*. A grant counts only while the pairing's current identity still equals the stored id. |
| D2 | **Seat pairing id** = `seatPairingID(sha256Hex(key))`, a one-way, non-reversible id of the pairing's key. It is public (shown as `seat_pairing_id` on `GET /api/peers`) so the owner can copy it into the config. Re-pairing mints a new key, so a reused name never inherits a grant. |
| D3 | **No grant, no seat management.** Every peer seat route answers `403` with the text `seat-management access` unless the caller's pairing is granted: list, save, delete, pause, queue, nudge, seat-stages list, answer and cancel. A disabled pairing is `403`; a revoked one stays `401`. |
| D4 | **Stages are project-confined.** `GET /api/peers/{peer}/seat-stages` lists only stages whose project the owner has shared with that peer (`store.SetPeerProjectAccess`). Answer and cancel on a stage outside that set, or that does not exist, return `404` `no such stage` and never reach the seat. |
| D5 | **Queue files stay in the owner queue directory.** A remote `queue_file` must resolve inside that directory; anything else (absolute path elsewhere, symlink out) is `400`. Reading a seat's queue that points outside is `403` and returns none of the file. Custom remote nudge templates are refused (`400`). |
| D6 | **Receipts are keyed by direction, peer, request id and pairing id**, so an incoming and an outgoing request with the same id never collide and an old pairing's receipt never answers a new pairing. Receipts survive a restart; an in-flight receipt found after a restart is reported uncertain and never repeated. |
| D7 | `TestDeclaredSeatProviderRegistrationAndClear`, which the RED commit deletes, is **kept**. |

## 3. Requirements

- **FR-1** `seatPairingID`, `Config.PeerSeatManagers`, public `seat_pairing_id` on `/api/peers` (D1, D2).
- **FR-2** One grant check used by every peer seat route (D3). It runs after key authentication and before any action.
- **FR-3** Project-confined seat-stage list/answer/cancel on both the owning node and the operator proxy (D4).
- **FR-4** Queue-file confinement and template refusal (D5).
- **FR-5** `peerSeatRequestRef{direction, peer, id, pairingID}` replaces the bare request id in the journal's begin/finish (D6).
- **FR-6** Test helpers the acceptance test needs: `pairPeersWithReceiver`, `envOpt.seats`, `peerSeatRequest`, a recording seat control. They live in `_test.go` files only.

## 4. Out of scope

The seat task backlog panel (SEATS-UI-01..03, tracker FS3-371..373) is separate; `web/agentflow/js/seatbacklog.ts` already exists on `dev`. No change to nudge cadence or wording. No terminal service (see the multissh decision).

## 5. Acceptance

The whole of `peer_seats_test.go` from the RED branch passes unchanged in meaning, `TestDeclaredSeatProviderRegistrationAndClear` still passes, and `go vet ./...` and the full `go test -timeout 40m ./...` pass.

## 6. Task split (dependency order; one branch per task)

| Task | Work | Needs |
|---|---|---|
| T1 | FR-1: pairing id, config field, `/api/peers` field | none |
| T2 | FR-5: `peerSeatRequestRef` in the journal and its tests | none |
| T3 | FR-6 + FR-2: test helpers, the grant gate on every route | T1 |
| T4 | FR-3: project-confined stage routes | T3 |
| T5 | FR-4: queue-file confinement, template refusal | T3 |
| T6 | Land the full RED test file, keep D7's test, run the whole suite | T1-T5 |

T1 and T2 run in parallel. T4 and T5 run in parallel.
