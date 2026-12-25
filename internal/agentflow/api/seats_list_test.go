package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// meetingMux answers a seat's screen only when every seat has been asked for its own.
type meetingMux struct {
	*mux.Fake
	asked chan struct{} // has a place for each seat
}

func (m meetingMux) Capture(ctx context.Context, name string, lines int) (string, error) {
	select {
	case m.asked <- struct{}{}:
		for len(m.asked) < cap(m.asked) && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
	default:
	}
	return "ready", ctx.Err()
}

// A page shows every seat, and each terminal takes its time to answer.
func TestTheSeatsAreAskedAtTheSameTime(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	names := []string{"fb-1", "fb-2", "fb-3"}
	term := meetingMux{Fake: &mux.Fake{}, asked: make(chan struct{}, len(names))}
	t.Cleanup(term.KillAll)
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return term, nil }}
	for _, name := range names {
		if err := st.CreateSeat(t.Context(), "t", store.Seat{Callsign: name, Node: "local", Provider: "p", Workdir: t.TempDir(), Backend: "b-" + name, Profile: "freebuff", Session: name, DesiredState: "running"}); err != nil {
			t.Fatal(err)
		}
		if err := term.Create(t.Context(), mux.Spec{Name: name, Dir: t.TempDir(), Argv: []string{"/bin/sleep", "30"}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	seats, err := sm.List(ctx, "local")
	if err != nil || ctx.Err() != nil || len(seats) != len(names) {
		t.Fatalf("%d seats, %v, %v", len(seats), err, ctx.Err())
	}
	for i, s := range seats {
		if s.Callsign != names[i] || s.State != "running" {
			t.Errorf("seat %d is %s, %s", i, s.Callsign, s.State)
		}
	}
}
