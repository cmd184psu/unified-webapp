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
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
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

// The HomesView shows the running jobs of the providers of the other nodes too, with the node that runs them.
func TestHomesViewShowsProviderJobsOfPeers(t *testing.T) {
	alpha, beta := newClusterNode(t, "alpha", "1"), newClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	step(alpha, beta)
	alpha.provider("cpu", "http://cpu.example", "key-cpu")
	beta.provider("gpu", "http://gpu.example", "key-gpu")
	localJob := alpha.busy("cpu")
	peerJob := beta.busy("gpu")
	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	byName := map[string]Provider{}
	for _, p := range view.Providers {
		byName[p.Name] = p
	}
	if p, ok := byName["cpu"]; !ok || p.Node != "" || len(p.Jobs) != 1 || p.Jobs[0].Stage != localJob {
		t.Errorf("the local provider = %+v, want its job %d and no node", p, localJob)
	}
	if p, ok := byName["gpu"]; !ok || p.Node != "beta" || len(p.Jobs) != 1 || p.Jobs[0].Stage != peerJob {
		t.Errorf("the peer provider = %+v, want its job %d on beta", p, peerJob)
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

// grokHomeEmail is the sign-in email of a Grok home.
func grokHomeEmail(home string) string { return home + "@example.com" }

// signInGrokHome writes the sign-in file of a Grok home into the homes folder under root.
func signInGrokHome(t *testing.T, root, home, email string) {
	t.Helper()
	writeProviderFile(t, filepath.Join(root, "homes", home, ".grok", "auth.json"), `{"account":{"email":"`+email+`"}}`)
}

// signOutGrokHome removes the sign-in file of a Grok home.
func signOutGrokHome(t *testing.T, root, home string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, "homes", home, ".grok", "auth.json")); err != nil {
		t.Fatal(err)
	}
}

// signInGrokHomes signs all four Grok homes in under root.
func signInGrokHomes(t *testing.T, root string) {
	t.Helper()
	for _, home := range providerHomes {
		signInGrokHome(t, root, home, grokHomeEmail(home))
	}
}

// grokHome finds a home by name in a view.
func grokHome(t *testing.T, view HomesView, name string) Home {
	t.Helper()
	for _, h := range view.Homes {
		if h.Name == name {
			return h
		}
	}
	t.Fatalf("no home %s in %+v", name, view.Homes)
	return Home{}
}

// withoutGrok hides the computer's own grok, which a new Grok seat would start.
func withoutGrok(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", "/usr/bin:/bin")
}

