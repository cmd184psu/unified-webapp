package seat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func engagedProfiles(queue string) func(context.Context) map[string]Profile {
	return func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(100 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{
				ScreenStateIdle:    {"owner seat idle"},
				ScreenStateWorking: {"agent working..."},
			},
			HaltTexts: []string{"in use elsewhere"}}}
	}
}

// A seat that took the task and then sits idle with no result is cancelled.
func TestQueueEngagedIdleSeatIsCancelled(t *testing.T) {
	a, _, queue := queueSeat(t, "takes")
	a.Profiles = engagedProfiles(queue)
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	o := get(t, runAsync(a, ctx, req))
	if ctx.Err() != nil || !errors.Is(o.err, ErrGaveUp) || !o.res.Incomplete {
		t.Fatalf("want the seat cancelled for re-picking, got %+v, %v", o.res, o.err)
	}
	if !slices.Contains(events.snapshot(), "seat.cancelled") {
		t.Fatalf("no seat.cancelled event: %v", events.snapshot())
	}
}

// A seat that reads as working is never cancelled, however long it goes without a result.
func TestQueueEngagedWorkingSeatIsLeftAlone(t *testing.T) {
	a, _, queue := queueSeat(t, "takes-busy")
	a.Profiles = engagedProfiles(queue)
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	select {
	case o := <-ch:
		t.Fatalf("a working seat was given up: %+v, %v", o.res, o.err)
	case <-time.After(3 * time.Second):
	}
	if !slices.Contains(events.snapshot(), "seat.nudged") || slices.Contains(events.snapshot(), "seat.cancelled") {
		t.Fatalf("want a nudged seat that is not cancelled, got %v", events.snapshot())
	}
	cancel()
	get(t, ch)
}

// A seat whose screen shows nothing at all is given up like an idle one, not held until the job's deadline.
func TestQueueBlankSeatIsCancelled(t *testing.T) {
	a, fm, queue := queueSeat(t, "blank")
	if err := fm.SendText(context.Background(), ownerSession, "blankscreen"); err != nil {
		t.Fatal(err)
	}
	if err := fm.SendKeys(context.Background(), ownerSession, "Enter"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an empty screen", func() bool {
		screen, err := fm.Capture(context.Background(), ownerSession, 200)
		return err == nil && strings.TrimSpace(screen) == ""
	})
	a.Profiles = engagedProfiles(queue)
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	o := get(t, runAsync(a, ctx, req))
	if ctx.Err() != nil || !errors.Is(o.err, ErrGaveUp) || !o.res.Incomplete {
		t.Fatalf("want the seat cancelled for re-picking, got %+v, %v", o.res, o.err)
	}
}
