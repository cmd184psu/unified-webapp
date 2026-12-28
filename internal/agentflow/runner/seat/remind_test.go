package seat

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A seat read its task and stopped with "tell me if you want me to run the task". Nobody answered it, and
// after the idle limit its work was given up.
func TestASeatThatAsksWhetherToStartIsToldToGoOn(t *testing.T) {
	a, fm, queue := queueSeat(t, "asks")
	a.IdleTimeout = 5 * time.Second
	a.ReminderAfter = 100 * time.Millisecond
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}}}}
	}
	o := get(t, runAsync(a, context.Background(), queueReq(t, "worker")))
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	if o.err != nil || !strings.Contains(o.res.Final, "queue task done") {
		t.Fatalf("the seat never finished: %v, typed %q", o.err, typed)
	}
	if n := strings.Count(typed, "Yes, go on"); n != 1 {
		t.Fatalf("told to go on %d times, want once: %q", n, typed)
	}
}
