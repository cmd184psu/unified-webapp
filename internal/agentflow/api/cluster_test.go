package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// clusterNode is a whole service with its own data that other nodes can reach.
type clusterNode struct {
	*env
	name   string
	web    *httptest.Server
	cutOff atomic.Bool // nobody reaches it, and it reaches nobody
	term   *mux.Fake
	seats  *SeatManager
}

// newClusterNode starts a node with the homes named, of two seats each. Its waits are short.
func newClusterNode(t *testing.T, name, rank string, homes ...string) *clusterNode {
	t.Helper()
	n := &clusterNode{env: newEnv(t, envOpt{widthZero: true, engineGit: true, seats: &recordingSeatControl{}}), name: name, term: &mux.Fake{}}
	t.Cleanup(n.term.KillAll)
	n.set("node_name", name, "node_rank", rank, "peers_enabled", "on", "seat_mux", "termsvc:"+filepath.Join(n.dataDir, "termd.sock"),
		"node_silence", "300ms", "home_grace", "900ms", "home_release", "1200ms")
	n.api.deps.DataDir = n.dataDir
	n.seats = &SeatManager{Store: n.st, Mux: n.terminals, Actor: "t", QueueDir: filepath.Join(n.dataDir, "seat-queues"), SyncLanes: n.eng.SyncLanes}
	n.api.deps.SeatManager = n.seats
	for _, h := range homes {
		moveMust(t, n.seats.createHome(t.Context(), h, []string{h + "-a", h + "-b"}))
	}
	n.web = httptest.NewServer(http.HandlerFunc(n.serve))
	t.Cleanup(n.web.Close)
	return n
}

func (n *clusterNode) terminals(context.Context) (mux.Multiplexer, error) { return n.term, nil }

func (n *clusterNode) serve(w http.ResponseWriter, r *http.Request) {
	if n.cutOff.Load() {
		http.Error(w, "nobody here", http.StatusForbidden)
		return
	}
	n.mux.ServeHTTP(w, r)
}

func (n *clusterNode) set(pairs ...string) {
	n.t.Helper()
	change := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		change[pairs[i]] = pairs[i+1]
	}
	moveMust(n.t, n.st.UpdateSettings(n.t.Context(), "t", change))
}

// pairNodes lets two nodes reach each other.
func pairNodes(t *testing.T, a, b *clusterNode) {
	t.Helper()
	peerclient.ResetBreakersForTest()
	a.knows(b, a.name+b.name, b.name+a.name)
	b.knows(a, b.name+a.name, a.name+b.name)
}

func (n *clusterNode) knows(other *clusterNode, out, in string) {
	n.t.Helper()
	ctx := n.t.Context()
	moveMust(n.t, n.st.UpsertPeer(ctx, store.Peer{Name: other.name, BaseURL: other.web.URL, Enabled: true, PairedAt: time.Now().Unix()}))
	moveMust(n.t, n.api.writePeerKey(other.name, out))
	moveMust(n.t, n.st.StoreInboundKey(ctx, other.name, sha256Hex(in)))
}

