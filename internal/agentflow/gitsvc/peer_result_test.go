package gitsvc

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPeerResultTwoReposReplayAndConflict(t *testing.T) {
	owner := newRepo(t)
	root := t.TempDir()
	remote := filepath.Join(t.TempDir(), "remote")
	tgit(t, root, "clone", "--no-local", "--", owner, remote)
	base := tgit(t, owner, "rev-parse", "HEAD")
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, remote, "a.txt", "peer\n")
	tgit(t, remote, "add", "a.txt")
	tgit(t, remote, "commit", "-qm", "remote change")
	result := tgit(t, remote, "rev-parse", "HEAD")
	bundle := filepath.Join(t.TempDir(), "result.bundle")
	if err := s.CreatePeerResultBundle(bg, remote, bundle, result, base); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("1", 32)
	for range 2 {
		if err := s.ImportPeerResult(bg, owner, bundle, id, result, base, []string{result}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ImportPeerResult(bg, owner, bundle, id, base, base, nil, nil); !errors.Is(err, ErrPeerResult) {
		t.Fatalf("wrong commit accepted: %v", err)
	}
	main := treeState(t, owner)
	paths, err := s.PeerResultPaths(bg, owner, id, base, result)
	if err != nil || len(paths) != 1 || paths[0] != "a.txt" {
		t.Fatalf("changed paths: %v, %v", paths, err)
	}
	branch, err := s.EnsureIntegrationBranch(bg, owner, "effort-1", base, "")
	if err != nil {
		t.Fatal(err)
	}
	wt, err := s.AddIntegrationWorktree(bg, owner, "local", "effort-1", branch)
	if err != nil {
		t.Fatal(err)
	}
	write(t, wt.Path, "a.txt", "owner change\n")
	tgit(t, wt.Path, "add", "a.txt")
	tgit(t, wt.Path, "commit", "-qm", "owner diverged")
	before := tgit(t, wt.Path, "rev-parse", "HEAD")
	if _, err := s.MergePeerResult(bg, owner, wt.Path, branch, id, result); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict: %v", err)
	}
	if tgit(t, wt.Path, "rev-parse", "HEAD") != before || tgit(t, wt.Path, "status", "--porcelain") != "" {
		t.Fatal("conflict changed integration")
	}
	write(t, wt.Path, "a.txt", "one\n")
	write(t, wt.Path, "local.txt", "kept\n")
	tgit(t, wt.Path, "add", "-A")
	tgit(t, wt.Path, "commit", "-qm", "owner resolved conflicting path")
	merged, err := s.MergePeerResult(bg, owner, wt.Path, branch, id, result)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PeerResultIntegrated(bg, owner, result, merged); err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, wt.Path, "show", "HEAD:a.txt"); got != "peer" {
		t.Fatalf("remote bytes: %q", got)
	}
	if got := tgit(t, wt.Path, "show", "HEAD:local.txt"); got != "kept" {
		t.Fatalf("local bytes: %q", got)
	}
	if treeState(t, owner) != main {
		t.Fatal("main checkout changed")
	}
}
