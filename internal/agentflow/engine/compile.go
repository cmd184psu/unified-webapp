package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Compilation turns an approved plan into a queue draft (QA1) and the queue's
// approval pins the whole queue by hash (QA2, QA3). The compiler emits no
// executable content: a reply with a verify field, a cycle or a dangling
// dependency is rejected inside the stage like any malformed reply, with the
// one corrective follow-up and then infra:unparseable (SO2, V1).

const (
	eventCompileStart  = "compile.start"
	eventCompileHalted = "compile.halted"
)

// compiledTasks converts the compiler's tasks to queue definitions and
// validates them: required fields, unique keys, no dangling dependency, no
// cycle, and no absolute path in a prompt or a touched file. It also carries
// the compiler's Reference (the path and name of the nearest existing similar
// code for a UI or API task) onto the task definition, filling it from the
// project repository when the compiler left it empty.
func compiledTasks(args ...interface{}) ([]model.TaskDef, error) {
	var out schema.CompileOut
	var repoPath string
	for _, a := range args {
		switch v := a.(type) {
		case schema.CompileOut:
			out = v
		case *schema.CompileOut:
			if v != nil {
				out = *v
			}
		case string:
			if repoPath == "" {
				repoPath = v
			}
		}
	}
	defs := make([]model.TaskDef, len(out.Tasks))
	for i, t := range out.Tasks {
		defs[i] = model.TaskDef{
			Key: t.ID, Phase: t.Phase, Title: t.Title, Prompt: t.Prompt,
			Acceptance: t.Acceptance, FilesTouched: t.FilesTouched, DependsOn: t.DependsOn,
			Toolchains: t.Toolchains, Reference: t.Reference,
		}
		// The compiler's hint can add a toolchain, never remove the one the
		// files imply: the engine stores and runs the union (AF-6b).
		defs[i].Toolchains = model.TaskToolchains(defs[i])
		// Fill the reference for tasks that add UI or API code when the compiler
		// did not name one, using the nearest existing similar file in the repo.
		if strings.TrimSpace(defs[i].Reference) == "" && repoPath != "" {
			defs[i].Reference = nearestSimilarCode(repoPath, defs[i])
		}
		for _, f := range append([]string{t.Prompt}, t.FilesTouched...) {
			if strings.HasPrefix(f, "/") {
				return nil, fmt.Errorf("task %s contains absolute path %q: use paths relative to the project", t.ID, f)
			}
		}
	}
	if err := model.ValidateTasks(defs); err != nil {
		return nil, err
	}
	orderSharedFiles(defs)
	if err := unorderedSharedFiles(defs); err != nil {
		return nil, err
	}
	return defs, nil
}

// A legacy phrase can imply Go evidence only in a scope consisting of
// eligible Go tasks. Mixed-language prose needs an explicit qualifier.
type compileProofScope struct {
	eligible, ineligible, marked bool
}

func (s compileProofScope) with(eligible, marked bool) compileProofScope {
	return compileProofScope{s.eligible || eligible, s.ineligible || !eligible, s.marked || marked}
}

func (s compileProofScope) missing(text string) bool {
	return !s.marked && (strings.Contains(text, model.GoRegressionMarker) ||
		(s.eligible && !s.ineligible && model.RequestsBeforeAfter(text)))
}

