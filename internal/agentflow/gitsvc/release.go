package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	ErrReleaseConflict   = ErrConflict
	ErrReleaseStale      = errors.New("gitsvc: release candidate or branch changed")
	ErrReleaseCheckedOut = errors.New("gitsvc: release branch is checked out or busy")
	// ErrReleaseCheckoutUnclean is ErrReleaseCheckedOut with a reason: the release branch is checked out in a
	// working copy that cannot be fast-forwarded without risking someone's work.
	ErrReleaseCheckoutUnclean = fmt.Errorf("%w: its checkout is not clean", ErrReleaseCheckedOut)
)

// ReleaseCandidate pins the two branch tips and the exact resulting commit.
type ReleaseCandidate struct {
	Base   string `json:"base"`
	Source string `json:"source"`
	Commit string `json:"commit"`
}

func releaseName(branch string) error {
	if err := overrideCheck(branch); err != nil {
		return err
	}
	for _, p := range strings.Split(branch, "/") {
		if p == "" || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".") || strings.HasSuffix(strings.ToLower(p), ".lock") {
			return ErrInvalidName
		}
	}
	return nil
}

// ValidateReleaseBranch accepts plain local delivery branches only.
func ValidateReleaseBranch(branch string) error {
	if err := releaseName(branch); err != nil {
		return err
	}
	root, _, _ := strings.Cut(strings.ToLower(branch), "/")
	switch root {
	case "main", "master", "head", "refs", "agentflow", "agentflow-task", "agentflow-peer", "remotes":
		return fmt.Errorf("%w: protected release branch %q", ErrForbiddenRef, branch)
	}
	return nil
}

// Release operations must also stay local in a partial clone with missing
// promisor objects. Git's ordinary implicit fetching is disabled here.
func (s *Service) releaseGit(ctx context.Context, repo string, input []byte, args ...string) (string, error) {
	h, err := s.Hardened(ctx, repo)
	if err != nil {
		return "", err
	}
	env := append(h.Env, "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
	return s.exec(ctx, h.Args, env, repo, nil, input, args)
}

func (s *Service) releaseOwned(ctx context.Context, repo, branch string) (bool, error) {
	if ownedBranch(branch) {
		return true, nil
	}
	_, err := s.releaseGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", ownerRef(branch))
	if releaseExit(err, 1) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) releaseBranches(ctx context.Context, repo, target, source string) (ReleaseCandidate, error) {
	var c ReleaseCandidate
	if err := ValidateReleaseBranch(target); err != nil {
		return c, err
	}
	if err := releaseName(source); err != nil {
		return c, err
	}
	replacements, err := s.releaseGit(ctx, repo, nil, "for-each-ref", "--count=1", "--format=%(refname)", "refs/replace/")
	if err != nil {
		return c, err
	}
	if replacements != "" {
		return c, fmt.Errorf("%w: release requires original objects, repository has replacement refs", ErrForbiddenRef)
	}
	targetOwned, err := s.releaseOwned(ctx, repo, target)
	if err != nil {
		return c, err
	}
	sourceOwned, err := s.releaseOwned(ctx, repo, source)
	if err != nil {
		return c, err
	}
	if strings.EqualFold(target, source) || targetOwned || strings.HasPrefix(source, "agentflow-task/") || strings.HasPrefix(source, "af-task/") || !sourceOwned {
		return c, ErrForbiddenRef
	}
	for _, br := range []string{target, source} {
		_, err := s.releaseGit(ctx, repo, nil, "symbolic-ref", "-q", "refs/heads/"+br)
		if err == nil {
			return c, ErrForbiddenRef
		}
		if !releaseExit(err, 1) {
			return c, err
		}
	}
	c.Base, err = s.releaseGit(ctx, repo, nil, "show-ref", "--verify", "--hash", "refs/heads/"+target)
	if err != nil {
		return c, err
	}
	c.Source, err = s.releaseGit(ctx, repo, nil, "show-ref", "--verify", "--hash", "refs/heads/"+source)
	return c, err
}

func releaseExit(err error, code int) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == code
}

