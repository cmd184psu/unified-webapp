package api

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A seat can stand at "your session is in use elsewhere" although nobody else uses its account. A new start cures it
// (UNIFIED-269). AF does that once during each rest, so the seat is fresh before a job reaches it. Nothing is typed at
// the question.

// inUseTry is the restart of a seat during one rest.
type inUseTry struct {
	until     int64
	looked    time.Time
	restarted bool
	told      bool
}

// inUseLookEvery is how often AF looks at the screen of such a seat.
const inUseLookEvery = 5 * time.Second

// inUseRests are the seats that rest now because they were in use elsewhere, by backend.
func (m *SeatManager) inUseRests(ctx context.Context) map[string]store.SeatRest {
	out := map[string]store.SeatRest{}
	rests, err := m.Store.SeatRests(ctx)
	if err != nil {
		return out
	}
	now := m.clock().UnixMilli()
	for _, r := range rests {
		if r.Until > now && strings.HasPrefix(r.Reason, seat.InUseReason) {
			out[r.Backend] = r
		}
	}
	return out
}

// freeInUse restarts a resting seat that still stands at the question, once for each rest, and tells how it went.
// Only the seat watch calls it, one seat after the other.
func (m *SeatManager) freeInUse(ctx context.Context, s store.Seat, rest store.SeatRest, mx mux.Multiplexer) {
	try := m.inUseTries[s.Callsign]
	if try.until != rest.Until {
		try = inUseTry{until: rest.Until}
	}
	if try.told || m.clock().Sub(try.looked) < inUseLookEvery {
		return
	}
	try.looked = m.clock()
	if stage, _, _, _, _ := m.currentSeatStage(ctx, s); stage == 0 {
		m.lookInUse(ctx, s, &try, mx)
	}
	if m.inUseTries == nil {
		m.inUseTries = map[string]inUseTry{}
	}
	m.inUseTries[s.Callsign] = try
}

// lookInUse looks at the seat's screen and does the next step: the restart, or telling whether it helped.
func (m *SeatManager) lookInUse(ctx context.Context, s store.Seat, try *inUseTry, mx mux.Multiplexer) {
	screen, err := mx.Capture(ctx, s.Session, 200)
	if err != nil {
		return
	}
	prof := m.profileFor(ctx, s.Profile)
	stuck := seat.InUseHalt(prof, screen)
	switch {
	case !try.restarted && stuck:
		try.restarted = true
		if _, err := m.Restart(ctx, m.nodeDefault(s.Node), s.Callsign); err != nil {
			log.Printf("agentflow: seat %s stands at \"in use elsewhere\" and could not be restarted: %v", s.Callsign, err)
		}
	case try.restarted && (stuck || seat.IdleState(prof, screen)):
		try.told = true
		m.tellInUse(ctx, s, try.until, !stuck)
	}
}

// tellInUse says whether the restart helped.
func (m *SeatManager) tellInUse(ctx context.Context, s store.Seat, until int64, helped bool) {
	word := "that did not help"
	if helped {
		word = "that helped"
	}
	log.Printf("agentflow: seat %s stood at \"in use elsewhere\" and was restarted; %s. It rests until %s.",
		s.Callsign, word, time.UnixMilli(until).Format("15:04"))
	_ = m.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, m.actor(), "seat.freed_in_use", "seat", s.Callsign, map[string]any{"helped": helped, "until": until})
		return err
	})
}
