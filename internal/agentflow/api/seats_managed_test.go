package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestSeatsManagedBasic(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	// create backend profile settings already default
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/echo", "hi"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	_, _ = sm.Create(context.Background(), "local", seat)
	ms, err := sm.Get(context.Background(), "local", "cs")
	if err != nil {
		t.Fatal(err)
	}
	if ms.State == "" {
		t.Fatal("no state")
	}
	lst, err := sm.List(context.Background(), "local")
	if err != nil || len(lst) == 0 {
		t.Fatalf("list: %v %d", err, len(lst))
	}
	// reconcile missing session
	_ = fake.Kill(context.Background(), "sess")
	_ = sm.Reconcile(context.Background(), "local")
	if ok, _ := fake.Has(context.Background(), "sess"); !ok {
		t.Fatal("not restarted")
	}
	// stop
	_, _ = sm.Stop(context.Background(), "local", "cs")
	if ms2, _ := sm.Get(context.Background(), "local", "cs"); ms2.State != "stopped" {
		t.Fatalf("state %s", ms2.State)
	}
}

func TestSeatsManagedRestartCommandlessLeavesSession(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Actor: "t"}
	// pre-create the live session adopted by name
	if err := fake.Create(context.Background(), mux.Spec{Name: "sess", Argv: []string{"/bin/sleep", "30"}, Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	_, err := sm.Restart(context.Background(), "local", "cs")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	var fe *store.FieldError
	if !errors.As(err, &fe) || fe.Field != "command" {
		t.Fatalf("field = %+v", fe)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); !ok {
		t.Fatal("session killed")
	}
}

func TestSeatsManagedReconcileCommandlessRecordsEvent(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Actor: "t"}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running", Node: "local"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	// session missing
	if err := sm.Reconcile(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); ok {
		t.Fatal("session created")
	}
	evs, err := st.ListEvents(context.Background(), "seat", "cs", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("no event recorded")
	}
	found := false
	for _, e := range evs {
		if e.Action == "seat.session_missing" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("seat.session_missing event not recorded")
	}
	// dedup: second reconcile does not add another
	if err := sm.Reconcile(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	evs2, _ := st.ListEvents(context.Background(), "seat", "cs", 10)
	if len(evs2) != len(evs) {
		t.Fatalf("spam: %d -> %d", len(evs), len(evs2))
	}
}

func TestSeatsManagedRestingStatus(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Clock: func() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local) }}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/echo", "hi"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestSeat(context.Background(), "b", "freebuff", "refused", 2, sm.clock()); err != nil {
		t.Fatal(err)
	}
	ms, err := sm.Get(context.Background(), "local", "cs")
	if err != nil {
		t.Fatal(err)
	}
	if ms.State != "resting, strike 2" || ms.Status != "resting, strike 2" {
		t.Fatalf("state/status = %q/%q", ms.State, ms.Status)
	}
	lst, err := sm.List(context.Background(), "local")
	if err != nil || len(lst) == 0 {
		t.Fatalf("list: %v %d", err, len(lst))
	}
	if lst[0].State != "resting, strike 2" {
		t.Fatalf("list state = %q", lst[0].State)
	}
}
