// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// memoryGroupProc is a started program group for the memory limiter tests. The shell and the program it starts
// ignore SIGTERM, so only a SIGKILL to the whole group ends them.
type memoryGroupProc struct {
	pid   int
	child int
}

// memoryStartGroup starts a shell in its own process group with a child program that ignores SIGTERM.
func memoryStartGroup(t *testing.T) memoryGroupProc {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := fmt.Sprintf(`trap '' TERM; (trap '' TERM; sleep 300) & echo $! > %q; wait`, pidFile)
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	var data []byte
	memoryWait(t, "the child program to write its pid", 5*time.Second, func() bool {
		var err error
		data, err = os.ReadFile(pidFile)
		return err == nil && len(strings.TrimSpace(string(data))) > 0
	})
	child, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("child pid %q: %v", data, err)
	}
	return memoryGroupProc{pid: cmd.Process.Pid, child: child}
}

// memoryAlive reports whether the process is still there.
func memoryAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// memoryWait waits until cond is true, and fails the test when the time runs out.
func memoryWait(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", d, what)
}

// memoryStoppedCause reads cause as a MemoryStopped error.
func memoryStoppedCause(t *testing.T, cause error) MemoryStopped {
	t.Helper()
	switch s := cause.(type) {
	case MemoryStopped:
		return s
	case *MemoryStopped:
		return *s
	}
	t.Fatalf("command cause = %v, want MemoryStopped", cause)
	return MemoryStopped{}
}

// TestCommandOverLimitEnded checks that a command over the per-command limit ends with all its programs, gets the
// MemoryStopped cause, and that the message names the bytes it used and the limit.
func TestCommandOverLimitEnded(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	run.memoryFree(16)
	e.deps.MemoryPerCommand = func() int { return 1 }
	proc := memoryStartGroup(t)
	e.deps.ProcessMemory = func(pid int) uint64 {
		if pid == proc.pid {
			return 2 * gib
		}
		return 0
	}
	cmdCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	e.TrackCommand(TrackedCommand{
		PID: proc.pid, Kind: "check", Project: run.slug, Task: run.tasks[0].Key, Role: "worker",
		Command: "memory over limit", Build: "e1", Started: time.Now(), Cancel: cancel,
	})
	e.EnforceMemory(time.Now())
	stopped := memoryStoppedCause(t, context.Cause(cmdCtx))
	want := MemoryStopped{Amount: 2 * gib, Limit: 1 * gib}
	if stopped != want {
		t.Errorf("stopped = %+v, want %+v", stopped, want)
	}
	wantMsg := fmt.Sprintf("stopped: used %d bytes (limit %d bytes)", 2*gib, 1*gib)
	if stopped.Error() != wantMsg {
		t.Errorf("message = %q, want %q", stopped.Error(), wantMsg)
	}
	memoryWait(t, "the command and its child to end", 5*time.Second, func() bool {
		return !memoryAlive(proc.pid) && !memoryAlive(proc.child)
	})
}

// TestMemoryCheckedAtLeastEveryTwoSeconds checks that memory is watched at least every two seconds and that an
// over-limit command ends without a grace period.
func TestMemoryCheckedAtLeastEveryTwoSeconds(t *testing.T) {
	if watchEvery > 2*time.Second {
		t.Fatalf("memory check period = %v, want at most 2s", watchEvery)
	}
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	run.memoryFree(16)
	e.deps.MemoryPerCommand = func() int { return 1 }
	tracked := map[int]bool{}
	first, second := memoryStartGroup(t), memoryStartGroup(t)
	tracked[first.pid], tracked[second.pid] = true, true
	e.deps.ProcessMemory = func(pid int) uint64 {
		if tracked[pid] {
			return 2 * gib
		}
		return 0
	}
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go e.WatchComputer(watchCtx)

	firstCtx, firstCancel := context.WithCancelCause(ctx)
	defer firstCancel(nil)
	e.TrackCommand(TrackedCommand{PID: first.pid, Kind: "check", Project: run.slug, Task: run.tasks[0].Key, Command: "first", Cancel: firstCancel})
	memoryWait(t, "the first over-limit command to end", 10*time.Second, func() bool {
		return context.Cause(firstCtx) != nil
	})
	memoryStoppedCause(t, context.Cause(firstCtx))
	memoryWait(t, "the first command group to end without a grace period", 2*time.Second, func() bool {
		return !memoryAlive(first.pid) && !memoryAlive(first.child)
	})

	started := time.Now()
	secondCtx, secondCancel := context.WithCancelCause(ctx)
	defer secondCancel(nil)
	e.TrackCommand(TrackedCommand{PID: second.pid, Kind: "check", Project: run.slug, Task: run.tasks[0].Key, Command: "second", Cancel: secondCancel})
	memoryWait(t, "the next over-limit command to end", watchEvery+3*time.Second, func() bool {
		return context.Cause(secondCtx) != nil
	})
	if elapsed := time.Since(started); elapsed > watchEvery+2*time.Second {
		t.Errorf("the next memory check took %v, want at most %v", elapsed, watchEvery+2*time.Second)
	}
	memoryStoppedCause(t, context.Cause(secondCtx))
	memoryWait(t, "the second command group to end without a grace period", 2*time.Second, func() bool {
		return !memoryAlive(second.pid) && !memoryAlive(second.child)
	})
}

