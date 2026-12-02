# The consolidation branch

Status: built 2026-12-02. Settings and API only; the project form in the UI does not show the new fields yet.

Agentflow delivers each finished effort to the project's **release branch** (`release_branch`, for FreeSociety3 `dev`). Never
`main`: `main`, `master` and agentflow's own namespaces are refused as release targets, and a human merges release to main by
pull request after a combined smoke test. This note covers what happens around that delivery.

## The loop

1. An effort works in its own branch (`agentflow/effort-N`, task branches under `agentflow-task/effort-N/`), as before.
2. When the effort is done, the engine syncs the release branch from the project's remote (`publish_remote`): it fast-forwards,
   creates the branch from the remote if the clone lacks it, or merges when both moved. A conflicting merge blocks the release
   with a reason and moves nothing. If the sync changed the release branch after a candidate was prepared, the candidate is
   prepared, verified and reviewed again.
3. The existing gates run on the exact merge candidate: verification, then a review by a model that did not work on it.
4. The release branch advances (unchanged from before) and is then **published**: pushed to the remote, never forced. A push
   the remote rejects because it moved is answered by syncing again and retrying.
5. The effort's branches are **retired**: the integration branch and the task branches, locally, and the remote's copy of any of
   them that was pushed. Retirement happens before the effort is marked complete, once its integration worktree is gone.

## Settings (per project)

| Setting | Default | Meaning |
|---|---|---|
| `release_branch` | empty | The branch that receives finished efforts. Empty keeps merging manual. |
| `publish_remote` | empty | A remote **name** configured in the repo (`origin`), never a URL. Empty keeps everything local. Needs a release branch. |
| `keep_merged_branches` | false | `true` turns off retirement. |

## Branch hygiene rules

A branch is deleted only when all of these hold; otherwise it is kept and the reason is recorded in the `branches.retired`
event:
- agentflow created it, or the owner had it adopt it (below); a branch of yours is never touched;
- every commit on it is already in the release branch;
- it is not the release branch, `main`, `master` or `dev`, and not checked out anywhere;
- for the remote copy: the remote's release branch already holds this release commit (so nothing goes before it is safe
  upstream) and the remote branch's tip is in the release branch.

A slow or unreachable remote only delays the remote deletions: a sweep on the engine tick retries completed efforts whose
remote copies were held back, a few at a time.

## Adopting an existing feature branch

`POST /api/projects/{slug}/efforts/{id}/adopt-branch {"branch": "feature/audio", "remote": "origin"}` makes the effort resume
that branch instead of starting a new one. The effort's base becomes where the branch left the release branch, so the reviews
and the release see the whole branch. A branch missing locally is fetched from the remote. Only before the effort has started
its own branch, only with a release branch set, never `main`, the release branch or the base branch, and not a branch another
active effort already has.

An adopted branch is retired like any other once merged. **Abandoning the effort never deletes it**: agentflow lets go of the
branch and leaves it with its commits.

## Safety

- The only refs agentflow pushes are the release branch (no force) and deletions of merged branches it owns. `push` appears in
  one file, `gitsvc/publish.go`; `TestPushOnlyInInstructions` allows exactly that file and `coord/git.go`.
- Git runs with hooks, credential helpers and external protocols off. Only `file`, `ssh` and `https` transports are allowed and
  ssh never prompts (BatchMode), so credentials must work non-interactively for the service user.
- Remote and branch names are validated; a project cannot point agentflow at an address of its own choosing.
- The release branch must not be checked out in any working tree; the engine refuses to move a branch under a checkout.

## Both nodes

The behaviour is the same on the Mac and the builder: each node merges into its own clone and pushes to the shared remote.
Syncing before the release and again just before it advances is what makes two nodes releasing to the same branch safe.

## Not built yet

See `backlog.md`: the form fields in the UI, a remote health check in project health, creating a missing release branch from the
base branch, and rolling a rejected release back instead of merging the remote into it.
