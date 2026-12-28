package api

import (
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The setting adds and removes Grok seats at once. A home that is switched off stays off when it gets another seat.
func TestTheSettingSaysHowManySeatsAGrokHomeHas(t *testing.T) {
	f, _ := grokHomesFlow(t)
	check := func(step string, seats int, offHome string) {
		t.Helper()
		view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
		if len(view.Homes) != len(providerHomes) {
			t.Fatalf("%s: homes = %+v", step, view.Homes)
		}
		for _, h := range view.Homes {
			if len(h.Seats) != seats || (h.State == HomeOff) != (h.Name == offHome) {
				t.Errorf("%s: %s has %d seats and is %s, want %d seats and only %q off", step, h.Name, len(h.Seats), h.State, seats, offHome)
			}
		}
	}
	set := func(n string) { f.ok("PUT", "/api/settings", map[string]string{store.TuneGrokSeats: n}, http.StatusOK) }

	check("at first", 2, "")
	set("1")
	check("one seat", 1, "")
	f.ok("PUT", "/api/homes/home-2?provider=grok", map[string]any{"on": false}, http.StatusOK)
	set("3")
	check("three seats, home 2 off", 3, "home-2")
	set("1")
	check("one seat again", 1, "home-2")
	for _, name := range []string{"b-grok-home-1-b", "b-grok-home-1-c"} {
		if b, err := f.st.GetBackend(t.Context(), name); err == nil && !b.Retired {
			t.Errorf("%s can still get work: %+v", name, b)
		}
	}
	f.ok("PUT", "/api/homes/home-2?provider=grok", map[string]any{"on": true}, http.StatusOK)
	check("home 2 on again", 1, "")
}

func TestAGrokHomeHasOneSeatUnlessTheSettingsSayMore(t *testing.T) {
	f := newFlow(t, envOpt{})
	set, err := f.st.GetSettings(t.Context())
	if err != nil || set.Tuned(store.TuneGrokSeats) != 1 {
		t.Errorf("%d seats, %v; want one", set.Tuned(store.TuneGrokSeats), err)
	}
}

// The number is the same on every computer of the cluster, and so are the seats it makes.
func TestTheNumberOfGrokSeatsReachesTheOtherComputers(t *testing.T) {
	a, b := grokClusterNode(t, "a", "2"), grokClusterNode(t, "b", "1")
	pairNodes(t, a, b)
	step(a, b)
	a.ok("PUT", "/api/settings", map[string]string{store.TuneGrokSeats: "1"}, http.StatusOK)
	step(a, b)
	wantText(t, "seats per home on b", b.setting(store.TuneGrokSeats), "1")
	for _, n := range []*clusterNode{a, b} {
		seats, err := n.st.ListSeats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		grok := 0
		for _, s := range seats {
			if s.Provider == "grok" {
				grok++
			}
		}
		if grok != len(providerHomes) {
			t.Errorf("%s has %d Grok seats, want one in each home", n.name, grok)
		}
	}
}
