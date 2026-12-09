package api

import (
	"context"
	"testing"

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