// ReleaseConflictError says which files the release branch and the build changed differently, and the commit of the
// release branch that was tried.
type ReleaseConflictError struct {
	Base  string
	Files []string
}

func (e *ReleaseConflictError) Error() string {
	return "gitsvc: the release branch conflicts in " + strings.Join(e.Files, ", ")
}

func (e *ReleaseConflictError) Is(target error) bool { return target == ErrReleaseConflict }

// releaseConflict reads the files from what merge-tree printed: the tree first, then each file in conflict.
func releaseConflict(base string, err error) error {
	var ge *GitError
	if !errors.As(err, &ge) {
		return ErrReleaseConflict
	}
	out := splitPaths(ge.Stdout)
	if len(out) < 2 {
		return ErrReleaseConflict
	}
	return &ReleaseConflictError{Base: base, Files: out[1:]}
}

// releaseCommit uses the repository's object database but none of its config,
// attributes overrides, replacement refs, merge drivers, hooks or signing settings.
func (s *Service) releaseCommit(ctx context.Context, repo, branch, source string, c ReleaseCandidate) (string, error) {
	objects, err := s.raw(ctx, repo, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return "", err
	}
	format, err := s.raw(ctx, repo, "rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	if format != "sha1" && format != "sha256" {
		return "", fmt.Errorf("gitsvc: unsupported object format %q", format)
	}
	tmp, err := os.MkdirTemp("", "agentflow-release-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if _, err = s.raw(ctx, tmp, "init", "--bare", "--template=", "--object-format="+format, "."); err != nil {
		return "", err
	}
	env := append(s.gitEnv(), "GIT_OBJECT_DIRECTORY="+objects, "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_AUTHOR_NAME=Agentflow", "GIT_AUTHOR_EMAIL=agentflow@localhost", "GIT_COMMITTER_NAME=Agentflow", "GIT_COMMITTER_EMAIL=agentflow@localhost")
	run := func(args ...string) (string, error) { return s.exec(ctx, baseConfig, env, tmp, nil, nil, args) }
	if _, err := run("merge-base", "--is-ancestor", c.Source, c.Base); err == nil {
		return c.Base, nil
	} else if !releaseExit(err, 1) {
		return "", err
	}
	out, err := run("merge-tree", "--write-tree", "--no-messages", "--name-only", "-z", c.Base, c.Source)
	if releaseExit(err, 1) {
		return "", releaseConflict(c.Base, err)
	}
	if err != nil {
		return "", err
	}
	tree := strings.TrimRight(out, "\x00")
	if !peerObjectID(tree) {
		return "", errors.New("gitsvc: invalid release merge tree")
	}
	stamp, err := run("show", "-s", "--format=%ct", c.Source)
	if err != nil {
		return "", err
	}
	env = append(env, "GIT_AUTHOR_DATE=@"+stamp+" +0000", "GIT_COMMITTER_DATE=@"+stamp+" +0000")
	return run("commit-tree", tree, "-p", c.Base, "-p", c.Source, "-m", "Merge "+source+" into "+branch)
}

// PrepareRelease writes only objects. Neither named branch nor any worktree moves.
func (s *Service) PrepareRelease(ctx context.Context, repo, branch, sourceBranch string) (ReleaseCandidate, error) {
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return ReleaseCandidate{}, err
	}
	defer unlock()
	c, err := s.releaseBranches(ctx, repo, branch, sourceBranch)
	if err != nil {
		return ReleaseCandidate{}, err
	}
	c.Commit, err = s.releaseCommit(ctx, repo, branch, sourceBranch, c)
	if err != nil {
		return ReleaseCandidate{}, err
	}
	return c, nil
}

