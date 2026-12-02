# Agentflow feature backlog

Features that are wanted but not built. Newest decisions first. Each entry says why it waits and what has to happen first.
Nothing here is scheduled. Last updated 2026-12-01.

## Peer projects and moves
Design: `peer-project-ownership.md`. Built so far: a moved effort completes when its result integrates, and the owner can cancel a move.

- **Offline-peer retry window and stuck flag.** A peer that stays offline for a configurable window (default 10 minutes, set in
  the JSON config file) turns the move into a "stuck project" that needs a human choice: claw the task back and redo it locally
  (the peer is told to abandon; claw back is final), run what can run and suspend, or abandon. Today the cancel notice is retried
  forever and nothing flags the stuck project.
- **chown.** Hand ownership of a project to a peer at any time. Ownership means who shepherds the work, not who runs it. The
  receiving node treats the project as if it had initiated it.
- **Owner "done" ruling.** When the owner finishes a project (validated, merged), it sends the peer a delete ruling for the peer's
  working copy. Same flow as the owner's own cleanup, no special case.
- **Move single efforts when the laptop is hot, and an emergency "move all".**

## Consolidation branch
Built: `consolidation-branch.md`. Still to do:
- **UI fields** for `publish_remote` and `keep_merged_branches` on the project form (they are API-only today).
- **Remote health.** Show whether the publish remote answers (`CheckRemote` exists) in project health, and run it as the pilot's preflight.
- **Create a missing release branch** from the base branch instead of blocking the release.
- **Retire adopted branches that were merged by hand** (the sweep only covers efforts that completed through a release).
- **Abandoned efforts' branches.** Abandoning cleans the effort's own branches; it does not look for older leftovers.

## Docker sandbox (AF-12)
Built and reviewed, not exercised: no project uses it, Colima is stopped on the Mac, the builder has no Docker. Keep it, because
Ghidra work is expected once the FreeSociety3/Civ3 extraction work is done, and C# may follow. Before that work starts:

- **Docker doctor.** One command (and a read-only status endpoint for the UI) that checks Docker CLI and Colima are installed and
  at a compatible version, the VM runs or can start, the daemon is reachable, the VM shares the data directory and repositories,
  and the worker image exists and is not older than its Dockerfile. It prints the fix commands and only runs them with `--fix`.
- **Image build script** with the Ghidra, .NET and Java versions pinned in one place and the Ghidra download checked by SHA256.
- **Hello-world smokes through agentflow.** A project with `sandbox: docker` runs a task with the scripted fake model, and its
  feedback command runs in the container: `dotnet run` printing hello, and Ghidra `analyzeHeadless` importing a tiny binary.
  Skip cleanly when the doctor says Docker is not ready.
- Run the existing container tests once for a baseline: `AGENTFLOW_DOCKER_IT=1 go test ./internal/agentflow/sandbox -run Integration -v`.
- Decide whether the builder gets Docker (needs `sudo`; would also test the Linux native-daemon path).

## Operations
- **Builder coordinator/kilo failure** (`kilo auth.json missing`). Global and unrelated to the work above.
- **Smoke operator key.** One semi-permanent key, `smoke-op`, is registered on both nodes (only its hash is in `~/.unified-webapp.json`).
  The plaintext is in `~/.agentflow_api_key` on the Mac (mode 0400), which the smoke scripts read by default. It is not rotated.
- **Reset agentflow and drop all project shards** on both nodes together, after a fresh DB backup and a check of what lives in the
  shards (peer pairing and grants, model and seat config) against the main DB and the JSON config.

## UI
- **Seats page and UI redesign.** The UI has not been aligned with the API since the merge. The Mac served a stale Nov 29 build
  until 2026-12-01 (now served from `web/agentflow`); check how it renders against the current API.
- Peer-seat UI is not wired (cross-node seat management backend is merged).

## Internal terminal (browser seats on our own tmux)

Owner idea, 2026-12-02. Replace "attach AF to an external tmux session" with a terminal AF owns:

