package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Closing a group (C9, C10). Its last task writes nothing: it starts with the tests. When they or the review
// fail, each file at fault gets a repair task of its own, and the group is tested again after those.

// eventClusterRepair is the queue change that adds repair tasks (detail: clusterRepairEvent).
const eventClusterRepair = "queue.cluster_repair"

type clusterRepairEvent struct {
	Task         string   `json:"task"`
	AfterAttempt int64    `json:"after_attempt"`
	Repairs      []string `json:"repairs"`
}

// closeCluster takes the next step of a group whose parts are all in.
func (e *Engine) closeCluster(ctx context.Context, ef model.Effort, hash string, p store.Project, t model.Task) error {
	open, last, err := e.unrepaired(ctx, ef.ID, t)
	if err != nil {
		return err
	}
	if open {
		return e.repairCluster(ctx, p, ef, t, last)
	}
	if err := e.submitAdmission(ctx, VerifyLane); err != nil {
		return err
	}
	if _, err := e.clusterPlace(ctx, p, ef.ID, t.Key); err != nil {
		return err
	}
	writer, err := e.mainWriter(ctx, ef.ID, t.Cluster)
	if err != nil {
		return err
	}
	att, err := e.deps.Store.StartAttempt(ctx, t.ID, model.AttemptNormal, e.taskWorktreePath(p.Slug, ef.ID, t), writer)
	if err != nil {
		return err
	}
	c := &chain{proj: p, eff: ef, task: t, att: att}
	if err := e.submitVerify(ctx, c, model.Stage{QueueHash: hash}); err != nil {
		_ = e.deps.Store.FinishAttempt(context.WithoutCancel(ctx), att.ID, model.OutcomeAbandoned, "", "")
		return err
	}
	return e.setWaiting(ctx, t, "")
}

// mainWriter is the model that wrote most of a group. The group is reviewed by another one (R14).
func (e *Engine) mainWriter(ctx context.Context, effort int64, cluster string) (string, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return "", err
	}
	most, count := "", map[string]int{}
	for _, t := range tasks {
		if t.Cluster != cluster || !t.WritesForCluster() {
			continue
		}
		atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
		if err != nil {
			return "", err
		}
		for _, a := range atts {
			if a.Outcome != model.OutcomePassed {
				continue
			}
			count[a.WorkerModel]++
			if count[a.WorkerModel] > count[most] {
				most = a.WorkerModel
			}
		}
	}
	return most, nil
}

// unrepaired says whether the group's last try failed and nothing was done about it yet.
func (e *Engine) unrepaired(ctx context.Context, effort int64, t model.Task) (bool, model.Attempt, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil || len(atts) == 0 {
		return false, model.Attempt{}, err
	}
	last := atts[len(atts)-1]
	if last.Outcome != model.OutcomeFailed {
		return false, last, nil
	}
	judged, err := e.effortEvents(ctx, effort, eventTaskJudged)
	if err != nil || decidedAfter(judgmentsOf(judged, t.Key), last.ID) {
		return false, last, err
	}
	repairs, err := e.effortEvents(ctx, effort, eventClusterRepair)
	if err != nil {
		return false, last, err
	}
	for _, ev := range repairs {
		var d clusterRepairEvent
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Task == t.Key && d.AfterAttempt == last.ID {
			return false, last, nil
		}
	}
	return true, last, nil
}

// repairCluster adds a repair task for each part at fault. The closing task then waits for them.
func (e *Engine) repairCluster(ctx context.Context, p store.Project, ef model.Effort, closing model.Task, failed model.Attempt) error {
	stages, err := e.deps.Store.ListAttemptStages(ctx, failed.ID)
	if err != nil || len(stages) == 0 {
		return err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return err
	}
	planned, err := e.plannedTests(ctx, ef.ID)
	if err != nil {
		return err
	}
	f := newFaultFinder(tasks, closing, planned, p.RepoPath)
	f.sort(faultsIn(stages[len(stages)-1]))
	defs := f.repairs()
	keys := make([]string, len(defs))
	for i, d := range defs {
		keys[i] = d.Key
	}
	detail := map[string]any{"task": closing.Key, "after_attempt": failed.ID, "repairs": keys}
	return e.deps.Store.AddTasks(ctx, SystemActor, ef.ID, e.AutoRiskTasks(ctx, defs), eventClusterRepair, detail)
}