// checkCompileProofCoverage prevents a correction from discarding an
// explicit before/after requirement when it rewrites the task text.
func (e *Engine) checkCompileProofCoverage(ctx context.Context, effort int64, raw json.RawMessage) error {
	var out schema.CompileOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	s := e.deps.Store
	approved, err := s.ApprovedRevision(ctx, effort, model.DocPlan)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	d, err := s.GetDoc(ctx, effort, model.DocPlan, approved.Revision)
	if err != nil {
		return err
	}
	var plan planDoc
	if err := json.Unmarshal(d.JSON, &plan); err != nil {
		return err
	}
	var testPlan compileProofScope
	phases := map[string]compileProofScope{}
	criteria := map[string]compileProofScope{}
	for _, task := range out.Tasks {
		eligible := model.HasGoRegressionFile(task.FilesTouched)
		marked := false
		for _, criterion := range task.Acceptance {
			qualified := strings.Contains(criterion, model.GoRegressionMarker)
			marked = marked || qualified
			if label, _, ok := strings.Cut(criterion, ":"); ok {
				id := strings.TrimSpace(label)
				criteria[id] = criteria[id].with(eligible, qualified)
			}
		}
		phases[task.Phase] = phases[task.Phase].with(eligible, marked)
		testPlan = testPlan.with(eligible, marked)
	}
	for _, phase := range plan.Phases {
		if phases[phase.ID].missing(phase.TasksDescription) {
			return fmt.Errorf("phase %s requires runner-owned red/base and green/head evidence: retain %s on its Go regression task", phase.ID, model.GoRegressionMarker)
		}
	}
	if testPlan.missing(strings.Join(plan.TestPlan, "\n")) {
		return fmt.Errorf("the approved test plan requires runner-owned red/base and green/head evidence: retain %s in acceptance", model.GoRegressionMarker)
	}
	f, ok, err := e.effortFRD(ctx, effort)
	if err != nil || !ok {
		return err
	}
	for _, req := range f.Requirements {
		if criteria[req.ID].missing(req.Description) {
			return fmt.Errorf("%s requires runner-owned red/base and green/head evidence: cite it in acceptance with %s", req.ID, model.GoRegressionMarker)
		}
	}
	for _, ac := range f.AcceptanceCriteria {
		if criteria[ac.ID].missing(ac.Criterion) {
			return fmt.Errorf("%s requires runner-owned red/base and green/head evidence: cite it in acceptance with %s", ac.ID, model.GoRegressionMarker)
		}
	}
	return nil
}

