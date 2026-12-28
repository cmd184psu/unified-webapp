package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// planProblems is code's own check of a plan, before any reviewer reads it. A plan with a problem goes
// back to the planner with this list. It is empty when every requirement has a test (F12), every task
// has files of its own (T4) and the tasks hold together.
func (e *Engine) planProblems(ctx context.Context, p store.Project, effort int64, f model.FRD, plan schema.PlanOut) ([]string, error) {
	if len(plan.Tasks) == 0 {
		return []string{"There is no plan. The points you asked about are settled: reply with the plan."}, nil
	}
	limit, err := e.groupLimit(ctx, p)
	if err != nil {
		return nil, err
	}
	if probs := clusterProblems(plan, limit); len(probs) > 0 {
		return probs, nil
	}
	plan = tidyClusters(plan)
	if probs := orderProblems(f, plan); len(probs) > 0 {
		return probs, nil
	}
	defs := tasksOfPlan(f, plan)
	dir, err := e.planFolder(ctx, p, effort)
	if err != nil {
		return nil, err
	}
	probs := fileProblems(dir, plan)
	probs = append(probs, testProblems(f, plan)...)
	probs = append(probs, loneTestProblems(plan)...)
	probs = append(probs, researchProblems(p.Research, plan)...)
	probs = append(probs, model.QueueOrderProblems(defs)...)
	probs = append(probs, firstBuildProblems(dir, defs)...)
	probs = append(probs, model.QueueTestShapeProblems(defs)...)
	probs = append(probs, model.QueueFileNameProblems(defs)...)
	v, err := e.newView(ctx)
	if err != nil {
		return nil, err
	}
	return append(probs, QueueContextProblems(defs, workerWindows(v, p))...), nil
}

// groupLimit is the most files the planner may put in one group.
func (e *Engine) groupLimit(ctx context.Context, p store.Project) (int, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	return set.Tuned(store.TuneGroupFiles), err
}

// firstBuildProblems finds a new Go program that cannot build after its first task. A project that has
// main.go already builds whichever task comes first.
func firstBuildProblems(repo string, defs []model.TaskDef) []string {
	if _, err := os.Stat(filepath.Join(repo, "main.go")); err == nil {
		return nil
	}
	return model.MainComesLate(defs)
}

// setupFiles are small files that come with the first code of a project and need no task of their own.
var setupFiles = []string{"go.mod", "go.sum", "main.go", "package.json"}

// fileProblems finds tasks without a text, paths outside the project and renames that do not fit.
func fileProblems(repo string, plan schema.PlanOut) []string {
	var out []string
	for _, t := range plan.Tasks {
		if t.Prompt == promptBelow(t.ID) {
			out = append(out, fmt.Sprintf("Task %s has no text of its own: give its `prompt` in full.", t.ID))
		}
		for _, f := range t.FilesTouched {
			if path.IsAbs(f) || strings.HasPrefix(path.Clean(f), "..") {
				out = append(out, fmt.Sprintf("Task %s lists %q, which is not a path inside the project.", t.ID, f))
			}
		}
		if t.Rename != nil {
			out = append(out, renameProblems(repo, t)...)
		}
	}
	return out
}

// wideTasks are the tasks that write more than one file and its test (T3).
func (e *Engine) wideTasks(ctx context.Context, p store.Project, effort int64, plan schema.PlanOut) ([]string, error) {
	limit, err := e.groupLimit(ctx, p)
	if err != nil {
		return nil, err
	}
	dir, err := e.planFolder(ctx, p, effort)
	return tooWide(dir, plan, limit), err
}

// tooWide says of each task that writes several files how to split it. The setup task of a group starts all of its
// files. limit is the most files a group may have, 0 for no groups.
func tooWide(repo string, plan schema.PlanOut, limit int) []string {
	var out []string
	for _, t := range plan.Tasks {
		if own := ownFiles(repo, t); len(own) > 1 && !t.Setup {
			out = append(out, fmt.Sprintf("Task %s writes %d files (%s). %s", t.ID, len(own), strings.Join(own, ", "), waysToSplit(limit)))
		}
	}
	return out
}