// faultsIn are the separate things a failed stage said were wrong.
func faultsIn(st model.Stage) []string {
	if r, err := schema.Parse[schema.ReviewOut](st.Parsed); st.Role == "reviewer" && err == nil && len(r.Issues) > 0 {
		out := make([]string, len(r.Issues))
		for i, is := range r.Issues {
			out[i] = issueText(is)
		}
		return out
	}
	rep := verify.VerifyReport{}
	if st.Role == "merge" {
		var m mergeReport
		if json.Unmarshal(st.Parsed, &m) == nil && m.Report != nil {
			rep = *m.Report
		}
	} else {
		_ = json.Unmarshal(st.Parsed, &rep) // a stage without a report has its words below
	}
	var out []string
	for _, ch := range rep.Checks {
		if ch.Pass {
			continue
		}
		for _, d := range ch.Details {
			text := evidenceFor(rep, d)
			if text == "" && hasFailedSubtest(ch.Details, d) {
				continue // it says nothing of its own; its subtests say what is wrong
			}
			out = append(out, d+text)
		}
	}
	if len(out) == 0 {
		return []string{clip(st.RawOutput, maxEntryDetail)}
	}
	return out
}

func hasFailedSubtest(details []string, test string) bool {
	for _, d := range details {
		if strings.HasPrefix(d, test+"/") {
			return true
		}
	}
	return false
}

// evidenceFor is what the failing test printed, on a line of its own.
func evidenceFor(rep verify.VerifyReport, detail string) string {
	for _, ev := range rep.Evidence {
		if ev.Sig == detail {
			return "\n" + ev.Text
		}
	}
	return ""
}

// faultFinder gives each fault of a group to the part that has to mend it.
type faultFinder struct {
	tasks   []model.Task
	closing model.Task
	parts   []model.Task // the parts of the plan: a repair goes by the name of the part it mends
	planned []schema.PlanTest
	repo    string              // the project's folder
	faults  map[string][]string // by part key; "" is for faults that no part can be named for
}

func newFaultFinder(tasks []model.Task, closing model.Task, planned []schema.PlanTest, repo string) *faultFinder {
	f := &faultFinder{tasks: tasks, closing: closing, planned: planned, repo: repo, faults: map[string][]string{}}
	for _, t := range tasks {
		if t.Cluster == closing.Key && (t.Part == model.PartSetup || t.Part == model.PartFile || t.Part == model.PartWrite) {
			f.parts = append(f.parts, t)
		}
	}
	for _, t := range tasks { // on one branch the fault can be in a file of another group
		if closing.ChecksOnBranch() && t.Cluster != closing.Key && t.Part == model.PartWrite {
			f.parts = append(f.parts, t)
		}
	}
	return f
}

func hasTask(tasks []model.Task, key string) bool {
	for _, t := range tasks {
		if t.Key == key {
			return true
		}
	}
	return false
}

func (f *faultFinder) sort(faults []string) {
	for _, text := range faults {
		key := f.partFor(text)
		f.faults[key] = append(f.faults[key], text)
	}
}

// partFor names the part at fault: the one whose planned test failed, else the one whose file the text names,
// else the one whose file the named test is for.
func (f *faultFinder) partFor(text string) string {
	for _, p := range f.planned {
		name, _, _ := strings.Cut(p.Name, "/")
		if name != "" && strings.Contains(text, name) && hasTask(f.parts, p.Task) {
			return p.Task
		}
	}
	for _, wantSetup := range []bool{false, true} {
		for _, t := range f.parts {
			if (t.Part == model.PartSetup) == wantSetup && namesAFileOf(text, t) {
				return t.Key
			}
		}
	}
	return ""
}

// namesAFileOf says whether text names a file the part answers for, or the test of such a file. The setup task
// answers for the tests only.
func namesAFileOf(text string, t model.Task) bool {
	words := strings.FieldsFunc(text, isPathBreak)
	for _, file := range t.FilesTouched {
		if t.Part == model.PartSetup && !model.IsTestFile(file) {
			continue
		}
		for _, w := range words {
			w = strings.TrimPrefix(w, "./")
			if w == file || (w == path.Base(file) && inFolder(folderNamed(text), path.Dir(file))) {
				return true
			}
		}
	}
	return false
}

// folderNamed is the package or folder that a failed test's signature names ("go test|example.org/m/rules|TestScore"),
// "" when the text begins with no such signature.
func folderNamed(text string) string {
	words := strings.SplitN(text, "|", 3)
	if len(words) < 3 || strings.ContainsAny(words[0]+words[1], "\n") || strings.Contains(words[1], " ") {
		return ""
	}
	return words[1]
}

// inFolder says whether a package, whose name may begin with the module's, can be the folder. An unknown one can be any.
func inFolder(pkg, folder string) bool {
	return pkg == "" || folder == "." || strings.HasSuffix("/"+pkg, "/"+folder)
}

// testsOutside are the failed tests' files that are not in the group.
func (f *faultFinder) testsOutside(faults []string) []string {
	var out []string
	for _, text := range faults {
		for _, w := range strings.FieldsFunc(text, isPathBreak) {
			if !model.IsTestFile(w) || strings.Contains(w, "/") {
				continue
			}
			file := f.fileOf(folderNamed(text), w)
			if file != "" && !slices.Contains(f.closing.FilesTouched, file) && !slices.Contains(out, file) {
				out = append(out, file)
			}
		}
	}
	return out
}

