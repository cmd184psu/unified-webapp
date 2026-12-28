package api

import (
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (n *clusterNode) seatsPage() HomesView {
	n.t.Helper()
	return decode[HomesView](n.t, n.ok("GET", "/api/homes", nil, http.StatusOK))
}

func (n *clusterNode) placeOf(home string) HomePlace {
	n.t.Helper()
	for _, h := range n.seatsPage().Homes {
		if h.Name == home && h.Place != nil {
			return *h.Place
		}
	}
	n.t.Fatalf("%s does not say where %s is", n.name, home)
	return HomePlace{}
}

func TestAHomeStaysOnTheComputerTheOwnerChose(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	if p := mac.placeOf("home-1"); p.At != "mac" || p.To != "mac" || p.Pinned || p.Moving {
		t.Errorf("a home nobody moved: %+v", p)
	}
	mac.ok("PUT", "/api/nodes/homes/home-1", map[string]any{"node": "mac", "pin": true}, http.StatusOK)
	step(mac, box, mac, box)
	for _, n := range []*clusterNode{mac, box} {
		if p := n.placeOf("home-1"); !p.Pinned || p.To != "mac" {
			t.Errorf("%s shows the chosen home as %+v", n.name, p)
		}
	}
	box.ok("PUT", "/api/nodes/homes/home-1", map[string]any{"pin": false}, http.StatusOK)
	step(box, mac, box)
	if p := mac.placeOf("home-1"); p.Pinned || p.At != "mac" {
		t.Errorf("a home left to AF again: %+v", p)
	}
	if c := mac.seatsPage().Computers; len(c) != 2 || !c[0].Here || c[0].Off || c[1].Off {
		t.Errorf("computers: %+v", c)
	}
}

func TestAProviderIsSwitchedOffForOneComputerOnly(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	key := store.Backend{Name: "beam-key", APIType: "openai_compatible", Host: "http://127.0.0.1:1", Slots: 2, Models: []store.BackendModel{{Model: "Beam-1.0"}}}
	for _, n := range []*clusterNode{mac, box} {
		if err := n.st.CreateBackend(t.Context(), "t", key); err != nil {
			t.Fatal(err)
		}
	}
	mac.ok("PUT", "/api/providers/beam-key/switch", map[string]any{"node": "box", "on": false}, http.StatusOK)
	if !providerOn(t, mac, "beam-key", "") || providerOn(t, mac, "beam-key", "box") || providerOn(t, box, "beam-key", "") {
		t.Errorf("providers on mac: %+v; on box: %+v", mac.seatsPage().Providers, box.seatsPage().Providers)
	}
	mac.ok("PUT", "/api/providers/nobody/switch", map[string]any{"on": false}, http.StatusNotFound)
}

func providerOn(t *testing.T, n *clusterNode, name, node string) bool {
	t.Helper()
	for _, p := range n.seatsPage().Providers {
		if p.Name == name && p.Node == node {
			return p.Beam && p.On
		}
	}
	t.Fatalf("%s does not show %s of %q", n.name, name, node)
	return false
}

// Home 1 of Grok and Home 1 of Freebuff are two accounts.
func TestHomesOfTwoMakersKeepTheirOwnAccounts(t *testing.T) {
	f := homesFlow(t)
	ctx := t.Context()
	if err := f.api.setHomeAccount(ctx, "t", "grok", "home-1", "grok@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := f.api.setHomeAccount(ctx, "t", "freebuff", "home-1", "free@example.com"); err != nil {
		t.Fatal(err)
	}
	set, err := f.st.GetSettings(ctx)
	if err != nil || set.HomeAccount("grok", "home-1") != "grok@example.com" || set.HomeAccount("freebuff", "home-1") != "free@example.com" {
		t.Errorf("accounts = %v, %v", set.HomeAccounts, err)
	}
}
