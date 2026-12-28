package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// homesFlow is a service with two homes of two seats each; only home-1 has a sign-in.
func homesFlow(t *testing.T) *flow {
	t.Helper()
	return homesFlowWith(t, envOpt{})
}

// homesFlowWith is homesFlow with engine options.
func homesFlowWith(t *testing.T, opt envOpt) *flow {
	t.Helper()
	opt.widthZero = true
	f := newFlow(t, opt)
	root := t.TempDir()
	ctx := context.Background()
	st := f.st
	profiles := `{"p1":{"home":"home-1"},"p2":{"home":"home-2"}}`
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": profiles, "seat_mux": "termsvc:" + filepath.Join(root, "termd.sock")}); err != nil {
		t.Fatal(err)
	}
	login := filepath.Join(root, "homes", "home-1", ".config", "manicode")
	if err := os.MkdirAll(login, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(login, "credentials.json"), []byte(`{"default":{"email":"one@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Actor: "t"}
	f.api.deps.SeatManager = sm
	for _, name := range []string{"1a", "1b", "2a", "2b"} {
		if err := st.CreateBackend(ctx, "t", store.Backend{Name: "b-fb-" + name, APIType: "freebuff_seat", Slots: 1, Models: []store.BackendModel{{Model: "m"}}}); err != nil {
			t.Fatal(err)
		}
		seat := store.Seat{Callsign: "fb-" + name, Provider: "freebuff", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(),
			Backend: "b-fb-" + name, Profile: "p" + name[:1], Session: "s" + name, DesiredState: "running"}
		if _, err := sm.Create(ctx, "local", seat); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestHomesGroupTheSeatsOfOneAccount(t *testing.T) {
	f := homesFlow(t)
	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	if len(view.Homes) != 2 || len(view.Homes[0].Seats) != 2 {
		t.Fatalf("homes = %+v, want two with two seats each", view.Homes)
	}
	if h := view.Homes[0]; h.Name != "home-1" || h.State != HomeReady || h.Account != "one@example.com" {
		t.Errorf("first home = %+v", h)
	}
	if h := view.Homes[1]; h.State != HomeSignedOut {
		t.Errorf("a home without a sign-in = %+v", h)
	}
	board := decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 1 || board.Needs[0].Kind != engine.NeedSeat || board.Needs[0].Message != "Home 2 needs you to sign in." {
		t.Errorf("needs = %+v, want the sign-in of home 2", board.Needs)
	}

	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-2", map[string]any{"on": false}, http.StatusOK))
	if view.Homes[1].State != HomeOff {
		t.Errorf("a home that was switched off = %+v", view.Homes[1])
	}
	board = decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 0 {
		t.Errorf("a home that is off needs nobody: %+v", board.Needs)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-2", map[string]any{"on": true}, http.StatusOK))
	if view.Homes[1].State != HomeSignedOut {
		t.Errorf("a home that was switched on again = %+v", view.Homes[1])
	}
	f.ok("PUT", "/api/homes/home-9", map[string]any{"on": true}, http.StatusNotFound)
}

func TestARestingSeatRestsItsHome(t *testing.T) {
	f := homesFlow(t)
	until := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	if _, err := f.st.RestSeat(context.Background(), "b-fb-1a", "m", "refused", 3, time.Now(), until); err != nil {
		t.Fatal(err)
	}
	h := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0]
	if h.State != HomeResting || h.Strikes != 3 || h.Until != until.UnixMilli() {
		t.Errorf("home = %+v, want it resting until %d with 3 strikes", h, until.UnixMilli())
	}
}

func TestAnotherAccountInAHomeIsCalledOut(t *testing.T) {
	f := homesFlow(t)
	view := decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"account": "own@example.com"}, http.StatusOK))
	if h := view.Homes[0]; h.Account != "own@example.com" || h.SignedIn != "one@example.com" {
		t.Fatalf("home = %+v, want its own account and who is signed in", h)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"account": "one@example.com"}, http.StatusOK))
	if h := view.Homes[0]; h.Account != h.SignedIn {
		t.Errorf("home = %+v, want the owner's acceptance of the account", h)
	}
	if h := view.Homes[0]; h.State != HomeReady || len(h.Seats) != 2 {
		t.Errorf("a change of account must not switch the home: %+v", h)
	}
}

func TestAHomeIsPutOnTheFastModelAndBack(t *testing.T) {
	f := homesFlow(t)
	if h := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0]; h.Fast {
		t.Errorf("a home nobody changed is fast: %+v", h)
	}
	view := decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"fast": true}, http.StatusOK))
	if !view.Homes[0].Fast || view.Homes[1].Fast {
		t.Errorf("homes = %+v, want only the first fast", view.Homes)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"fast": false}, http.StatusOK))
	if view.Homes[0].Fast || view.Homes[0].State != HomeReady {
		t.Errorf("home = %+v, want it back as it was", view.Homes[0])
	}
	f.ok("PUT", "/api/homes/home-9", map[string]any{"fast": true}, http.StatusNotFound)
}

// useUp notes that the account of a seat is used up until a time.
func useUp(t *testing.T, st *store.Store, backend string, until time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := st.NoteUsedUp(ctx, store.UsageLimit{Backend: backend, Model: "m", Said: "Not enough hours"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.RestBackendUntil(ctx, backend, store.RestUsedUp, until, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestAUsedUpSeatSaysWhenItIsBack(t *testing.T) {
	f := homesFlow(t)
	until := time.Now().Add(3 * time.Hour)
	useUp(t, f.st, "b-fb-1a", until)
	seats := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0].Seats
	if seats[0].Until != until.UnixMilli() || seats[1].Until != 0 {
		t.Errorf("the seats are back at %d and %d, want %d and 0", seats[0].Until, seats[1].Until, until.UnixMilli())
	}
}

// noFallbackSeats is a seat control whose home has no known free fallback model.
type noFallbackSeats struct{ *recordingSeatControl }

func (*noFallbackSeats) HomeFallbackModels(context.Context, string) ([]string, bool) {
	return nil, true
}

// noteHomeUsedUp records that a home is used up on a model until a time.
func noteHomeUsedUp(t *testing.T, st *store.Store, home, model string, until time.Time) {
	t.Helper()
	if err := st.NoteHomeUsedUp(context.Background(), home, model, until.UnixMilli(), store.RefusalHours, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestLimitHomesAPIUsedUp checks the used-up list of a home and when the whole home rests.
func TestLimitHomesAPIUsedUp(t *testing.T) {
	f := homesFlow(t)
	now := time.Now().Truncate(time.Millisecond)
	deepseekUntil := now.Add(time.Hour)
	beamUntil := now.Add(2 * time.Hour)
	noteHomeUsedUp(t, f.st, "home-1", "DeepSeek", deepseekUntil)
	noteHomeUsedUp(t, f.st, "home-1", "Beam 1.0", beamUntil)
	h := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0]
	if h.State != HomeReady {
		t.Errorf("partial used-up home state = %q, want %q", h.State, HomeReady)
	}
	wantPartial := []HomeUsedUpItem{{Model: "DeepSeek", Until: deepseekUntil.UnixMilli()}, {Model: "Beam 1.0", Until: beamUntil.UnixMilli()}}
	if !slices.Equal(h.UsedUp, wantPartial) {
		t.Errorf("partial used_up = %+v, want %+v", h.UsedUp, wantPartial)
	}

	solarUntil := now.Add(3 * time.Hour)
	noteHomeUsedUp(t, f.st, "home-1", "Solar Pro 4", solarUntil)
	h = decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0]
	if h.State != HomeReady {
		t.Errorf("all used-up home with fallback available state = %q, want %q", h.State, HomeReady)
	}
	wantAll := []HomeUsedUpItem{
		{Model: "DeepSeek", Until: deepseekUntil.UnixMilli()},
		{Model: "Beam 1.0", Until: beamUntil.UnixMilli()},
		{Model: "Solar Pro 4", Until: solarUntil.UnixMilli()},
	}
	if !slices.Equal(h.UsedUp, wantAll) {
		t.Errorf("all used_up = %+v, want %+v", h.UsedUp, wantAll)
	}

	f2 := homesFlowWith(t, envOpt{seats: &noFallbackSeats{recordingSeatControl: &recordingSeatControl{}}})
	now2 := time.Now().Truncate(time.Millisecond)
	earliest := now2.Add(time.Hour)
	noteHomeUsedUp(t, f2.st, "home-1", "Beam 1.0", now2.Add(2*time.Hour))
	noteHomeUsedUp(t, f2.st, "home-1", "Solar Pro 4", now2.Add(3*time.Hour))
	noteHomeUsedUp(t, f2.st, "home-1", "DeepSeek", earliest)
	if err := f2.eng.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f2.eng.HomeNoFallback("home-1") {
		t.Fatal("engine did not block fallback for home-1")
	}
	h2 := decode[HomesView](t, f2.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[0]
	if h2.State != HomeResting || h2.Until != earliest.UnixMilli() {
		t.Errorf("all used-up home with no fallback = state %q until %d, want %q until %d", h2.State, h2.Until, HomeResting, earliest.UnixMilli())
	}
	if len(h2.UsedUp) != 3 {
		t.Errorf("used_up = %+v, want three models", h2.UsedUp)
	}
}

// TestLimitClearUsedUpAPI checks that clearing one model at once returns the home's seats to it.
func TestLimitClearUsedUpAPI(t *testing.T) {
	f := homesFlow(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	noteHomeUsedUp(t, f.st, "home-1", "DeepSeek", now.Add(time.Hour))
	noteHomeUsedUp(t, f.st, "home-1", "Beam 1.0", now.Add(2*time.Hour))
	noteHomeUsedUp(t, f.st, "home-1", "Solar Pro 4", now.Add(3*time.Hour))
	for _, backend := range []string{"b-fb-1a", "b-fb-1b"} {
		if err := f.st.SetSeatLastModel(ctx, backend, "DeepSeek"); err != nil {
			t.Fatal(err)
		}
	}
	view := decode[HomesView](t, f.ok("POST", "/api/homes/home-1/used-up/clear", map[string]string{"model": "DeepSeek"}, http.StatusOK))
	h := view.Homes[0]
	if len(h.UsedUp) != 2 {
		t.Fatalf("used_up after clear = %+v, want two models", h.UsedUp)
	}
	for _, item := range h.UsedUp {
		if item.Model == "DeepSeek" {
			t.Errorf("used_up still lists the cleared model: %+v", h.UsedUp)
		}
	}
	active, err := f.st.ActiveHomeUsedUp(ctx, "home-1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 {
		t.Errorf("active used_up = %+v, want two models", active)
	}
	for _, backend := range []string{"b-fb-1a", "b-fb-1b"} {
		state, err := f.st.GetSeatModelState(ctx, backend)
		if err != nil {
			t.Fatal(err)
		}
		if !state.Reclaim {
			t.Errorf("seat %s reclaim = false, want true", backend)
		}
	}
	f.ok("POST", "/api/homes/home-1/used-up/clear", map[string]string{"model": "   "}, http.StatusBadRequest)
	f.ok("POST", "/api/homes/home-9/used-up/clear", map[string]string{"model": "Beam 1.0"}, http.StatusNotFound)
}

// An account with too few hours for the fast model may have enough for the one that costs less.
func TestAUsedUpSeatWorksAgainWhenItsHomeIsNoLongerFast(t *testing.T) {
	f := homesFlow(t)
	f.ok("PUT", "/api/homes/home-1", map[string]any{"fast": true}, http.StatusOK)
	useUp(t, f.st, "b-fb-1a", time.Now().Add(3*time.Hour))
	if view := decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"fast": true}, http.StatusOK)); view.Homes[0].Seats[0].Until == 0 {
		t.Error("the seat works again although nothing changed")
	}
	if view := decode[HomesView](t, f.ok("PUT", "/api/homes/home-1", map[string]any{"fast": false}, http.StatusOK)); view.Homes[0].Seats[0].Until != 0 {
		t.Error("the seat still waits for hours it does not need")
	}
}
