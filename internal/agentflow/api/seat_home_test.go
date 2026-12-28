package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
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

// A stage on a Grok backend is queued into the seat's own callsign session, the session the
// Seats page watches; agentflow starts no session of its own for it.
func TestAGrokSeatStageIsQueuedIntoItsCallsignSession(t *testing.T) {
	withoutGrok(t)
	sm, fake := seatHomeTestManager(t, "")
	sm.QueueDir = t.TempDir()
	ctx := context.Background()
	if err := sm.seatHomeCreateGrokSeat(ctx, "local", "home-1", "grok-home-1-a", "running"); err != nil {
		t.Fatal(err)
	}
	prof := sm.profileFor(ctx, "grok-home-1-a")
	if prof.TmuxSession != "grok-home-1-a" || prof.Home != "home-1" {
		t.Fatalf("profile tmux_session = %q home = %q, want the callsign grok-home-1-a and home-1", prof.TmuxSession, prof.Home)
	}
	if s, err := sm.Store.GetSeat(ctx, "grok-home-1-a"); err != nil || s.Workdir != "/" {
		t.Fatalf("seat = %+v, %v; want / as its folder, which stands for one of its own", s, err)
	}
	if want := filepath.Join(sm.QueueDir, "grok-home-1-a.md"); prof.QueueFile != want {
		t.Fatalf("profile queue_file = %q, want %q", prof.QueueFile, want)
	}
	if err := fake.Create(ctx, mux.Spec{Name: "grok-home-1-a", Argv: []string{"/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prompt := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(prompt, []byte("Add a feature."), 0o600); err != nil {
		t.Fatal(err)
	}
	req := runner.Request{Role: "worker", Model: "grok-home-1-a", Backend: runner.Backend{Name: "b-grok-home-1-a", APIType: seat.APIType},
		Workdir: t.TempDir(), StageDir: dir, PromptPath: prompt,
		Job: runner.Job{Project: "demo.app", Effort: 3, Task: "T001", Stage: 42}}
	a := &seat.Adapter{
		Mux:      func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		Profiles: func(context.Context) map[string]seat.Profile { return map[string]seat.Profile{"grok-home-1-a": prof} },
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = a.Run(runCtx, req)
	}()
	queuedSession := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "queue-seat.json"))
		if err != nil {
			return ""
		}
		var st struct {
			Session string `json:"session"`
		}
		if json.Unmarshal(b, &st) != nil {
			return ""
		}
		return st.Session
	}
	waitFor(t, "the stage queued", func() bool { return queuedSession() != "" })
	if got := queuedSession(); got != "grok-home-1-a" {
		t.Fatalf("the stage was queued into %q, want the callsign session grok-home-1-a", got)
	}
	if names, _ := fake.List(ctx, ""); !slices.Equal(names, []string{"grok-home-1-a"}) {
		t.Fatalf("sessions = %v, want only the seat's own session", names)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the cancel")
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
		Open:   []string{started.Dir, filepath.Join(sm.DataDir, "stages"), filepath.Join(sm.DataDir, "jobs"), filepath.Join(sm.DataDir, "worktrees"), filepath.Join(root, "homes", "home-1")},
	}.Wrap([]string{"/bin/sleep", "30"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(started.Argv, want) {
		t.Fatalf("started as %q, want %q", started.Argv, want)
	}
}
