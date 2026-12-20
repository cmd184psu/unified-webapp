package gitsvc

// The consolidation branch: the project's release branch is synced from its remote before a release, published to it after,
// and the branches a release made redundant are retired locally and on the remote.
//
// This is the only code in agentflow that talks to a remote. It is narrow on purpose:
//   - it touches only the release branch (fetch, fast-forward or merge locally, push without force) and the retirement of
//     branches agentflow itself created or adopted;
//   - the release branch is validated like any release target, so main, master and agentflow's own namespaces are refused;
//   - a push that the remote rejects is an error the caller handles by syncing again; there is never a force push;
//   - hooks, credential helpers and external protocols stay off. Only the transports a LAN git server needs are allowed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	// ErrPublishRejected means the remote refused a push because it moved ahead of the local release branch.
	ErrPublishRejected = errors.New("gitsvc: the remote rejected the push; it has commits the release branch lacks")
	// ErrPublishRefused means the remote refused the push for another reason (a hook, a checkout rule). Its message is kept.
	ErrPublishRefused = errors.New("gitsvc: the remote refused the push")
	// ErrRemoteUnreachable wraps a failure to talk to the remote (network, credentials, a missing remote).
	ErrRemoteUnreachable = errors.New("gitsvc: remote unreachable")
	// ErrNotMerged means a branch still holds commits the release branch does not contain.
	ErrNotMerged = errors.New("gitsvc: branch is not merged into the release branch")
)

const netTimeout = 90 * time.Second

var remoteRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateRemoteName accepts a plain remote name such as "origin". URLs are refused: the remote must be configured in the
// repository, so a project setting can never point agentflow at an address of its own choosing.
func ValidateRemoteName(name string) error {
	if !remoteRE.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") {
		return fmt.Errorf("%w: remote %q", ErrInvalidName, name)
	}
	return nil
}

// netConfig is baseConfig without the ssh lockout: the transports below need the user's ssh.
func netConfig() []string {
	out := make([]string, 0, len(baseConfig))
	for i := 0; i+1 < len(baseConfig); i += 2 {
		if baseConfig[i+1] == "core.sshCommand=false" {
			continue
		}
		out = append(out, baseConfig[i], baseConfig[i+1])
	}
	return out
}

// netEnv is gitEnv with the user's real home (for ~/.ssh) and the transports a publish needs. ssh never prompts.
func (s *Service) netEnv() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = s.dataDir
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LANG=C", "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
		"GIT_ALLOW_PROTOCOL=file:ssh:https",
		"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=20",
	}
	if v := os.Getenv("SSH_AUTH_SOCK"); v != "" {
		env = append(env, "SSH_AUTH_SOCK="+v)
	}
	return env
}

func (s *Service) netGit(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, netTimeout)
	defer cancel()
	return s.exec(ctx, netConfig(), s.netEnv(), repo, nil, nil, args)
}

func gitStderr(err error) string {
	var ge *GitError
	if errors.As(err, &ge) {
		return ge.Stderr
	}
	return err.Error()
}

// RemoteBranchTip is the commit the remote holds for branch, or "" when the remote has no such branch.
func (s *Service) RemoteBranchTip(ctx context.Context, repo, remote, branch string) (string, error) {
	if err := ValidateRemoteName(remote); err != nil {
		return "", err
	}
	if err := releaseName(branch); err != nil {
		return "", err
	}
	out, err := s.netGit(ctx, repo, "ls-remote", "--heads", "--", remote, "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(gitStderr(err)))
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "refs/heads/"+branch && peerObjectID(f[0]) {
			return f[0], nil
		}
	}
	return "", nil
}

// CheckRemote reports whether the remote answers, for the health view and a pilot's preflight.
func (s *Service) CheckRemote(ctx context.Context, repo, remote string) error {
	if err := ValidateRemoteName(remote); err != nil {
		return err
	}
	if _, err := s.netGit(ctx, repo, "ls-remote", "--heads", "--", remote); err != nil {
		return fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(gitStderr(err)))
	}
	return nil
}

func (s *Service) localTip(ctx context.Context, repo, branch string) (string, error) {
	out, err := s.releaseGit(ctx, repo, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		if releaseExit(err, 1) {
			return "", nil
		}
		return "", err
	}
	return out, nil
}

