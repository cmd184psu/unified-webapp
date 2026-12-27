package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
)

// memoryFree sets how much memory the computer has left.
func (r *chainRun) memoryFree(gb uint64) {
	r.eng.deps.Meter.Set(computer.Use{Processors: 10, Disk: 1, MemoryFree: gb * gib, MemoryTotal: 24 * gib})
}

// When memory gets short, the biggest command ends, also when it is a check's. The newest check does not end as well.
func TestAShortageOfMemoryEndsTheBiggestCheckOnly(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	e.deps.MemoryPerCommand = func() int { return 8 }
	if err := run.st.UpdateSettings(ctx, "t", map[string]string{"verify_slots": "2"}); err != nil {
		t.Fatal(err)
	}
	run.memoryFree(8)
	big := e.room.place("proj", "BIG")
	small := e.room.place("proj", "SMALL")
	bigRoom, err := big.Enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer big.Leave()
	smallRoom, err := small.Enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Leave()

	const bigPID, smallPID = -1, -2
	e.deps.ProcessMemory = func(pid int) uint64 {
		switch pid {
		case bigPID:
			return 4 * gib
		case smallPID:
			return 1 * gib
		}
		return 0
	}
	e.TrackCommand(TrackedCommand{
		PID: bigPID, Kind: "check", Command: "big", Place: big,
		Cancel: context.CancelCauseFunc(big.stopCheck),
	})
	e.TrackCommand(TrackedCommand{
		PID: smallPID, Kind: "check", Command: "small", Place: small,
		Cancel: context.CancelCauseFunc(small.stopCheck),
	})

	run.memoryFree(1)
	e.guardMemory(ctx)

	if stopped := memoryStoppedCause(t, context.Cause(bigRoom)); stopped.Amount != 4*gib {
		t.Errorf("the big check stopped with %+v, want amount %d", stopped, 4*gib)
	}
	if smallRoom.Err() != nil {
		t.Errorf("the newer check ended too: %v", context.Cause(smallRoom))
	}
	if big.turned != 1 || small.turned != 0 {
		t.Errorf("turned = %d for the big check and %d for the small check, want 1 and 0", big.turned, small.turned)
	}
	if notices := e.MemoryNotices(); len(notices) != 1 || notices[0].Command != "big" {
		t.Errorf("notices = %+v, want one notice for the big check", notices)
	}
}

// A check whose command keeps being ended for want of memory does not go round for ever.
func TestACheckThatNeverFitsEnds(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	e.deps.MemoryPerCommand = func() int { return 8 }
	e.deps.ProcessMemory = func(int) uint64 { return 4 * gib }
	const pid = -1
	big := e.room.place("proj", "big")
	for i := range turnsOut {
		run.memoryFree(8)
		inRoom, err := big.Enter(ctx)
		if err != nil {
			t.Fatal(err)
		}
		e.TrackCommand(TrackedCommand{
			PID: pid, Kind: "check", Command: "big", Place: big,
			Cancel: context.CancelCauseFunc(big.stopCheck),
		})
		run.memoryFree(1)
		e.guardMemory(ctx)
		if inRoom.Err() == nil {
			t.Fatalf("stop %d: the check did not have to leave", i+1)
		}
		big.Leave()
	}
	if _, err := big.Enter(ctx); err == nil || !strings.Contains(err.Error(), "ran short of memory") {
		t.Errorf("after %d times it says %v", turnsOut, err)
	}
}
