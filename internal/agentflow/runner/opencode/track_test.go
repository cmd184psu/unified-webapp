package opencode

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

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// fakeEngine records the commands the adapter tracks and untracks.
type fakeEngine struct {
	tracked   chan engine.TrackedCommand
	untracked chan int
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{
		tracked:   make(chan engine.TrackedCommand, 1),
		untracked: make(chan int, 1),
	}
}

func (f *fakeEngine) TrackCommand(c engine.TrackedCommand) { f.tracked <- c }

func (f *fakeEngine) UntrackCommand(pid int) { f.untracked <- pid }

// waitPidFile waits until path holds a process id.
func waitPidFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(path)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid file %s not written", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitProcessGone waits until pid no longer exists.
func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunTracksStartedCommandAndKillsItsGroupOnMemoryStop(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "", 0, "echo $$ > pid; sleep 30 & echo $! > child; wait")
	eng := newFakeEngine()
	a := h.adapter()
	a.Engine = eng
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	type outcome struct {
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		_, err := a.Run(ctx, h.request([]byte("p")))
		done <- outcome{err: err}
	}()

	var tracked engine.TrackedCommand
	select {
	case tracked = <-eng.tracked:
	case <-time.After(10 * time.Second):
		t.Fatal("command was not tracked")
	}
	leader := waitPidFile(t, filepath.Join(h.worktree, "pid"))
	child := waitPidFile(t, filepath.Join(h.worktree, "child"))
	if tracked.PID != leader {
		t.Fatalf("tracked pid = %d, want %d", tracked.PID, leader)
	}
	if pgid, err := syscall.Getpgid(leader); err != nil || pgid != leader {
		t.Fatalf("process group = %d, %v; want %d", pgid, err, leader)
	}
	if tracked.Cancel == nil {
		t.Fatal("TrackedCommand.Cancel is nil")
	}

	stopped := engine.MemoryStopped{Amount: 200, Limit: 100}
	tracked.Cancel(stopped)
	select {
	case out := <-done:
		var got engine.MemoryStopped
		if !errors.As(out.err, &got) || got != stopped {
			t.Fatalf("Run error = %v, want MemoryStopped %+v", out.err, stopped)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop after Cancel")
	}
	select {
	case pid := <-eng.untracked:
		if pid != leader {
			t.Fatalf("untracked pid = %d, want %d", pid, leader)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command was not untracked")
	}
	waitProcessGone(t, leader)
	waitProcessGone(t, child)
}

func TestRunDoesNotTrackCommandThatFailedToStart(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "", 0, "")
	eng := newFakeEngine()
	a := h.adapter()
	a.Engine = eng
	a.Command = func(ctx context.Context, req runner.Request, argv, env []string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, filepath.Join(h.stage, "missing-binary")), nil
	}
	_, err := a.Run(runCtx(t), h.request([]byte("p")))
	wantClass(t, err, runner.ErrCrash)
	select {
	case c := <-eng.tracked:
		t.Fatalf("failed start was tracked: %+v", c)
	default:
	}
	select {
	case pid := <-eng.untracked:
		t.Fatalf("failed start was untracked: %d", pid)
	default:
	}
}
