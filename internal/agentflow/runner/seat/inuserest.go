package seat

import (
	"context"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// longestInUseRest is the longest a seat rests that keeps standing at "in use elsewhere".
const longestInUseRest = 2 * time.Hour

// InUseReason starts the reason of a rest after "in use elsewhere".
const InUseReason = "in use"

// InUseHalt says whether the screen shows the question about a session that is in use elsewhere. Nothing is ever
// typed at it.
func InUseHalt(prof Profile, screen string) bool { return inUseHalt(prof, screen) }

// restInUse lets a seat rest that was in use elsewhere, and says until when. Each rest since its last finished job is
// twice as long as the one before.
func (a *Adapter) restInUse(ctx context.Context, req runner.Request, session, login string) time.Time {
	now := a.now()
	count := a.inUseCount(ctx, req.Backend.Name, req.Model) + 1
	until := now.Add(inUseRestLength(a.seatInUseRestDuration(ctx), count))
	a.recordInUseRest(session, until)
	if a.Store != nil {
		_, _ = a.Store.RestSeat(ctx, req.Backend.Name, req.Model, InUseReason+": "+login, count, now, until)
	}
	return until
}

// inUseRestLength is how long the rest with this number lasts.
func inUseRestLength(first time.Duration, count int) time.Duration {
	length := first
	for i := 1; i < count && length < longestInUseRest; i++ {
		length *= 2
	}
	return max(first, min(length, longestInUseRest))
}

// inUseCount is how often a seat rested for this since it last finished a job.
func (a *Adapter) inUseCount(ctx context.Context, backend, model string) int {
	if a.Store == nil {
		return 0
	}
	rests, err := a.Store.SeatRests(ctx)
	if err != nil {
		return 0
	}
	for _, r := range rests {
		if r.Backend == backend && r.Model == model && strings.HasPrefix(r.Reason, InUseReason) {
			return r.Strike
		}
	}
	return 0
}

// jobFinished ends the count of a seat's rests.
func (a *Adapter) jobFinished(ctx context.Context, req runner.Request) {
	if a.Store != nil {
		_, _ = a.Store.ClearInUseSeatRest(context.WithoutCancel(ctx), req.Backend.Name, req.Model)
	}
}
