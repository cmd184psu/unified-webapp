package agy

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

func fakeAgy(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := "#!/bin/sh\ncat <<'EOF'\n" + body + "\nEOF\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func trackRequest(t *testing.T) runner.Request {
	t.Helper()
	stage := t.TempDir()
	prompt := filepath.Join(stage, "prompt.md")
	if err := os.WriteFile(prompt, []byte("do it"), 0o600); err != nil {
		t.Fatal(err)
	}
	return runner.Request{Role: "worker", Model: "gemini-3.8-flash-low", Workdir: t.TempDir(), StageDir: stage, PromptPath: prompt,
		Backend: runner.Backend{Name: "agy", APIType: APIType}}
}

const okStream = `{"event":"init","init":{"conversation_id":"c-1"}}
{"event":"result","result":{"conversation_id":"c-1","status":"SUCCESS","response":"pong"}}`

func TestRunTracksStartedCommandAndUntracksIt(t *testing.T) {
	bin := fakeAgy(t, okStream)
	req := trackRequest(t)
	req.Job = runner.Job{Project: "proj", Task: "T1"}
	tracker := newRecordingTracker()
	res, err := (&Adapter{Path: bin, Engine: tracker}).Run(context.Background(), req)
	if err != nil || res.Final != "pong" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	tracked := <-tracker.tracked
	if tracked.Kind != "model" || tracked.Project != "proj" || tracked.Task != "T1" || tracked.Role != "worker" {
		t.Fatalf("tracked = %+v", tracked)
	}
	if tracked.PID <= 0 || tracked.Command != "agy" || tracked.Cancel == nil {
		t.Fatalf("tracked = %+v", tracked)
	}
	if pid := <-tracker.untracked; pid != tracked.PID {
		t.Fatalf("untracked pid = %d, want %d", pid, tracked.PID)
	}
}

func TestStoppedRunReturnsCancelCauseAndKillsGroup(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + filepath.Join(dir, "child.pid") + "\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	req := trackRequest(t)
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
