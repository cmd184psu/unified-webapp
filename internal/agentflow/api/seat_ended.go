package api

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A seat's program can end while its terminal stays, with the last thing it said on the screen. Such a seat looked as
// if it was running and got work (UNIFIED-260). The page now says what it stopped on, and AF starts it again.

// endedAgainAfter is how long AF leaves a seat alone whose program it has started again.
const endedAgainAfter = 5 * time.Minute

const programEnded = "its program ended"

// endedHalt is what a seat stopped at when its program has ended, empty while it runs.
func endedHalt(ctx context.Context, mx mux.Multiplexer, session string) string {
	if dead, err := mx.Dead(ctx, session); err != nil || !dead {
		return ""
	}
	screen, err := mx.Capture(ctx, session, 50)
	if last := lastWords(screen); err == nil && last != "" {
		return programEnded + ": " + last
	}
	return programEnded
}

// lastWords is the last line of a screen that says something.
func lastWords(screen string) string {
	lines := strings.Split(strings.TrimSpace(screen), "\n")
	line := []rune(strings.TrimSpace(lines[len(lines)-1]))
	return string(line[:min(len(line), 200)])
}

// startEnded starts a seat again whose program has ended. Only the seat watch calls it.
func (m *SeatManager) startEnded(ctx context.Context, s store.Seat, mx mux.Multiplexer) {
	if m.clock().Sub(m.endedStarts[s.Callsign]) < endedAgainAfter {
		return
	}
	why := endedHalt(ctx, mx, s.Session)
	if why == "" || len(s.Command) == 0 {
		return
	}
	if b, err := m.Store.GetBackend(ctx, s.Backend); err == nil && b.Retired {
		return // its home is switched off
	}
	if m.endedStarts == nil {
		m.endedStarts = map[string]time.Time{}
	}
	m.endedStarts[s.Callsign] = m.clock()
	log.Printf("agentflow: seat %s is started again: %s", s.Callsign, why)
	if _, err := m.Restart(ctx, m.nodeDefault(s.Node), s.Callsign); err != nil {
		log.Printf("agentflow: seat %s could not be started again: %v", s.Callsign, err)
		return
	}
	_ = m.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, m.actor(), "seat.session_restarted", "seat", s.Callsign, map[string]any{"callsign": s.Callsign, "session": s.Session, "why": why})
		return err
	})
}
