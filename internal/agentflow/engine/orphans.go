package engine

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// OrphanWorktree is an agentflow worktree that no longer has an owner: an
// effort that was deleted, or a job that is over.
type OrphanWorktree struct {
	Project string
	Path    string
	Dirty   int
	Why     string
}

// OrphanWorktrees lists the registered agentflow worktrees of every project
// that belong to a deleted effort or to a job that is over. It only reads; it
// never removes a worktree or writes to git.
func (e *Engine) OrphanWorktrees(ctx context.Context) ([]OrphanWorktree, error) {
	if e.deps.Git == nil {
		return []OrphanWorktree{}, nil
	}
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	var out []OrphanWorktree
	for _, p := range projects {
		if p.RepoPath == "" {
			continue
		}
		entries, err := e.deps.Git.AgentflowWorktrees(ctx, p.RepoPath)
		if err != nil {
			// One project whose repository is gone or unreadable must not hide every other
			// project's attention items.
			log.Printf("agentflow: leftover worktrees of %s not checked: %v", p.Slug, err)
			continue
		}
		root := filepath.Join(e.deps.Git.WorktreeRoot(), p.Slug)
		for _, wt := range entries {
			rel, err := filepath.Rel(root, wt.Path)
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			why, ok, err := e.orphanWhy(ctx, rel)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, OrphanWorktree{Project: p.Slug, Path: wt.Path, Dirty: e.deps.Git.CountUncommitted(ctx, p.RepoPath, wt.Path), Why: why})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// orphanWhy reports whether the worktree at rel (relative to the project's
// worktree folder) is an orphan, and why.
func (e *Engine) orphanWhy(ctx context.Context, rel string) (string, bool, error) {
	segs := strings.Split(rel, string(filepath.Separator))
	if len(segs) < 2 {
		return "", false, nil
	}
	if n, ok := strings.CutPrefix(segs[0], "effort-"); ok {
		id, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return "", false, nil
		}
		_, err = e.deps.Store.GetEffort(ctx, id)
		if err == nil {
			return "", false, nil
		}
		if errors.Is(err, store.ErrNotFound) {
			return "effort " + strconv.FormatInt(id, 10) + " no longer exists", true, nil
		}
		return "", false, err
	}
	if segs[0] == "_reviews" && strings.HasPrefix(segs[1], "job-") {
		id := strings.TrimPrefix(segs[1], "job-")
		if e.jobIsLive(id) {
			return "", false, nil
		}
		st, err := e.GetJob(ctx, id)
		if err != nil || (st.State != "running" && st.State != "queued") {
			return "job is over", true, nil
		}
	}
	return "", false, nil
}