// checkCompileTaskSize rejects a compiler reply in which any task lists more
// than two files in files_touched: such a task is too large and must be split.
func (e *Engine) checkCompileTaskSize(ctx context.Context, effort int64, raw json.RawMessage) error {
	var out schema.CompileOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	var bad []string
	for _, t := range out.Tasks {
		if len(t.FilesTouched) > 2 {
			bad = append(bad, fmt.Sprintf("task %s lists %d files in files_touched: split it into smaller tasks that each touch at most two files", t.ID, len(t.FilesTouched)))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return errors.New(strings.Join(bad, "; "))
}

// unorderedSharedFiles rejects two tasks that list the same file with no
// dependency path between them. Tasks that may run side by side must not touch
// the same file: whichever finished last would overwrite the other, and a
// merge would conflict. Tasks that do share a file are ordered by depends_on.
// A test file next to the code (model.IsTestFile) is shared, not owned (AF-13):
// tasks that add tests to the same package's test file need no order, and the
// merge stage serialises them.
// orderSharedFiles gives a task that lists a non-test file an earlier task also lists, with no
// dependency path between them, a depends_on on that earlier task (queue order is the order the
// compiler wrote). A later task depending on an earlier one cannot make a cycle. A pair that is
// already ordered, directly or through others, keeps exactly the dependencies it was given.
func orderSharedFiles(defs []model.TaskDef) {
	deps := map[string][]string{}
	for _, d := range defs {
		deps[d.Key] = d.DependsOn
	}
	owners := map[string][]int{} // file -> indexes of the tasks that list it, in queue order
	for i := range defs {
		for _, f := range defs[i].FilesTouched {
			if !model.IsTestFile(f) {
				owners[f] = append(owners[f], i)
			}
		}
	}
	for i := range defs {
		for _, f := range defs[i].FilesTouched {
			for _, j := range owners[f] {
				if j >= i || reaches(deps, defs[i].Key, defs[j].Key) || reaches(deps, defs[j].Key, defs[i].Key) {
					continue
				}
				defs[i].DependsOn = append(defs[i].DependsOn, defs[j].Key)
				deps[defs[i].Key] = defs[i].DependsOn
			}
		}
	}
}

func unorderedSharedFiles(defs []model.TaskDef) error {
	deps := map[string][]string{}
	for _, d := range defs {
		deps[d.Key] = d.DependsOn
	}
	owners := map[string][]string{} // file -> the tasks that list it, in queue order
	for _, d := range defs {
		for _, f := range d.FilesTouched {
			if !model.IsTestFile(f) {
				owners[f] = append(owners[f], d.Key)
			}
		}
	}
	for _, d := range defs {
		for _, f := range d.FilesTouched {
			for _, other := range owners[f] {
				if other == d.Key || reaches(deps, d.Key, other) || reaches(deps, other, d.Key) {
					continue
				}
				return fmt.Errorf("tasks %s and %s both list %q but neither depends on the other: order them with depends_on, or give each its own file", other, d.Key, f)
			}
		}
	}
	return nil
}

// compileStart keeps validation, retry prompts and initial prompts on the
// same pair of immutable documents, even if an owner edits the effort later.
type compileStart struct {
	After        int64 `json:"after_stage"`
	PlanRevision int   `json:"plan_revision,omitempty"`
	FRDRevision  int   `json:"frd_revision,omitempty"`
}

func (e *Engine) approvedCompileInput(ctx context.Context, effort int64) (compileStart, error) {
	var start compileStart
	s := e.deps.Store
	approval, err := s.ApprovedRevision(ctx, effort, model.DocPlan)
	if err != nil {
		return start, err
	}
	start.PlanRevision = approval.Revision
	doc, err := s.GetDoc(ctx, effort, model.DocPlan, approval.Revision)
	if err != nil {
		return start, err
	}
	var pd planDoc
	if err = json.Unmarshal(doc.JSON, &pd); err != nil {
		return start, err
	}
	if pd.FRDRevision > 0 && pd.Stage > 0 {
		// Exported plan metadata may refer to a different node's stage/revision.
		st, err := s.GetStage(ctx, pd.Stage)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return start, err
		}
		if err == nil && st.Effort == effort && st.Role == "planner" {
			start.FRDRevision = pd.FRDRevision
			return start, nil
		}
	}
	frdAppr, err := s.ApprovedRevision(ctx, effort, model.DocFRD)
	if err == nil {
		start.FRDRevision = frdAppr.Revision
		return start, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return start, err
	}
	// Fall back to the latest revision only when no approved FRD exists.
	frd, err := s.GetDoc(ctx, effort, model.DocFRD, 0)
	if errors.Is(err, store.ErrNotFound) {
		return start, nil
	}
	start.FRDRevision = frd.Revision
	return start, err
}

func (e *Engine) loadCompileStart(ctx context.Context, effort int64) (compileStart, error) {
	var start compileStart
	evs, err := e.effortEvents(ctx, effort, eventCompileStart)
	if err != nil {
		return start, err
	}
	if len(evs) > 0 {
		if err = json.Unmarshal([]byte(evs[len(evs)-1].DetailJSON), &start); err != nil {
			return start, err
		}
		if start.PlanRevision > 0 {
			return start, nil
		}
	}
	// An already-running legacy session has its historical floor but no pins.
	legacy, err := e.approvedCompileInput(ctx, effort)
	legacy.After = start.After
	return legacy, err
}

// Compile starts compilation of the effort's approved plan: the effort moves
// to compiling and the compiler stage is submitted. It is ErrConflict unless
// the plan is approved (or a draft queue is being recompiled). On an effort
// that is already compiling it only nudges the driver.
func (e *Engine) Compile(ctx context.Context, actor string, effort int64) error {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	return e.startCompileLocked(ctx, actor, effort)
}

func (e *Engine) startCompileLocked(ctx context.Context, actor string, effort int64) error {
	s := e.deps.Store
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	p, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	switch ef.Status {
	case model.EffortCompiling:
		e.setPlanWaiting(effort, "")
		return e.advanceCompile(ctx, p, ef)
	case model.EffortPlanApproved, model.EffortQueueDraft:
	default:
		return fmt.Errorf("effort %d is %s, the plan is not approved: %w", effort, ef.Status, store.ErrConflict)
	}
	start, err := e.approvedCompileInput(ctx, effort)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("effort %d has no approved plan: %w", effort, store.ErrConflict)
	} else if err != nil {
		return err
	}
	floor, err := e.maxStageID(ctx, effort)
	if err != nil {
		return err
	}
	start.After = floor
	if err := e.noteEffort(ctx, actor, eventCompileStart, effort, start); err != nil {
		return err
	}
	compiling := model.EffortCompiling
	if ef, err = s.UpdateEffort(ctx, actor, effort, store.EffortPatch{Status: &compiling}); err != nil {
		return err
	}
	e.setPlanWaiting(effort, "")
	return e.advanceCompile(ctx, p, ef)
}

