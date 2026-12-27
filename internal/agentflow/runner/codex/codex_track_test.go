package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

type recordingTracker struct {
	tracked   chan engine.TrackedCommand
	untracked chan int
}

func newRecordingTracker() *recordingTracker {
	return &recordingTracker{
		tracked:   make(chan engine.TrackedCommand, 1),
		untracked: make(chan int, 1),
	}
}

func (r *recordingTracker) TrackCommand(c engine.TrackedCommand) { r.tracked <- c }

func (r *recordingTracker) UntrackCommand(pid int) { r.untracked <- pid }

func TestRunTracksStartedCommandAndUntracksIt(t *testing.T) {
	bin, _ := fakeCodex(t, okStream, 0)
	req := request(t, "worker")
	req.Job = runner.Job{Project: "proj", Task: "T1"}
	tracker := newRecordingTracker()
	res, err := (&Adapter{Path: bin, Engine: tracker}).Run(context.Background(), req)
	if err != nil || res.Final == "" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	tracked := <-tracker.tracked
	if tracked.Kind != "runner" || tracked.Project != "proj" || tracked.Task != "T1" || tracked.Role != "worker" {
		t.Fatalf("tracked = %+v", tracked)
	}
	if tracked.PID <= 0 || !strings.Contains(tracked.Command, "codex") || tracked.Cancel == nil {
		t.Fatalf("tracked = %+v", tracked)
	}
	if pid := <-tracker.untracked; pid != tracked.PID {
		t.Fatalf("untracked pid = %d, want %d", pid, tracked.PID)
	}
}

func TestStoppedRunReturnsCancelCauseAndKillsGroup(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + filepath.Join(dir, "child.pid") + "\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	req := request(t, "worker")
	tracker := newRecordingTracker()
	a := &Adapter{Path: bin, Engine: tracker}
	done := make(chan error, 1)
	go func() {
		_, err := a.Run(context.Background(), req)
		done <- err
	}()
	tracked := <-tracker.tracked
	childPID := waitForChildPID(t, filepath.Join(dir, "child.pid"))
	cause := errors.New("stopped for test")
	tracked.Cancel(cause)
	err := <-done
	if err != cause {
		t.Fatalf("err = %v, want the cancel cause", err)
	}
	if pid := <-tracker.untracked; pid != tracked.PID {
		t.Fatalf("untracked pid = %d, want %d", pid, tracked.PID)
	}
	waitForDead(t, tracked.PID)
	waitForDead(t, childPID)
}

func waitForChildPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("child pid was not written")
	return 0
}

func waitForDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d is still alive", pid)
}
