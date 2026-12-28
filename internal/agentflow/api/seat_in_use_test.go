package api

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const inUsePrompt = "Your paid session is in use elsewhere. Take over to move it here"

// stuckSeat is a seat whose program shows the question each time it starts, or only the first time when curable.
func stuckSeat(t *testing.T, curable bool) (*SeatManager, *mux.Fake, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll(); st.Close() })
	now := time.Now()
	m := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		Clock: func() time.Time { return now }, Actor: "t"}
	again := "echo '" + inUsePrompt + "'"
	if curable {
		again = "echo 'Enter a coding task or / for commands'"
	}
	script := "if [ -e " + dir + "/seen ]; then " + again + "; else touch " + dir + "/seen; echo '" + inUsePrompt + "'; fi; echo x >> " + dir + "/starts; exec cat"
	seat := store.Seat{Callsign: "fb-9a", Provider: "freebuff", Command: []string{"/bin/sh", "-c", script}, Workdir: dir,
		Backend: "fb-9a", Profile: "freebuff", Session: "af-fb-9a", DesiredState: "running", Node: "local"}
	if _, err := m.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	seatShows(t, fake, inUsePrompt)
	return m, fake, &now
}

func seatShows(t *testing.T, fake *mux.Fake, want string) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if screen, _ := fake.Capture(context.Background(), "af-fb-9a", 50); strings.Contains(screen, want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the seat never showed %q", want)
}

// watchSeat lets the seat watch look n times, each time after the pause between two looks.
func watchSeat(t *testing.T, m *SeatManager, now *time.Time, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		*now = now.Add(inUseLookEvery)
		if err := m.Reconcile(context.Background(), "local"); err != nil {
			t.Fatal(err)
		}
	}
}

func freedEvents(t *testing.T, m *SeatManager) int {
	t.Helper()
	events, err := m.Store.ListEvents(context.Background(), "seat", "fb-9a", 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Action == "seat.freed_in_use" {
			n++
		}
	}
	return n
}

func restSeat(t *testing.T, m *SeatManager, until time.Time) {
	t.Helper()
	if _, err := m.Store.RestSeat(context.Background(), "fb-9a", "q", "in use: a@example.com", 1, m.clock(), until); err != nil {
		t.Fatal(err)
	}
}

func TestARestingSeatInUseElsewhereIsStartedAgainOnce(t *testing.T) {
	m, fake, now := stuckSeat(t, true)
	watchSeat(t, m, now, 2)
	seatShows(t, fake, inUsePrompt) // no rest, so it is left alone
	restSeat(t, m, now.Add(10*time.Minute))
	watchSeat(t, m, now, 1)
	seatShows(t, fake, "Enter a coding task")
	watchSeat(t, m, now, 3)
	if n := freedEvents(t, m); n != 1 {
		t.Fatalf("told %d times how the restart went, want once", n)
	}
	if typed := fake.TypedInto("af-fb-9a"); len(typed) != 0 {
		t.Fatalf("typed %q at a seat that was in use elsewhere", typed)
	}
}

func TestASeatThatStaysInUseWaitsForItsNextRest(t *testing.T) {
	m, fake, now := stuckSeat(t, false)
	restSeat(t, m, now.Add(10*time.Minute))
	watchSeat(t, m, now, 1)
	seatShows(t, fake, inUsePrompt)
	watchSeat(t, m, now, 4)
	if n := freedEvents(t, m); n != 1 {
		t.Fatalf("restarted or told %d times during one rest, want once", n)
	}
	restSeat(t, m, now.Add(20*time.Minute))
	watchSeat(t, m, now, 1)
	seatShows(t, fake, inUsePrompt)
	watchSeat(t, m, now, 2)
	if n := freedEvents(t, m); n != 2 {
		t.Fatalf("told %d times after two rests, want 2", n)
	}
}

func TestASeatOfAHomeElsewhereIsNotStartedAgain(t *testing.T) {
	m, fake, now := stuckSeat(t, true)
	restSeat(t, m, now.Add(10*time.Minute))
	if err := m.Store.SeatLeaves(context.Background(), "fb-9a"); err != nil {
		t.Fatal(err)
	}
	if away, _ := m.Store.SeatsAway(context.Background()); away["fb-9a"] == "" {
		t.Fatal("the seat is not marked as being elsewhere")
	}
	watchSeat(t, m, now, 3)
	seatShows(t, fake, inUsePrompt)
	if n := freedEvents(t, m); n != 0 {
		t.Fatal("a seat of a home on another computer was restarted")
	}
}