// advanceCompile takes the next step of a compiling effort. planMu is held.
func (e *Engine) advanceCompile(ctx context.Context, p store.Project, ef model.Effort) error {
	start, err := e.loadCompileStart(ctx, ef.ID)
	if err != nil {
		return err
	}
	all, err := e.deps.Store.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return err
	}
	var stages []model.Stage
	for _, st := range all {
		if st.Role == "compiler" && st.ID > start.After {
			stages = append(stages, st)
		}
	}
	for _, st := range stages {
		if st.State != model.StageDone {
			return nil // in flight
		}
	}
	if len(stages) == 0 {
		return e.startEffortStage(ctx, p, ef.ID, "compiler", nil, "")
	}
	last := stages[len(stages)-1]
	if IsInfra(last.Outcome) {
		return e.effortInfra(ctx, p, stages, last,
			func(avoid string) error {
				if avoid != "" { // after a crash or timeout, keep away from every model already tried, not only the last
					avoid = avoidTried(stages)
				}
				return e.startEffortStage(ctx, p, ef.ID, "compiler", nil, avoid)
			},
			func(reason string) error { return e.haltCompile(ctx, ef, last, reason) })
	}
	if last.Outcome != OutcomePass {
		return e.haltCompile(ctx, ef, last, "stage ended "+last.Outcome)
	}
	out, err := schema.Parse[schema.CompileOut](last.Parsed)
	if err != nil {
		return e.haltCompile(ctx, ef, last, err.Error())
	}
	defs, err := compiledTasks(p.RepoPath, out)
	if err != nil {
		return e.haltCompile(ctx, ef, last, err.Error())
	}
	var f model.FRD
	var ok bool
	if start.FRDRevision > 0 {
		f, ok, err = e.effortFRDRevision(ctx, ef.ID, start.FRDRevision)
	}
	if err != nil {
		return err
	} else if ok {
		var added []string
		if defs, added = model.RepairCoverage(f, defs); len(added) > 0 {
			if err := e.noteEffort(ctx, SystemActor, "compile.repaired", ef.ID, map[string]any{"stage": last.ID, "added": added}); err != nil {
				return err
			}
		}
	}
	if miss := queueMissingLiterals(f, defs); ok && len(miss) > 0 {
		if repliesRead(stages) < 3 { // two more tries, each on another model; the prompt names the strings that must appear
			return e.startEffortStage(ctx, p, ef.ID, "compiler", nil, avoidTried(stages))
		}
		return e.haltCompile(ctx, ef, last, (&literalsError{missing: miss, from: "the task queue"}).Error())
	}
	if probs, err := e.queueProblems(ctx, ef.ID, f, ok, defs); err != nil {
		return err
	} else if len(probs) > 0 {
		// Early stop on a repeated identical coverage failure: a second
		// candidate reporting the same problem list cannot be fixed by
		// trying again, so halt instead of starting a third.
		repeated := false
		if len(stages) >= 2 {
			prev := stages[len(stages)-2]
			if prev.Outcome == OutcomePass {
				if prevOut, perr := schema.Parse[schema.CompileOut](prev.Parsed); perr == nil {
					if prevDefs, derr := compiledTasks(p.RepoPath, prevOut); derr == nil {
						if ok {
							prevDefs, _ = model.RepairCoverage(f, prevDefs)
						}
						if prevProbs, _ := e.queueProblems(ctx, ef.ID, f, ok, prevDefs); len(prevProbs) > 0 {
							if len(prevProbs) == len(probs) {
								same := true
								for i := range probs {
									if prevProbs[i] != probs[i] {
										same = false
										break
									}
								}
								repeated = same
							}
						}
					}
				}
			}
		}
		if repeated {
			return e.haltCompile(ctx, ef, last, "the task queue does not match the FRD: "+strings.Join(probs, "; "), probs)
		}
		if repliesRead(stages) < 3 { // two more tries, each on another model; the prompt names the problems
			return e.startEffortStage(ctx, p, ef.ID, "compiler", nil, avoidTried(stages))
		}
		return e.haltCompile(ctx, ef, last, "the task queue does not match the FRD: "+strings.Join(probs, "; "), probs)
	}
	q, err := e.deps.Store.SaveQueue(ctx, "compiler:"+last.Model, ef.ID, e.AutoRiskTasks(ctx, defs))
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return e.haltCompile(ctx, ef, last, err.Error())
		}
		return err
	}
	draft := model.EffortQueueDraft
	if _, err := e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &draft}); err != nil {
		return err
	}
	e.changed()
	e.setPlanWaiting(ef.ID, "")
	auto := false
	if set, err := e.deps.Store.EffectiveSettings(ctx, ef.Project); err == nil {
		auto = set.AutoApprove
	}
	if e.yoloGate(ctx, ef.ID) || auto {
		if auto && !e.yoloGate(ctx, ef.ID) {
			_ = e.noteEffort(ctx, SystemActor, "auto_approve", ef.ID, map[string]any{"stage": "queue"})
		}
		_, err := e.approveQueue(ctx, yoloActor, ef.ID, q.Hash)
		return err
	}
	return nil
}

