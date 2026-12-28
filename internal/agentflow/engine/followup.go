package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A worker writes only the files its task names (T2). When it needs another one it says so in its
// result, and the engine arranges it without asking anyone: a test becomes its own too, because it passes only
// together with the code, and so does the file that lists a new one; for any other file the task that owns it goes first, or the file becomes a small task of its own. The task
// that asked waits, then carries on in the same copy.

// eventTaskFollowUp records one request (detail: followUpEvent) on the effort.
const eventTaskFollowUp = "task.follow_up"

type followUpEvent struct {
	Task  string              `json:"task"`
	Waits []string            `json:"waits_for"`
	Files []schema.NeededFile `json:"files"`
	Own   []string            `json:"own_tests,omitempty"` // tests and lists, given to the task itself
}

// followUp handles an attempt that ended because the worker needs files its task does not own. It
// reports whether it did: a task past its limit fails like any other.
func (e *Engine) followUp(ctx context.Context, c *chain, f Failure) (bool, error) {
	files := neededFiles(f.Stage, c.task)
	if f.Kind != FailBlocked || len(files) == 0 {
		return false, nil
	}
	if ok, err := e.mayFollowUp(ctx, c.eff, c.task); err != nil || !ok {
		return false, err
	}
	if why := e.offLimits(ctx, c.eff.ID, files); why != "" {
		return false, e.deps.Store.AppendProgress(ctx, c.task.ID, c.att.ID, why+" Finish the task without it.")
	}
	if c.task.WritesOnBranch() {
		if err := e.passOn(ctx, c, files); err != nil {
			return false, err
		}
		return true, e.finishAttempt(ctx, c, model.OutcomeAbandoned)
	}
	asker, err := e.waitingWriter(ctx, c, files)
	if err != nil {
		return false, err
	}
	if asker.ID != 0 {
		return true, e.joinInto(ctx, c, asker)
	}
	if err := e.waitForFile(ctx, c, files); err != nil {
		return false, err
	}
	return true, e.finishAttempt(ctx, c, model.OutcomeAbandoned)
}

// offLimits says why one of the files may not be changed by any task, or nothing when all may.
func (e *Engine) offLimits(ctx context.Context, effort int64, files []schema.NeededFile) string {
	frd, _, err := e.effortFRD(ctx, effort)
	if err != nil {
		frd = model.FRD{}
	}
	for _, f := range files {
		if !filepath.IsLocal(f.Path) || f.Path == "." || strings.HasPrefix(f.Path, ".git/") {
			return fmt.Sprintf("You asked for %s, which is not a file of this project.", f.Path)
		}
		if rule := forbiddenBy(frd, f.Path); rule != "" {
			return fmt.Sprintf("You asked for %s, which the requirements rule out: %q.", f.Path, rule)
		}
	}
	return ""
}

// forbiddenBy is the line of the requirements that says a file must not change, or nothing.
func forbiddenBy(frd model.FRD, file string) string {
	file = strings.ToLower(file)
	for _, c := range frd.Constraints {
		low := strings.ToLower(c)
		if strings.Contains(low, file) && (strings.Contains(low, "must not") || strings.Contains(low, "mustn't") || strings.Contains(low, "do not")) {
			return c
		}
	}
	for _, o := range frd.OutOfScope {
		if strings.Contains(strings.ToLower(o), file) {
			return o
		}
	}
	return ""
}

// mayFollowUp says whether the task has asked for files fewer times than the limit.
func (e *Engine) mayFollowUp(ctx context.Context, ef model.Effort, t model.Task) (bool, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, ef.Project)
	if err != nil {
		return false, err
	}
	n, err := e.followUpsOf(ctx, ef.ID, t.Key)
	return n < set.Tuned(store.TuneFollowUps), err
}

func (e *Engine) followUpsOf(ctx context.Context, effort int64, key string) (int, error) {
	events, err := e.effortEvents(ctx, effort, eventTaskFollowUp)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ev := range events {
		var d followUpEvent
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Task == key {
			n++
		}
	}
	return n, nil
}

