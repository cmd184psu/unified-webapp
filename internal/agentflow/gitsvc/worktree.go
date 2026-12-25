package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Worktree is an agentflow-created worktree.
type Worktree struct {
	Path   string
	Branch string
	// Commit is the checked-out commit for a detached review worktree (AF-14).
	Commit string
}

// worktreeEntry is one record of `git worktree list --porcelain`.
type worktreeEntry struct {
	Path     string
	Head     string
	Branch   string // short name, empty when detached
	Prunable bool
}

func (s *Service) listWorktrees(ctx context.Context, repo string) ([]worktreeEntry, error) {
	out, err := s.run(ctx, repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var list []worktreeEntry
	var cur *worktreeEntry
	for _, field := range strings.Split(out, "\x00") {
		if strings.TrimSpace(field) == "" {
			cur = nil
			continue
		}
		key, val, _ := strings.Cut(field, " ")
		switch key {
		case "worktree":
			list = append(list, worktreeEntry{Path: val})
			cur = &list[len(list)-1]
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	return list, nil
}

// WorktreeInfo is a read-only view of one registered agentflow worktree.
type WorktreeInfo struct {
	Path     string
	Branch   string
	Detached bool
}

// AgentflowWorktrees lists the registered worktrees of repo that lie under the
// worktree root. Prunable entries and paths outside the root are skipped. It never writes, removes or prunes.
func (s *Service) AgentflowWorktrees(ctx context.Context, repo string) ([]WorktreeInfo, error) {
	list, err := s.listWorktrees(ctx, repo)
	if err != nil {
		return nil, err
	}
	var out []WorktreeInfo
	for _, e := range list {
		if e.Prunable || !s.underRoot(e.Path) {
			continue
		}
		out = append(out, WorktreeInfo{
			Path:     e.Path,
			Branch:   e.Branch,
			Detached: e.Branch == "",
		})
	}
	return out, nil
}

// underRoot reports whether p is strictly inside the worktree root.
func (s *Service) underRoot(p string) bool {
	rel, err := filepath.Rel(s.WorktreeRoot(), resolve(p))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// registered finds the worktree entry whose path is wt.
func (s *Service) registered(ctx context.Context, repo, wt string) (worktreeEntry, error) {
	list, err := s.listWorktrees(ctx, repo)
	if err != nil {
		return worktreeEntry{}, err
	}
	want := resolve(wt)
	for _, e := range list {
		if resolve(e.Path) == want {
			return e, nil
		}
	}
	return worktreeEntry{}, fmt.Errorf("%w: %s", ErrNotRegistered, wt)
}

func (s *Service) taskPath(project, effort, task string) (string, error) {
	for _, n := range [][2]string{{"project", project}, {"effort", effort}, {"task", task}} {
		if err := validName(n[0], n[1]); err != nil {
			return "", err
		}
	}
	return filepath.Join(s.WorktreeRoot(), project, effort, task), nil
}

// IntegrationPath is where the effort's integration worktree lives. Task names
// cannot start with "_", so it never collides with a task.
func (s *Service) IntegrationPath(project, effort string) (string, error) {
	if err := validName("project", project); err != nil {
		return "", err
	}
	if err := validName("effort", effort); err != nil {
		return "", err
	}
	return filepath.Join(s.WorktreeRoot(), project, effort, "_integration"), nil
}

// AddTaskWorktree creates branch agentflow-task/<effort>/<task> at fromCommit in
// <data_dir>/worktrees/<project>/<effort>/<task>.
func (s *Service) AddTaskWorktree(ctx context.Context, repo, project, effort, task, fromCommit string) (Worktree, error) {
	path, err := s.taskPath(project, effort, task)
	if err != nil {
		return Worktree{}, err
	}
	branch := TaskBranch(effort, task)
	if !s.underRoot(path) {
		return Worktree{}, ErrOutsideDataDir
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if s.branchExists(ctx, repo, branch) {
		return Worktree{}, fmt.Errorf("%w: %s", ErrBranchExists, branch)
	}
	commit, err := s.resolveCommit(ctx, repo, fromCommit)
	if err != nil {
		return Worktree{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, err
	}
	if _, err := s.run(ctx, repo, "worktree", "add", "--no-track", "-b", branch, "--end-of-options", path, commit); err != nil {
		return Worktree{}, err
	}
	return Worktree{Path: path, Branch: branch}, nil
}

// AddIntegrationWorktree checks the integration branch out in the effort's
// _integration worktree, reusing it when it already exists. The branch must
// already exist (EnsureIntegrationBranch) and must not be checked out elsewhere.
func (s *Service) AddIntegrationWorktree(ctx context.Context, repo, project, effort, branch string) (Worktree, error) {
	path, err := s.IntegrationPath(project, effort)
	if err != nil {
		return Worktree{}, err
	}
	if !s.underRoot(path) {
		return Worktree{}, ErrOutsideDataDir
	}
	if err := validateIntegrationBranch(effort, branch); err != nil {
		return Worktree{}, err
	}
	if !isCanonicalIntegrationBranch(effort, branch) && !s.owned(ctx, repo, branch) {
		return Worktree{}, fmt.Errorf("gitsvc: integration branch %q is not this effort's integration branch nor agentflow-owned", branch)
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if e, err := s.registered(ctx, repo, path); err == nil {
		if e.Branch != branch {
			return Worktree{}, fmt.Errorf("gitsvc: integration worktree is on %q, not %q", e.Branch, branch)
		}
		return Worktree{Path: path, Branch: branch}, nil
	}
	if !s.branchExists(ctx, repo, branch) {
		return Worktree{}, fmt.Errorf("gitsvc: integration branch %q does not exist", branch)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, err
	}
	if _, err := s.run(ctx, repo, "worktree", "add", "--end-of-options", path, branch); err != nil {
		return Worktree{}, err
	}
	return Worktree{Path: path, Branch: branch}, nil
}

// AddReviewWorktree checks rev (a branch, tag or sha) out detached under
// <data_dir>/worktrees/<project>/_reviews/<name>. The API uses it so a review
// reads exactly the branch it was asked about and writes nothing back.
func (s *Service) AddReviewWorktree(ctx context.Context, repo, project, name, rev string) (Worktree, error) {
	return s.addDetachedReview(ctx, repo, project, name, rev, false)
}

// AddReleaseWorktree checks out only the exact immutable object that the
// release plan approved, ignoring replacement refs and implicit fetches.
func (s *Service) AddReleaseWorktree(ctx context.Context, repo, project, name, commit string) (Worktree, error) {
	if !peerObjectID(commit) {
		return Worktree{}, ErrInvalidName
	}
	return s.addDetachedReview(ctx, repo, project, name, commit, true)
}

// ReadingCopy is a detached copy of commit that is kept under its name for several readers in a row. An
// existing one is brought to the commit, and whatever a reader left in it is thrown away.
func (s *Service) ReadingCopy(ctx context.Context, repo, project, name, commit string) (Worktree, error) {
	path := filepath.Join(s.WorktreeRoot(), project, "_reviews", name)
	if _, err := s.registered(ctx, repo, path); errors.Is(err, ErrNotRegistered) {
		return s.AddReviewWorktree(ctx, repo, project, name, commit)
	} else if err != nil {
		return Worktree{}, err
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	sha, err := s.resolveCommit(ctx, repo, commit)
	if err != nil {
		return Worktree{}, err
	}
	if _, err := s.run(ctx, path, "checkout", "--detach", "--force", sha); err != nil {
		return Worktree{}, err
	}
	if _, err := s.run(ctx, path, "clean", "-f", "-d"); err != nil {
		return Worktree{}, err
	}
	return Worktree{Path: path, Commit: sha}, nil
}

func (s *Service) addDetachedReview(ctx context.Context, repo, project, name, rev string, release bool) (Worktree, error) {
	if err := validName("project", project); err != nil {
		return Worktree{}, err
	}
	if err := validName("review", name); err != nil {
		return Worktree{}, err
	}
	if strings.TrimSpace(rev) == "" {
		return Worktree{}, fmt.Errorf("gitsvc: a review needs a branch or commit")
	}
	path := filepath.Join(s.WorktreeRoot(), project, "_reviews", name)
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	run := s.run
	if release {
		run = func(ctx context.Context, repo string, args ...string) (string, error) {
			return s.releaseGit(ctx, repo, nil, args...)
		}
	}
	if strings.HasPrefix(rev, "-") {
		return Worktree{}, ErrInvalidName
	}
	commit, err := run(ctx, repo, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return Worktree{}, err
	}
	if release {
		if resolve(path) != path || !s.underRoot(path) {
			return Worktree{}, ErrOutsideDataDir
		}
		if _, err := os.Lstat(path); err == nil {
			return s.reuseReleaseCheckout(ctx, repo, path, commit)
		} else if !errors.Is(err, os.ErrNotExist) {
			return Worktree{}, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, err
	}
	if _, err := run(ctx, repo, "worktree", "add", "--detach", "--end-of-options", path, commit); err != nil {
		return Worktree{}, err
	}
	return Worktree{Path: path, Commit: commit}, nil
}

// ReuseWorktree returns the existing worktree of a task for a repair attempt
// (PX2/D14). It fails unless git still has it registered on the task branch.
func (s *Service) ReuseWorktree(ctx context.Context, repo, project, effort, task string) (Worktree, error) {
	path, err := s.taskPath(project, effort, task)
	if err != nil {
		return Worktree{}, err
	}
	e, err := s.registered(ctx, repo, path)
	if err != nil {
		return Worktree{}, err
	}
	if want := TaskBranch(effort, task); e.Branch != want {
		return Worktree{}, fmt.Errorf("gitsvc: worktree %s is on %q, not %q", path, e.Branch, want)
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return Worktree{}, fmt.Errorf("%w: %s is missing on disk", ErrNotRegistered, path)
	}
	return Worktree{Path: path, Branch: e.Branch}, nil
}

// RemoveWorktree removes an agentflow worktree (ST4), then prunes stale
// administrative entries when that is safe. The path must lie under the
// worktree root and be registered; the main worktree can never match.
//
// A worktree with uncommitted work (tracked edits or untracked files that are
// not ignored) is left exactly as it is and the call returns ErrDirtyWorktree:
// the worker commits finished work, so what is still uncommitted is usually
// unfinished and belongs to the owner. Finishing flows treat that as "kept".
func (s *Service) RemoveWorktree(ctx context.Context, repo, wt string) error {
	return s.removeWorktree(ctx, repo, wt, false)
}

// RemoveReviewWorktree force-removes a review worktree. Reviews are detached,
// read-only checkouts with no branch, so nothing in them is work worth keeping.
func (s *Service) RemoveReviewWorktree(ctx context.Context, repo, wt string) error {
	if !strings.Contains(filepath.ToSlash(wt), "/_reviews/") {
		return fmt.Errorf("%w: %s is not a review worktree", ErrOutsideDataDir, wt)
	}
	return s.removeWorktree(ctx, repo, wt, true)
}

func (s *Service) removeWorktree(ctx context.Context, repo, wt string, force bool) error {
	if !s.underRoot(wt) {
		return fmt.Errorf("%w: %s", ErrOutsideDataDir, wt)
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if _, err := s.registered(ctx, repo, wt); err != nil {
		return err
	}
	if !force {
		if files := s.dirtyFiles(ctx, repo, wt); len(files) > 0 {
			return fmt.Errorf("%w: %s (%d path(s), first: %s)", ErrDirtyWorktree, wt, len(files), files[0])
		}
	}
	if _, err := s.run(ctx, repo, "worktree", "remove", "--force", "--force", "--end-of-options", wt); err != nil {
		// git refuses when $WT/.git was tampered with. The path is already
		// known to be a registered agentflow worktree, so delete it ourselves
		// (never through a symlink) and let prune drop the admin entry.
		if st, lerr := os.Lstat(wt); lerr != nil || st.Mode()&os.ModeSymlink != 0 {
			return err
		}
		if rerr := os.RemoveAll(wt); rerr != nil {
			return rerr
		}
	}
	return s.pruneLocked(ctx, repo)
}

// CountUncommitted counts the uncommitted files of a worktree. It reads the whole tree, so ask only where it matters.
func (s *Service) CountUncommitted(ctx context.Context, repo, wt string) int {
	return len(s.dirtyFiles(ctx, repo, wt))
}

// dirtyFiles lists uncommitted paths in a worktree: tracked changes and
// untracked files that are not ignored. It returns nil when the worktree is
// clean or when git cannot tell (a tampered .git), so a damaged worktree can
// still be removed.
func (s *Service) dirtyFiles(ctx context.Context, repo, wt string) []string {
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil
	}
	out, err := s.runIn(ctx, repo, wt, pre, nil, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
		}
	}
	return files
}

// PruneWorktrees drops administrative entries of agentflow worktrees whose
// directories vanished. It never prunes if any stale entry belongs to someone
// else, because git cannot scope `worktree prune` to a path.
func (s *Service) PruneWorktrees(ctx context.Context, repo string) error {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	return s.pruneLocked(ctx, repo)
}

func (s *Service) pruneLocked(ctx context.Context, repo string) error {
	list, err := s.listWorktrees(ctx, repo)
	if err != nil {
		return err
	}
	stale := 0
	for _, e := range list {
		if !e.Prunable {
			continue
		}
		if !s.underRoot(e.Path) {
			return nil // a foreign stale entry: leave everything for its owner
		}
		stale++
	}
	if stale == 0 {
		return nil
	}
	_, err = s.run(ctx, repo, "worktree", "prune", "--expire", "now")
	return err
}

// isCanonicalIntegrationBranch reports whether branch is this effort's canonical
// integration branch (current or legacy naming).
func isCanonicalIntegrationBranch(effort, branch string) bool {
	id := strings.TrimPrefix(effort, "effort-")
	return branch == "af/effort-"+effort || branch == "agentflow/effort-"+effort ||
		branch == "af/effort-"+id || branch == "agentflow/effort-"+id
}

// validateIntegrationBranch rejects task branches and integration branches that
// belong to another effort, while allowing a configured override branch.
func validateIntegrationBranch(effort, branch string) error {
	if strings.HasPrefix(branch, "af-task/") || strings.HasPrefix(branch, "agentflow-task/") {
		return fmt.Errorf("gitsvc: integration branch %q is a task branch", branch)
	}
	for _, prefix := range []string{"af/effort-", "agentflow/effort-"} {
		if strings.HasPrefix(branch, prefix) {
			// The caller passes the effort's name (effort-113) or its bare id; a
			// legacy branch is agentflow/effort-113, the canonical one af/effort-effort-113.
			got := strings.TrimPrefix(branch, prefix)
			if got != effort && got != strings.TrimPrefix(effort, "effort-") {
				return fmt.Errorf("gitsvc: integration branch %q belongs to another effort", branch)
			}
			return nil
		}
	}
	return nil
}

// AttachReturnedBranch switches only an existing, clean, managed integration
// worktree. A diverged or operator-edited checkout requires local review.
func (s *Service) AttachReturnedBranch(ctx context.Context, repo, project, effort, oldBranch, newBranch string) error {
	path, err := s.IntegrationPath(project, effort)
	if err != nil {
		return err
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	entry, err := s.registered(ctx, repo, path)
	if errors.Is(err, ErrNotRegistered) {
		return nil
	}
	if err != nil {
		return err
	}
	if entry.Branch == newBranch {
		return nil
	}
	if entry.Branch != oldBranch || !s.owned(ctx, repo, newBranch) {
		return ErrForeignBranch
	}
	clean, err := s.run(ctx, path, "status", "--porcelain")
	if err != nil || clean != "" {
		return fmt.Errorf("integration worktree has local edits")
	}
	if _, err = s.run(ctx, repo, "merge-base", "--is-ancestor", entry.Head, newBranch); err != nil {
		return err
	}
	_, err = s.run(ctx, path, "-c", "core.hooksPath=/dev/null", "switch", "--no-guess", newBranch)
	return err
}
