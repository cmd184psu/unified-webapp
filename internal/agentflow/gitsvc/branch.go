package gitsvc

import "context"

// EnsureBranch makes a branch when the repository does not have it: from the remote's branch of that name,
// else from what is checked out. No working tree is touched.
func (s *Service) EnsureBranch(ctx context.Context, repo, branch string) error {
	if err := ValidateReleaseBranch(branch); err != nil {
		return err
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if s.branchExists(ctx, repo, branch) {
		return nil
	}
	commit, err := s.BranchTip(ctx, repo, branch)
	if err != nil {
		if commit, err = s.BranchTip(ctx, repo, ""); err != nil {
			return err
		}
	}
	_, err = s.run(ctx, repo, "branch", "--no-track", "--end-of-options", branch, commit)
	return err
}
