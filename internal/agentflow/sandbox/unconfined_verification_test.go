package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestUnconfinedVerificationRejectsDirectOutputDestination(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "fixture.json")
	executable := filepath.Join(dir, "producer")
	const producer = "#!/bin/sh\nprintf '%s' '{}' > \"$AF_VERIFICATION_OUTPUT\"\n"
	if err := os.WriteFile(executable, []byte(producer), 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(producer))
	profile := config.AgentflowVerificationProfile{
		Executable: executable, Directory: dir, SHA256: hex.EncodeToString(digest[:]),
		Args: []string{dest}, TimeoutSec: 10, JSONOutput: dest,
	}
	if _, err := RunUnconfined(context.Background(), profile, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "cannot take arguments") {
		t.Fatalf("output producer accepted a destination argument: %v", err)
	}
}

func TestUnconfinedVerificationPublishJSON(t *testing.T) {
	src := filepath.Join(t.TempDir(), "candidate.json")
	dest := filepath.Join(t.TempDir(), "fixture.json")
	const original = `{"version":1}`
	const updated = `{"version":2}`
	if err := os.WriteFile(dest, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0o640); err != nil {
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
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Fatalf("published mode = %o; want 640", mode)
	}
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