// queueMissingLiterals lists the exact strings of the effort's FRD that no
// task of a compiled queue carries (H1).
func queueMissingLiterals(f model.FRD, defs []model.TaskDef) []string {
	return model.MissingLiterals(model.ExtractLiterals(model.FRDText(f)), model.TasksText(defs))
}

// queueProblems checks a compiled queue against the effort's FRD (H14): foreign
// criterion labels, requirements no task cites, tests in a tests/ directory.
func (e *Engine) queueProblems(ctx context.Context, effort int64, f model.FRD, ok bool, defs []model.TaskDef) ([]string, error) {
	if !ok {
		return nil, nil
	}
	probs := append(model.QueueCoverageProblems(f, defs), model.QueueTestShapeProblems(defs)...)
	probs = append(probs, model.QueueFileNameProblems(defs)...)
	ctxProbs, err := e.queueContextProblems(ctx, effort, defs)
	if err != nil {
		return nil, err
	}
	return append(probs, ctxProbs...), nil
}

// queueContextProblems finds tasks too big for every worker candidate's
// context window (H15).
func (e *Engine) queueContextProblems(ctx context.Context, effort int64, defs []model.TaskDef) ([]string, error) {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return nil, err
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return nil, err
	}
	v, err := e.newView(ctx)
	if err != nil {
		return nil, err
	}
	return QueueContextProblems(defs, workerWindows(v, p)), nil
}

func (e *Engine) effortFRD(ctx context.Context, effort int64) (model.FRD, bool, error) {
	return e.effortFRDRevision(ctx, effort, 0)
}

func (e *Engine) effortFRDRevision(ctx context.Context, effort int64, revision int) (model.FRD, bool, error) {
	var f model.FRD
	d, err := e.deps.Store.GetDoc(ctx, effort, model.DocFRD, revision)
	if revision == 0 && errors.Is(err, store.ErrNotFound) {
		return f, false, nil
	} else if err != nil {
		return f, false, err
	}
	return f, json.Unmarshal(d.JSON, &f) == nil, nil
}

// haltCompile gives up compilation: the effort goes back to where it came from
// (a draft queue if one exists, else the approved plan) with an audit event.
// found carries the ids the failing candidate produced (coverage problems); it
// is recorded under found, ids and found_ids for callers that read any of them.
func (e *Engine) haltCompile(ctx context.Context, ef model.Effort, last model.Stage, reason string, found ...any) error {
	ids := normalizeFoundIDs(found)
	defer e.changed()
	back := model.EffortPlanApproved
	if _, err := e.deps.Store.GetQueue(ctx, ef.ID); err == nil {
		back = model.EffortQueueDraft
	}
	if _, err := e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &back}); err != nil {
		return err
	}
	e.setPlanWaiting(ef.ID, "compile halted: "+reason+"; clear it by opening the plan again or pressing Compile")
	return e.noteEffort(ctx, SystemActor, eventCompileHalted, ef.ID, map[string]any{"stage": last.ID, "reason": reason, "found": ids, "ids": ids, "found_ids": ids})
}

// normalizeFoundIDs flattens the variadic found argument into a non-nil slice
// of strings so the halted event always carries arrays, never null.
func normalizeFoundIDs(found []any) []string {
	out := []string{}
	for _, v := range found {
		switch x := v.(type) {
		case nil:
		case string:
			out = append(out, x)
		case []string:
			out = append(out, x...)
		case []any:
			out = append(out, normalizeFoundIDs(x)...)
		default:
			out = append(out, fmt.Sprint(x))
		}
	}
	return out
}

// ApproveQueue approves the whole draft queue the approver reviewed: the hash
// pins what was shown, so a queue edited or recompiled since is ErrConflict
// (409) and nothing changes (QA2). Under YOLO the run starts at once.
func (e *Engine) ApproveQueue(ctx context.Context, actor string, effort int64, expectedHash string) (model.Queue, error) {
	return e.approveQueue(ctx, actor, effort, expectedHash)
}

func (e *Engine) approveQueue(ctx context.Context, actor string, effort int64, expectedHash string) (model.Queue, error) {
	s := e.deps.Store
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return model.Queue{}, err
	}
	if ef.Status != model.EffortQueueDraft {
		return model.Queue{}, fmt.Errorf("effort %d is %s, not queue_draft: %w", effort, ef.Status, store.ErrConflict)
	}
	q, err := s.ApproveQueue(ctx, actor, effort, expectedHash)
	if err != nil {
		return q, err
	}
	if err := e.healQueueStatus(ctx, ef); err != nil {
		return q, err
	}
	startRun := e.yoloGate(ctx, effort)
	if !startRun {
		if cur, err := s.GetEffort(ctx, effort); err == nil && cur.AutoStart {
			startRun = true
		}
	}
	if startRun {
		if err := e.runs.Start(ctx, yoloActor, ef.Project); err != nil {
			return q, err
		}
	}
	return q, nil
}