// TestShortFreeMemoryEndsBiggestCommand checks that short free memory ends the biggest command with the same
// notice, and that the stop does not count as a limit hit.
func TestShortFreeMemoryEndsBiggestCommand(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	e.deps.MemoryPerCommand = func() int { return 8 }
	big, small := memoryStartGroup(t), memoryStartGroup(t)
	e.deps.ProcessMemory = func(pid int) uint64 {
		switch pid {
		case big.pid:
			return 4 * gib
		case small.pid:
			return 1 * gib
		}
		return 0
	}
	bigCtx, bigCancel := context.WithCancelCause(ctx)
	defer bigCancel(nil)
	smallCtx, smallCancel := context.WithCancelCause(ctx)
	defer smallCancel(nil)
	key := run.tasks[0].Key
	e.TrackCommand(TrackedCommand{PID: big.pid, Project: run.slug, Task: key, Role: "worker", Command: "big", Cancel: bigCancel})
	e.TrackCommand(TrackedCommand{PID: small.pid, Project: run.slug, Task: key, Role: "worker", Command: "small", Cancel: smallCancel})
	run.memoryFree(1)
	e.guardMemory(ctx)

	stopped := memoryStoppedCause(t, context.Cause(bigCtx))
	if stopped.Amount != 4*gib || stopped.Limit == 0 {
		t.Errorf("big command stopped = %+v, want amount %d and a limit", stopped, 4*gib)
	}
	if msg, want := stopped.Error(), fmt.Sprintf("stopped: used %d bytes (limit %d bytes)", stopped.Amount, stopped.Limit); msg != want {
		t.Errorf("message = %q, want %q", msg, want)
	}
	if cause := context.Cause(smallCtx); cause != nil || !memoryAlive(small.pid) {
		t.Errorf("the small command ended too: %v", cause)
	}
	memoryWait(t, "the big command and its child to end", 5*time.Second, func() bool {
		return !memoryAlive(big.pid) && !memoryAlive(big.child)
	})

	notices := e.MemoryNotices()
	var got *MemoryLimitNotice
	for i := range notices {
		if notices[i].Command == "big" {
			got = &notices[i]
		}
		if notices[i].Command == "small" {
			t.Errorf("the small command has a notice: %+v", notices[i])
		}
	}
	if got == nil {
		t.Fatalf("no notice for the big command: %+v", notices)
	}
	if got.Amount != 4*gib || got.Limit != stopped.Limit || got.Project != run.slug || got.Task != key {
		t.Errorf("notice = %+v, want the big command's stop in %s for %s", *got, run.slug, key)
	}
	if len(e.room.limitHits) != 0 {
		t.Errorf("a short-memory stop counted as a limit hit: %v", e.room.limitHits)
	}
}

