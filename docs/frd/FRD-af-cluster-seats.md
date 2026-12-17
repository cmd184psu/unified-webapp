# Mini-FRD: cluster seats, any seat on any node from any node

Status: **DRAFT.** Owner decisions of 2026-12-16 are recorded below (D7 and FR-7 to FR-10 added the same day, all **future requirements**: recorded, not scheduled); the task split needs the owner's go before any work starts.
Scope: `internal/agentflow/api`, `internal/agentflow/store`, `internal/agentflow/runner/seat*`, the seats page in `web/agentflow`.
Builds on: `FRD-af-peer-seat-grants.md` (who may manage a node's seats), effort 130 TERMSVC (the terminal service that replaces tmux seats).

## 1. Goal

The Mac and rockymac are one cluster and trust each other with everything, credentials included. The owner can see, create, edit, start, stop, pause and delete **any seat on any node** from **either node's** UI, and can copy a seat, with its credentials and details, to the other node.

Why: a second node is only useful if the owner does not have to log in to it to run its seats, and if a seat set up once does not have to be set up again by hand.

## 2. Decisions (owner, 2026-12-16)

| # | Decision |
|---|----------|
| D1 | **A seat belongs to one node.** Its cluster identity is `node:callsign`; its backend keeps the callsign as its name. Names do not collide across nodes: where a seat of that name already exists on a node, the name stands. |
| D2 | **Symmetric.** Management goes both ways, Mac to rockymac and rockymac to Mac. Today only the Mac side has operator routes; the other direction is wanted ("ultimately"), not first. |
| D3 | **Operator routes first.** The existing `/api/peers/{name}/seats/...` routes carry the management. They answer `403 seat-management access` until the owning node grants the pairing (peer-seat-grants D1-D3). That grant is the first step, and the owner approves it. |
| D4 | **A copy is a copy.** Syncing a seat from one node to another creates an independent seat there with the same credentials and details. Afterwards the two do not follow each other. Deferred: until it exists the owner creates seats by hand on each node. |
| D5 | **The sync does not copy sessions.** It copies a seat's definition and credentials, never a running terminal. A stage is never routed to a seat that does not run on the node the stage runs on. |
| D6 | **One seat method.** Seats run on the terminal service (effort 130). No tmux seat is created, kept or documented. Rockymac's tmux seats `rockyfb-1` and `rockyfb-3` were deleted on 2026-12-16; `rockyfb-2` is pending the owner's word. |
| D7 | **One kind of seat, from the user's point of view.** A seat AgentFlow manages and a seat the user created by hand are indistinguishable: same list, same controls, same terminal, same mechanism (the terminal service). There is no second registry or second runner behind a second set of buttons. |

## 3. Requirements

- **FR-1** The seats page lists the seats of every enabled peer next to the local ones, with a node column, using the existing peer routes. A peer that does not answer or has not granted access shows as such, not as an empty list.
- **FR-2** Creating a seat asks which node it lives on (default: this one) and creates it there through the peer route.
- **FR-3** Start, stop, restart, pause, edit, delete and the terminal view work on a peer's seat the same way as on a local one. The terminal view goes through the Mac, never straight to the peer's service.
- **FR-4** The same routes exist in both directions, gated by the grant on the receiving node (D2).
- **FR-5 (deferred, D4)** "Copy to node" on a seat: create the seat on the other node with the same definition and credentials, mark it as a copy, no link afterwards. Credentials travel over the paired link only.
- **FR-6** The backend sync (`POST /api/peers/{name}/backends/sync`) stays out of seat backends until FR-5 exists; its response says so by name, as it does today.

- **FR-7** Any seat can be seen at any time: its terminal opens whether the seat is idle, working or stopped-with-history, and whichever node it lives on (FR-3). Viewing never changes what the program sees: no focus reports, no resize that is not the viewer's own, no input.
- **FR-8** Scrolling back works in the seat terminal. A program on the alternate screen (Freebuff is one) has no scrollback in the browser terminal, so the history comes from the service's emulator, which keeps the program's own scrollback. The scrollback is not lost when the viewer closes and reopens.
- **FR-9** Selecting text and copying it works in the seat terminal, including while the program has the mouse (Freebuff does: it enables mouse tracking, so a plain drag goes to the program, not to a selection). The owner must not have to know a modifier-key trick: a visible control or an automatic behaviour gives a selection that Copy and the keyboard shortcut put on the clipboard. Owner's suggested design: a button in the lightbox header that shows the terminal's mouse state (the program has the mouse, or the page has it) and toggles it, so that with the mouse off a plain drag is a normal terminal highlight and copy. Turning it off must stop the page forwarding mouse events to the program, not alter the program's own mode.
- **FR-10** Paste works into the same terminal, as one paste (bracketed paste when the program asked for it).
- **FR-11** A seat's family follows from the model chosen **when the seat is created**. Creating a seat asks for the model (Freebuff has no model flag: the choice is made with its /model command, which the service can type once the program is up), records it as the seat backend's model, and sets the family from it, so independent review works without a hand label. Today a managed seat has no model or family field and both stay empty; the owner labels them by hand (fb-1 deepseek, fb-2 beam, 2026-12-16).
- **FR-12** Accounts follow the families pattern: an editable list that AgentFlow tracks (a table with its own list, add, rename and delete routes, like `families`), not a free-text field. A seat's account is chosen **when the seat is created**, from an editable drop-down of that list, and stays fixed; the seat's home gets that account's login from the credential vault. Each account is an entry (its email and a label); the login itself is a credential file held in the vault, never in the list. The seats page and the terminal panel show the seat's email (shown today from the login file in the seat's own home; with FR-12 it is the chosen account, checked against the login). **One live session per account:** Freebuff allows one live session per account, cluster-wide. Observed 2026-12-16: `fb-2` (Mac) and `rockyfb-2` (rockymac) share the cmd184psu account, and when both had a Freebuff running the second showed "Your paid session is in use elsewhere. Take over to move it here and stop its current instance" and AgentFlow halted that seat (correctly: taking over stops the other instance). So two seats on different nodes cannot both be running on one account. The account entry must say so, and AgentFlow must start a seat only when no other seat holds that account, stop or refuse the others, and never take over by itself while the other instance is working.
- **FR-13 (future, owner suggestion 2026-12-16)** A seat program is confined: it cannot reach the host's keychain, desktop services (open, osascript, clipboard, screen), the person's real home or other seats' homes. Today a managed seat runs as the user with no confinement (it caused the macOS keychain notices when seats moved to their own homes). Mechanism not decided: the sandbox AgentFlow already has for stage commands (seatbelt on macOS, bwrap on Linux) is the cheaper first step, one mechanism on both nodes; a container (colima VM on the Mac) is the stronger option and needs an image with Freebuff, Go and git and mounts for repositories and worktrees.
- **FR-14 (future, owner 2026-12-16)** termctl works from any machine over AgentFlow's own HTTP and websocket API, with no access to a node's termd socket or filesystem. Installed on a third system and given an AgentFlow address and an operator credential, it lists every seat the cluster has (this node's and each peer's, with node, state, account and model), attaches to any of them through the owning node (the routed terminal of FR-3), and can capture, send text, press keys and show a login URL. Its local mode (talking to termd's socket on the node itself) stays. Done already (2026-12-16): termctl finds the installed socket without an environment variable, and `list` shows each session's state. Needs FR-1 to FR-3 first.
- **FR-15 (future, owner idea 2026-12-17) Seat flavors.** Each seat has its own home, and Freebuff keeps its model choice in that home (`<home>/.config/manicode/settings.json`, key `freebuffModelKey`: observed 2026-12-17, `fb-2` after a `/model` pick of Beam holds `m-9877f4d3ee`; a seat never switched holds no key and uses the account default, DeepSeek). A **flavor** is a home template: an account login (`credentials.json`, from the vault) and a settings file naming the model, with the family the model belongs to. The account is one of the available logins (two today: owner 2026-12-17, each flavor uses one of the two email addresses, and the model is preset in that environment), so the same model can exist as a flavor on either account, which spreads the one-live-session-per-account limit (FR-12). The flavors are a tracked, editable list like families (FR-12); creating a seat picks one, AgentFlow copies the template into the seat's new home, and the seat's model and family are known from the flavor with no typing into the TUI. AgentFlow still reads the status line before each stage and flags a seat whose screen names another model. FR-11 (choose the model at creation) and FR-12 (accounts list) are then two fields of the flavor. Reviewers and critics for independence come from other flavors or from API backends (Beam through reflection*, Muse); all Freebuff seats may be one family (DeepSeek, fast as a worker).

Current state, observed 2026-12-16 (to be proven red/green in a real browser before any of FR-8 to FR-10 is called done): Freebuff's output switches to the alternate screen and enables mouse tracking, so the browser terminal's own scrollback stays empty and a drag is reported to the program. The service keeps 1000 lines of scrollback in its emulator and the browser terminal 5000, but neither is reachable from the lightbox today. Managed seats live in the `seats` table; hand-run seats live in the coordinator's `coord.json` registry (disabled on both nodes): two registries, which D7 removes.

## 4. Out of scope

Routing a stage to another node's seat (that is project delegation, a separate mechanism). Shared state between a seat and its copy. Cluster-wide seat names.

## 5. Order

1. The grant for the Mac-to-rockymac pairing (config on rockymac), so FR-1 can be exercised at all.
2. The seat runner on the terminal service, if it is not the only seat method yet (D6).
3. FR-1 to FR-3 in the UI, red/green with a stub peer.
4. FR-4, then FR-5 and FR-6.
5. FR-8 to FR-10 (scrollback, selection, paste), red/green in a real browser against a seat on the terminal service.
6. D7: fold hand-run seats into the one seat registry.

Each step is its own task with a test first; nothing starts without the owner's authorization.
