# Peer project ownership (design direction, mostly NOT implemented)

Status: design note, 2026-12-01. Owner-stated direction. Today only effort moves
and result return exist (native transfer); nothing below the "Today" section is built.

## Rule
- The node where a project was initiated is its **owner**. It alone declares the
  project done or abandoned.
- When the owner declares done/abandoned, every peer that holds a portion
  (moved efforts, delegated tasks, clones, worktrees) receives a **ruling** to
  remove its portion when the owner's own done/merged test says deleting is safe. The peer
  honors the order and does not decide for itself.
- **Chown**: the owner may hand the whole project to a peer. From then on the
  receiver is treated exactly as if it had initiated the project: it owns
  done/abandoned/delete, even though the other node created it. The previous
  owner relinquished authority by the chown, and becomes an ordinary peer.
- Work must always be both **abandonable** and **completable**, on either side.

## Today (gap found by scripts/agentflow-peer-split-smoke.sh)
- After a moved effort's result is integrated, the source effort on the origin
  node stays `draft` with its delegation `running`. It cannot be abandoned
  (transfer fence, then "assigned to peer" task lock), so the project cannot be
  deleted through the API. The smoke script warns and the test rows must be
  cleared from the DB by hand.
- Needed first step: when a peer result is integrated, complete the source
  effort and release the delegation fence and task lock. Then the owner ruling,
  then chown.

## Peer offline: degraded state (owner decision)
A node cannot magically bring its peer back; it can only work around the problem.
- Rulings and transfers to an offline peer go on a queue and are retried.
- After the retry window (default 10 minutes, configurable in the JSON
  configuration file) the project becomes **stuck**, flagged in the UI, and
  needs a human decision. Choices offered:
  1. **Claw back**: redo the peer's tasks locally and queue a notice to abandon
     that task/effort/project on the peer (delivered when it returns).
  2. **Run on, then suspend**: do as much as possible locally, then suspend
     until the peer returns.
  3. **Abandon** the whole thing.
- Claw back is final once chosen. The window is the chance to recover the peer;
  after it the owner has committed to redoing the task locally, possibly wasting
  the peer's work. When the peer returns it receives the abandon notice and
  discards that portion. Its work is not merged: that would conflict with the
  local redo. (It may save a patch before discarding.)
- Which is right depends on the situation. Keep the flow lenient and intuitive:
  suggest a default, never force one, and only choose claw back deliberately,
  since it cannot be undone.

## What "appropriate" means
There is no special peer case. The owner applies the normal workflow: once the
work is done, validated and merged, deleting the working copy is safe. A portion
held by a peer does not change that. The owner issues a delete order to the peer
and the peer honors it. The peer does not second-guess it.