func (s *Service) isAncestor(ctx context.Context, repo, a, b string) (bool, error) {
	_, err := s.releaseGit(ctx, repo, nil, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if releaseExit(err, 1) {
		return false, nil
	}
	return false, err
}

func (s *Service) haveObject(ctx context.Context, repo, id string) bool {
	_, err := s.releaseGit(ctx, repo, nil, "cat-file", "-e", id+"^{commit}")
	return err == nil
}

// SyncResult says what SyncRelease did to the local release branch.
type SyncResult struct {
	// Action is none, created, fast-forward, merged, ahead (local has unpublished commits) or remote-missing.
	Action string `json:"action"`
	Local  string `json:"local,omitempty"`
	Remote string `json:"remote,omitempty"`
}

// moveBranch advances refs/heads/branch from old to next under the release reservation, which also refuses a branch that is
// checked out somewhere (moving it would leave that working tree stale).
func (s *Service) moveBranch(ctx context.Context, repo, branch, old, next string) (err error) {
	finish, err := s.reserveRelease(ctx, repo, branch, true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, finish()) }()
	_, err = s.releaseGit(ctx, repo, nil, "update-ref", "--no-deref", "refs/heads/"+branch, next, old)
	return err
}

// SyncRelease brings the remote's copy of the release branch into the local one: it creates the branch from the remote when
// absent, fast-forwards it when it is behind, and merges when the two diverged. A merge that conflicts returns
// ErrReleaseConflict and moves nothing. A remote without the branch is not an error: the first publish creates it.
func (s *Service) SyncRelease(ctx context.Context, repo, remote, branch string) (SyncResult, error) {
	var res SyncResult
	if err := ValidateReleaseBranch(branch); err != nil {
		return res, err
	}
	if err := ValidateRemoteName(remote); err != nil {
		return res, err
	}
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return res, err
	}
	defer unlock()
	remoteTip, err := s.RemoteBranchTip(ctx, repo, remote, branch)
	if err != nil {
		return res, err
	}
	local, err := s.localTip(ctx, repo, branch)
	if err != nil {
		return res, err
	}
	res.Local, res.Remote = local, remoteTip
	if remoteTip == "" {
		res.Action = "remote-missing"
		return res, nil
	}
	if _, err := s.netGit(ctx, repo, "fetch", "--no-tags", "--no-write-fetch-head", "--", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err != nil {
		return res, fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(gitStderr(err)))
	}
	switch {
	case local == "":
		if _, err := s.releaseGit(ctx, repo, nil, "update-ref", "--no-deref", "refs/heads/"+branch, remoteTip, ""); err != nil {
			return res, err
		}
		res.Action, res.Local = "created", remoteTip
		return res, nil
	case local == remoteTip:
		res.Action = "none"
		return res, nil
	}
	if ok, err := s.isAncestor(ctx, repo, remoteTip, local); err != nil {
		return res, err
	} else if ok {
		res.Action = "ahead"
		return res, nil
	}
	if ok, err := s.isAncestor(ctx, repo, local, remoteTip); err != nil {
		return res, err
	} else if ok {
		// A working copy with the branch checked out is advanced the way a pull would be.
		if path, err := s.humanCheckout(ctx, repo, branch); err != nil {
			return res, err
		} else if path != "" {
			if err := s.fastForwardCheckedOut(ctx, repo, path, local, remoteTip); err != nil {
				return res, err
			}
		} else if err := s.moveBranch(ctx, repo, branch, local, remoteTip); err != nil {
			return res, err
		}
		res.Action, res.Local = "fast-forward", remoteTip
		return res, nil
	}
	merged, err := s.releaseCommit(ctx, repo, branch, remote+"/"+branch, ReleaseCandidate{Base: local, Source: remoteTip})
	if err != nil {
		return res, err
	}
	if err := s.moveBranch(ctx, repo, branch, local, merged); err != nil {
		return res, err
	}
	res.Action, res.Local = "merged", merged
	return res, nil
}