// fileOf is the path in the project of a package's file, "" when there is none. The package's name may begin with the module's.
func (f *faultFinder) fileOf(pkg, name string) string {
	for folder, more := pkg, pkg != ""; more; {
		file := path.Join(folder, name)
		if _, err := os.Stat(filepath.Join(f.repo, filepath.FromSlash(file))); err == nil {
			return file
		}
		_, folder, more = strings.Cut(folder, "/")
	}
	return ""
}

func isPathBreak(r rune) bool { return strings.ContainsRune(" \t\n\"'`:;,()[]|", r) }

// repairs are the tasks that mend the faults found, in the order of the plan. Two that change the same file
// follow each other.
func (f *faultFinder) repairs() []model.TaskDef {
	var out []model.TaskDef
	for _, t := range f.parts {
		if faults := f.faults[t.Key]; len(faults) > 0 {
			out = append(out, afterSharers(f.repair(t, faults), out))
		}
	}
	if faults := f.faults[""]; len(faults) > 0 {
		out = append(out, afterSharers(f.wholeGroup(faults), out))
	}
	return out
}

func afterSharers(d model.TaskDef, before []model.TaskDef) model.TaskDef {
	for _, b := range before {
		if model.SharesFile(b.FilesTouched, d.FilesTouched) {
			d.DependsOn = append(d.DependsOn, b.Key)
		}
	}
	return d
}

func (f *faultFinder) repair(t model.Task, faults []string) model.TaskDef {
	d := t.TaskDef
	d.Key = nextTaskKey(f.tasks, t.Key, "R")
	d.Title = "Repair: " + t.Title
	d.DependsOn = nil
	d.Part = model.PartRepair
	if t.Part == model.PartSetup { // only its tests are wrong; the files belong to the others now
		d.FilesTouched = testFilesOf(t.TaskDef)
	}
	d.Prompt = fmt.Sprintf("This part is written, but the finished group `%s` does not pass. Correct your file. Leave what works as it is.\n\nWhat is wrong:\n\n%s\n\nThe part as it was given:\n\n%s",
		f.closing.Key, joinLines(faults), t.Prompt)
	return d
}

// wholeGroup is the repair of a fault that no single file can be named for. It may change every file of the
// group, and the tests outside it that failed.
func (f *faultFinder) wholeGroup(faults []string) model.TaskDef {
	outside := f.testsOutside(faults)
	d := model.TaskDef{Key: nextTaskKey(f.tasks, f.closing.Key, "R"), Phase: f.closing.Phase, Cluster: f.closing.Key, Part: model.PartRepair,
		Title: "Repair the group " + f.closing.Key, Acceptance: f.closing.Acceptance, FilesTouched: slices.Concat(f.closing.FilesTouched, outside), Toolchains: f.closing.Toolchains}
	d.Prompt = fmt.Sprintf("The files of the group `%s` are written, but together they do not pass. ", f.closing.Key) +
		"Find the file at fault and correct it. Leave what works as it is, and do not make a test easier to pass.\n\n" +
		fmt.Sprintf("What is wrong:\n\n%s\n\nWhat the files had to do:\n\n%s", joinLines(faults), f.closing.Prompt)
	if len(outside) > 0 {
		d.Prompt += "\n\nThese failed tests are outside the group: " + strings.Join(outside, ", ") + ". When this work changes on purpose what they check, " +
			"correct the values they expect and give the reason in your report. Otherwise the group's code is at fault, and they stay as they are."
	}
	return d
}

// addedPart is what a task that is added for t does in t's group: it writes files with the other parts, or it
// mends what they wrote. Outside a group it is nothing.
func addedPart(t model.Task) string {
	switch {
	case t.Cluster == "":
		return ""
	case onOneBranch(t):
		return model.PartMend
	case t.ClosesCluster() || t.Part == model.PartRepair:
		return model.PartRepair
	}
	return model.PartFile
}

// addRewrittenPart is a rewrite by the planner of a task nobody writes for: a repair that does what the planner
// wrote, on the files of the group.
func (e *Engine) addRewrittenPart(ctx context.Context, j *judgment, st model.Stage, out schema.JudgeOut) error {
	tasks, err := e.deps.Store.ListTasks(ctx, j.eff.ID)
	if err != nil {
		return err
	}
	d := j.task.TaskDef
	d.Key, d.Part, d.DependsOn = nextTaskKey(tasks, j.task.Key, "S"), model.PartRepair, nil
	d.Title, d.Prompt = "Correct the group "+j.task.Key, out.Prompt
	detail := map[string]any{"task": j.task.Key, "stage": st.ID}
	return e.deps.Store.AddTasks(ctx, SystemActor, j.eff.ID, e.AutoRiskTasks(ctx, []model.TaskDef{d}), "queue.split", detail)
}

func testFilesOf(d model.TaskDef) []string {
	var out []string
	for _, f := range d.FilesTouched {
		if model.IsTestFile(f) {
			out = append(out, f)
		}
	}
	return out
}