// ownFiles are the files of a task that could each be a task of their own: its code, or its texts when it writes no
// code. Tests, the first files of a project and files that only get a new name come along with the others.
func ownFiles(repo string, t schema.PlanTask) []string {
	var code, texts []string
	for _, f := range t.FilesTouched {
		switch {
		case !isCodeFile(f) || slices.Contains(setupFiles, f) || usesOldName(repo, f, t.Rename):
		case path.Ext(f) == ".md":
			texts = append(texts, f)
		default:
			code = append(code, f)
		}
	}
	if len(code) == 0 {
		return texts
	}
	return code
}

// loneTestProblems finds tasks that only write a test for a mistake which another task corrects. The test fails until
// then, and nothing that fails is merged, so such a task could never end.
func loneTestProblems(plan schema.PlanOut) []string {
	var out []string
	for _, t := range plan.Tasks {
		marked := strings.Contains(strings.Join(t.Acceptance, "\n"), model.GoRegressionMarker)
		if marked && t.Cluster == "" && !slices.ContainsFunc(t.FilesTouched, isCodeFile) {
			out = append(out, fmt.Sprintf("Task %s only writes a test that fails until another task corrects the code. It can never be merged. "+
				"Put the test into the task that corrects the code: AF itself runs it on the code as it was, and there it must fail. "+
				"When several files have to change for it, make them a group, whose setup task writes the test.", t.ID))
		}
	}
	return out
}

func isCodeFile(p string) bool { return !model.IsTestFile(p) && !model.IsTestData(p) }

// waysToSplit tells the planner what to do with a task that writes several files.
func waysToSplit(limit int) string {
	alone := "Give each file its own task: one file and its test."
	if limit == 0 {
		return alone
	}
	return "When these files use names from each other, make them a group: one task with \"setup\": true and one task for each file, " +
		"all with the same `cluster`. When they do not: " + strings.ToLower(alone[:1]) + alone[1:]
}

// renameProblems checks that a rename names both names and a file that uses the old one.
func renameProblems(repo string, t schema.PlanTask) []string {
	if t.Rename.From == "" || t.Rename.To == "" {
		return []string{fmt.Sprintf("Task %s has a rename without the old and the new name.", t.ID)}
	}
	for _, f := range t.FilesTouched {
		if usesOldName(repo, f, t.Rename) {
			return nil
		}
	}
	return []string{fmt.Sprintf("Task %s renames %s, but none of its files uses that name.", t.ID, t.Rename.From)}
}

// usesOldName tells whether a file of the project holds the name that a rename replaces.
func usesOldName(repo, file string, r *schema.PlanRename) bool {
	if r == nil || r.From == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(repo, file))
	return err == nil && strings.Contains(string(b), r.From)
}

// testProblems finds requirements without a test, and tests that do not fit the plan.
func testProblems(f model.FRD, plan schema.PlanOut) []string {
	files := map[string][]string{}
	setups := setupOf(plan.Tasks)
	for _, t := range plan.Tasks {
		files[t.ID] = t.FilesTouched
		if t.Cluster != "" { // the tests of a group are its setup task's
			files[t.ID] = setups[t.Cluster].FilesTouched
		}
	}
	var out []string
	covered := map[string]bool{}
	for _, t := range plan.Tests {
		owned, ok := files[t.Task]
		switch {
		case lineText(f, t.Requirement) == "" && !hasCriterion(f, t.Requirement):
			out = append(out, fmt.Sprintf("`tests` names requirement %s, which does not exist.", t.Requirement))
			continue
		case !ok:
			out = append(out, fmt.Sprintf("The test for requirement %s names task %s, which does not exist.", t.Requirement, t.Task))
		case t.CannotTest == "" && !slices.Contains(owned, t.File):
			out = append(out, fmt.Sprintf("The test for requirement %s is in %s, which task %s does not list in files_touched.", t.Requirement, t.File, t.Task))
		}
		covered[strings.TrimSpace(t.Requirement)] = true
	}
	for _, r := range f.Requirements {
		if !covered[r.ID] {
			out = append(out, fmt.Sprintf("Requirement %s has no entry in `tests`: %s", r.ID, clip(r.Description, 160)))
		}
	}
	return out
}

