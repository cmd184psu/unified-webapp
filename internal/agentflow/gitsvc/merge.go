package gitsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	// Artifact paths (generated files) are resolved by the build, not by the
	// textual merge: take the integration side for them and exclude them from
	// conflict reporting. Resolve the list once for this repository.
	artifacts, err := s.ArtifactPaths(ctx, repo)
	if err != nil {
		return "", err
	}
	isArtifact := map[string]bool{}
	for _, a := range artifacts {
		isArtifact[a] = true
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
		if cerr != nil || len(files) == 0 {
			aerr := s.abortMerge(ctx, repo, integrationWT, pre, admin)
			return "", errors.Join(err, aerr)
		}
		// Take the integration side for artifact paths and drop them from the
		// reported conflict set.
		var remaining []string
		for _, f := range files {
			if isArtifact[f] {
				_, _ = s.runIn(ctx, repo, integrationWT, pre, nil, "checkout", "--ours", "--", f)
				_, _ = s.runIn(ctx, repo, integrationWT, pre, nil, "add", "--", f)
			} else {
				remaining = append(remaining, f)
			}
		}
		if len(remaining) > 0 {
			aerr := s.abortMerge(ctx, repo, integrationWT, pre, admin)
			return "", errors.Join(&ConflictError{Files: remaining}, aerr)
		}
		// All conflicts were on artifact paths: commit the resolved merge.
		_, cerr = s.runIn(ctx, repo, integrationWT, pre, nil,
			"-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
			"commit", "--no-verify", "--no-edit")
		if cerr != nil {
			aerr := s.abortMerge(ctx, repo, integrationWT, pre, admin)
			return "", errors.Join(cerr, aerr)
		}
	}
	// Dropped-line guard: a merge that removes target lines the task did not
	// remove is refused and the integration branch is restored. Artifact paths
	// are generated, not merged textually, so they are skipped.
	// Work that already holds the whole target cannot drop anything of it by merging.
	if base == strings.TrimSpace(preHead) {
		taskChanged = nil
	}
	for _, file := range taskChanged {
		if isArtifact[file] {
			continue
		}
		targetContent, ok := targetContents[file]
		if !ok {
			// File absent from the target: nothing to protect.
			continue
		}
		resultContent := ""
		resultExists := false
		if b, rerr := os.ReadFile(filepath.Join(integrationWT, file)); rerr == nil {
			resultContent = string(b)
			resultExists = true
		}
		removed := map[string]int{}
		if removedByTask[file] != nil {
			for k, v := range removedByTask[file] {
				removed[k] = v
			}
		}
		// A file the task's own diff deletes is allowed when no result file
		// remains and every target line is accounted for as removed by the task.
		if !resultExists {
			remaining := map[string]int{}
			for k, v := range removed {
				remaining[k] = v
			}
			allRemoved := true
			for _, l := range splitLines(targetContent) {
				if remaining[l] > 0 {
					remaining[l]--
				} else {
					allRemoved = false
					break
				}
			}
			if allRemoved {
				continue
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
		if strings.HasPrefix(line, "diff --git ") {
			file = ""
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			p := strings.TrimPrefix(line, "--- ")
			if strings.HasPrefix(p, "a/") {
				file = strings.TrimPrefix(p, "a/")
			} else if p == "/dev/null" {
				file = ""
			}
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			p := strings.TrimPrefix(line, "+++ ")
			if p == "/dev/null" {
				// deletion hunk: keep path from --- header
			} else if strings.HasPrefix(p, "b/") {
				file = strings.TrimPrefix(p, "b/")
			}
			continue
		}
		if file == "" {
			continue
		}
		if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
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
	commit, err := s.branchCommit(ctx, repo, integrationBranch)
	if err != nil {
		return nil, err
	}
	return s.PrepareMerge(ctx, repo, taskWT, commit)
}

// PrepareMerge does the same with one commit, for a caller that has to know exactly what was merged in while
// the branch moves on.
func (s *Service) PrepareMerge(ctx context.Context, repo, taskWT, commit string) ([]string, error) {
	pre, admin, err := s.wtPre(ctx, repo, taskWT)
	if err != nil {
		return nil, err
	}
	if commit, err = s.resolveCommit(ctx, repo, commit); err != nil {
		return nil, err
	}
	artifacts, err := s.ArtifactPaths(ctx, repo)
	if err != nil {
		return nil, err
	}
	isArtifact := map[string]bool{}
	for _, a := range artifacts {
		isArtifact[a] = true
	}
	_, err = s.runIn(ctx, repo, taskWT, pre, nil,
		"-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
		"merge", "--no-ff", "--no-commit", "--no-verify", commit)
	if err == nil {
		return nil, nil
	}
	bg := context.WithoutCancel(ctx)
	files, cerr := s.conflicted(bg, repo, taskWT, pre)
	if cerr != nil || len(files) == 0 {
		return nil, errors.Join(err, s.abortMerge(ctx, repo, taskWT, pre, admin))
	}
	// Take the integration side (theirs, since the integration branch is being
	// merged in) for artifact paths and exclude them from the conflict set.
	var remaining []string
	for _, f := range files {
		if isArtifact[f] {
			_, _ = s.runIn(ctx, repo, taskWT, pre, nil, "checkout", "--theirs", "--", f)
			_, _ = s.runIn(ctx, repo, taskWT, pre, nil, "add", "--", f)
		} else {
			remaining = append(remaining, f)
		}
	}
	if len(remaining) > 0 {
		return remaining, nil
	}
	return nil, nil
}

// CompleteMerge completes an in-progress merge in the worktree by staging the
// resolved files and creating the merge commit from the in-progress merge
// message (MERGE_MSG). It is a no-op when no merge is in progress.
func (s *Service) CompleteMerge(ctx context.Context, repo, wt string) error {
	pre, admin, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		// No merge in progress.
		return nil
	}
	if _, err := s.runIn(ctx, repo, wt, pre, nil, addAllArgs...); err != nil {
		return err
	}
	_, err = s.runIn(ctx, repo, wt, pre, nil,
		"-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
		"commit", "--no-verify", "--no-edit")
	return err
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

// ArtifactPaths resolves the generated artifact paths for repo by running
// `node scripts/list-artifacts.mjs` in the repository root. A repository
// without that script has no artifact paths.
func (s *Service) ArtifactPaths(ctx context.Context, repo string) ([]string, error) {
	script := filepath.Join(repo, "scripts", "list-artifacts.mjs")
	if _, err := os.Stat(script); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "node", "scripts/list-artifacts.mjs")
	cmd.Dir = repo
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gitsvc: list artifacts: %w: %s", err, strings.TrimSpace(errb.String()))
	}
	var paths []string
	for _, line := range strings.Split(out.String(), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, filepath.ToSlash(line))
		}
	}
	return paths, nil
}

