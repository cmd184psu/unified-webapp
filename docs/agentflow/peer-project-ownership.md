# Peer project ownership (design direction, mostly NOT implemented)

Status: design note, 2026-12-01. Owner-stated direction. Today only effort moves
and result return exist (native transfer); nothing below the "Today" section is built.

## Rule
- The node where a project was initiated is its **owner**. It alone declares the
  project done or abandoned.
- When the owner declares done/abandoned, every peer that holds a portion
  (moved efforts, delegated tasks, clones, worktrees) receives a **ruling** to
  remove its portion when it is appropriate (nothing uncommitted, result already
  returned or no longer wanted). The peer does not decide for itself.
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
- After the retry window the project becomes **stuck**, flagged in the UI, and
  needs a human decision. Choices offered:
  1. **Claw back**: redo the peer's tasks locally and queue a notice to abandon
     that task/effort/project on the peer (delivered when it returns).
  2. **Run on, then suspend**: do as much as possible locally, then suspend
     until the peer returns.
  3. **Abandon** the whole thing.
- Which is right depends on the situation. Keep the flow lenient and intuitive:
  suggest a default, never force one, and make every choice reversible until the
  peer's notice is delivered.

## Open questions for the build
- Retry window length before a project is declared stuck.
- A returning peer holding work already clawed back (proposal: it discards on receipt of the notice, after saving a patch).
- What "appropriate" means when the peer still has unreturned or dirty work
  (proposal: peer keeps it and reports, owner may force after backup).
- Chown while efforts are running (proposal: refuse until stopped or drained).
