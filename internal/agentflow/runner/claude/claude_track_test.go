package claude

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

func fakeClaude(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + filepath.Join(dir, "args.txt") + "\ncat > " + filepath.Join(dir, "stdin.txt") + "\ncat <<'EOF'\n" + body + "\nEOF\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

func request(t *testing.T, role string) runner.Request {
	t.Helper()
	stage := t.TempDir()
	prompt := filepath.Join(stage, "prompt.md")
	if err := os.WriteFile(prompt, []byte("do it please"), 0o600); err != nil {
		t.Fatal(err)
	}
	return runner.Request{Role: role, Model: "claude-haiku-5-5", Workdir: t.TempDir(), StageDir: stage, PromptPath: prompt,
		Backend: runner.Backend{Name: "claude", APIType: "claude"}}
}

const okStream = `{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"{\"ok\": true}"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"{\"ok\": true}","session_id":"s-1"}`

func TestRunTracksStartedCommandAndUntracksIt(t *testing.T) {
	bin, _ := fakeClaude(t, okStream)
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
	if tracked.PID <= 0 || !strings.Contains(tracked.Command, "claude") || tracked.Cancel == nil {
		t.Fatalf("tracked = %+v", tracked)
	}
	if pid := <-tracker.untracked; pid != tracked.PID {
		t.Fatalf("untracked pid = %d, want %d", pid, tracked.PID)
	}
}

func TestStoppedRunReturnsCancelCauseAndKillsGroup(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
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