// grokHomesFlow is a service with the four Grok homes of two seats each, all signed in. It returns the homes root.
func grokHomesFlow(t *testing.T) (*flow, string) {
	t.Helper()
	withoutGrok(t)
	f := newFlow(t, envOpt{widthZero: true})
	root := t.TempDir()
	ctx := context.Background()
	if err := f.st.UpdateSettings(ctx, "t", map[string]string{"seat_mux": "termsvc:" + filepath.Join(root, "termd.sock")}); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	sm := &SeatManager{Store: f.st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Actor: "t"}
	f.api.deps.SeatManager = sm
	signInGrokHomes(t, root)
	if err := f.api.ProvisionGrokHomes(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	return f, root
}

// grokClusterNode is a cluster node with its four Grok homes, all signed in.
func grokClusterNode(t *testing.T, name, rank string) *clusterNode {
	t.Helper()
	withoutGrok(t)
	n := newClusterNode(t, name, rank)
	signInGrokHomes(t, n.dataDir)
	if err := n.api.ProvisionGrokHomes(n.t.Context(), "local"); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGrokHomesProvisioned(t *testing.T) {
	f, _ := grokHomesFlow(t)
	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	if len(view.Homes) != len(providerHomes) {
		t.Fatalf("homes = %+v, want the four Grok homes", view.Homes)
	}
	for i, h := range view.Homes {
		want := providerHomes[i]
		if h.Name != want || h.Provider != "grok" || len(h.Seats) != 2 {
			t.Errorf("home = %+v, want %s with provider grok and two seats", h, want)
		}
		if h.State != HomeReady || h.SignedIn != grokHomeEmail(want) {
			t.Errorf("home %s = state %s signed in as %q, want ready as %q", h.Name, h.State, h.SignedIn, grokHomeEmail(want))
		}
	}
	if len(view.Terminals) != 0 {
		t.Errorf("terminals = %+v, want none: Grok seats belong to homes", view.Terminals)
	}
}

func TestAGrokHomeAccountIsItsSignIn(t *testing.T) {
	f, root := grokHomesFlow(t)
	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	for _, h := range view.Homes {
		if h.Account != h.SignedIn || h.Account != grokHomeEmail(h.Name) {
			t.Errorf("home %s = account %q signed in as %q, want both %q", h.Name, h.Account, h.SignedIn, grokHomeEmail(h.Name))
		}
	}
	signOutGrokHome(t, root, "home-4")
	view = decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-4"); h.SignedIn != "" || h.Account != "" {
		t.Errorf("a signed-out Grok home = account %q signed in as %q, want both empty", h.Account, h.SignedIn)
	}
}

func TestFreebuffAndGrokHomesOfTheSameNameStayApart(t *testing.T) {
	f, root := grokHomesFlow(t)
	ctx := context.Background()
	sm := f.api.deps.SeatManager
	writeProviderFile(t, filepath.Join(root, "homes", "home-1", ".config", "manicode", "credentials.json"), `{"default":{"email":"fb@example.com"}}`)
	if err := sm.seatHomeSaveProfile(ctx, "fb-home-1-profile", seat.Profile{Home: "home-1"}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.CreateBackend(ctx, "t", store.Backend{Name: "b-fb-home-1-a", APIType: "freebuff_seat", Slots: 1, Models: []store.BackendModel{{Model: "m"}}}); err != nil {
		t.Fatal(err)
	}
	fbSeat := store.Seat{Callsign: "home-1-a", Provider: "freebuff", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(),
		Backend: "b-fb-home-1-a", Profile: "fb-home-1-profile", Session: "s-fb-1a", DesiredState: "running"}
	if _, err := sm.Create(ctx, "local", fbSeat); err != nil {
		t.Fatal(err)
	}
	homesByKey := func(view HomesView) map[homeKey]Home {
		out := map[homeKey]Home{}
		for _, h := range view.Homes {
			out[homeKey{name: h.Name, provider: h.Provider}] = h
		}
		return out
	}
	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	got := homesByKey(view)
	fb, hasFB := got[homeKey{name: "home-1", provider: "freebuff"}]
	gr, hasGrok := got[homeKey{name: "home-1", provider: "grok"}]
	if !hasFB || !hasGrok {
		t.Fatalf("homes = %+v, want a Freebuff home-1 and a Grok home-1 apart", view.Homes)
	}
	if len(fb.Seats) != 1 || fb.Seats[0].Callsign != "home-1-a" || fb.SignedIn != "fb@example.com" || fb.State != HomeReady {
		t.Errorf("Freebuff home-1 = %+v, want only its seat signed in as fb@example.com and ready", fb)
	}
	if len(gr.Seats) != 2 || gr.Seats[0].Callsign != "grok-home-1-a" || gr.Seats[1].Callsign != "grok-home-1-b" || gr.SignedIn != grokHomeEmail("home-1") || gr.State != HomeReady {
		t.Errorf("Grok home-1 = %+v, want only its two seats signed in as %q and ready", gr, grokHomeEmail("home-1"))
	}

	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-1?provider=grok", map[string]any{"on": false}, http.StatusOK))
	got = homesByKey(view)
	if h := got[homeKey{name: "home-1", provider: "grok"}]; h.State != HomeOff {
		t.Errorf("Grok home-1 after a switch off = %+v, want off", h)
	}
	if h := got[homeKey{name: "home-1", provider: "freebuff"}]; h.State != HomeReady {
		t.Errorf("Freebuff home-1 after switching off the Grok home = %+v, want ready", h)
	}
	fbBackend, err := f.st.GetBackend(ctx, "b-fb-home-1-a")
	if err != nil {
		t.Fatal(err)
	}
	if fbBackend.Retired {
		t.Error("the Freebuff backend was retired with the Grok home")
	}
	grokBackend, err := f.st.GetBackend(ctx, "b-grok-home-1-a")
	if err != nil {
		t.Fatal(err)
	}
	if !grokBackend.Retired {
		t.Error("the Grok backend was not retired with its home")
	}
}

func TestGrokHomeSwitchOnOff(t *testing.T) {
	f, root := grokHomesFlow(t)
	view := decode[HomesView](t, f.ok("PUT", "/api/homes/home-2", map[string]any{"on": false}, http.StatusOK))
	if h := grokHome(t, view, "home-2"); h.State != HomeOff {
		t.Errorf("a Grok home that was switched off = %+v", h)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-2", map[string]any{"on": true}, http.StatusOK))
	if h := grokHome(t, view, "home-2"); h.State != HomeReady {
		t.Errorf("a Grok home that was switched on again = %+v", h)
	}

	signOutGrokHome(t, root, "home-4")
	view = decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-4"); h.State != HomeSignedOut {
		t.Fatalf("a Grok home without a sign-in = %+v, want signed out", h)
	}
	board := decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 1 || board.Needs[0].Message != "Home 4 needs you to sign in." {
		t.Errorf("needs = %+v, want the sign-in of home 4", board.Needs)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-4", map[string]any{"on": false}, http.StatusOK))
	if h := grokHome(t, view, "home-4"); h.State != HomeOff {
		t.Errorf("a signed-out Grok home that was switched off = %+v", h)
	}
	board = decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 0 {
		t.Errorf("a Grok home that is off needs nobody: %+v", board.Needs)
	}
	view = decode[HomesView](t, f.ok("PUT", "/api/homes/home-4", map[string]any{"on": true}, http.StatusOK))
	if h := grokHome(t, view, "home-4"); h.State != HomeSignedOut {
		t.Errorf("a signed-out Grok home that was switched on again = %+v", h)
	}
}

func TestGrokUsedUpPropagates(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	until := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	if err := alpha.api.RestGrokHome(t.Context(), "home-1", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	h := grokHome(t, view, "home-1")
	if h.State != HomeResting || h.Until != until.UnixMilli() || len(h.Seats) != 2 {
		t.Fatalf("home-1 on alpha = %+v, want resting until %d with two seats", h, until.UnixMilli())
	}
	for _, seat := range h.Seats {
		if seat.Until != until.UnixMilli() {
			t.Errorf("seat %s on alpha is back at %d, want %d: the used-up home blocks both seats", seat.Callsign, seat.Until, until.UnixMilli())
		}
	}
	view = decode[HomesView](t, beta.ok("GET", "/api/homes", nil, http.StatusOK))
	h = grokHome(t, view, "home-1")
	if h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-1 on beta = %+v, want it resting until %d as on alpha", h, until.UnixMilli())
	}
	for _, seat := range h.Seats {
		if seat.Until != until.UnixMilli() {
			t.Errorf("seat %s on beta is back at %d, want %d", seat.Callsign, seat.Until, until.UnixMilli())
		}
	}
	if err := alpha.api.ClearGrokHomeRest(t.Context(), "home-1"); err != nil {
		t.Fatal(err)
	}
	view = decode[HomesView](t, beta.ok("GET", "/api/homes", nil, http.StatusOK))
	h = grokHome(t, view, "home-1")
	if h.State != HomeReady || h.Until != 0 {
		t.Fatalf("home-1 on beta after alpha cleared the rest = %+v, want ready", h)
	}
	for _, seat := range h.Seats {
		if seat.Until != 0 {
			t.Errorf("seat %s on beta still waits until %d after alpha cleared the rest", seat.Callsign, seat.Until)
		}
	}
}

func TestGrokUsedUpAsksNothing(t *testing.T) {
	f, root := grokHomesFlow(t)
	signOutGrokHome(t, root, "home-2")
	if err := f.api.RestGrokHome(context.Background(), "home-1", store.RestUsedUp, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	board := decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 1 || board.Needs[0].Kind != engine.NeedSeat || board.Needs[0].Message != "Home 2 needs you to sign in." {
		t.Errorf("needs = %+v, want only the sign-in of home 2: a used-up home asks nothing", board.Needs)
	}
}

func TestGrokTwoSeatsPerHomePerComputer(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	step(alpha, beta)
	for _, paired := range []struct {
		here, there *clusterNode
	}{{alpha, beta}, {beta, alpha}} {
		n := paired.here
		view := decode[HomesView](t, n.ok("GET", "/api/homes", nil, http.StatusOK))
		if len(view.Homes) != 2*len(providerHomes) {
			t.Fatalf("%s has homes %+v, want all four Grok accounts on each of the two computers", n.name, view.Homes)
		}
		for _, want := range providerHomes {
			for _, on := range []struct{ node string }{{""}, {paired.there.name}} {
				var found []Home
				for _, h := range view.Homes {
					if h.Name == want && h.Provider == "grok" && h.Node == on.node {
						found = append(found, h)
					}
				}
				if len(found) != 1 {
					t.Errorf("%s: found %d homes %s on node %q, want one", n.name, len(found), want, on.node)
					continue
				}
				if h := found[0]; len(h.Seats) != 2 {
					t.Errorf("%s: home = %+v, want %s on node %q with two seats", n.name, h, want, on.node)
				}
				if h := found[0]; h.State != HomeReady {
					t.Errorf("%s: home %s on node %q = state %s, want ready", n.name, h.Name, on.node, h.State)
				}
			}
		}
		if len(view.Terminals) != 0 {
			t.Errorf("%s: terminals = %+v, want none", n.name, view.Terminals)
		}
	}
}

func TestGrokHomeLimitBelongsToAccount(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	until := time.Now().Add(2 * time.Hour).Truncate(time.Millisecond)
	if err := beta.api.RestGrokHome(t.Context(), "home-3", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-3 on alpha = %+v, want it resting until %d as on beta: the limit belongs to the account", h, until.UnixMilli())
	}
	for _, name := range []string{"home-1", "home-2", "home-4"} {
		if h := grokHome(t, view, name); h.State != HomeReady {
			t.Errorf("home %s on alpha = %+v, want ready: only the used-up account rests", name, h)
		}
	}
}

// homeRestedUntil is when the seats of a Grok home on a node are rested until, read from the node's store
// without loading its homes page. Zero means the home is not rested.
func homeRestedUntil(t *testing.T, n *clusterNode, home string) int64 {
	t.Helper()
	backends, err := n.api.grokHomeBackends(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, b := range backends {
		want[b] = true
	}
	modelUntil := map[string]int64{}
	rests, err := n.st.ModelRests(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rests {
		if want[r.Backend] && r.Reason == store.RestUsedUp {
			modelUntil[r.Backend] = max(modelUntil[r.Backend], r.Until)
		}
	}
	seatUntil := map[string]int64{}
	seatRests, err := n.st.SeatRests(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range seatRests {
		if want[r.Backend] && r.Reason == store.RestUsedUp {
			seatUntil[r.Backend] = max(seatUntil[r.Backend], r.Until)
		}
	}
	var until int64
	for _, b := range backends {
		if modelUntil[b] == 0 || modelUntil[b] != seatUntil[b] {
			return 0
		}
		until = modelUntil[b]
	}
	return until
}

// A rest found on one computer reaches the others through the background sync, with nobody loading their homes page.
func TestGrokRestReachesPeersWithoutAPageLoad(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	alpha.set("peer_poll_seconds", "1")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		alpha.api.RunGrokRestSync(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	until := time.Now().Add(2 * time.Hour).Truncate(time.Millisecond)
	if err := beta.api.RestGrokHome(t.Context(), "home-3", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "alpha to rest home-3", func() bool {
		return homeRestedUntil(t, alpha, "home-3") == until.UnixMilli()
	})
	if got := homeRestedUntil(t, alpha, "home-1"); got != 0 {
		t.Fatalf("home-1 on alpha is rested until %d, want only home-3 rested", got)
	}

	if err := beta.api.ClearGrokHomeRest(t.Context(), "home-3"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "alpha to clear home-3", func() bool {
		return homeRestedUntil(t, alpha, "home-3") == 0
	})
}

// A copied rest stays while the peer that found it does not answer: a network failure or a restart must not let
// this computer dispatch work to the used-up account.
func TestGrokCopiedRestStaysWhenPeerDoesNotAnswer(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	until := time.Now().Add(2 * time.Hour).Truncate(time.Millisecond)
	if err := beta.api.RestGrokHome(t.Context(), "home-3", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-3 on alpha = %+v, want resting until %d as on beta", h, until.UnixMilli())
	}
	beta.cutOff.Store(true)
	view = decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-3 on alpha while beta does not answer = %+v, want it resting until %d", h, until.UnixMilli())
	}
	if got := homeRestedUntil(t, alpha, "home-3"); got != until.UnixMilli() {
		t.Fatalf("home-3 on alpha is rested until %d while beta does not answer, want %d", got, until.UnixMilli())
	}
	beta.cutOff.Store(false)
	if err := beta.api.ClearGrokHomeRest(t.Context(), "home-3"); err != nil {
		t.Fatal(err)
	}
	view = decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeReady || h.Until != 0 {
		t.Fatalf("home-3 on alpha after beta answered without the rest = %+v, want ready", h)
	}
}

// A copied rest is cleared once its recorded until has passed, even when the peer that found it does not answer:
// the account is used up only until that time, so a later sync may release it.
func TestGrokCopiedRestClearsWhenRecordedUntilPassed(t *testing.T) {
	alpha, beta := grokClusterNode(t, "alpha", "1"), grokClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	until := time.Now().Add(100 * time.Millisecond).Truncate(time.Millisecond)
	if err := beta.api.RestGrokHome(t.Context(), "home-3", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-3 on alpha = %+v, want resting until %d as on beta", h, until.UnixMilli())
	}
	time.Sleep(time.Until(until.Add(20 * time.Millisecond)))
	beta.cutOff.Store(true)
	view = decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	if h := grokHome(t, view, "home-3"); h.State != HomeReady || h.Until != 0 {
		t.Fatalf("home-3 on alpha after recorded until passed while beta does not answer = %+v, want ready", h)
	}
	if got := homeRestedUntil(t, alpha, "home-3"); got != 0 {
		t.Fatalf("home-3 on alpha is rested until %d, want 0", got)
	}
}

func TestGrokUsedUpGetsNothing(t *testing.T) {
	f, _ := grokHomesFlow(t)
	until := time.Now().Add(3 * time.Second).Truncate(time.Millisecond)
	if err := f.api.RestGrokHome(context.Background(), "home-1", store.RestUsedUp, until); err != nil {
		t.Fatal(err)
	}
	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	h := grokHome(t, view, "home-1")
	if h.State != HomeResting || h.Until != until.UnixMilli() {
		t.Fatalf("home-1 = %+v, want resting until %d", h, until.UnixMilli())
	}
	for _, seat := range h.Seats {
		if seat.Until != until.UnixMilli() {
			t.Errorf("seat %s is back at %d, want %d: a used-up home gets nothing until it is back", seat.Callsign, seat.Until, until.UnixMilli())
		}
	}
	board := decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Needs) != 0 {
		t.Errorf("needs = %+v, want none: a used-up home asks nothing", board.Needs)
	}
	waitFor(t, "home-1 to be back", func() bool {
		v := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
		back := grokHome(t, v, "home-1")
		return back.State == HomeReady && back.Until == 0
	})
	view = decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	for _, seat := range grokHome(t, view, "home-1").Seats {
		if seat.Until != 0 {
			t.Errorf("seat %s still waits until %d after home-1 is back", seat.Callsign, seat.Until)
		}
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
