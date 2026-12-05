# Mini-FRD: model families you can label, so review independence means what it says

Status: **DRAFT, waiting for the owner's approval.**
Story: UNIFIED-13 (urgent: it directly improves code quality, because a model must not review its own kind).
Scope: `internal/agentflow/model`, `store`, `engine`, `api`, `web/agentflow`.

## 1. Goal

AF decides who may review whom by a model's family. Today the family comes only from the model name, so:

1. Queue seats (fb-1..fb-3) are named after themselves, so each looks like its own family. The owner can flip a seat to any model in the Freebuff TUI at any time, and AF cannot tell.
2. One model reached by several routes (Beam via `reflection`, `reflection2`, Freebuff and opencode; `freebuff/terra` and `openai/terra`) looks like several families.

After this FRD the owner labels models with families from a list the owner keeps, AF uses the label everywhere it decides independence, and the GUI keeps the labels honest.

## 2. Decisions

| # | Decision |
|---|----------|
| D1 | **A label belongs to a backend model**, the pair (backend, model) as AF already stores them in `backend_models`. A queue seat's pair is (seat name, seat name). The label is a family name from the list (D2) or empty. |
| D2 | **The owner keeps the list.** A new `families` table holds the names. It is seeded once with `unconstrained` and the families the name table in `model/family.go` already knows. The owner can add, rename and delete families; `unconstrained` cannot be deleted or renamed, and a family in use cannot be deleted. |
| D3 | **`unconstrained` is the default and means "no constraint except itself".** An unlabeled model whose name matches no known prefix is `unconstrained`. A model labeled or treated `unconstrained` may review anything except itself, including another `unconstrained` model. This is how AF behaves today, so nothing changes for existing setups. |
| D4 | **"Itself" means the same backend and model**, or the same seat. Two different seats, or `reflection` and `reflection2`, are not "itself"; they are kept apart only by giving them the same family label. |
| D5 | **Resolution order:** a label on the (backend, model) wins; else the name table (today's prefix rules) gives the family; else `unconstrained`. One function, `Families.Of(backend, model)`, does this, and every place that now calls `model.ModelFamily` goes through it (review pick, release reviewer pick, panel and cleanup reviewers, dispatch, stats, independence badge). |
| D6 | **Same family never reviews each other**, as today (`allow_same_family_review` stays the explicit override). Families other than `unconstrained` are compared by label; `unconstrained` is compared by identity (D4). |
| D7 | **Guard rails in the GUI.** The backend and model editor has a family dropdown fed by the list. The seats page shows each seat's family; a queue seat with no label shows a visible hint ("the model is chosen in the TUI: label it so reviews stay independent"). Review-independence badges and the health page use labels. When two seats or models with the same label are the only candidates left for a review, the existing banner explains why. |
| D8 | **Nothing is guessed from a seat's terminal.** AF does not read the TUI to learn the model; the owner labels it. (A later liveness check may help, out of scope.) |
| D9 | **Migration keeps data.** Existing backend models get no label (they resolve by name as before). Existing efforts' recorded independence results are left as they are. |

## 3. Requirements

- **FR-1** `families` table, `backend_models.family` column, migration, seed (D2, D9).
- **FR-2** `model.Families` (or a store-backed resolver) with `Of(backend, model)` following D3-D5, with a cached snapshot the engine loads per scheduling pass and refreshes when labels change.
- **FR-3** Replace every `model.ModelFamily` call in `engine/review.go`, `engine/release.go`, `engine/cleanup.go`, `engine/dispatch.go`, `api/stats.go`, and `ReviewIndependence` with the resolver; keep `ModelFamily` as the name table only.
- **FR-4** API: `GET/POST/PATCH/DELETE /api/families`; family on the backend model view and its PATCH; the validation rules of D2.
- **FR-5** GUI: families list page, dropdown in the backend editor, seat page column and hint (D7), independence badge uses the resolver.
- **FR-6** Tests: resolution order, `unconstrained` rules, same-label exclusion for two seats and for `reflection`/`reflection2`, reviewer pick with labels, release reviewer pick with labels, list rules (rename in use, delete in use), migration on a copy of a real database.

## 4. Out of scope

Reading the model from a seat's terminal, automatic labeling, cross-peer label sync, changing the reviewer pick order.

## 5. Acceptance

- Two seats labeled `deepseek` never review each other's work; with one of them relabeled `unconstrained` and the other `deepseek`, they may.
- `reflection` and `reflection2` labeled `beam` never review each other; both unlabeled, they follow today's name rule (same model, not allowed to review itself).
- An unlabeled model with an unknown name can review anything except itself.
- A family in use cannot be deleted; `unconstrained` cannot be renamed or deleted.
- Reviewer and release-reviewer picks, the stats page and the independence badge all agree with the labels.
- `go vet ./cmd/... ./internal/...` and the full test suite pass.

## 6. Task split

| Task | Work | Needs |
|---|---|---|
| T1 | FR-1 table, column, migration, seed | none |
| T2 | FR-2 resolver with snapshot | T1 |
| T3 | FR-3 switch every caller | T2 |
| T4 | FR-4 API | T1 |
| T5 | FR-5 GUI | T4 |
| T6 | FR-6 acceptance tests and full suite | T3, T5 |
