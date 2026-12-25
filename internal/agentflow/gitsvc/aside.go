package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"slices"
)

// asideRefs hold commits that belong to no branch, so that git keeps them while they are needed.
const asideRefs = "refs/agentflow/aside/"

// ownIndex runs git on a worktree with an index of its own: the worktree's index and its branch stay as they are.
type ownIndex struct {
	s              *Service
	args, env, pre []string
	wt, dir        string
}

func (s *Service) newOwnIndex(ctx context.Context, repo, wt string) (*ownIndex, error) {
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, err
	}
	h, err := s.Hardened(ctx, repo)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.dataDir, "index-")
	if err != nil {
		return nil, err
	}
	env := append(slices.Clone(h.Env), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
	return &ownIndex{s: s, args: h.Args, env: env, pre: pre, wt: wt, dir: dir}, nil
}

func (x *ownIndex) run(ctx context.Context, args ...string) (string, error) {
	return x.s.exec(ctx, x.args, x.env, x.wt, x.pre, nil, args)
}

func (x *ownIndex) close() { os.RemoveAll(x.dir) }

// stageOnto fills the index with a commit and everything the worktree holds beyond it.
func (x *ownIndex) stageOnto(ctx context.Context, commit string) error {
	if _, err := x.run(ctx, "read-tree", commit); err != nil {
		return err
	}
	_, err := x.run(ctx, addAllArgs...)
	return err
}

// CommitAside makes a commit of what a worktree holds now, on top of its HEAD. No branch moves; DropAside lets the
// commit go again.
func (s *Service) CommitAside(ctx context.Context, repo, wt string) (string, error) {
	x, err := s.newOwnIndex(ctx, repo, wt)
	if err != nil {
		return "", err
	}
	defer x.close()
	if err := x.stageOnto(ctx, "HEAD"); err != nil {
		return "", err
	}
	tree, err := x.run(ctx, "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := x.run(ctx, "-c", "user.name="+engineName, "-c", "user.email="+engineEmail,
		"commit-tree", tree, "-p", "HEAD", "-m", "work to be checked")
	if err != nil {
		return "", err
	}
	_, err = x.run(ctx, "update-ref", asideRefs+commit, commit)
	return commit, err
}

// DropAside lets a commit of CommitAside go.
func (s *Service) DropAside(ctx context.Context, repo, commit string) error {
	h, err := s.Hardened(ctx, repo)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, h.Args, h.Env, repo, nil, nil, []string{"update-ref", "-d", asideRefs + commit})
	return err
}

// LayDown makes a worktree's files those of a commit, whatever the worktree holds now. Its branch and its index stay.
func (s *Service) LayDown(ctx context.Context, repo, wt, commit string) error {
	x, err := s.newOwnIndex(ctx, repo, wt)
	if err != nil {
		return err
	}
	defer x.close()
	if err := x.stageOnto(ctx, "HEAD"); err != nil {
		return err
	}
	tree, err := x.run(ctx, "write-tree")
	if err != nil {
		return err
	}
	_, err = x.run(ctx, "read-tree", "-u", "-m", tree, commit)
	return err
}
