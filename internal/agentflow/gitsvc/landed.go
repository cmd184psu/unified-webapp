package gitsvc

import (
	"context"
	"fmt"
	"strings"
)

// HasLanded reports whether commit is part of branch: the remote's branch when remote is set, else the local
// one. A branch that does not exist contains nothing.
func (s *Service) HasLanded(ctx context.Context, repo, remote, branch, commit string) (bool, error) {
	if remote == "" {
		tip, err := s.localTip(ctx, repo, branch)
		if err != nil || tip == "" {
			return false, err
		}
		return s.isAncestor(ctx, repo, commit, tip)
	}
	tip, err := s.RemoteBranchTip(ctx, repo, remote, branch)
	if err != nil || tip == "" {
		return false, err
	}
	if _, err := s.netGit(ctx, repo, "fetch", "--no-tags", "--no-write-fetch-head", "--", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err != nil {
		return false, fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(gitStderr(err)))
	}
	return s.isAncestor(ctx, repo, commit, tip)
}