// freebuffStandIn puts a program called freebuff on the path that only waits.
func freebuffStandIn(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	moveMust(t, os.WriteFile(filepath.Join(dir, "freebuff"), []byte("#!/bin/sh\nexec sleep 60\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// step has each node do its round, as RunCluster would. A node that is cut off reaches nobody.
func step(nodes ...*clusterNode) {
	for _, n := range nodes {
		peerclient.ResetBreakersForTest()
		if n.cutOff.Load() {
			_, err := n.api.clusterRound(n.t.Context())
			moveMust(n.t, err)
		} else {
			n.api.clusterStep(n.t.Context(), true)
		}
		moveMust(n.t, n.seats.Reconcile(n.t.Context(), "local"))
	}
}

// until steps the nodes until a node uses exactly the homes named.
func (n *clusterNode) until(want string, nodes ...*clusterNode) {
	n.t.Helper()
	got := ""
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		step(nodes...)
		if got = n.uses(); got == want {
			return
		}
	}
	n.t.Fatalf("%s uses %q, want %q; list %+v, issues %v", n.name, got, want, n.list(), n.api.cluster.issues)
}

// uses names the homes whose seats are switched on and have their terminals open. A home that is only half
// open or half closed is a fault.
func (n *clusterNode) uses() string {
	n.t.Helper()
	seats, err := n.api.homeSeats(n.t.Context())
	moveMust(n.t, err)
	var out []string
	for _, s := range seats {
		b, err := n.st.GetBackend(n.t.Context(), s.Backend)
		moveMust(n.t, err)
		open, _ := n.term.Has(n.t.Context(), s.Session)
		if !b.Retired != open {
			return "half of " + s.home
		}
		if open && !slices.Contains(out, s.home) {
			out = append(out, s.home)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (n *clusterNode) list() []cluster.Home {
	homes, _, err := n.st.ClusterSelf(n.t.Context())
	moveMust(n.t, err)
	return homes
}

func TestAHomeMovesToAnotherNodeAndBack(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	mac.until("home-1 home-2", mac, box)
	if got := box.uses(); got != "" {
		t.Fatalf("box uses %q before anything moved", got)
	}
	// Any node takes the owner's word (M8).
	moveMust(t, box.api.moveHome(t.Context(), "home-2", "box", cluster.Moving{}))
	box.until("home-2", box, mac)
	if got := mac.uses(); got != "home-1" {
		t.Errorf("mac uses %q after home-2 has gone", got)
	}
	if err := mac.st.EnableBackend(t.Context(), "t", "home-2-a"); err == nil {
		t.Error("a seat was switched on while its home is on another node")
	}
	mac.ok("PUT", "/api/homes/home-2", map[string]any{"on": true}, http.StatusBadRequest)
	if there := decode[HomesView](t, mac.ok("GET", "/api/homes", nil, http.StatusOK)).Homes[1]; there.State != HomeAway || there.Node != "box" {
		t.Errorf("mac shows home-2 as %s on %q", there.State, there.Node)
	}
	mac.api.clusterStep(t.Context(), true) // a node that was silent for a while is not asked
	view := decode[HomesView](t, box.ok("GET", "/api/homes", nil, http.StatusOK))
	if len(view.Homes) != 2 || view.Homes[1].State != HomeSignedOut || len(view.Homes[1].Seats) != 2 {
		t.Errorf("on box the home waits for the owner's sign-in: %+v", view.Homes)
	}
	moveMust(t, mac.api.moveHome(t.Context(), "home-2", "mac", cluster.Moving{}))
	mac.until("home-1 home-2", mac, box)
	if got := box.uses(); got != "" {
		t.Errorf("box still uses %q", got)
	}
}

// busy gives a seat a job that runs until the stage is finished.
func (n *clusterNode) busy(backend string) int64 {
	n.t.Helper()
	ctx := n.t.Context()
	moveMust(n.t, n.st.CreateProject(ctx, "t", store.Project{Slug: "p1", RepoPath: repo(n.t), ModelScope: "any"}))
	ef, err := n.st.CreateEffort(ctx, "t", "p1", "first", false)
	moveMust(n.t, err)
	st, err := n.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "planner", Backend: backend, Model: backend})
	moveMust(n.t, err)
	moveMust(n.t, n.st.StartStage(ctx, st.ID, "x"))
	return st.ID
}

func TestARunningJobIsFinishedBeforeItsHomeMoves(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	mac.until("home-1", mac, box)
	job := mac.busy("home-1-a")
	moveMust(t, mac.api.moveHome(t.Context(), "home-1", "box", cluster.Moving{}))
	for i := 0; i < 4; i++ {
		step(mac, box)
	}
	if open, _ := mac.term.Has(t.Context(), "home-1-a"); !open {
		t.Error("the terminal of a running job was closed")
	}
	if b, err := mac.st.GetBackend(t.Context(), "home-1-a"); err != nil || !b.Retired {
		t.Errorf("a leaving seat still takes work: %+v %v", b.Retired, err)
	}
	if got := box.uses(); got != "" {
		t.Fatalf("box uses %q while mac still works in it", got)
	}
	moveMust(t, mac.st.FinishStage(t.Context(), job, "pass", "", nil))
	box.until("home-1", mac, box)
	if got := mac.uses(); got != "" {
		t.Errorf("mac still uses %q", got)
	}
}

// The owner thinks again while the last job still runs: nothing was given away yet, so the home just stays.
func TestAHomeThatHasNotLeftYetStays(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	mac.until("home-1", mac, box)
	mac.busy("home-1-a")
	moveMust(t, mac.api.moveHome(t.Context(), "home-1", "box", cluster.Moving{}))
	step(mac, box)
	moveMust(t, mac.api.moveHome(t.Context(), "home-1", "mac", cluster.Moving{}))
	mac.until("home-1", mac, box)
}

func TestANodeThatLosesTheOthersClosesItsHomes(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	box.cutOff.Store(true)
	if box.until("home-2", box); box.api.cluster.self.Lost {
		t.Fatal("it gives up at once")
	}
	box.until("", mac, box)
	if !box.api.cluster.self.Lost {
		t.Error("box does not know that it is lost")
	}
	if got := mac.uses(); got != "home-1" {
		t.Errorf("the node with the highest rank goes on: %q", got)
	}
	box.cutOff.Store(false)
	box.until("home-2", mac, box)
}

func TestTheNextNodeLeadsWhenTheFirstIsSilent(t *testing.T) {
	freebuffStandIn(t)
	mac, box, rocky := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "5", "home-2"), newClusterNode(t, "rocky", "1")
	pairNodes(t, mac, box)
	pairNodes(t, mac, rocky)
	pairNodes(t, box, rocky)
	step(mac, box, rocky, mac, box, rocky)
	if got := rocky.api.cluster.self.Master; got != "mac" {
		t.Fatalf("%s leads", got)
	}
	mac.cutOff.Store(true)
	moveMust(t, box.api.moveHome(t.Context(), "home-2", "rocky", cluster.Moving{}))
	rocky.until("home-2", box, rocky)
	if got := rocky.api.cluster.self.Master; got != "box" {
		t.Errorf("%s leads", got)
	}
}

func TestNodesThatCannotBeToldApartAreRefused(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-1")
	pairNodes(t, mac, box)
	step(mac, box)
	if got := mac.api.cluster.issues["box"].text; !strings.Contains(got, "home-1") {
		t.Errorf("two different homes of one name: %q", got)
	}
	if mac.uses() != "home-1" || box.uses() != "home-1" {
		t.Errorf("a refused pairing must change nothing: %q %q", mac.uses(), box.uses())
	}
	twin := newClusterNode(t, "mac", "1")
	moveMust(t, twin.st.UpsertPeer(t.Context(), store.Peer{Name: "other", BaseURL: "http://127.0.0.1:1", Enabled: true}))
	if err := twin.api.hearNode(t.Context(), "other", clusterMessage{Node: cluster.Node{Name: "mac"}}); err == nil {
		t.Error("two nodes of one name")
	}
}

func TestALongStopClosesTheHomesUntilTheOthersWereHeard(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	_, last, err := box.st.ClusterSelf(t.Context())
	moveMust(t, err)
	moveMust(t, CloseHomesAfterLongStop(t.Context(), box.st, last.Add(100*time.Millisecond)))
	if got := box.uses(); got != "home-2" {
		t.Fatalf("after a short stop box uses %q", got)
	}
	moveMust(t, CloseHomesAfterLongStop(t.Context(), box.st, last.Add(time.Hour)))
	moveMust(t, box.api.closeAwaySeats(t.Context()))
	moveMust(t, box.seats.Reconcile(t.Context(), "local"))
	if got := box.uses(); got != "" {
		t.Fatalf("after a long stop box uses %q", got)
	}
	box.until("home-2", box, mac)
}

// While the nodes are updated one after the other, a newer one may say something an older one does not know.
func TestANewerNodeIsUnderstood(t *testing.T) {
	a, b := newClusterNode(t, "mac", "10"), newClusterNode(t, "box", "5")
	pairNodes(t, a, b)
	said, err := a.api.clusterMessage(t.Context())
	moveMust(t, err)
	raw, err := json.Marshal(said)
	moveMust(t, err)
	newer := strings.Replace(string(raw), "{", `{"something_new":1,`, 1)
	var answer map[string]any
	moveMust(t, a.api.moveCall(t.Context(), "box", "cluster", json.RawMessage(newer), &answer))
}
