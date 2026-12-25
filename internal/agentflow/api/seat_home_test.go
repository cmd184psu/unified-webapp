package api

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func seatHomeTestManager(t *testing.T, profiles string) (*SeatManager, *mux.Fake) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if profiles != "" {
		if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_profiles": profiles}); err != nil {
			t.Fatal(err)
		}
	}
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	return sm, fake
}

func createRunningSeat(t *testing.T, sm *SeatManager, callsign, profile, session string) {
	t.Helper()
	seat := store.Seat{
		Callsign: callsign, Provider: "p", Command: []string{"/bin/sleep", "30"},
		Workdir: t.TempDir(), Backend: "b-" + callsign, Profile: profile,
		Session: session, DesiredState: "running",
	}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
}

func TestSeatHomeProfileSharedByTwoSeats(t *testing.T) {
	sm, fake := seatHomeTestManager(t, `{"p1":{"home":"shared"},"p2":{"home":"shared"}}`)
	createRunningSeat(t, sm, "fb-1", "p1", "sess-1")
	createRunningSeat(t, sm, "fb-2", "p2", "sess-2")
	if got := fake.Created["sess-1"].Home; got != "shared" {
		t.Fatalf("first seat's home = %q, want shared", got)
	}
	if got := fake.Created["sess-2"].Home; got != "shared" {
		t.Fatalf("second seat's home = %q, want shared", got)
	}
}

func TestSeatHomeProfileWithoutHomeUsesCallsign(t *testing.T) {
	sm, fake := seatHomeTestManager(t, `{"p1":{}}`)
	createRunningSeat(t, sm, "fb-1", "p1", "sess-1")
	if got := fake.Created["sess-1"].Home; got != "fb-1" {
		t.Fatalf("home = %q, want callsign fb-1", got)
	}
}

func TestSeatHomeProfileUnsafeFallsBackToCallsign(t *testing.T) {
	for _, home := range []string{"../x", "a/b", "   ", "..", ".", `a\b`} {
		t.Run(home, func(t *testing.T) {
			sm, fake := seatHomeTestManager(t, `{"p1":{"home":"`+home+`"}}`)
			createRunningSeat(t, sm, "fb-1", "p1", "sess-1")
			if got := fake.Created["sess-1"].Home; got != "fb-1" {
				t.Fatalf("unsafe home %q gave home %q, want callsign fb-1", home, got)
			}
		})
	}
}

func TestSeatAccountSharedHomeReportsSameEmail(t *testing.T) {
	sm, _ := seatHomeTestManager(t, `{"p1":{"home":"shared"},"p2":{"home":"shared"}}`)
	root := sm.seatHomesRootForTest(t)
	creds := filepath.Join(root, "homes", "shared", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"default":{"name":"Shared User","email":"shared@example.com"}}`
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	createRunningSeat(t, sm, "fb-1", "p1", "sess-1")
	createRunningSeat(t, sm, "fb-2", "p2", "sess-2")
	for _, cs := range []string{"fb-1", "fb-2"} {
		got, err := sm.Get(context.Background(), "local", cs)
		if err != nil {
			t.Fatal(err)
		}
		if got.AccountEmail != "shared@example.com" {
			t.Fatalf("seat %s email = %q, want shared@example.com", cs, got.AccountEmail)
		}
	}
}

func (m *SeatManager) seatHomesRootForTest(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := m.Store.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	return root
}

// A seat's program sees its tasks, its working folder and its own home, and nothing else of AF's or of the other seats'.
func TestASeatStartsInsideAFence(t *testing.T) {
	sm, fake := seatHomeTestManager(t, `{"p1":{"home":"home-1"}}`)
	root := sm.seatHomesRootForTest(t)
	sm.DataDir = t.TempDir()
	createRunningSeat(t, sm, "fb-1", "p1", "sess-1")
	started := fake.Created["sess-1"]
	want, err := sandbox.Fence{
		Closed: []string{sm.DataDir, root},
		Open:   []string{started.Dir, filepath.Join(sm.DataDir, "stages"), filepath.Join(sm.DataDir, "worktrees"), filepath.Join(root, "homes", "home-1")},
	}.Wrap([]string{"/bin/sleep", "30"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(started.Argv, want) {
		t.Fatalf("started as %q, want %q", started.Argv, want)
	}
}
