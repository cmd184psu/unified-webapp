package engine

import (
	"context"
	"fmt"
	"path"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A worker that needs a file its task does not list says so in its result (needs_files). The engine
// arranges it by itself (followup.go). A person or a session that steps in on a held task may also add
// the files to it (AllowFiles).

// neededFiles are the files st's worker asked for that the task does not list yet.
func neededFiles(st model.Stage, t model.Task) []schema.NeededFile {
	if st.Role != "worker" {
		return nil
	}
	w, err := schema.Parse[schema.WorkerOut](st.Parsed)
	if err != nil {
		return nil
	}
	listed := map[string]bool{}
	for _, f := range t.FilesTouched {
		listed[path.Clean(f)] = true
	}
	var out []schema.NeededFile
	for _, f := range w.NeedsFiles {
		f.Path = path.Clean(strings.TrimPrefix(strings.TrimSpace(f.Path), "./"))
		if !listed[f.Path] {
			listed[f.Path] = true
			out = append(out, f)
		}
	}
	return out
}

func neededPaths(nf []schema.NeededFile) []string {
	out := make([]string, len(nf))
	for i, f := range nf {
		out[i] = f.Path
	}
	return out
}

// PendingNeededFiles are the files the task's newest try asked for and the task still does not list.
func (e *Engine) PendingNeededFiles(ctx context.Context, t model.Task) ([]schema.NeededFile, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil || len(atts) == 0 {
		return nil, err
	}
	last := atts[len(atts)-1]
	stages, err := e.deps.Store.ListAttemptStages(ctx, last.ID)
	if err != nil {
		return nil, err
	}
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Role == "worker" {
			return neededFiles(stages[i], t), nil
		}
	}
	return nil, nil
}

// AllowFiles adds files a stopped task asked for to its files_touched and retries it, keeping
// its worktree. files empty means every file it asked for; a file it did not ask for is refused.
func (e *Engine) AllowFiles(ctx context.Context, actor string, task int64, files []string) ([]string, error) {
	_, _, t, err := e.locateTask(ctx, task)
	if err != nil {
		return nil, err
	}
	pending, err := e.PendingNeededFiles(ctx, t)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, fmt.Errorf("task %s did not ask for any file: %w", t.Key, store.ErrConflict)
	}
	asked := map[string]bool{}
	for _, f := range pending {
		asked[f.Path] = true
	}
	var allow []string
	if len(files) == 0 {
		for _, f := range pending {
			allow = append(allow, f.Path)
		}
	}
	for _, f := range files {
		f = path.Clean(strings.TrimPrefix(strings.TrimSpace(f), "./"))
		if !asked[f] {
			return nil, store.Invalid("files", fmt.Sprintf("task %s did not ask for %s", t.Key, f))
		}
		allow = append(allow, f)
	}
	if err := e.deps.Store.AllowTaskFiles(ctx, actor, task, allow); err != nil {
		return nil, err
	}
	if atts, err := e.deps.Store.ListAttempts(ctx, task); err == nil && len(atts) > 0 {
		note := "These files were added to this task: " + strings.Join(allow, ", ") + ". Finish the task in the same copy; you may change them."
		if err := e.deps.Store.AppendProgress(ctx, task, atts[len(atts)-1].ID, note); err != nil {
			return nil, err
		}
	}
	return allow, e.Retry(ctx, actor, task, false)
}

// autoRetry reports whether the project has the AF-17 auto-retry rule enabled.
func (e *Engine) autoRetry(ctx context.Context, proj string) bool {
	set, err := e.deps.Store.EffectiveSettings(ctx, proj)
	if err != nil {
		return true
	}
	return set.AutoRetry
}

// autoReplan reports whether the project has the AF-17 auto-replan rule enabled.
func (e *Engine) autoReplan(ctx context.Context, proj string) bool {
	set, err := e.deps.Store.EffectiveSettings(ctx, proj)
	if err != nil {
		return false
	}
	return set.AutoReplan
}

// contradictionQuote returns the quoted FRD constraint the blocked reason
// references, or "" when none.
func contradictionQuote(reason string, f model.FRD) string {
	// find the first quoted substring in the reason
	start := strings.IndexByte(reason, '"')
	if start < 0 {
		return ""
	}
	end := strings.IndexByte(reason[start+1:], '"')
	if end < 0 {
		return ""
	}
	q := strings.TrimSpace(reason[start+1 : start+1+end])
	if q == "" {
		return ""
	}
	ql := strings.ToLower(q)
	for _, c := range f.Constraints {
		if strings.Contains(strings.ToLower(c), ql) {
			return q
		}
	}
	return ""
}
