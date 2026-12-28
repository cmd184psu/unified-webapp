package api

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// signedIn signs the homes of a node in, all with the account of their name.
func (n *clusterNode) signedIn(homes ...string) {
	n.t.Helper()
	for _, h := range homes {
		login := filepath.Join(n.homesRoot(), h, ".config", "manicode")
		moveMust(n.t, os.MkdirAll(login, 0o755))
		moveMust(n.t, os.WriteFile(filepath.Join(login, "credentials.json"), []byte(`{"default":{"email":"`+h+`@example.com"}}`), 0o600))
	}
}

func (n *clusterNode) homesRoot() string { return filepath.Join(n.dataDir, "homes") }

// hadHome gives a node a home that was used there once and has left, switched on or off.
func (n *clusterNode) hadHome(home string, on bool) {
	n.t.Helper()
	moveMust(n.t, n.seats.createHome(n.t.Context(), home, []string{home + "-a", home + "-b"}))
	seats, err := n.api.homeSeats(n.t.Context())
	moveMust(n.t, err)
	for _, s := range seatsOf(seats, home) {
		moveMust(n.t, closeSeatHere(n.t.Context(), n.st, s.Seat))
		moveMust(n.t, n.st.SeatWasOn(n.t.Context(), s.Backend, on))
		stopped := s.Seat
		stopped.DesiredState = "stopped"
		moveMust(n.t, n.st.UpdateSeat(n.t.Context(), "t", stopped))
		moveMust(n.t, n.seats.closeTerminal(n.t.Context(), s.Seat))
	}
}

// needsSeat gives a node work that finds no free seat of its own.
func (n *clusterNode) needsSeat() { n.eng.SeatWanted() }

func TestANodeWithWorkTakesAWholeIdleHome(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	mac.signedIn("home-1", "home-2")
	box.signedIn("home-1", "home-2")
	mac.busy("home-1-a")
	box.hadHome("home-2", false)
	mac.until("home-1 home-2", mac, box)
	step(mac, box)
	if got := box.uses(); got != "" {
		t.Fatalf("box took %q without work", got)
	}
	box.needsSeat()
	box.until("home-2", mac, box)
	if got := mac.uses(); got != "home-1" {
		t.Errorf("mac uses %q, want only the home it works in", got)
	}
	box.needsSeat()
	for range 4 {
		step(mac, box)
	}
	if got := box.uses(); got != "home-2" {
		t.Errorf("box uses %q: it took a home with a running job", got)
	}
}

func TestAShutDownNodeLeavesItsHomes(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	mac.signedIn("home-1", "home-2")
	box.signedIn("home-2")
	mac.busy("home-1-a")
	box.until("home-2", mac, box)
	mac.hadHome("home-2", true)
	step(mac, box)
	box.api.leaveCluster()
	if got := box.uses(); got != "" {
		t.Fatalf("box uses %q after its shutdown", got)
	}
	mac.needsSeat()
	mac.until("home-1 home-2", mac)
	box.api.cluster.left.Store(nil) // it is back
	box.until("", box, mac)
}

// A Grok seat's backend is not a Freebuff seat that lost its record.
func TestAGrokSeatIsNotAdoptedAsFreebuff(t *testing.T) {
	mac := newClusterNode(t, "mac", "9", "home-1")
	ctx := t.Context()
	moveMust(t, mac.api.ProvisionGrokHomes(ctx, "local"))
	before, err := mac.st.ListSeats(ctx)
	moveMust(t, err)
	double := before[slices.IndexFunc(before, isGrokSeat)]
	double.Callsign, double.Provider = double.Backend, "freebuff"
	moveMust(t, mac.st.CreateSeat(ctx, "t", double))
	moveMust(t, mac.seats.AdoptExisting(ctx))
	after, err := mac.st.ListSeats(ctx)
	moveMust(t, err)
	if len(after) != len(before) {
		t.Errorf("%d seats became %d", len(before), len(after))
	}
}

func TestAHomeThatIsSwitchedOnOpensItsStoppedSeats(t *testing.T) {
	freebuffStandIn(t)
	mac := newClusterNode(t, "mac", "9", "home-1")
	seats, err := mac.st.ListSeats(t.Context())
	moveMust(t, err)
	for _, s := range seats {
		_, err := mac.seats.Stop(t.Context(), "local", s.Callsign)
		moveMust(t, err)
	}
	mac.ok("PUT", "/api/homes/home-1", map[string]any{"on": true}, http.StatusOK)
	moveMust(t, mac.seats.Reconcile(t.Context(), "local"))
	if got := mac.uses(); got != "home-1" {
		t.Errorf("mac uses %q, want home-1 open again", got)
	}
}
