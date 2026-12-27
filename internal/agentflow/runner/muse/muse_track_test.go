package muse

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

// TestRunTracksCommandAndReturnsStoppedCause checks that a started muse command is tracked,
// that stopping it kills its whole process group, and that Run returns the stop cause.
func TestRunTracksCommandAndReturnsStoppedCause(t *testing.T) {
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child.pid")
	stub := filepath.Join(dir, "muse")
	script := "#!/bin/sh\nsleep 60 &\necho $! > " + childFile + "\nwait\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prompt := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(prompt, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "stage")
	if err := os.Mkdir(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	eng := &engine.Engine{}
	a := &Adapter{Path: stub, Engine: eng}
	type outcome struct {
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		_, err := a.Run(context.Background(), runner.Request{
			Role: "worker", Model: "m", Workdir: dir, StageDir: stage, PromptPath: prompt,
		})
		done <- outcome{err}
	}()
	var tracked []engine.TrackedCommand
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		tracked = eng.TrackedCommands()
		if len(tracked) == 1 {
			if _, err := os.Stat(childFile); err == nil {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(tracked) != 1 {
		t.Fatalf("tracked = %+v, want one command", tracked)
	}
	if tracked[0].Role != "worker" || tracked[0].PID <= 0 {
		t.Fatalf("tracked command = %+v", tracked[0])
	}
	stopped := engine.MemoryStopped{Amount: 2, Limit: 1}
	tracked[0].Cancel(stopped)
	var out outcome
	select {
	case out = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after stop")
	}
	var got engine.MemoryStopped
	if !errors.As(out.err, &got) || got != stopped {
		t.Fatalf("Run error = %v, want cause %+v", out.err, stopped)
	}
	if left := eng.TrackedCommands(); len(left) != 0 {
		t.Fatalf("tracked after end = %+v, want none", left)
	}
	waitForDead(t, childFile)
}

// waitForDead waits until the process recorded in path has ended.
func waitForDead(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
		if err == nil && perr == nil && syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the command's child process is still alive after the stop")
}