// waitForFile arranges the files a task asked for: tests and lists become its own, and for the others it waits for
// whoever will write them.
func (e *Engine) waitForFile(ctx context.Context, c *chain, files []schema.NeededFile) error {
	owners, err := e.unpassedFileOwners(ctx, c.eff, c.task, files)
	if err != nil {
		return err
	}
	before, err := e.filesBefore(ctx, c)
	if err != nil {
		return err
	}
	own, others := splitOwn(c.task, files, before)
	writers, err := e.fileWriters(ctx, c, owners, others)
	if err != nil {
		return err
	}
	waits := append(earlierWriters(c.task, owners, own), writers...)
	slices.Sort(waits)
	waits = slices.Compact(waits)
	s := e.deps.Store
	if len(own) > 0 {
		if err := s.AllowTaskFiles(ctx, SystemActor, c.task.ID, own); err != nil {
			return err
		}
	}
	if len(waits) > 0 {
		if err := s.AddTaskDeps(ctx, SystemActor, c.task.ID, waits); err != nil {
			return err
		}
	}
	if err := e.noteEffort(ctx, SystemActor, eventTaskFollowUp, c.eff.ID, followUpEvent{Task: c.task.Key, Waits: waits, Files: files, Own: own}); err != nil {
		return err
	}
	return s.AppendProgress(ctx, c.task.ID, c.att.ID, followUpNote(own, neededPaths(others), writers))
}

// splitOwn takes the tests (T33), and the files that list a new file of the task (T39), out of the files it asked for.
// before are the files that were there when the task started.
func splitOwn(t model.Task, files []schema.NeededFile, before []string) (own []string, others []schema.NeededFile) {
	for _, f := range files {
		if !isCodeFile(f.Path) || isAboutNewFile(t.TaskDef, f.Reason, before) {
			own = append(own, f.Path)
		} else {
			others = append(others, f)
		}
	}
	return own, others
}

// isAboutNewFile says whether the reason names a file of the task that did not exist before: a list, an index or a
// build file wants a line for it.
func isAboutNewFile(t model.TaskDef, reason string, before []string) bool {
	for _, f := range t.FilesTouched {
		if len(before) > 0 && !slices.Contains(before, f) && strings.Contains(reason, f) {
			return true
		}
	}
	return false
}

func testsAFileOf(t model.TaskDef, test string) bool {
	for _, f := range t.FilesTouched {
		if model.IsOwnTest(test, f) {
			return true
		}
	}
	return false
}

// earlierWriters are the tasks that will change one of the asker's files before it does: no two tasks change one file at
// the same time (T4).
func earlierWriters(asker model.Task, owners []fileOwner, own []string) []string {
	var keys []string
	for _, o := range owners {
		if !o.dependent && listsAny(o.task, own) {
			keys = append(keys, doneWith(asker, o.task, owners))
		}
	}
	return keys
}

// willBeWritten says whether a task that does not wait on the asker still has to write the file.
func willBeWritten(owners []fileOwner, file string) bool {
	for _, o := range owners {
		if !o.dependent && listsFile(o.task, file) {
			return true
		}
	}
	return false
}

// followUpNote tells the worker, on its next try, what became of the files it asked for.
func followUpNote(own, others, waits []string) string {
	var parts []string
	if len(own) > 0 {
		parts = append(parts, fmt.Sprintf("You asked for %s. It goes with the work of this task, so it now belongs to this task: write it together with that work.", strings.Join(own, ", ")))
	}
	if len(others) > 0 {
		parts = append(parts, fmt.Sprintf("You asked for %s. That was written by %s and is now in your copy, together with what you wrote before. Read it.", strings.Join(others, ", "), strings.Join(waits, ", ")))
	}
	return strings.Join(append(parts, "Then finish this task. Write only the files this task names."), " ")
}

