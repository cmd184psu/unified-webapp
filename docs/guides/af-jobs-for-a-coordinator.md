# Sending bricks to AgentFlow as jobs (for a coordinator)

A **job** is one well-defined piece of work that AgentFlow (AF) gives to a free model seat. The seat works in its own
fresh git checkout of your project and reports back. **Nothing a job produces is merged for you**: you read the result,
take what you want into your own branch, test it, and the owner decides what merges.

Use jobs for bricks you can state in one prompt (one FRD slice, one bug with a failing test, one refactor). Use an
effort (FRD, then plan) for anything bigger.

## Where AF is

On the Mac that runs AF: `http://localhost:8787` with the header `Host: agentflow.applepipro.cmdhome.net`.
From elsewhere: `https://agentflow.applepipro.cmdhome.net`. The second node answers at
`agentflow.rockymac.cmdhome.net`; send jobs to the Mac unless told otherwise. FS3's project slug in AF is `fs3`.

## Submit

```
curl -s -X POST -H 'Host: agentflow.applepipro.cmdhome.net' -H 'Content-Type: application/json' \
  localhost:8787/api/jobs -d @spec.json
```

`spec.json`:

| field | meaning |
|---|---|
| `project` | `fs3` |
| `kind` | `model` (default): a seat works on the prompt. `verify`: runs the project's own checks with no model |
| `queue` | `true` always. The job waits for a free seat instead of failing |
| `base` | branch, tag or commit to start from. `dev` works: AF fetches first, so it is the current tip of FS3 `dev` |
| `family` | optional, e.g. `deepseek` or `beam`. Do not name a seat; the pool changes |
| `role` | `worker` (default, may write) or `reviewer` (read only, for a second opinion on a diff) |
| `timeout_seconds` | bounds the whole job including waiting; 1800 to 3000 is typical |
| `prompt` | the task. See below |

Do not set `backend`/`model` unless the owner asks for a particular seat.

The reply has the job `id` and `state` (`queued`).

## Write the prompt so a cold seat can finish it

The seat sees only the checkout and your prompt. Put in the prompt:

1. The one brick, in a few sentences: what changes and what does not.
2. The FRD id and acceptance criteria, or the failing behavior.
3. Exact files to touch (and a list of files to leave alone).
4. The test to write first and the exact command to run (targeted: `go test ./src/engine -run TestName`; never `./...`).
5. The repo rules: "Read AGENTS.md first. Minimal diffs, Apache header on new files, no font or color changes, no new dependencies."
6. The finish: "Commit in this checkout, write DONE.txt in the checkout root (what changed, files, test commands and their output, anything unsure). If blocked write BLOCKED.txt and stop. Then write RESULT.json as TASK.md describes. Do not push."

Keep it to one brick. Two bricks that edit the same file should not run at the same time (they will conflict); send them one after the other.

## Watch

`GET /api/jobs/{id}` gives `state`: `queued`, `running`, `done` or `failed`, plus `summary`, `files_changed`, `error`,
`base`, `commit` and `report` (and `worktree` while it runs). `GET /api/jobs` lists all. Typical time is 5 to 25 minutes. `POST /api/jobs/{id}/cancel` stops one.

You do not need to poll fast. A check every few minutes is enough, and `done` means the seat has stopped, not that the work is right.

## Take the result

The seat's checkout is removed when the job ends, so read the result from the job, not from a folder:

- `report` holds what the seat wrote in the checkout root: `done` (DONE.txt), `blocked` (BLOCKED.txt) and `result`
  (RESULT.json), each cut at 64 KB.
- `base` is the commit the checkout started from. `commit` is the last commit of the seat's work: its own, or one AF made
  of what it left uncommitted (without the report files). It is kept under `refs/agentflow-jobs/{id}` in the project
  repository. `commit` is empty when the seat changed nothing.

Read `report.done`, then look at the change yourself:

```
git -C <project repo> diff <base> <commit>
git -C <project repo> log --oneline <base>..<commit>
```

Bring it into your own branch with `git cherry-pick <base>..<commit>` or `git diff <base> <commit> | git apply --3way`,
**run the tests yourself**, and read the diff. A seat's own "tests pass" is a claim, not a proof. If it is wrong or
partial, resend a corrected, narrower job. Do not hand-fix large amounts; that defeats the point.

## How many at once

AF runs several jobs at the same time (up to 4 per node, and no more than 4 per model login). Extra queued jobs wait their
turn. Sending 8 to 12 bricks at once is fine; AF spreads them across the free seats. Builds and test runs are limited to 2
at a time per node, so a burst of verify jobs queues up.

## Rules that always hold

- Nothing merges to `dev` or `main` without the owner. Jobs never push.
- Never put passwords, tokens or API keys in a prompt.
- Do not start, stop or log in seats yourself. If jobs sit `queued` for a long time, tell the owner.
- A seat can occasionally stall ("your paid account is in use elsewhere"). If a job is `running` far longer than expected, cancel it and resend; tell the owner if it repeats.
