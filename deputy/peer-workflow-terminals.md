# Live seat terminals (TASK-1271)

Callsign: **solar**
Branch: `af/peer-workflow-terminals-1125`
Worktree: `/Users/cdelezenski/work/af-peer-workflow-terminals-1125`
Base commit: `0bb3b6076a332105cd4c00434f98e0240cae3e8f`
Implementation commit: `002486162a683c8b626a7685bdefab06e91176d7`

This is a local-only lane. Nothing was pushed and no production configuration was changed.

## What changed

The Seats page now has one sub-tab per registered seat, local or paired. Tabs are built only
from lightweight inventory metadata; opening Seats allocates no terminal renderer and starts no
screen polling. Selecting a tab creates one xterm viewer and one authenticated WebSocket. Switching
tabs disposes the old viewer and attaches the newly selected seat from tmux. A 22-seat web test
asserts that an unopened seat allocates no renderer.

Each tab shows the execution node, provider/kind, registered tmux session, stable seat ID (callsign),
and resolved queue file. A configured queue path is preserved; otherwise the default is
`<queue_dir>/<callsign>.md`. Remote tabs first show the paired-node inventory fields and are then
enriched by the owning node's terminal metadata route.

The browser sends keyboard and paste input as binary WebSocket frames. The renderer supports
scrollback, fit/resize, disconnect, and reattach. Closing a viewer, switching tabs, or tearing down
an idle stream only closes the attach PTY; it never kills the seat's tmux session. GUI-only seats
keep their existing card controls and allocate no renderer.

Send writes the input text plus Enter directly to the selected terminal socket. Request update uses
the existing local nudge route for local seats and B120's peer nudge route for remote seats.

The Mac (or whichever node the browser talks to) proxies paired-node terminals over the peer API.
The upstream WebSocket is dialed with the stored outbound peer key; terminal credentials never
reach the browser. The owning node chooses the tmux target from its own seat registry, so the
browser never supplies a session name, shell command, or tmux key.

## API owned by this lane

### Local owner node

- `GET /api/seats/{callsign}/terminal/info` — JSON metadata: `node`, `callsign`, `kind`,
  `provider`, optional `session`, optional `queue_file`, and `terminal`.
- `GET /api/seats/{callsign}/terminal` — authenticated same-origin WebSocket attach. Optional query
  `cols` and `rows` set the initial PTY size; defaults are 80x24.

### Owning node, peer-facing

These are called by the proxy node with the paired bearer key, not by a browser.

- `GET /api/peer/seats/{callsign}/terminal/info`
- `GET /api/peer/seats/{callsign}/terminal`

### Proxy node (browser-facing)

- `GET /api/peers/{name}/seats/{callsign}/terminal/info`
- `GET /api/peers/{name}/seats/{callsign}/terminal`

The browser-facing routes require the normal owner session and same-origin WebSocket origin.
The peer-facing routes require `Authorization: Bearer <paired key>`.

## WebSocket messages

Server to browser:

- binary frames — raw terminal output
- `{"type":"status","state":"connected"}`
- `{"type":"status","state":"disconnected"}`
- `{"type":"error","message":"..."}`

Browser to server:

- binary frames — raw keyboard/paste input
- `{"type":"resize","cols":120,"rows":36}`
- `{"type":"disconnect"}`

## B120 contract consumed

This lane consumes, but does not implement or modify, the B120 operator routes:

- `GET /api/peers` — find enabled paired nodes.
- `GET /api/peers/{name}/seats` — paired-node seat inventory (`node`, `callsign`, `kind`,
  `running`, `dead`, `ready`, `queue_name`, `status`, ...). The inventory does not include the
  remote tmux session or full queue path; this lane enriches a selected remote tab from the owning
  node's `terminal/info` route above.
- `POST /api/peers/{name}/seats/{callsign}/nudge` — remote Request update, sent with a
  `request_id`.
- `POST /api/seats/{callsign}/nudge` — local Request update.

B120's routes are not present in the base commit `0bb3b60`; this branch implements its own
terminal routes independently and binds to the documented B120 contract. Remote tab population
requires a node running B120's peer seat routes.

## Dependency

`github.com/creack/pty` v1.1.24 attaches the local `tmux attach-session` PTY. The renderer reuses
the project's existing `@xterm/xterm` and `@xterm/addon-fit` packages; the agentflow bundle emits no
CSS, so the required xterm CSS is included in `web/agentflow/style.css`.

## Verification run

- `go test ./internal/agentflow/api -count=1` — pass.
- `go test ./internal/agentflow/api -run 'TestSeatTerminal' -count=1 -v` — pass, including
  `TestSeatTerminalRealTmux`, which uses a disposable real tmux session and proves detach and
  reattach leave the session alive.
- `go test ./internal/agentflow -run 'TestAPIWalk_EveryRouteIsExercised' -count=1` — pass; the walk
  also covers two pre-existing candidate append routes that had no walk call before.
- `go test ./internal/agentflow/coord ./internal/agentflow/peerclient ./internal/agentflow/runner/seat -count=1` — pass.
- `go vet` over the same four packages — pass.
- `gofmt -l` on the changed Go files — no output.
- `git diff --check` — clean.
- `npm run build` — pass; rebuilt `web/agentflow/js/bundle.js`.
- `npm run test:web` — pass: 48 suites, 189 tests, 0 failures.
- Focused `npx tsc --noEmit` filtering on the changed frontend files — no new errors. The repository
  has pre-existing unrelated TypeScript errors outside this lane.

A full `go test ./internal/agentflow/...` run exceeded the 420-second command limit and was stopped;
the affected packages above were run separately and passed.

## Limitations

- B120 is a dependency: until its peer seat routes are merged into the running node, remote tabs
  cannot be populated, though local tabs and terminal attach work on this branch.
- This lane deliberately does not implement registration, pause/resume, queue assignment, removal,
  generic remote shell, SSH, raw tmux key APIs, or nudge wording/watcher changes.
- Local commit only; no push, no deployment, no production changes.