// PublishRelease pushes the local release branch to the remote without force. A remote that moved ahead rejects it with
// ErrPublishRejected; the caller syncs and tries again.
func (s *Service) PublishRelease(ctx context.Context, repo, remote, branch string) (string, error) {
	if err := ValidateReleaseBranch(branch); err != nil {
		return "", err
	}
	if err := ValidateRemoteName(remote); err != nil {
		return "", err
	}
	tip, err := s.localTip(ctx, repo, branch)
	if err != nil {
		return "", err
	}
	if tip == "" {
		return "", fmt.Errorf("gitsvc: release branch %q does not exist", branch)
	}
	_, err = s.netGit(ctx, repo, "push", "--no-verify", "--no-follow-tags", "--", remote, tip+":refs/heads/"+branch)
	if err != nil {
		msg := gitStderr(err)
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "non-fast-forward") || strings.Contains(lower, "fetch first") {
			return tip, fmt.Errorf("%w: %s", ErrPublishRejected, strings.TrimSpace(msg))
		}
		if strings.Contains(lower, "rejected") || strings.Contains(lower, "denied") {
			return tip, fmt.Errorf("%w: %s", ErrPublishRefused, strings.TrimSpace(msg))
		}
		return tip, fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(msg))
	}
	return tip, nil
}

// Retired lists what RetireMerged did. Skipped maps a branch to why it was left alone.
type Retired struct {
	Local   []string          `json:"local,omitempty"`
	Remote  []string          `json:"remote,omitempty"`
	Skipped map[string]string `json:"skipped,omitempty"`
}

func retirable(name, release string) error {
	if err := releaseName(name); err != nil {
		return err
	}
	if name == release {
		return ErrForbiddenRef
	}
	root, _, _ := strings.Cut(strings.ToLower(name), "/")
	switch root {
	case "main", "master", "head", "refs", "remotes", "dev":
		return ErrForbiddenRef
	}
	return nil
}

// RetireMerged deletes branches the release branch already contains: the local branch, and the remote's copy when remote is
// set. It deletes only branches agentflow created or adopted, only when every commit on them is in the release branch, and
// the remote copy only once the remote's release branch holds that same release commit (so nothing is deleted before it
// is safe upstream). A branch that fails any check is left alone and listed in Skipped.
func (s *Service) RetireMerged(ctx context.Context, repo, release, remote string, branches []string) (Retired, error) {
	out := Retired{Skipped: map[string]string{}}
	if err := ValidateReleaseBranch(release); err != nil {
		return out, err
	}
	if remote != "" {
		if err := ValidateRemoteName(remote); err != nil {
			return out, err
		}
	}
	relTip, err := s.localTip(ctx, repo, release)
	if err != nil || relTip == "" {
		return out, fmt.Errorf("gitsvc: release branch %q is unavailable: %v", release, err)
	}
	published := false
	if remote != "" {
		if rt, err := s.RemoteBranchTip(ctx, repo, remote, release); err == nil && rt != "" {
			if rt == relTip {
				published = true
			} else if s.haveObject(ctx, repo, rt) {
				published, _ = s.isAncestor(ctx, repo, relTip, rt)
			}
		}
	}
	seen := map[string]bool{}
	sort.Strings(branches)
	for _, b := range branches {
		if seen[b] {
			continue
		}
		seen[b] = true
		if err := retirable(b, release); err != nil {
			out.Skipped[b] = "protected or invalid name"
			continue
		}
		if !s.owned(ctx, repo, b) {
			out.Skipped[b] = "not created or adopted by agentflow"
			continue
		}
		tip, err := s.localTip(ctx, repo, b)
		if err != nil {
			out.Skipped[b] = err.Error()
			continue
		}
		if tip != "" {
			if ok, err := s.isAncestor(ctx, repo, tip, relTip); err != nil || !ok {
				out.Skipped[b] = "not merged into " + release
				continue
			}
			if err := s.DeleteBranch(ctx, repo, b); err != nil {
				out.Skipped[b] = "kept: " + strings.TrimSpace(err.Error())
				continue
			}
			out.Local = append(out.Local, b)
		}
		if remote == "" {
			continue
		}
		rt, err := s.RemoteBranchTip(ctx, repo, remote, b)
		if err != nil {
			out.Skipped["remote:"+b] = err.Error()
			continue
		}
		if rt == "" {
			continue
		}
		if !published {
			out.Skipped["remote:"+b] = "kept: " + release + " is not published to " + remote + " yet"
			continue
		}
		if !s.haveObject(ctx, repo, rt) {
			out.Skipped["remote:"+b] = "kept: the remote holds commits this clone has not fetched"
			continue
		}
		if ok, err := s.isAncestor(ctx, repo, rt, relTip); err != nil || !ok {
			out.Skipped["remote:"+b] = "kept: the remote branch has commits " + release + " lacks"
			continue
		}
		if _, err := s.netGit(ctx, repo, "push", "--no-verify", "--", remote, ":refs/heads/"+b); err != nil {
			out.Skipped["remote:"+b] = "kept: " + strings.TrimSpace(gitStderr(err))
			continue
		}
		out.Remote = append(out.Remote, b)
	}
	if len(out.Skipped) == 0 {
		out.Skipped = nil
	}
	return out, nil
}

