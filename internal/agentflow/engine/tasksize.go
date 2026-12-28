package engine

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A task that adds far more lines than the others of its effort is pointed out, to the work reviewer and on
// the attention list. Its size comes from a git diff, which is too slow for a page to wait for. So the engine
// measures between its rounds (measureSizes), and a page shows what is known by then.

const (
	outlierLines   = 150 // a smaller task is never an outlier
	outlierTimes   = 3   // how many times the middle size it must exceed
	sizeKeptFor    = time.Minute
	sizeOutlierAsk = "\n\n## Size outlier\n\nThis task is a size outlier: it adds %d lines, over 3x the effort median (%d). What could be deleted?\n"
)

type taskSize struct {
	attempt  int64
	finished bool
	at       time.Time
	lines    int
}

type taskSizes struct {
	mu    sync.Mutex
	known map[int64]taskSize // by task
}

// addedLines is how many lines a task has added, measured again only when it may have changed.
// atts are the task's attempts, oldest first.
func (e *Engine) addedLines(ctx context.Context, project string, effort int64, t model.Task, atts []model.Attempt) int {
	last := newestAttempt(atts)
	now := e.deps.Clock()
	e.sizes.mu.Lock()
	known, ok := e.sizes.known[t.ID]
	e.sizes.mu.Unlock()
	if ok && known.attempt == last.ID && (known.finished || last.Finished == 0 && now.Sub(known.at) < sizeKeptFor) {
		return known.lines
	}
	size := taskSize{attempt: last.ID, finished: last.Finished != 0, at: now, lines: e.taskAddedDiffLines(ctx, project, effort, t, last)}
	e.sizes.mu.Lock()
	defer e.sizes.mu.Unlock()
	if e.sizes.known == nil {
		e.sizes.known = map[int64]taskSize{}
	}
	e.sizes.known[t.ID] = size
	return size.lines
}

// newestAttempt is the last of a task's attempts, the zero value when it has none.
func newestAttempt(atts []model.Attempt) model.Attempt {
	if len(atts) == 0 {
		return model.Attempt{}
	}
	return atts[len(atts)-1]
}

// taskAddedDiffLines counts the lines a task added, from its working copy's diff against the commit it
// started from. It is 0 when there is no working copy yet or git cannot say.
func (e *Engine) taskAddedDiffLines(ctx context.Context, project string, effort int64, t model.Task, last model.Attempt) int {
	if e.deps.Git == nil {
		return 0
	}
	worktree := last.Worktree
	if worktree == "" {
		worktree = e.taskWorktreePath(project, effort, t)
	}
	if _, err := os.Stat(worktree); err != nil {
		return 0
	}
	base := e.taskBase(ctx, effort, t.ID)
	if base == "" {
		return 0
	}
	proj, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return 0
	}
	diff, err := e.deps.Git.Diff(ctx, proj.RepoPath, worktree, base, 0)
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			n++
		}
	}
	return n
}

// taskBase is the commit a task's work started from, "" when it is not known.
func (e *Engine) taskBase(ctx context.Context, effort, task int64) string {
	if base := e.notedBase(task); base != "" {
		return base
	}
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return ""
	}
	return ef.BaseCommit
}

// middleSize is the middle number of lines the effort's tasks added.
func (e *Engine) middleSize(ctx context.Context, project string, effort int64, tasks []model.Task, atts map[int64][]model.Attempt) int {
	var sizes []int
	for _, t := range tasks {
		sizes = append(sizes, e.addedLines(ctx, project, effort, t, atts[t.ID]))
	}
	return middleOf(sizes)
}

func middleOf(sizes []int) int {
	if len(sizes) == 0 {
		return 0
	}
	sizes = slices.Sorted(slices.Values(sizes))
	n := len(sizes)
	return (sizes[(n-1)/2] + sizes[n/2]) / 2
}

func isOutlier(lines, middle int) bool {
	return middle > 0 && lines >= outlierLines && lines > outlierTimes*middle
}

// sizeOutliers names the tasks of an effort that are outliers, each with what the owner is told about it. It goes
// by the sizes that are known and says nothing while one is missing.
func (e *Engine) sizeOutliers(tasks []model.Task) map[string]string {
	e.sizes.mu.Lock()
	defer e.sizes.mu.Unlock()
	var sizes []int
	for _, t := range tasks {
		known, ok := e.sizes.known[t.ID]
		if !ok {
			return nil
		}
		sizes = append(sizes, known.lines)
	}
	middle := middleOf(sizes)
	out := map[string]string{}
	for _, t := range tasks {
		if lines := e.sizes.known[t.ID].lines; isOutlier(lines, middle) {
			out[t.Key] = fmt.Sprintf("%s %q is %d added lines, over 3x the median (%d)", t.Key, t.Title, lines, middle)
		}
	}
	return out
}

// measureSizes brings the sizes of the tasks under way up to date.
func (e *Engine) measureSizes(ctx context.Context) {
	efforts, err := e.deps.Store.ListRunningEfforts(ctx)
	if err != nil {
		return
	}
	for _, ef := range efforts {
		tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
		if err != nil {
			continue
		}
		atts, err := e.deps.Store.EffortAttempts(ctx, ef.ID)
		if err != nil {
			continue
		}
		e.middleSize(ctx, ef.Project, ef.ID, tasks, atts)
	}
}

// sizeOutlierFigure tells the work reviewer that the task is an outlier and asks what could go; "" when it is none.
func (e *Engine) sizeOutlierFigure(ctx context.Context, task model.Task) string {
	p, ef, _, err := e.locateTask(ctx, task.ID)
	if err != nil {
		return ""
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return ""
	}
	atts, err := e.deps.Store.EffortAttempts(ctx, ef.ID)
	if err != nil {
		return ""
	}
	if release, err := e.releaseToBringIn(ctx, ef.ID, task.Key); err != nil || release != "" {
		return "" // seen from the release branch it holds the whole build
	}
	middle := e.middleSize(ctx, p.Slug, ef.ID, tasks, atts)
	lines := e.taskAddedDiffLines(ctx, p.Slug, ef.ID, task, newestAttempt(atts[task.ID]))
	if !isOutlier(lines, middle) {
		return ""
	}
	return fmt.Sprintf(sizeOutlierAsk, lines, middle)
}
