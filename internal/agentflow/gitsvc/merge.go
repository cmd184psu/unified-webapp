package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrConflict is wrapped by *ConflictError.
var ErrConflict = errors.New("gitsvc: merge conflict")

// ConflictError lists the files a merge could not combine.
type ConflictError struct{ Files []string }

func (e *ConflictError) Error() string {
	return fmt.Sprintf("%v: %s", ErrConflict, strings.Join(e.Files, ", "))
}

func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// DroppedLinesError reports lines that a merge or repair dropped from a file.
type DroppedLinesError struct {
	File  string
	Lines []int
}

func (e *DroppedLinesError) Error() string {
	return fmt.Sprintf("gitsvc: dropped lines in %s: %v", e.File, e.Lines)
}

// conflicted lists the unmerged paths of the worktree.
func (s *Service) conflicted(ctx context.Context, repo, wt string, pre []string) ([]string, error) {
	out, err := s.runIn(ctx, repo, wt, pre, nil, "diff", "--name-only", "-z", "--diff-filter=U", "--no-ext-diff", "--no-textconv")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// abortMerge ends a merge in progress. It ignores cancellation of ctx, so a
// cancelled caller cannot leave MERGE_HEAD behind, and is a no-op when no merge
// is in progress.
func (s *Service) abortMerge(ctx context.Context, repo, wt string, pre []string, admin string) error {
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		return nil
	}
	_, err := s.runIn(context.WithoutCancel(ctx), repo, wt, pre, nil, "merge", "--abort")
	return err
}

func (s *Service) branchCommit(ctx context.Context, repo, branch string) (string, error) {
	if err := overrideCheck(branch); err != nil {
		return "", err
	}
	return s.resolveCommit(ctx, repo, "refs/heads/"+branch)
}

func overrideCheck(branch string) error {
	if !overrideRE.MatchString(branch) || strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return fmt.Errorf("%w: branch %q", ErrInvalidName, branch)
	}
	return nil
}

