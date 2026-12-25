package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A worktree gets links to the project's files that are not in git, and git does not see the links.
func TestLocalFilesAreLinkedAndIgnored(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	ctx := context.Background()
	for _, file := range []string{"assets/logo.txt", "data/big/one.bin"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, file), []byte("local"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wt, err := s.AddTaskWorktree(ctx, repo, "proj", "e1", "t1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"assets", "data/big", "gone"}
	for range 2 { // a second time changes nothing
		places, err := s.LinkLocalFiles(ctx, repo, wt.Path, names)
		if err != nil || len(places) != 2 {
			t.Fatalf("places %q, %v", places, err)
		}
	}
	for _, file := range []string{"assets/logo.txt", "data/big/one.bin"} {
		if b, err := os.ReadFile(filepath.Join(wt.Path, file)); err != nil || string(b) != "local" {
			t.Errorf("%s in the worktree: %q, %v", file, b, err)
		}
	}
	if seen, err := s.run(ctx, wt.Path, "status", "--porcelain", "--untracked-files=all"); err != nil || seen != "" {
		t.Errorf("git sees the links: %q, %v", seen, err)
	}
	if err := s.RemoveWorktree(ctx, repo, wt.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "assets/logo.txt")); err != nil {
		t.Errorf("removing the worktree took the project's own file: %v", err)
	}
}

// A name that the worktree has already stays what it is.
func TestALocalFileNeverReplacesOneOfTheWorktree(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	ctx := context.Background()
	wt, err := s.AddTaskWorktree(ctx, repo, "proj", "e1", "t1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(wt.Path, "own.txt")
	for _, file := range []string{own, filepath.Join(repo, "own.txt")} {
		if err := os.WriteFile(file, []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.LinkLocalFiles(ctx, repo, wt.Path, []string{"own.txt"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(own); string(b) != own {
		t.Errorf("the worktree's file was replaced by %q", b)
	}
}
