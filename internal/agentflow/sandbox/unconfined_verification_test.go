package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestUnconfinedVerificationPublishJSON(t *testing.T) {
	src := filepath.Join(t.TempDir(), "candidate.json")
	dest := filepath.Join(t.TempDir(), "fixture.json")
	const original = `{"version":1}`
	const updated = `{"version":2}`
	if err := os.WriteFile(dest, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	assert := func(want string) {
		t.Helper()
		body, err := os.ReadFile(dest)
		if err != nil || string(body) != want {
			t.Fatalf("output = %q, %v; want %s", body, err, want)
		}
	}
	if err := os.WriteFile(src, []byte("truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readVerificationJSON(src); err == nil {
		t.Fatal("invalid JSON published")
	}
	assert(original)
	if err := os.WriteFile(src, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := readVerificationJSON(src)
	if err != nil {
		t.Fatal(err)
	}
	assert(original)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := publishVerificationJSON(ctx, output, dest); err == nil {
		t.Fatal("canceled publication succeeded")
	}
	assert(original)
	if err := publishVerificationJSON(context.Background(), output, dest); err != nil {
		t.Fatal(err)
	}
	assert(updated)
}

func TestUnconfinedVerificationRejectsUnapprovedInputPaths(t *testing.T) {
	worktree := t.TempDir()
	outside := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(outside, []byte(`{"outside":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(worktree, "file-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(worktree, "dir-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(worktree, "hard-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(worktree, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git", "config"), []byte("test metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"../fixture.json", outside, ".git/config", ".GIT/config", "file-link.json", "dir-link/fixture.json", "hard-link.json", "missing.json"} {
		t.Run(name, func(t *testing.T) {
			if hash, err := snapshotVerificationInputs(context.Background(), root, t.TempDir(), []string{name}); err == nil || hash != "" {
				t.Fatalf("unapproved input accepted: hash %q, error %v", hash, err)
			}
		})
	}
	if err := ValidateVerificationInputs([]string{"fixtures/.Git/config"}); err == nil {
		t.Fatal("mixed-case git metadata path accepted")
	}
	if err := ValidateVerificationInputs([]string{"fixture.json", "Fixture.json"}); err == nil {
		t.Fatal("case-variant duplicate input accepted")
	}
}
