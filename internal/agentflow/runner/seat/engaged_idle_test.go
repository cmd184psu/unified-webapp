package seat

import (
	"context"
	"errors"
	"slices"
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
	if ctx.Err() != nil || !errors.Is(o.err, context.Canceled) || !o.res.Incomplete {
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