// AdvanceRelease reserves the checkout using Git's worktree rules before updating
// the release and verifying its source in one reference transaction.
func (s *Service) AdvanceRelease(ctx context.Context, repo, branch, sourceBranch string, c ReleaseCandidate) (result error) {
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	live, err := s.releaseBranches(ctx, repo, branch, sourceBranch)
	if err != nil {
		return err
	}
	if !peerObjectID(c.Base) || !peerObjectID(c.Source) || !peerObjectID(c.Commit) || live.Source != c.Source || (live.Base != c.Base && live.Base != c.Commit) {
		return ErrReleaseStale
	}
	want, err := s.releaseCommit(ctx, repo, branch, sourceBranch, c)
	if err != nil {
		return err
	}
	if want != c.Commit {
		return ErrReleaseStale
	}
	target := "refs/heads/" + branch
	update := "verify " + target + " " + c.Commit
	moving := live.Base != c.Commit
	if moving {
		// The release branch may be the one the humans have checked out. Advance it in that working copy, as a
		// pull would, rather than refusing.
		if path, err := s.humanCheckout(ctx, repo, branch); err != nil {
			return err
		} else if path != "" {
			return s.advanceCheckedOut(ctx, repo, path, branch, sourceBranch, c)
		}
	}
	finish, err := s.reserveRelease(ctx, repo, branch, moving)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, finish()) }()
	if moving {
		update = "update " + target + " " + c.Commit + " " + c.Base
	}
	tx := "start\noption no-deref\nverify refs/heads/" + sourceBranch + " " + c.Source + "\noption no-deref\n" + update + "\nprepare\ncommit\n"
	_, err = s.releaseGit(ctx, repo, []byte(tx), "update-ref", "--stdin")
	if err != nil {
		return errors.Join(ErrReleaseStale, err)
	}
	return nil
}

// An adopted reviewer retains its original stage directory. Reuse it only
// when the worktree and both directions of Git's registration still match.
func (s *Service) reuseReleaseCheckout(ctx context.Context, repo, path, commit string) (Worktree, error) {
	dir, err := s.releaseAdmin(ctx, repo, path)
	if err != nil {
		return Worktree{}, err
	}
	run := func(args ...string) (string, error) {
		pre := []string{"--git-dir=" + dir, "--work-tree=" + path}
		return s.releaseGit(ctx, repo, nil, append(pre, args...)...)
	}
	if _, err = run("symbolic-ref", "-q", "HEAD"); err == nil {
		return Worktree{}, ErrReleaseStale
	} else if !releaseExit(err, 1) {
		return Worktree{}, err
	}
	oid, err := run("rev-parse", "--verify", "HEAD")
	if err != nil {
		return Worktree{}, err
	}
	if oid != commit {
		return Worktree{}, ErrReleaseStale
	}
	// Skip-worktree and assume-unchanged entries can conceal modified bytes
	// from status. An ordinary detached release checkout has neither flag.
	entries, err := run("ls-files", "-v", "-z")
	if err != nil {
		return Worktree{}, err
	}
	for _, entry := range strings.Split(entries, "\x00") {
		if entry != "" && !strings.HasPrefix(entry, "H ") {
			return Worktree{}, ErrReleaseStale
		}
	}
	status, err := run("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return Worktree{}, err
	}
	if status != "" {
		return Worktree{}, ErrReleaseStale
	}
	return Worktree{Path: path, Commit: commit}, nil
}

func (s *Service) releaseAdmin(ctx context.Context, repo, path string) (string, error) {
	dir, err := s.AdminGitDir(ctx, repo, path)
	if err != nil {
		return "", err
	}
	marker, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimSuffix(string(marker), "\n"), "gitdir: ")
	if !ok {
		return "", ErrTamperedWorktree
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(path, target)
	}
	if resolve(target) != resolve(dir) {
		return "", ErrTamperedWorktree
	}
	return dir, nil
}
