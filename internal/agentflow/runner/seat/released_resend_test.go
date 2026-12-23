package seat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// The seat resends its saved message on Enter: agentflow presses Enter, sees the seat
// working, and must not type the task a second time.
func TestQueueSeatResendOnEnterDoesNotTypeTaskAgain(t *testing.T) {
	a, fm, queue := queueSeat(t, "released-resend")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{
				ScreenStateIdle:    {"owner seat idle"},
				ScreenStateWorking: {"agent working...", "working..."},
			},
			HaltTexts: []string{"in use elsewhere", "Take over to move it here"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res.Final, err)
	}
	typed := fm.TypedInto(ownerSession)
	nudgeCount := 0
	for _, s := range typed {
		if strings.Contains(s, "TASK-") {
			nudgeCount++
		}
	}
	if nudgeCount != 1 {
		t.Fatalf("expected the task to be typed once, got %d (typed %v)", nudgeCount, typed)
	}
}

// The seat comes back idle on Enter: agentflow presses Enter, sees idle, and types the
// task once, as before.
func TestQueueSeatComesBackIdleOnEnterTypesTaskOnce(t *testing.T) {
	a, fm, queue := queueSeat(t, "released")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere", "Take over to move it here"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res.Final, err)
	}
	typed := fm.TypedInto(ownerSession)
	nudgeCount := 0
	for _, s := range typed {
		if strings.Contains(s, "TASK-") {
			nudgeCount++
		}
	}
	if nudgeCount < 2 {
		t.Fatalf("expected the task to be typed again after idle, got %d (typed %v)", nudgeCount, typed)
	}
}

var _ = mux.Fake{}
