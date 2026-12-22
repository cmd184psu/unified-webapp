package seat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// workingSeat is a queue seat that takes its task and then stays busy.
func workingSeat(t *testing.T) (*Adapter, *mux.Fake) {
	a, fm, queue := queueSeat(t, "working")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(time.Minute),
			ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"agent working..."}}}}
	}
	return a, fm
}

func busy(fm *mux.Fake) bool {
	s, _ := fm.Capture(context.Background(), ownerSession, 0)
	return strings.Contains(s, "agent working...")
}

func TestCancellingAStageStopsAWorkingSeat(t *testing.T) {
	a, fm := workingSeat(t)
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the seat to take the task", func() bool { return busy(fm) })
	if err := a.Kill(context.Background(), req.Job.Stage, req.StageDir); err != nil {
		t.Fatal(err)
	}
	if typed := fm.TypedInto(ownerSession); !slices.Contains(typed, "<Escape>") {
		t.Fatalf("the seat was left working: %q", typed)
	}
	cancel()
	get(t, ch)
}

func TestASeatReviewThatChangesFilesIsStopped(t *testing.T) {
	a, fm := workingSeat(t)
	a.GuardEvery = 10 * time.Millisecond
	req := queueReq(t, "reviewer")
	req.Damaged = func(context.Context) []string {
		if busy(fm) {
			return []string{"a.go"}
		}
		return nil
	}
	_, err := a.Run(context.Background(), req)
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrCrash || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("err = %v", err)
	}
	if typed := fm.TypedInto(ownerSession); !slices.Contains(typed, "<Escape>") {
		t.Fatalf("the seat was left working: %q", typed)
	}
}