func hasCriterion(f model.FRD, id string) bool {
	for _, ac := range f.AcceptanceCriteria {
		if ac.ID == strings.TrimSpace(id) {
			return true
		}
	}
	return false
}

// tasksOfPlan turns a plan into the task queue (F9). Each task gets, as acceptance, the requirements it
// delivers with the test that shows each one, so nothing depends on a model repeating them.
func tasksOfPlan(f model.FRD, plan schema.PlanOut) []model.TaskDef {
	return model.FormClusters(plainTasks(f, tidyClusters(plan)))
}

// plainTasks are the tasks as the planner gave them, before the groups are formed.
func plainTasks(f model.FRD, plan schema.PlanOut) []model.TaskDef {
	defs := make([]model.TaskDef, len(plan.Tasks))
	for i, t := range plan.Tasks {
		defs[i] = model.TaskDef{
			Key: t.ID, Title: t.Title, Prompt: t.Prompt, FilesTouched: t.FilesTouched, DependsOn: t.DependsOn,
			Toolchains: t.Toolchains, Reference: strings.TrimSpace(t.Reference), Cluster: t.Cluster, Part: partOf(t),
			Kind: t.Kind, Read: t.Read,
			Acceptance: append(testLines(plan.Tests, t.ID), t.Acceptance...),
		}
		if len(defs[i].Acceptance) == 0 {
			defs[i].Acceptance = []string{"The files do what the task says, the project builds and its tests pass."}
		}
		defs[i].Toolchains = model.TaskToolchains(defs[i])
	}
	orderSharedFiles(defs)
	defs, _ = model.RepairCoverage(f, defs)
	addGroupTests(defs, plan.Tests)
	return defs
}

func testLines(tests []schema.PlanTest, task string) []string {
	var out []string
	for _, t := range tests {
		if t.Task != task {
			continue
		}
		if t.CannotTest != "" {
			out = append(out, fmt.Sprintf("%s: %s (no test can show this: %s)", t.Requirement, t.Shows, t.CannotTest))
			continue
		}
		out = append(out, fmt.Sprintf("%s: %s (%s: %s)", t.Requirement, t.Shows, t.File, t.Name))
	}
	return out
}

// planSetAside keeps a sound plan back when a build in front touches the same files (Q3). It says whether it did.
func (e *Engine) planSetAside(ctx context.Context, ef model.Effort, plan planRec) (bool, error) {
	ok, blocker, reason, err := e.canBuildNow(ctx, ef, &plan)
	if err != nil || ok {
		return false, err
	}
	ready := model.EffortReady
	if _, err := e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &ready}); err != nil {
		return false, err
	}
	e.changed()
	return true, e.waitForTurn(ctx, ef, blocker, reason)
}

// buildQueue saves the plan's tasks as the approved queue and starts the run (P1). planMu is held.
// Repeating it after a stop part-way gives the same queue. open are the faults of the plan that were not mended.
func (e *Engine) buildQueue(ctx context.Context, p store.Project, ef model.Effort, plan planRec, open []schema.PlanIssue) error {
	if waits, err := e.planSetAside(ctx, ef, plan); err != nil || waits {
		return err
	}
	f, _, err := e.effortFRDRevision(ctx, ef.ID, plan.FRDRevision)
	if err != nil {
		return err
	}
	dir, err := e.planFolder(ctx, p, ef.ID)
	if err != nil {
		return err
	}
	defs := e.AutoRiskTasks(ctx, tasksOfPlan(f, plan.PlanOut))
	for i := range defs {
		if defs[i].Reference == "" && !defs[i].ClosesCluster() {
			defs[i].Reference = nearestSimilarCode(dir, defs[i])
		}
	}
	tellOpenIssues(defs, plan.Tests, open)
	q, err := e.deps.Store.SaveQueue(ctx, SystemActor, ef.ID, defs)
	if err != nil {
		return err
	}
	if _, err := e.deps.Store.ApproveDoc(ctx, SystemActor, ef.ID, model.DocPlan, plan.Revision); err != nil {
		return err
	}
	if _, err := e.deps.Store.ApproveQueue(ctx, SystemActor, ef.ID, q.Hash); err != nil {
		return err
	}
	ready := model.EffortQueueAppr
	if ef, err = e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &ready}); err != nil {
		return err
	}
	e.dropPlanFolder(ctx, p, ef.ID)
	e.changed()
	return e.startPlanned(ctx, ef)
}