// Merge merges taskBranch into the integration worktree, which must have
// integrationBranch checked out, with --no-ff as the
// engine (PX3). It takes the per-repository lock, so merges for one repository
// are serialised, and returns the new integration HEAD. On a conflict it
// aborts the merge, leaving the integration worktree clean, and returns a
// *ConflictError (errors.Is ErrConflict) naming the files.
func (s *Service) Merge(ctx context.Context, repo, integrationWT, integrationBranch, taskBranch string) (string, error) {
	if !strings.HasPrefix(taskBranch, "agentflow-task/") && !strings.HasPrefix(taskBranch, "af-task/") {
		return "", fmt.Errorf("%w: %q is not a task branch", ErrForbiddenRef, taskBranch)
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	commit, err := s.branchCommit(ctx, repo, taskBranch)
	if err != nil {
		return "", err
	}
	return s.mergeCommit(ctx, repo, integrationWT, integrationBranch, taskBranch, commit)
}

func (s *Service) mergeCommit(ctx context.Context, repo, integrationWT, integrationBranch, label, commit string) (string, error) {
	pre, admin, err := s.wtPre(ctx, repo, integrationWT)
	if err != nil {
		return "", err
	}
	if e, err := s.registered(ctx, repo, integrationWT); err != nil || e.Branch != integrationBranch || integrationBranch == "" {
		return "", fmt.Errorf("gitsvc: %s is not on integration branch %q", integrationWT, integrationBranch)
	}
	// Record the integration tip before the merge so a dropped-line refusal
	// can reset to it, and the merge base so the task's own removed hunks are
	// known for the dropped-line guard.
	preHead, err := s.runIn(ctx, repo, integrationWT, pre, nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	base, berr := s.MergeBase(ctx, repo, integrationBranch, commit)
	if berr != nil {
		return "", berr
	}
	taskChanged, _ := s.ChangedFiles(ctx, repo, base, commit)
	taskDiff, _ := s.DiffRefs(ctx, repo, base, commit, 1<<20)
	removedByTask := taskRemovedLines(taskDiff)
	targetContents := map[string]string{}
	for _, f := range taskChanged {
		if b, err := os.ReadFile(filepath.Join(integrationWT, f)); err == nil {
			targetContents[f] = string(b)
		}
	}

	_, err = s.runIn(ctx, repo, integrationWT, pre, nil,
		"-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
		"merge", "--no-ff", "--no-verify", "--no-edit", "-m", "agentflow: merge "+label, commit)
	if err != nil {
		bg := context.WithoutCancel(ctx)
		files, cerr := s.conflicted(bg, repo, integrationWT, pre)
		aerr := s.abortMerge(ctx, repo, integrationWT, pre, admin)
		if cerr == nil && len(files) > 0 {
			return "", errors.Join(&ConflictError{Files: files}, aerr)
		}
		return "", errors.Join(err, aerr)
	}
	// Dropped-line guard: a merge that removes target lines the task did not
	// remove is refused and the integration branch is restored.
	for _, file := range taskChanged {
		targetContent, ok := targetContents[file]
		if !ok {
			// File absent from the target: nothing to protect.
			continue
		}
		resultContent := ""
		if b, rerr := os.ReadFile(filepath.Join(integrationWT, file)); rerr == nil {
			resultContent = string(b)
		}
		removed := map[string]int{}
		if removedByTask[file] != nil {
			for k, v := range removedByTask[file] {
				removed[k] = v
			}
		}
		if dropped := droppedLines(targetContent, resultContent, removed); len(dropped) > 0 {
			// Reset integration branch to its pre-merge commit.
			_, _ = s.runIn(ctx, repo, integrationWT, pre, nil, "reset", "--hard", "-q", preHead)
			return "", &DroppedLinesError{File: file, Lines: dropped}
		}
	}
	return s.runIn(ctx, repo, integrationWT, pre, nil, "rev-parse", "--verify", "HEAD")
}

func taskRemovedLines(diff string) map[string]map[string]int {
	out := map[string]map[string]int{}
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			file = strings.TrimPrefix(line, "+++ b/")
			if file == "/dev/null" {
				file = ""
			}
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			continue
		}
		if file == "" {
			continue
		}
		if strings.HasPrefix(line, "-") {
			content := strings.TrimPrefix(line, "-")
			if out[file] == nil {
				out[file] = map[string]int{}
			}
			out[file][content]++
		}
	}
	return out
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func droppedLines(target, result string, removed map[string]int) []int {
	tLines := splitLines(target)
	rLines := splitLines(result)
	counts := map[string]int{}
	for _, l := range rLines {
		counts[l]++
	}
	if removed == nil {
		removed = map[string]int{}
	}
	var out []int
	for i, l := range tLines {
		if counts[l] > 0 {
			counts[l]--
			continue
		}
		if removed[l] > 0 {
			removed[l]--
			continue
		}
		out = append(out, i+1)
	}
	return out
}

// PrepareConflictRepair merges the integration branch into the task worktree
// without committing, so that a conflicted file carries markers for the repair
// attempt (PX3). It returns the conflicted files; none means the merge was
// clean and is staged, and the engine's next CommitAll completes it. Only the
// task worktree and its branch are touched.
func (s *Service) PrepareConflictRepair(ctx context.Context, repo, taskWT, integrationBranch string) ([]string, error) {
	pre, admin, err := s.wtPre(ctx, repo, taskWT)
	if err != nil {
		return nil, err
	}
	commit, err := s.branchCommit(ctx, repo, integrationBranch)
	if err != nil {
		return nil, err
	}
	_, err = s.runIn(ctx, repo, taskWT, pre, nil,
		"-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
		"merge", "--no-ff", "--no-commit", "--no-verify", commit)
	if err == nil {
		return nil, nil
	}
	files, cerr := s.conflicted(context.WithoutCancel(ctx), repo, taskWT, pre)
	if cerr == nil && len(files) > 0 {
		return files, nil
	}
	return nil, errors.Join(err, s.abortMerge(ctx, repo, taskWT, pre, admin))
}

// ResetIntegration moves the integration branch back to commit with a hard
// reset in the integration worktree, undoing a merge whose post-merge verify
// failed (PX3). commit must be an ancestor the caller recorded before the
// merge; only the engine-owned integration worktree and branch are touched.
func (s *Service) ResetIntegration(ctx context.Context, repo, integrationWT, integrationBranch, commit string) error {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	pre, _, err := s.wtPre(ctx, repo, integrationWT)
	if err != nil {
		return err
	}
	if e, err := s.registered(ctx, repo, integrationWT); err != nil || e.Branch != integrationBranch || integrationBranch == "" {
		return fmt.Errorf("gitsvc: %s is not on integration branch %q", integrationWT, integrationBranch)
	}
	c, err := s.resolveCommit(ctx, repo, commit)
	if err != nil {
		return err
	}
	_, err = s.runIn(ctx, repo, integrationWT, pre, nil, "reset", "--hard", "-q", c)
	return err
}

// ResetTask moves a task worktree and its branch back to commit, discarding
// every tracked change and untracked file made since (F2: a cleanup stage that
// broke verify). commit is one the engine recorded earlier; only the task
// worktree and branch are touched.
func (s *Service) ResetTask(ctx context.Context, repo, taskWT, commit string) error {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	pre, _, err := s.wtPre(ctx, repo, taskWT)
	if err != nil {
		return err
	}
	c, err := s.resolveCommit(ctx, repo, commit)
	if err != nil {
		return err
	}
	if _, err := s.runIn(ctx, repo, taskWT, pre, nil, "reset", "--hard", "-q", c); err != nil {
		return err
	}
	_, err = s.runIn(ctx, repo, taskWT, pre, nil, "clean", "-fdq")
	return err
}

// ChangedFiles returns the paths changed between fromRef and toRef.
func (s *Service) ChangedFiles(ctx context.Context, repo, fromRef, toRef string) ([]string, error) {
	out, err := s.run(ctx, repo, "diff", "--name-only", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", fromRef, toRef)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}