// BranchesWithPrefix lists local branches under refs/heads/<prefix>.
func (s *Service) BranchesWithPrefix(ctx context.Context, repo, prefix string) ([]string, error) {
	out, err := s.releaseGit(ctx, repo, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+prefix)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names, nil
}

// AdoptBranch makes an existing branch the engine's to work on and, later, to retire: it records agentflow's ownership of it.
// A branch missing locally is fetched from remote when one is named. The release branch, main, master and the checked-out
// branch are refused. It returns the branch tip.
func (s *Service) AdoptBranch(ctx context.Context, repo, branch, remote string) (string, error) {
	if err := retirable(branch, ""); err != nil || !overrideRE.MatchString(branch) || strings.Contains(branch, "@{") {
		return "", fmt.Errorf("%w: branch %q", ErrForbiddenRef, branch)
	}
	canon, err := s.run(ctx, repo, "check-ref-format", "--branch", branch)
	if err != nil || canon != branch {
		return "", fmt.Errorf("%w: branch %q", ErrInvalidName, branch)
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if h, err := s.Head(ctx, repo); err == nil && h.Branch == branch {
		return "", fmt.Errorf("%w: %q is checked out", ErrForbiddenRef, branch)
	}
	tip, err := s.localTip(ctx, repo, branch)
	if err != nil {
		return "", err
	}
	if tip == "" {
		if remote == "" {
			return "", fmt.Errorf("gitsvc: branch %q does not exist", branch)
		}
		if err := ValidateRemoteName(remote); err != nil {
			return "", err
		}
		rt, err := s.RemoteBranchTip(ctx, repo, remote, branch)
		if err != nil {
			return "", err
		}
		if rt == "" {
			return "", fmt.Errorf("gitsvc: branch %q exists neither here nor on %s", branch, remote)
		}
		if _, err := s.netGit(ctx, repo, "fetch", "--no-tags", "--no-write-fetch-head", "--", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err != nil {
			return "", fmt.Errorf("%w: %s", ErrRemoteUnreachable, strings.TrimSpace(gitStderr(err)))
		}
		if _, err := s.releaseGit(ctx, repo, nil, "update-ref", "--no-deref", "refs/heads/"+branch, rt, ""); err != nil {
			return "", err
		}
		tip = rt
	}
	if _, err := s.releaseGit(ctx, repo, nil, "update-ref", ownerRef(branch), tip); err != nil {
		return "", err
	}
	if _, err := s.releaseGit(ctx, repo, nil, "update-ref", adoptedRef(branch), tip); err != nil {
		return "", err
	}
	return tip, nil
}

func adoptedRef(branch string) string { return "refs/agentflow/adopted/" + branch }

// IsAdopted reports whether branch is somebody's branch that agentflow was asked to work on. Abandoning the effort must give
// it back, not delete it: only a merge into the release branch retires an adopted branch.
func (s *Service) IsAdopted(ctx context.Context, repo, branch string) bool {
	return s.refExists(ctx, repo, adoptedRef(branch))
}

// ReleaseAdoption gives an adopted branch back: agentflow forgets it owned the branch and leaves the branch itself alone.
func (s *Service) ReleaseAdoption(ctx context.Context, repo, branch string) error {
	for _, ref := range []string{adoptedRef(branch), ownerRef(branch)} {
		if s.refExists(ctx, repo, ref) {
			if _, err := s.releaseGit(ctx, repo, nil, "update-ref", "-d", ref); err != nil {
				return err
			}
		}
	}
	return nil
}
