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
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ApproveQueue approves the whole draft queue the approver reviewed: the hash
// pins what was shown, so a queue edited since is ErrConflict (409) and
// nothing changes (QA2). It is for a queue a person edited or imported: AF
// starts its own plans without it (P1).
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

// orderSharedFiles gives a task that lists a file an earlier task also lists, with no dependency path
// between them, a depends_on on that earlier task, so no two tasks that run together write the same file
// (T4). The order is the one the planner wrote. A later task depending on an earlier one cannot make a cycle. A pair that is
// already ordered, directly or through others, keeps exactly the dependencies it was given.
func orderSharedFiles(defs []model.TaskDef) {
	deps := map[string][]string{}
	for _, d := range defs {
		deps[d.Key] = d.DependsOn
	}
	owners := map[string][]int{} // file -> indexes of the tasks that list it, in queue order
	for i := range defs {
		for _, f := range defs[i].FilesTouched {
			owners[f] = append(owners[f], i)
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