// AbortMerge ends a merge in progress in the worktree, if any. It ignores
// cancellation of ctx so a cancelled caller cannot leave MERGE_HEAD behind,
// and is a no-op when no merge is in progress.
func (s *Service) AbortMerge(ctx context.Context, repo, wt string) error {
	pre, admin, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return err
	}
	return s.abortMerge(ctx, repo, wt, pre, admin)
}

// ChangedFiles returns the paths changed between fromRef and toRef.
func (s *Service) ChangedFiles(ctx context.Context, repo, fromRef, toRef string) ([]string, error) {
	out, err := s.run(ctx, repo, "diff", "--name-only", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", fromRef, toRef)
	return splitPaths(out), err
}

// ChangedOnBranch returns the paths a branch changed since it left base, without what base got in the meantime.
func (s *Service) ChangedOnBranch(ctx context.Context, repo, base, branch string) ([]string, error) {
	out, err := s.run(ctx, repo, "diff", "--name-only", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", base+"..."+branch)
	return splitPaths(out), err
}

// FilesAt returns the paths of all files a commit holds.
func (s *Service) FilesAt(ctx context.Context, repo, ref string) ([]string, error) {
	out, err := s.run(ctx, repo, "ls-tree", "-r", "-z", "--name-only", "--full-tree", ref)
	return splitPaths(out), err
}

// splitPaths reads the paths git prints with -z.
func splitPaths(out string) []string {
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}
