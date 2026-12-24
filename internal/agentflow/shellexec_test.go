package agentflow

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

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
	r, rwt := shellFixture(t, "reviewer")
	_, code, _ := r("echo x > made.txt")
	if code == 0 {
		t.Error("a read-only role wrote into the worktree")
	}
	if _, err := os.Stat(filepath.Join(rwt, "made.txt")); err == nil {
		t.Error("read-only role's file exists")
	}
}

// A command that leaves a background child holding its output pipe returns what it printed, with
// exec.ErrWaitDelay, instead of waiting for the child (UNIFIED-200, R6).
func TestShellExecReturnsWhenAChildHoldsThePipe(t *testing.T) {
	old := shellWaitDelay
	shellWaitDelay = 200 * time.Millisecond
	defer func() { shellWaitDelay = old }()
	run, _ := shellFixture(t, "worker")
	start := time.Now()
	out, code, err := run("sleep 20 & echo started")
	if !errors.Is(err, exec.ErrWaitDelay) || code != 0 || !strings.Contains(out, "started") {
		t.Fatalf("out=%q code=%d err=%v, want the output and exec.ErrWaitDelay", out, code, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %s: the command waited for the child", time.Since(start))
	}
}

// gone reports whether the program has ended, waiting up to three seconds for it.
func gone(pid int) bool {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
	}
	return false
}

// A reviewer started the finished program in the background to try it, and it was still running and
// holding its port after the review: what a command starts ends with the command.
func TestShellExecEndsWhatTheCommandLeftRunning(t *testing.T) {
	run, _ := shellFixture(t, "reviewer")
	out, code, err := run("sleep 47 >/dev/null 2>&1 & echo $!")
	if err != nil || code != 0 {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatal(err)
	}
	if !gone(pid) {
		t.Fatalf("program %d still runs after the command that started it has ended", pid)
	}
}