// TestShortMemoryKillsDoNotCount checks that three short-memory kills of one task's commands do not stop the task
// or make it need attention.
func TestShortMemoryKillsDoNotCount(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	key := run.tasks[0].Key
	e.deps.Meter = computer.NewMeter()
	e.deps.MemoryPerCommand = func() int { return 8 }
	for i := range 3 {
		proc := memoryStartGroup(t)
		e.deps.ProcessMemory = func(pid int) uint64 {
			if pid == proc.pid {
				return 4 * gib
			}
			return 0
		}
		cmdCtx, cancel := context.WithCancelCause(ctx)
		e.TrackCommand(TrackedCommand{PID: proc.pid, Project: run.slug, Task: key, Command: fmt.Sprintf("big %d", i), Cancel: cancel})
		run.memoryFree(1)
		e.EnforceMemory(time.Now())
		e.guardMemory(ctx)
		stopped := memoryStoppedCause(t, context.Cause(cmdCtx))
		if stopped.Amount != 4*gib {
			t.Errorf("kill %d: stopped = %+v, want amount %d", i+1, stopped, 4*gib)
		}
		memoryWait(t, "the short-memory command to end", 5*time.Second, func() bool {
			return !memoryAlive(proc.pid) && !memoryAlive(proc.child)
		})
		task, err := run.st.GetTask(ctx, run.tasks[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.WaitingReason != "" || task.NeedsRepairReason != "" {
			t.Fatalf("after short-memory kill %d the task is stopped: waiting %q, repair %q", i+1, task.WaitingReason, task.NeedsRepairReason)
		}
	}
	statuses, err := run.st.TaskStatuses(ctx, run.effort, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if st := statuses[key]; st == model.StatusNeedsAttention || st.Halted() {
		t.Errorf("after three short-memory kills the task is %s, want it to go on", st)
	}
	if len(e.room.limitHits) != 0 {
		t.Errorf("short-memory kills counted as limit hits: %v", e.room.limitHits)
	}
}

// memoryCheckRoom is a Room for one check. The first visit gets a context that ends with the stopped cause, and
// the room counts how often the check enters it.
type memoryCheckRoom struct {
	entries int
	stopped MemoryStopped
}

func (r *memoryCheckRoom) Enter(ctx context.Context) (context.Context, error) {
	r.entries++
	if r.entries > 1 {
		return ctx, nil
	}
	inRoom, cancel := context.WithCancelCause(ctx)
	cancel(r.stopped)
	return inRoom, nil
}

func (r *memoryCheckRoom) Leave() {}

// TestCheckFailsWithStoppedMessage checks that a check whose command is stopped for memory fails with the stopped
// message and is not repeated by itself.
func TestCheckFailsWithStoppedMessage(t *testing.T) {
	_, _, cfg := unfinishedWork(t)
	ctx := t.Context()
	cfg.Timeout = 2 * time.Second
	stopped := MemoryStopped{Amount: 2 * gib, Limit: 1 * gib}
	room := &memoryCheckRoom{stopped: stopped}
	cfg.Room = room
	cmds := []verify.Argv{{"/bin/sh", "-c", "true"}}
	results, err := verify.RunFeedback(ctx, cfg, cmds)
	want := stopped.Error()
	if err != nil {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the check error = %q, want the stopped message %q", err, want)
		}
	} else {
		if len(results) != 1 || !results[0].Failed() {
			t.Fatalf("the check passed after its command was stopped: %+v", results)
		}
		if !strings.Contains(fmt.Sprint(results[0]), want) {
			t.Fatalf("the failed check does not show %q: %+v", want, results[0])
		}
		if err := verify.RunAgain(ctx, cfg, results, verify.Baseline{}, nil, 3); err != nil {
			t.Errorf("repeating the check: %v", err)
		}
	}
	if room.entries != 1 {
		t.Errorf("the check entered the room %d times, want once (not repeated by itself)", room.entries)
	}
}

// TestCheckCommandOverLimitEndsTheCheck checks that AF watches the commands of a check: one over the per-command
// limit ends with the stopped message, and the check is not run again.
func TestCheckCommandOverLimitEndsTheCheck(t *testing.T) {
	run, c, cfg := unfinishedWork(t)
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	run.memoryFree(16)
	e.deps.MemoryPerCommand = func() int { return 1 }
	e.deps.ProcessMemory = func(pid int) uint64 { return 2 * gib }
	place := cfg.Room.(*checkPlace)
	cfg.Track = e.checkTracker(c, place)
	done := make(chan error, 1)
	go func() {
		_, err := verify.RunFeedback(ctx, cfg, []verify.Argv{{"/bin/sh", "-c", "sleep 300"}})
		done <- err
	}()
	memoryWait(t, "the check command to be tracked", 5*time.Second, func() bool {
		tracked := e.TrackedCommands()
		return len(tracked) == 1 && tracked[0].Kind == "check" && tracked[0].Project == c.proj.Slug && tracked[0].Task == c.task.Key
	})
	e.EnforceMemory(time.Now())
	err := <-done
	want := MemoryStopped{Amount: 2 * gib, Limit: 1 * gib}.Error()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("the check error = %v, want the stopped message %q", err, want)
	}
	if tracked := e.TrackedCommands(); len(tracked) != 0 {
		t.Errorf("the stopped check command is still watched: %+v", tracked)
	}
	if _, err := place.Enter(ctx); err == nil {
		t.Error("the stopped check can enter the room again; it must not run again")
	}
}

// TestTaskNeedsAttentionAfterThreeLimits checks that a task needs attention only after three per-command hits,
// not after two.
func TestTaskNeedsAttentionAfterThreeLimits(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	key := run.tasks[0].Key
	e.deps.Meter = computer.NewMeter()
	run.memoryFree(16)
	e.deps.MemoryPerCommand = func() int { return 1 }
	for hit := 1; hit <= 3; hit++ {
		proc := memoryStartGroup(t)
		e.deps.ProcessMemory = func(pid int) uint64 {
			if pid == proc.pid {
				return 2 * gib
			}
			return 0
		}
		cmdCtx, cancel := context.WithCancelCause(ctx)
		e.TrackCommand(TrackedCommand{PID: proc.pid, Project: run.slug, Task: key, Command: fmt.Sprintf("over %d", hit), Cancel: cancel})
		e.EnforceMemory(time.Now())
		stopped := memoryStoppedCause(t, context.Cause(cmdCtx))
		if stopped != (MemoryStopped{Amount: 2 * gib, Limit: 1 * gib}) {
			t.Errorf("hit %d: stopped = %+v", hit, stopped)
		}
		memoryWait(t, "the over-limit command to end", 5*time.Second, func() bool {
			return !memoryAlive(proc.pid) && !memoryAlive(proc.child)
		})
		statuses, err := run.st.TaskStatuses(ctx, run.effort, testLimits)
		if err != nil {
			t.Fatal(err)
		}
		got := statuses[key]
		if hit < 3 {
			if got == model.StatusNeedsAttention || got.Halted() {
				t.Fatalf("after %d hits the task is %s, want it to wait for the third", hit, got)
			}
			continue
		}
		if got != model.StatusNeedsAttention {
			t.Fatalf("after three hits the task is %s, want needs_attention", got)
		}
	}
}

// TestProjectCardMemoryNotice checks that the work board carries the memory notice on the right project's card.
func TestProjectCardMemoryNotice(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, true)
	e := f.eng
	e.deps.Meter = computer.NewMeter()
	e.deps.MemoryPerCommand = func() int { return 1 }
	proc := memoryStartGroup(t)
	e.deps.ProcessMemory = func(pid int) uint64 {
		if pid == proc.pid {
			return 2 * gib
		}
		return 0
	}
	ef, err := f.st.GetEffort(ctx, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancelCause(ctx)
	e.TrackCommand(TrackedCommand{PID: proc.pid, Project: f.slug, Build: ef.Title, Task: "T1", Role: "worker", Command: "over limit", Cancel: cancel})
	e.EnforceMemory(time.Now())

	otherRepo := t.TempDir()
	gitT(t, otherRepo, "init", "-q")
	if err := f.st.CreateProject(ctx, "t", store.Project{Slug: "other", RepoPath: otherRepo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	later, err := f.st.CreateEffort(ctx, "t", "other", "later", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetUpNext(ctx, "t", []int64{later.ID, f.effort}); err != nil {
		t.Fatal(err)
	}
	board, err := e.WorkBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var projCard, otherCard *WorkCard
	for i := range board.Cards {
		switch board.Cards[i].Project {
		case f.slug:
			projCard = &board.Cards[i]
		case "other":
			otherCard = &board.Cards[i]
		}
	}
	if projCard == nil || otherCard == nil {
		t.Fatalf("cards = %+v, want cards for %s and other", board.Cards, f.slug)
	}
	if projCard.Effort != f.effort || projCard.MemoryNotice == nil {
		t.Fatalf("the card of %s has no memory notice: %+v", f.slug, projCard)
	}
	if got := *projCard.MemoryNotice; got.Project != f.slug || got.Amount != 2*gib || got.Limit != gib || got.Command != "over limit" {
		t.Errorf("notice on the card = %+v, want the stopped command's notice", got)
	}
	if otherCard.MemoryNotice != nil {
		t.Errorf("the other card carries a memory notice: %+v", otherCard.MemoryNotice)
	}
	if len(board.MemoryNotices) != 1 || board.MemoryNotices[0].Project != f.slug {
		t.Errorf("board memory notices = %+v, want the one notice of %s", board.MemoryNotices, f.slug)
	}
}

// TestWorkboardLatestNoticeWithoutBuild checks that a notice without a build matches a card of its project, and
// that a notice for another build or project does not.
func TestWorkboardLatestNoticeWithoutBuild(t *testing.T) {
	notices := []MemoryLimitNotice{
		{Time: 1, Project: "p", Build: "", Command: "no build"},
		{Time: 2, Project: "p", Build: "other", Command: "other build"},
		{Time: 3, Project: "q", Build: "b", Command: "other project"},
		{Time: 4, Project: "p", Build: "b", Command: "this build"},
	}
	got := workboardLatestNotice(notices, "p", "b")
	if got == nil || got.Command != "this build" {
		t.Errorf("latest notice = %+v, want the newest notice of build b", got)
	}
	got = workboardLatestNotice(notices[:1], "p", "b")
	if got == nil || got.Command != "no build" {
		t.Errorf("latest notice = %+v, want the notice without a build", got)
	}
	if got = workboardLatestNotice(notices[1:3], "p", "b"); got != nil {
		t.Errorf("latest notice = %+v, want nil for another build or project", got)
	}
}