// fileWriters are the keys of the tasks that will write the files, each once.
func (e *Engine) fileWriters(ctx context.Context, c *chain, owners []fileOwner, files []schema.NeededFile) ([]string, error) {
	var keys []string
	for _, f := range files {
		key, err := e.fileWriter(ctx, c, owners, f)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// fileWriter is the key of the task that will write one file: the unfinished task that owns it, which
// is told what is needed, or a new one. A task that waits on the asker cannot go first, so it does not count.
func (e *Engine) fileWriter(ctx context.Context, c *chain, owners []fileOwner, f schema.NeededFile) (string, error) {
	s := e.deps.Store
	for _, o := range owners {
		if o.dependent || !listsFile(o.task, f.Path) {
			continue
		}
		note := fmt.Sprintf("Task %s needs this in `%s`: %s", c.task.Key, f.Path, strings.TrimSpace(f.Reason))
		return doneWith(c.task, o.task, owners), s.AmendTaskPrompt(ctx, SystemActor, o.task.ID, note)
	}
	def, err := e.followUpTask(ctx, c, f)
	if err != nil {
		return "", err
	}
	detail := map[string]any{"task": c.task.Key, "file": f.Path, "reason": f.Reason}
	return def.Key, s.AddTasks(ctx, SystemActor, c.eff.ID, e.AutoRiskTasks(ctx, []model.TaskDef{def}), "queue.follow_up", detail)
}

// doneWith is the task after which the writer's file is in the asker's copy. What a group writes reaches a task
// outside it only when the whole group is done (C9), unless the group itself waits for the asker.
func doneWith(asker, writer model.Task, owners []fileOwner) string {
	if writer.Cluster == "" || writer.Cluster == asker.Cluster {
		return writer.Key
	}
	for _, o := range owners {
		if o.task.Key == writer.Cluster && o.dependent {
			return writer.Key
		}
	}
	return writer.Cluster
}

func listsAny(t model.Task, files []string) bool {
	for _, f := range files {
		if listsFile(t, f) {
			return true
		}
	}
	return false
}

func listsFile(t model.Task, file string) bool {
	for _, f := range t.FilesTouched {
		if path.Clean(strings.TrimSpace(f)) == file {
			return true
		}
	}
	return false
}

// followUpTask is the small task that writes one file for the task that asked.
func (e *Engine) followUpTask(ctx context.Context, c *chain, f schema.NeededFile) (model.TaskDef, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, c.eff.ID)
	if err != nil {
		return model.TaskDef{}, err
	}
	reason := strings.TrimSpace(f.Reason)
	return model.TaskDef{
		Key:     nextTaskKey(tasks, c.task.Key, "F"),
		Phase:   c.task.Phase,
		Cluster: c.task.Cluster,
		Part:    addedPart(c.task),
		Title:   fmt.Sprintf("Change %s for %s", f.Path, c.task.Key),
		Prompt: fmt.Sprintf("Change `%s` so that task %s (%s) can be finished.\n\nWhy that task asks for it, as things are today: %s\n\nThis may describe a fault: then remove the fault, do not keep what is described.\n\nMake only this change. If the file does not exist, create it. Everything that uses the file today must keep working.",
			f.Path, c.task.Key, c.task.Title, reason),
		Acceptance: []string{fmt.Sprintf("After the change to `%s`, task %s (%s) can be finished. What stood in its way, as things are today and not as they should stay: %s",
			f.Path, c.task.Key, c.task.Title, reason)},
		FilesTouched: []string{f.Path},
	}, nil
}

// nextTaskKey is the first free key of the form <task>-<kind><n>.
func nextTaskKey(tasks []model.Task, base, kind string) string {
	taken := map[string]bool{}
	for _, t := range tasks {
		taken[t.Key] = true
	}
	n := 1
	for taken[fmt.Sprintf("%s-%s%d", base, kind, n)] {
		n++
	}
	return fmt.Sprintf("%s-%s%d", base, kind, n)
}
