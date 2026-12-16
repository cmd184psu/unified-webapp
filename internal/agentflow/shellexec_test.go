package agentflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func shellFixture(t *testing.T, role string) (func(string) (string, int, error), string) {
	t.Helper()
	dir := t.TempDir()
	wt, repo, stage := filepath.Join(dir, "wt"), filepath.Join(dir, "repo.git"), filepath.Join(dir, "stage")
	for _, d := range []string{wt, repo, filepath.Join(repo, "worktrees", "x"), stage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gd := func(runner.Request) (string, string, error) { return repo, filepath.Join(repo, "worktrees", "x"), nil }
	ex := shellExec(gd, nil)
	req := runner.Request{Role: role, Workdir: wt, StageDir: stage}
	return func(c string) (string, int, error) { return ex(context.Background(), req, c) }, wt
}

func TestShellExecReturnsOutputAndExitStatus(t *testing.T) {
	run, _ := shellFixture(t, "worker")
	out, code, err := run("echo hello; exit 3")
	if err != nil || code != 3 || !strings.Contains(out, "hello") {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
}

func TestShellExecWorkerWritesAndReaderCannot(t *testing.T) {
	w, wt := shellFixture(t, "worker")
	if _, code, err := w("echo x > made.txt"); err != nil || code != 0 {
		t.Fatalf("worker write: code=%d err=%v", code, err)
	}
	if _, err := os.Stat(filepath.Join(wt, "made.txt")); err != nil {
		t.Fatalf("worker's file missing: %v", err)
	}
	r, rwt := shellFixture(t, "critique")
	_, code, _ := r("echo x > made.txt")
	if code == 0 {
		t.Error("a read-only role wrote into the worktree")
	}
	if _, err := os.Stat(filepath.Join(rwt, "made.txt")); err == nil {
		t.Error("read-only role's file exists")
	}
}
