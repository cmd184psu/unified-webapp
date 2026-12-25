package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// signInAs has the owner sign seat fb-9's home in under an account, and returns how the sign-in ended.
func signInAs(t *testing.T, sm *SeatManager, homes, account string) SeatLogin {
	t.Helper()
	if _, err := sm.Login(t.Context(), "fb-9", false); err != nil {
		t.Fatal(err)
	}
	signedInFile(t, filepath.Join(homes, "fb-9"), account)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got, err := sm.Login(t.Context(), "fb-9", true)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "waiting" {
			return got
		}
	}
	t.Fatal("the sign-in never ended")
	return SeatLogin{}
}

// signedInFile writes what the program keeps in a home once somebody has signed in.
func signedInFile(t *testing.T, home, account string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "manicode")
	moveMust(t, os.MkdirAll(dir, 0o700))
	moveMust(t, os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(`{"default":{"name":"N","email":"`+account+`"}}`), 0o600))
}

// nodeUsing stands for another node whose seat runs under an account.
func nodeUsing(t *testing.T, sm *SeatManager, account string) {
	t.Helper()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"node":"laptop","seats":[{"callsign":"fb-3a","account_email":"` + account + `","running":true}]}`))
	}))
	t.Cleanup(other.Close)
	moveMust(t, sm.Store.UpsertPeer(t.Context(), store.Peer{Name: "laptop", BaseURL: other.URL, Enabled: true}))
	sm.PeerKeyFunc = func(string) string { return "k" }
}

const signsIn = `case "$0" in login) echo "Open this URL: https://freebuff.com/login?auth_code=abc"; sleep 0.3; echo "Logged in as N (n@example.com)";; esac; sleep 30`

func TestAnAccountThatAnotherNodeUsesIsNotSignedInHere(t *testing.T) {
	sm, fake, root := loginSeat(t, signsIn)
	nodeUsing(t, sm, "three@example.com")
	if _, err := sm.Start(t.Context(), "local", "fb-9"); err != nil {
		t.Fatal(err) // signed out, it waits for the sign-in as tonight
	}
	got := signInAs(t, sm, filepath.Join(root, "homes"), "Three@example.com")
	if got.State != "in_use" || got.Node != "laptop" {
		t.Errorf("login = %+v, want in_use on laptop", got)
	}
	if open, _ := fake.Has(t.Context(), "sess-9"); open {
		t.Error("the seat stays open under an account that another node uses")
	}
	if s, err := sm.Store.GetSeat(t.Context(), "fb-9"); err != nil || s.DesiredState != "stopped" {
		t.Errorf("the seat would be opened again: %q %v", s.DesiredState, err)
	}
}

func TestASignInOpensTheSeatsOfTheHome(t *testing.T) {
	sm, fake, root := loginSeat(t, signsIn)
	nodeUsing(t, sm, "three@example.com")
	if got := signInAs(t, sm, filepath.Join(root, "homes"), "four@example.com"); got.State != "signed_in" {
		t.Fatalf("login = %+v, want signed_in", got)
	}
	if open, _ := fake.Has(t.Context(), "sess-9"); !open {
		t.Error("the seat of a home that is signed in now stays closed")
	}
}

func TestAHomeTakesItsAccountAlong(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	signedInFile(t, filepath.Join(mac.dataDir, "homes", "home-2"), "four@example.com")
	pairNodes(t, mac, box)
	mac.until("home-1 home-2", mac, box)
	moveMust(t, box.api.moveHome(t.Context(), "home-2", "box", cluster.Moving{}))
	box.until("home-2", box, mac)
	step(mac, box)
	view := decode[HomesView](t, box.ok("GET", "/api/homes", nil, http.StatusOK))
	if len(view.Homes) != 2 || view.Homes[1].State != HomeSignedOut || view.Homes[1].Account != "four@example.com" {
		t.Errorf("box does not say which account home-2 needs: %+v", view.Homes)
	}
}

// A node says which accounts its seats use although its coordinator is off, as on a node that only builds.
func TestANodeWithoutACoordinatorSaysWhichAccountsAreInUse(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	sm, _, root := loginSeat(t, signsIn)
	signedInFile(t, filepath.Join(root, "homes", "fb-9"), "nine@example.com")
	if _, err := sm.Start(t.Context(), "local", "fb-9"); err != nil {
		t.Fatal(err)
	}
	eb.api.deps.SeatManager, eb.api.deps.Coord = sm, nil
	code, body := peerSeatRequest(t, srvB, http.MethodGet, "/api/peer/accounts", keyAtoB, nil)
	var out peerSeatListResponse
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK {
		t.Fatalf("%d %s %v", code, body, err)
	}
	if len(out.Seats) != 1 || out.Seats[0].AccountEmail != "nine@example.com" || !out.Seats[0].Running {
		t.Errorf("seats = %+v", out.Seats)
	}
	if code, _ := peerSeatRequest(t, srvB, http.MethodGet, "/api/peer/accounts", "not-a-key", nil); code != http.StatusUnauthorized {
		t.Errorf("without a key = %d", code)
	}
}

// A node that answers with a refusal is there: the message says what is known, not that it cannot be reached.
func TestAStartThatCannotCheckAnAccountSaysSo(t *testing.T) {
	sm, _, root := loginSeat(t, signsIn)
	signedInFile(t, filepath.Join(root, "homes", "fb-9"), "nine@example.com")
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)
	moveMust(t, sm.Store.UpsertPeer(t.Context(), store.Peer{Name: "laptop", BaseURL: other.URL, Enabled: true}))
	sm.PeerKeyFunc = func(string) string { return "k" }
	_, err := sm.Start(t.Context(), "local", "fb-9")
	if err == nil || !strings.Contains(err.Error(), "laptop does not say whether it uses this account") || strings.Contains(err.Error(), "unreachable") {
		t.Errorf("err = %v", err)
	}
}