// tellOpenIssues hands the workers what the plan reviewer still found wrong after the last round. An issue goes to
// the tasks it concerns, or to all when it concerns none in particular.
func tellOpenIssues(defs []model.TaskDef, tests []schema.PlanTest, open []schema.PlanIssue) {
	for _, issue := range open {
		var concerned []int
		for i, d := range defs {
			if issueConcerns(issue, d, tests) {
				concerned = append(concerned, i)
			}
		}
		for i := range defs {
			if len(concerned) == 0 || slices.Contains(concerned, i) {
				defs[i].Prompt += fmt.Sprintf("\n\nThe review of the plan left this open (%s). Take care of the part that concerns your files: %s %s", issue.Requirement, issue.Problem, issue.Fix)
			}
		}
	}
}

// issueConcerns says whether the task delivers the requirement of the issue or writes a file the issue names.
func issueConcerns(issue schema.PlanIssue, d model.TaskDef, tests []schema.PlanTest) bool {
	for _, t := range tests {
		if t.Task == d.Key && t.Requirement == issue.Requirement {
			return true
		}
	}
	for _, file := range d.FilesTouched {
		if strings.Contains(issue.Problem+" "+issue.Fix, file) {
			return true
		}
	}
	return false
}

// startPlanned starts the run of an effort whose plan AF made. A queue a person or another node put
// there is started by them. A start that is refused is tried again on the next pass.
func (e *Engine) startPlanned(ctx context.Context, ef model.Effort) error {
	if _, err := e.deps.Store.ApprovedRevision(ctx, ef.ID, model.DocPlan); err != nil {
		return nil
	}
	started, err := e.deps.Store.LatestRunStart(ctx, ef.Project, ef.ID)
	if err != nil || started.ID != 0 {
		return err // it was started before: when it stands still now, the owner stopped it
	}
	if held, err := e.ownerHalted(ctx, ef); err != nil {
		return err
	} else if held {
		e.setPlanWaiting(ef.ID, "The build is ready. It starts when the project is started again.")
		return nil
	}
	if err := e.runs.StartEffort(ctx, SystemActor, ef.Project, ef.ID); err != nil {
		e.setPlanWaiting(ef.ID, "the build has not started: "+err.Error())
		return nil
	}
	e.setPlanWaiting(ef.ID, "")
	return nil
}

// ownerHalted says whether the project stands still with another build open that was started before: the owner paused
// or stopped it, so a new build does not set it going again.
func (e *Engine) ownerHalted(ctx context.Context, ef model.Effort) (bool, error) {
	if e.runs.State(ef.Project) == model.RunRunning {
		return false, nil
	}
	active, err := e.deps.Store.ActiveEfforts(ctx, ef.Project)
	if err != nil {
		return false, err
	}
	for _, o := range active {
		if o.ID == ef.ID {
			continue
		}
		started, err := e.deps.Store.LatestRunStart(ctx, ef.Project, o.ID)
		if err != nil || started.ID != 0 {
			return err == nil, err
		}
	}
	return false, nil
}

var labelBeforeColon = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)\s*:`)

// citedIDs are the requirement and criterion ids a task's acceptance lines start with.
func citedIDs(acceptance []string) map[string]bool {
	out := map[string]bool{}
	for _, a := range acceptance {
		if m := labelBeforeColon.FindStringSubmatch(a); m != nil {
			out[m[1]] = true
		}
		for _, id := range reFRDRef.FindAllString(a, -1) {
			out[id] = true
		}
	}
	return out
}
