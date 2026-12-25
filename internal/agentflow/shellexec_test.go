package agentflow

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func shellFixture(t *testing.T, role string) (func(string) (string, int, error), string) {
	t.Helper()
	return shellFixtureIn(t, context.Background(), role)
}

func shellFixtureIn(t *testing.T, ctx context.Context, role string) (func(string) (string, int, error), string) {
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
	return func(c string) (string, int, error) { return ex(ctx, req, c) }, wt
}

func TestShellExecReturnsOutputAndExitStatus(t *testing.T) {
	run, _ := shellFixture(t, "worker")
	out, code, err := run("echo hello; exit 3")
	if err != nil || code != 3 || !strings.Contains(out, "hello") {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
}

// A command that was stopped at its limit is an error, so that the model hears why. As an exit status it looked
// like a command that said nothing, and a reader started the same long tests again for twenty minutes.
func TestShellExecSaysThatACommandWasStopped(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	run, _ := shellFixtureIn(t, ctx, "reviewer")
	out, _, err := run("echo begun; sleep 20 | tail -1")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(out, "begun") {
		t.Errorf("out=%q err=%v, want what it printed and the deadline", out, err)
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

// A command that leaves a background child holding its output pipe returns what it printed instead of waiting
// for the child (UNIFIED-200, R6): on a Mac with exec.ErrWaitDelay; on Linux the sandbox has ended the child.
func TestShellExecReturnsWhenAChildHoldsThePipe(t *testing.T) {
	old := shellWaitDelay
	shellWaitDelay = 200 * time.Millisecond
	defer func() { shellWaitDelay = old }()
	run, _ := shellFixture(t, "worker")
	start := time.Now()
	out, code, err := run("sleep 20 & echo started")
	if (err != nil && !errors.Is(err, exec.ErrWaitDelay)) || code != 0 || !strings.Contains(out, "started") {
		t.Fatalf("out=%q code=%d err=%v, want the output and at most exec.ErrWaitDelay", out, code, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %s: the command waited for the child", time.Since(start))
	}
}

// running lists the programs with this command line. A process id would not do: on Linux the command sees other
// ids than the rest of the computer.
func running(commandLine string) string {
	out, _ := exec.Command("pgrep", "-f", commandLine).Output()
	return strings.TrimSpace(string(out))
}

// A reviewer started the finished program in the background to try it, and it was still running and
// holding its port after the review: what a command starts ends with the command.
func TestShellExecEndsWhatTheCommandLeftRunning(t *testing.T) {
	run, _ := shellFixture(t, "reviewer")
	left := fmt.Sprintf("sleep 47%06d", rand.Intn(1000000))
	out, code, err := run(left + " >/dev/null 2>&1 & kill -0 $! && echo started")
	if err != nil || code != 0 || !strings.Contains(out, "started") {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
	for end := time.Now().Add(3 * time.Second); running(left) != ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("program %s still runs after the command that started it has ended", running(left))
		}
	}
}
