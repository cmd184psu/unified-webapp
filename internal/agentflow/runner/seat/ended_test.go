package seat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// A seat whose program has ended takes no job: another seat does it (UNIFIED-260).
func TestASeatWhoseProgramEndedTakesNoJob(t *testing.T) {
	a, fm, _ := queueSeat(t, "react")
	ctx := context.Background()
	_ = fm.Kill(ctx, ownerSession)
	if err := fm.Create(ctx, mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", "-c", "echo 'bwrap: cannot mount'"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the program's end", func() bool { dead, _ := fm.Dead(ctx, ownerSession); return dead })
	if o := get(t, runAsync(a, ctx, queueReq(t, "worker"))); !errors.Is(o.err, ErrGaveUp) {
		t.Fatalf("want the job given to another seat, got %+v, %v", o.res, o.err)
	}
}

// After a reboot the seat's program starts with an empty chat while its job is still open. It is told to do the job
// (UNIFIED-240).
func TestAJobOutlivesTheSeatsReboot(t *testing.T) {
	a, fm, queue := queueSeat(t, "asks")
	a.IdleTimeout = 5 * time.Second
	a.ReminderAfter = 100 * time.Millisecond
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}}}}
	}
	req := queueReq(t, "worker")
	ctx, stop := context.WithCancel(context.Background())
	first := runAsync(a, ctx, req)
	waitFor(t, "the job on the seat", func() bool { st, ok := readQueueState(req.StageDir); return ok && st.Engaged })
	stop()
	get(t, first)
	before := len(fm.TypedInto(ownerSession))
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil || !strings.Contains(o.res.Final, "queue task done") {
		t.Fatalf("the job was lost: %v, typed %q", o.err, fm.TypedInto(ownerSession)[before:])
	}
}