- The owner opens agentflow in a browser and creates a **seat** by opening a websocket-backed terminal inside agentflow (like multissh does). That session starts inside an AF-internal tmux-like session manager, so it survives a browser close or a crash and can be reattached.
- AF drives it over the same websocket: send keys, capture the screen. This takes the host terminal out of the equation and gives AF direct control over Freebuff-style seats (nudging cadence, wording variance, screen reads).
- **Why:** capturing a pane on the Linux builder crashes tmux (known; see memory "No tmux capture on builder"). An internal session layer removes that failure mode.
- **DECISION (owner, 2026-12-02): evolve multissh into the terminal service.** The front end stays thin (browser terminal over a websocket) and holds no session state. All logic lives in Go: the server owns the PTY or SSH connection, keeps it alive when the browser goes away (tmux-style detach/reattach), and keeps a **screen emulator** (terminal state, scrollback) so AF can read "what is on screen" and send keys without a host terminal. Local sessions behave the same as SSH ones. multissh is already a module of this binary (`internal/multissh`, `internal/multissh/sshproxy`, `web/multissh`, FRD `shelved/multissh-FRD.md`): N browser terminals, broadcast typing, SFTP fan-out. What it lacks today: a session registry that outlives the websocket (the session currently dies with its socket), local PTY sessions, and a screen emulator.
- **Secondary source (owner's own code): `tmuxim`** ("tmux improved", Go, no CGO): ring buffer, PTY handling, session server, wire protocol. Standalone at `/opt/tmuxim` (63 uncommitted files, phase 2 in git log) and as a module in `/opt/cli-tools` (`internal/module/tmuxim`). Owner thinks tmuxim may be too weak on its own; use as a starting point for the session registry and ring buffer, not the whole design.
- **Emulator choice (for the FRD):** evaluate existing Go vt/terminal-state libraries before writing one; the fallback is a ring buffer with ANSI stripped, which cannot show cursor-addressed screens.
- Not started. Needs an FRD (session lifecycle, auth on the websocket, reconnect/detach semantics, capture API, nudge policy hooks). Related: seat nudge hardening (vary text, rate limit) in the Seats item under UI/Operations.

## Issue tracker as the source of work and archive of FRDs

Owner idea, 2026-12-02 (the issue tracker module exists in this binary and was activated on the Mac the same day; the coordinator board was imported into it as team `FS3`, see `~/work/backlog-cleanup/inventory/scripts/import_coordinator.py`).

- **Direction:** new work is created as an issue in the tracker. AF pulls issues/FRDs from it (a connector, or an in-process call since both are modules of one binary) instead of the owner pasting FRDs into AF. The tracker then doubles as the **archive of FRDs and their status**, in addition to being an issue tracker.
- **Shape to design (needs an FRD):**
  - Issue -> AF: an issue (or an issue carrying an FRD) becomes an AF effort/project task; the effort stores the issue id, the issue stores the effort id (two-way link).
  - Status back: effort states map to issue states (`backlog`, `todo`, `in_progress`, `blocked`, `in_review`, `completed`), e.g. plan approved -> `todo`, running -> `in_progress`, needs attention -> `blocked`, release candidate awaiting the owner's smoke test -> `in_review`, merged to the release branch -> stays `in_review` until the owner closes it (AF never marks `completed` on its own).
  - FRD storage: keep the structured FRD (the JSON AF already consumes) on the issue (description or attachment) so the archive is complete; keep revisions as comments or versions.
  - Idempotent and safe: re-pulling must not create duplicate efforts; a deleted/edited issue must not silently change a running effort.
  - Teams map to AF projects (FS3 -> the FS3 project, UNIFIED -> unified-webapp), so the issue identifier (`FS3-12`) is the stable reference in branch names and commit trailers.
- **Conventions already in the data:** imported coordinator items use `[ID] title` titles, tags `coordinator-frd` / `coordinator-task` / `folder-*`, and `in_review` + tag `dev-mentions-id` where origin/dev commit messages mention the id (probably done, owner to confirm). The importer never sets `completed`.
- **FRD authoring (owner, 2026-12-02):** the FRD is produced by an agent and the human working together as a **conversation that nails down requirements**, or alternatively by the human filling in a **large form on AF's initial page**. Auto-generating an FRD from the contents of an issue would be nice but is "probably a bridge too far": out of scope for now. The issue is the pointer and archive; the FRD is authored interactively (chat or form) and stored on the issue.
- **Open questions:** whether AF may create issues itself (follow-ups, review findings, "unresolved backlog" items) and under which team; auth between the modules (same process, so likely none); how the 292 imported backlog items get triaged against dev before anything is fed to AF.
- **Related:** the AF "redundant entries / unresolved backlog" misfire the owner saw on 2026-11-24 (screenshot) is exactly what a single tracker with dedup-by-id should prevent.
