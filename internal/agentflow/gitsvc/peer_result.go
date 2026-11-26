package gitsvc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const PeerResultBundleRef = "refs/agentflow-peer/result"

var ErrPeerResult = errors.New("gitsvc: invalid peer result")

func peerObjectID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

func peerResultRef(id string) (string, error) {
	if len(id) != 32 || strings.ToLower(id) != id {
		return "", ErrPeerResult
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", ErrPeerResult
	}
	return "refs/agentflow-peer/results/" + id, nil
}

func (s *Service) peerRepoLock(ctx context.Context, repo string) (func(), error) {
	m := s.repoMutex(ctx, repo)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if m.TryLock() {
			return m.Unlock, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

// CreatePeerResultBundle exports one exact object and a pinned prerequisite.
// It does not use a remote, publish a head, or include unrelated refs.
func (s *Service) CreatePeerResultBundle(ctx context.Context, repo, file, commit, base string) error {
	if !filepath.IsAbs(file) || !peerObjectID(commit) || !peerObjectID(base) || base == commit {
		return ErrPeerResult
	}
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.peerAncestry(ctx, repo, base, commit); err != nil {
		return err
	}
	if _, err := s.run(ctx, repo, "update-ref", PeerResultBundleRef, commit); err != nil {
		return err
	}
	defer s.run(context.WithoutCancel(ctx), repo, "update-ref", "-d", PeerResultBundleRef, commit)
	_, err = s.run(ctx, repo, "bundle", "create", file, PeerResultBundleRef, "^"+base)
	return err
}

// ImportPeerResult reuses an identical quarantined object and refuses to
// change its ref. Only one named ref may be transmitted. The bundle can only
// supply objects for this exact result and never updates a local branch.
func (s *Service) ImportPeerResult(ctx context.Context, repo, file, id, commit, base string, ancestors []string, check func([]byte) error) error {
	ref, err := peerResultRef(id)
	if err != nil || !filepath.IsAbs(file) || !peerObjectID(commit) || !peerObjectID(base) {
		return ErrPeerResult
	}
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return ErrPeerResult
	}
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	head, err := s.run(ctx, repo, "bundle", "list-heads", file)
	if err != nil || head != commit+" "+PeerResultBundleRef {
		return ErrPeerResult
	}
	old, err := s.resolveCommit(ctx, repo, ref)
	if err == nil && old != commit {
		return ErrPeerResult
	}
	inspectRepo := repo
	if err != nil {
		dir, err := os.MkdirTemp(filepath.Dir(file), ".objects-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if _, err := s.run(ctx, repo, "clone", "--bare", "--shared", "--no-tags", "--", repo, dir); err != nil {
			return errors.Join(ErrPeerResult, err)
		}
		if _, err := s.run(ctx, dir, "-c", "fetch.fsckObjects=true", "fetch", "--no-tags",
			"--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance", file,
			PeerResultBundleRef+":"+PeerResultBundleRef); err != nil {
			return errors.Join(ErrPeerResult, err)
		}
		inspectRepo = dir
	}
	if err := s.peerAncestry(ctx, inspectRepo, base, commit); err != nil {
		return err
	}
	for _, ancestor := range ancestors {
		if !peerObjectID(ancestor) || s.peerAncestry(ctx, inspectRepo, base, ancestor) != nil || s.peerAncestry(ctx, inspectRepo, ancestor, commit) != nil {
			return ErrPeerResult
		}
	}
	if check != nil {
		if err := s.ScanPeerResultObjects(ctx, inspectRepo, base, commit, check); err != nil {
			return err
		}
	}
	if old == commit {
		return nil
	}
	if _, err := s.run(ctx, repo, "-c", "fetch.fsckObjects=true", "fetch", "--no-tags", "--no-write-fetch-head",
		"--no-recurse-submodules", "--no-auto-maintenance", inspectRepo, commit); err != nil {
		return errors.Join(ErrPeerResult, err)
	}
	_, err = s.run(ctx, repo, "update-ref", ref, commit, strings.Repeat("0", len(commit)))
	return err
}

func (s *Service) peerAncestry(ctx context.Context, repo, base, commit string) error {
	_, err := s.run(ctx, repo, "merge-base", "--is-ancestor", base, commit)
	if err != nil {
		return errors.Join(ErrPeerResult, err)
	}
	return nil
}

// PeerResultPaths validates changed Git objects before the owner checks out
// or integrates the imported result.
func (s *Service) PeerResultPaths(ctx context.Context, repo, id, base, commit string) ([]string, error) {
	ref, err := peerResultRef(id)
	if err != nil || !peerObjectID(base) || !peerObjectID(commit) {
		return nil, ErrPeerResult
	}
	got, err := s.resolveCommit(ctx, repo, ref)
	if err != nil || got != commit {
		return nil, ErrPeerResult
	}
	if err := s.peerAncestry(ctx, repo, base, commit); err != nil {
		return nil, err
	}
	out, err := s.run(ctx, repo, "diff", "--raw", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", base, commit, "--")
	if err != nil || out == "" {
		return nil, err
	}
	parts := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(parts)%2 != 0 {
		return nil, ErrPeerResult
	}
	paths := make([]string, 0, len(parts)/2)
	for i := 0; i < len(parts); i += 2 {
		fields := strings.Fields(parts[i])
		path := parts[i+1]
		if len(fields) != 5 || !fs.ValidPath(path) || path == "." || strings.Contains(path, "\\") ||
			(fields[1] != "000000" && fields[1] != "100644" && fields[1] != "100755") {
			return nil, ErrPeerResult
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// MergePeerResult uses the same worktree, lock, conflict cleanup and merge
// command as a normal local task. The peer hash is already quarantined.
func (s *Service) MergePeerResult(ctx context.Context, repo, wt, branch, id, commit string) (string, error) {
	ref, err := peerResultRef(id)
	if err != nil || !peerObjectID(commit) {
		return "", ErrPeerResult
	}
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return "", err
	}
	defer unlock()
	got, err := s.resolveCommit(ctx, repo, ref)
	if err != nil || got != commit {
		return "", ErrPeerResult
	}
	return s.mergeCommit(ctx, repo, wt, branch, "peer result "+id, commit)
}

func (s *Service) PeerResultIntegrated(ctx context.Context, repo, remote, merged string) error {
	if !peerObjectID(remote) || !peerObjectID(merged) {
		return fmt.Errorf("%w: expected pinned integration", ErrPeerResult)
	}
	return s.peerAncestry(ctx, repo, remote, merged)
}

// HeadOfBranch resolves a local managed branch without touching its worktree.
func (s *Service) HeadOfBranch(ctx context.Context, repo, branch string) (string, error) {
	return s.branchCommit(ctx, repo, branch)
}

// ScanPeerResultObjects inspects the new reachable object bodies, including
// compressed blobs and commit messages, before a result can leave a node or
// move out of a disposable receiving repository.
func (s *Service) ScanPeerResultObjects(ctx context.Context, repo, base, commit string, check func([]byte) error) error {
	if !peerObjectID(base) || !peerObjectID(commit) || check == nil {
		return ErrPeerResult
	}
	objects, err := s.run(ctx, repo, "rev-list", "--objects", "--no-object-names", commit, "^"+base, "--")
	if err != nil || objects == "" {
		return err
	}
	ids := strings.Split(objects, "\n")
	if len(ids) > 4096 {
		return ErrPeerResult
	}
	input := []byte(objects + "\n")
	headers, err := s.runIn(ctx, repo, repo, nil, input, "cat-file", "--batch-check")
	if err != nil {
		return err
	}
	sizes := make([]int, 0, len(ids))
	total := 0
	for i, header := range strings.Split(headers, "\n") {
		fields := strings.Fields(header)
		if i >= len(ids) || len(fields) != 3 || fields[0] != ids[i] {
			return ErrPeerResult
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size > 8<<20 || total+size > 64<<20 {
			return ErrPeerResult
		}
		sizes = append(sizes, size)
		total += size
	}
	if len(sizes) != len(ids) {
		return ErrPeerResult
	}
	body, err := s.runIn(ctx, repo, repo, nil, input, "cat-file", "--batch")
	if err != nil {
		return err
	}
	for i, size := range sizes {
		header, rest, ok := strings.Cut(body, "\n")
		if !ok || !strings.HasPrefix(header, ids[i]+" ") {
			return ErrPeerResult
		}
		// The normal Git wrapper trims terminal newlines. Only the
		// final body's trailing newlines may be absent.
		if len(rest) < size {
			if i != len(sizes)-1 {
				return ErrPeerResult
			}
			return check([]byte(rest))
		}
		if err := check([]byte(rest[:size])); err != nil {
			return err
		}
		body = strings.TrimPrefix(rest[size:], "\n")
	}
	return nil
}

// PinUnchangedPeerResult records a no-op result whose complete object is
// already the owner's pinned base. It needs no transfer of repository history.
func (s *Service) PinUnchangedPeerResult(ctx context.Context, repo, id, base string) error {
	ref, err := peerResultRef(id)
	if err != nil || !peerObjectID(base) {
		return ErrPeerResult
	}
	unlock, err := s.peerRepoLock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	if got, err := s.resolveCommit(ctx, repo, base); err != nil || got != base {
		return ErrPeerResult
	}
	if existing, err := s.resolveCommit(ctx, repo, ref); err == nil {
		if existing != base {
			return ErrPeerResult
		}
		return nil
	}
	_, err = s.run(ctx, repo, "update-ref", ref, base, strings.Repeat("0", len(base)))
	return err
}
