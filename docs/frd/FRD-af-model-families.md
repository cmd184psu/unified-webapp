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
| D2 | **The owner keeps the list, and extends it freely.** A new `families` table holds the names. It is seeded once with the families the name table in `model/family.go` already knows. The owner adds, edits (rename) and deletes families in a lightbox editor on the backends page. A rename follows its labels. Deleting a family that has labels asks what to do with them (unlabel them) and does so only on confirmation. Any model of any backend kind (API, seat, tool) can get any family. |
| D3 | **Unlabeled is the default and means "only restricted from reviewing itself".** An unlabeled model keeps today's behavior: the name table may place it in a family (so `gpt-5` and `gpt-6` are both `openai`), and otherwise it is its own family. Nothing changes for models the owner does not label. |
| D4 | **"Itself" means the same backend and model**, or the same seat. Two different seats, or `reflection` and `reflection2`, are not "itself"; they are kept apart only by giving them the same family label. |
| D5 | **Resolution order:** a label on the (backend, model) wins; else the name table (today's prefix rules) gives the family; else the model is its own family (so it cannot review itself, and only itself). One function, `Families.Of(backend, model)`, does this, and every place that now calls `model.ModelFamily` goes through it (review pick, release reviewer pick, panel and cleanup reviewers, dispatch, stats, independence badge). |
| D6 | **Independence rules.** The family that wrote the code never reviews it. A second review (a future mode; the rule is built now) must come from a third family, different from both the author's and the first reviewer's. The panel for risky tasks and the release reviewer follow the same rule, using the families of everyone who has already touched the code. `allow_same_family_review` stays as an owner override, now reached through D10. |
| D7 | **Guard rails in the GUI.** Each model row in the backend editor has a family dropdown fed by the list (API, seat and tool backends alike), with a link to the list's lightbox editor. The seats page shows each seat's family; a queue seat with no label shows a visible hint ("the model is chosen in the TUI: label it so reviews stay independent"). Review-independence badges and the health page use labels. When two seats or models with the same label are the only candidates left for a review, the existing banner explains why. |
| D8 | **Nothing is guessed from a seat's terminal.** AF does not read the TUI to learn the model; the owner labels it. (A later liveness check may help, out of scope.) |
| D10 | **A dry spell warns and asks.** When no reviewer outside the author's family (or, for a second review, outside the families used) is available, the stage does not silently fall back. AF shows a warning on the effort and the project: "only <family> is available for review of task X". The owner chooses **Continue** (use a same-family reviewer for this review, recorded and shown as a weaker review) or **Hold** (the review waits until a model or provider of another family is available, and starts by itself when one appears). The default is Hold. The choice is per review, with an optional "always continue" project setting (today's `allow_same_family_review`). |
| D11 | **Smoke mode can have several families.** The smoke-test backends accept a family label per fake model, and the smoke setup creates at least three fake models in three families (for example fake-a, fake-b, fake-c) so review independence, the third-family rule and the dry spell are all testable without real providers. |
| D9 | **Migration keeps data.** Existing backend models get no label (they resolve by name as before). Existing efforts' recorded independence results are left as they are. |

## 3. Requirements

- **FR-1** `families` table, `backend_models.family` column, migration, seed (D2, D9).
- **FR-2** `model.Families` (or a store-backed resolver) with `Of(backend, model)` following D3-D5, with a cached snapshot the engine loads per scheduling pass and refreshes when labels change.
- **FR-3** Replace every `model.ModelFamily` call in `engine/review.go`, `engine/release.go`, `engine/cleanup.go`, `engine/dispatch.go`, `api/stats.go`, and `ReviewIndependence` with the resolver; keep `ModelFamily` as the name table only.
- **FR-4** API: `GET/POST/PATCH/DELETE /api/families`; family on the backend model view and its PATCH; the validation rules of D2.
- **FR-7** Review selection with author family, first-reviewer family and third-family rule (D6); dry-spell state, warning, Continue and Hold actions, automatic resume on Hold (D10).
- **FR-8** Smoke backends: per-model family label and three fake families in the smoke fixtures (D11).
- **FR-5** GUI: lightbox editor for the list (add, edit, delete), dropdown on every model row in the backend editor, seat page column and hint (D7), independence badge uses the resolver.
- **FR-6** Tests: resolution order, unlabeled rules, same-label exclusion for two seats and for `reflection`/`reflection2`, reviewer pick with labels, release reviewer pick with labels, list rules (rename follows labels, delete in use unlabels after confirmation), third-family rule, dry-spell Hold and Continue, migration on a copy of a real database.

## 4. Out of scope

Reading the model from a seat's terminal, automatic labeling, a general second-review mode (only the selection rule is built), cross-peer label sync, changing the reviewer pick order.

## 5. Acceptance

- Two seats labeled `deepseek` never review each other's work; with one of them unlabeled and the other `deepseek`, they may.
- `reflection` and `reflection2` labeled `beam` never review each other; both unlabeled, they follow today's name rule (same model, not allowed to review itself).
- An unlabeled model behaves as today: it only cannot review itself (and what the name table already groups with it).
- With author in family A, the first review comes from B, and a second review from C; never A again, never B again.
- With only family A available, the effort shows the warning; Hold waits and resumes by itself when a family-B model becomes available; Continue proceeds and records a same-family review.
- The smoke setup runs the above with fake models in three families.
- Renaming a family keeps its labels; deleting one in use asks first and unlabels its models.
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
| T6 | FR-7 third-family rule, dry-spell warning, Continue/Hold | T3 |
| T7 | FR-8 smoke families | T2 |
| T8 | FR-6 acceptance tests and full suite | T3, T5, T6, T7 |
