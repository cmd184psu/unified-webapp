package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The seats of a home ended at their start with an error. They were shown as running and got reviews.
func TestASeatWhoseProgramEndedSaysSoAndIsStartedAgain(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll(); st.Close() })
	now := time.Now()
	m := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		Clock: func() time.Time { return now }, Actor: "t"}
	starts := filepath.Join(dir, "starts")
	seat := store.Seat{Callsign: "fb-9a", Provider: "freebuff", Command: []string{"/bin/sh", "-c", "echo x >> " + starts + "; echo 'bwrap: cannot mount'"},
		Workdir: dir, Backend: "fb-9a", Profile: "freebuff", Session: "af-fb-9a", DesiredState: "running", Node: "local"}
	if _, err := m.Create(ctx, "local", seat); err != nil {
		t.Fatal(err)
	}
	started := func() int {
		b, _ := os.ReadFile(starts)
		return strings.Count(string(b), "x")
	}
	ended := func(times int) {
		t.Helper()
		for i := 0; i < 300; i++ {
			if dead, _ := fake.Dead(ctx, seat.Session); dead && started() == times {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the program was started %d times, want %d", started(), times)
	}
	ended(1)
	if got := m.seatState(ctx, seat, fake); got.State != "needs_attention" || stuckWord(got.Halt) != "Its program ended: bwrap: cannot mount" {
		t.Fatalf("state %q, halt %q", got.State, got.Halt)
	}
	watchSeat(t, m, &now, 1)
	ended(2)
	watchSeat(t, m, &now, 3) // it ended again at once: it is left alone for a while
	ended(2)
	now = now.Add(endedAgainAfter)
	watchSeat(t, m, &now, 1)
	ended(3)
	if err := st.RetireBackend(ctx, "t", seat.Backend); err != nil {
		t.Fatal(err)
	}
	now = now.Add(endedAgainAfter)
	watchSeat(t, m, &now, 1)
	ended(3) // its home is switched off
}