// healQueueStatus moves a queue_draft effort whose queue is approved to
// queue_approved. It completes an approval that stopped between the queue
// write and the status write.
func (e *Engine) healQueueStatus(ctx context.Context, ef model.Effort) error {
	s := e.deps.Store
	q, err := s.GetQueue(ctx, ef.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && q.Status != model.QueueApproved) {
		return nil
	}
	if err != nil {
		return err
	}
	cur, err := s.GetEffort(ctx, ef.ID)
	if err != nil || cur.Status != model.EffortQueueDraft {
		return err
	}
	_, err = s.UpdateEffortStatusIf(ctx, q.ApprovedBy, ef.ID, model.EffortQueueDraft, model.EffortQueueAppr)
	return err
}

// QueueView is the approval view of an effort's queue (QA3): every task with
// its prompt, files_touched, acceptance criteria and dependencies, and the
// hash an approval must quote.
type QueueView struct {
	Effort       int64        `json:"effort"`
	EffortStatus string       `json:"effort_status"`
	Revision     int          `json:"revision"`
	Hash         string       `json:"hash"`
	Status       string       `json:"status"`
	ApprovedBy   string       `json:"approved_by,omitempty"`
	Tasks        []model.Task `json:"tasks"`
}

// QueueView returns the effort's queue for approval.
func (e *Engine) QueueView(ctx context.Context, effort int64) (QueueView, error) {
	s := e.deps.Store
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return QueueView{}, err
	}
	q, err := s.GetQueue(ctx, effort)
	if err != nil {
		return QueueView{}, err
	}
	tasks, err := s.ListTasks(ctx, effort)
	if err != nil {
		return QueueView{}, err
	}
	return QueueView{Effort: effort, EffortStatus: ef.Status, Revision: q.Revision, Hash: q.Hash,
		Status: q.Status, ApprovedBy: q.ApprovedBy, Tasks: tasks}, nil
}

// refExts are the file extensions for which a task is treated as adding UI or
// API code and therefore benefits from a Reference to existing similar code.
func refExts() map[string]bool {
	return map[string]bool{
		".tsx": true, ".jsx": true, ".vue": true, ".svelte": true,
		".ts": true, ".js": true, ".mjs": true, ".cjs": true,
		".go": true, ".py": true, ".cs": true, ".rs": true, ".java": true,
		".html": true,
	}
}

func needsReference(def model.TaskDef) bool {
	for _, f := range def.FilesTouched {
		if refExts()[strings.ToLower(path.Ext(f))] {
			return true
		}
	}
	return false
}

// nearestSimilarCode walks repoPath for an existing file with the same extension
// as one of the task's UI/API files and returns its repo-relative path. It
// prefers files in the same directory, then the lexicographically smallest
// path. It returns "" when no candidate exists.
func nearestSimilarCode(repoPath string, def model.TaskDef) string {
	if !needsReference(def) || strings.TrimSpace(repoPath) == "" {
		return ""
	}
	var target string
	for _, f := range def.FilesTouched {
		if refExts()[strings.ToLower(path.Ext(f))] {
			target = f
			break
		}
	}
	if target == "" {
		return ""
	}
	ext := strings.ToLower(path.Ext(target))
	targetDir := path.Dir(target)

	var candidates []string
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "dist": true,
		"build": true, ".agentflow": true, "tmp": true,
	}
	_ = filepath.WalkDir(repoPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.ToLower(filepath.Ext(p)) != ext {
			return nil
		}
		rel, err := filepath.Rel(repoPath, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == target || strings.HasPrefix(rel, "../") {
			return nil
		}
		candidates = append(candidates, rel)
		return nil
	})
	if len(candidates) == 0 {
		return ""
	}
	// Prefer the same directory.
	var sameDir []string
	for _, c := range candidates {
		if path.Dir(c) == targetDir {
			sameDir = append(sameDir, c)
		}
	}
	pool := candidates
	if len(sameDir) > 0 {
		pool = sameDir
	}
	sort.Strings(pool)
	return pool[0]
}
