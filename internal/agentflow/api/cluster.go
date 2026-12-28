package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The nodes of a cluster (section 12 of the design). Each tells the others which homes it works in and what it
// knows about all of them. Package cluster decides from that who leads and who may use a home; cluster_homes.go
// acts on it.

// clusterMessage is what two nodes tell each other: one asks with its own and is answered with the other's.
type clusterMessage struct {
	Time   int64            `json:"time"` // the sender's clock, Unix ms
	Node   cluster.Node     `json:"node"`
	Shared store.SharedMark `json:"shared"`
}

// clusterState is what this node knows besides the database.
type clusterState struct {
	mu     sync.Mutex // one round at a time
	self   cluster.Self
	wake   chan struct{}
	tell   atomic.Bool // something was decided here that the others should hear now
	saidMu sync.Mutex
	issues map[string]nodeIssue // why a node was not heard, by the name it has here
	marks  map[string]store.SharedMark

	sharedMu sync.Mutex // one look at the shared settings at a time
	ownIssue nodeIssue  // what this node could not do as the others do

	checks atomic.Int64 // how many checks the others take, as last heard

	left atomic.Pointer[[]string] // the homes it has closed because the computer is shutting down
}

// nodeIssue is why a node was not heard. One that is away is announced only when it stays away (M23).
type nodeIssue struct {
	text string
	away bool
}

// clusterRepeats ends a run of rounds that never settles; the next one follows soon enough.
const clusterRepeats = 5

func (a *API) registerCluster(mux muxer) {
	mux.HandleFunc("POST /api/peer/cluster", a.receiveCluster)
	mux.HandleFunc("POST /api/peer/shared", a.receiveShared)
	mux.HandleFunc("POST /api/peer/project", a.receiveProject)
	mux.HandleFunc("GET /api/peer/projects/{slug}/history", a.sendHistory)
	mux.HandleFunc("POST /api/peer/checks", a.receiveCheck)
	mux.HandleFunc("POST /api/peer/checks/result", a.sendCheckResult)
	mux.HandleFunc("POST /api/peer/steps", a.receiveStep)
	mux.HandleFunc("POST /api/peer/steps/result", a.sendStepResult)
	mux.HandleFunc("POST /api/peer/steps/stop", a.receiveStepStop)
	a.registerAcquaint(mux)
}

// clusterOn says whether this node has others.
func (a *API) clusterOn(ctx context.Context) bool {
	if !a.peersEnabled() {
		return false
	}
	nodes, err := a.deps.Store.ClusterNodes(ctx)
	return err == nil && len(nodes) > 0
}

// localNode is this node's report. The list is read before the homes in use: a report must never say that a
// decision is known and a home let go when it is still open.
func (a *API) localNode(ctx context.Context) (cluster.Node, error) {
	n := cluster.Node{Name: a.nodeName(), Heard: time.Now(), Met: map[string]time.Time{}, Seats: map[string][]string{}}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return n, err
	}
	n.Rank, n.Checks = set.NodeRank, set.Tuned(store.TuneTakeChecks)
	hold, err := a.deps.Store.ServiceHold(ctx)
	if err != nil {
		return n, err
	}
	n.Draining = hold.Active
	if n.Homes, _, err = a.deps.Store.ClusterSelf(ctx); err != nil {
		return n, err
	}
	others, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return n, err
	}
	for _, o := range others {
		n.Met[o.Name] = o.Heard
	}
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return n, err
	}
	for _, s := range seats {
		n.Seats[s.home] = append(n.Seats[s.home], s.Callsign)
		if s.away != store.SeatAway && !slices.Contains(n.Holds, s.home) {
			n.Holds = append(n.Holds, s.home)
		}
	}
	n.Free, err = a.deps.Engine.SeatsToLend(ctx)
	return n, err
}

func (a *API) clusterMessage(ctx context.Context) (clusterMessage, error) {
	n, err := a.localNode(ctx)
	if err == nil {
		err = a.sayHomes(ctx, &n)
	}
	if err != nil {
		return clusterMessage{}, err
	}
	if left := a.cluster.left.Load(); left != nil {
		n.Closed, n.Idle = true, *left
	}
	set, err := a.sharedSet(ctx)
	return clusterMessage{Time: time.Now().UnixMilli(), Node: n, Shared: set.SharedMark}, err
}

// clusterPeer is the node that asks, by the name it has here.
func (a *API) clusterPeer(w http.ResponseWriter, r *http.Request) (string, bool) {
	name, ok := a.peerMoveIdentity(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return "", false
	}
	peer, err := a.deps.Store.GetPeer(r.Context(), name)
	if err != nil || !peer.Enabled {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "this node is switched off here"})
		return "", false
	}
	return name, true
}

// receiveCluster hears another node and answers with this one's report.
func (a *API) receiveCluster(w http.ResponseWriter, r *http.Request) {
	name, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var said clusterMessage
	if !decodeNode(w, r, &said) {
		return
	}
	answer, err := a.clusterMessage(r.Context())
	if err == nil {
		err = a.hearNode(r.Context(), name, said)
	}
	if err != nil {
		a.clusterIssue(name, err)
		writeErr(w, err)
		return
	}
	a.clusterIssue(name, nil)
	a.wakeCluster()
	writeJSON(w, http.StatusOK, answer)
}

// hearNode keeps what another node said.
func (a *API) hearNode(ctx context.Context, peer string, said clusterMessage) error {
	me, err := a.localNode(ctx)
	if err != nil {
		return err
	}
	if said.Node.Name == "" || said.Node.Name == me.Name {
		return store.Invalid("node_name", fmt.Sprintf("both nodes are called %q; give one of them another name", me.Name))
	}
	known, err := a.deps.Store.ClusterReported(ctx, peer)
	if err != nil {
		return err
	}
	if both := sharedHomes(me.Holds, said.Node.Holds); !known && len(both) > 0 {
		return store.Invalid("home", fmt.Sprintf("%s and %s each have a home called %s; rename it on one of them", me.Name, said.Node.Name, strings.Join(both, " and ")))
	}
	a.heardMark(peer, said.Shared)
	now := time.Now()
	err = a.deps.Store.SaveClusterReport(ctx, peer, said.Node.Arrived(now, time.UnixMilli(said.Time)), now)
	return errors.Join(err, a.followSwitches(ctx, said.Node))
}

func sharedHomes(mine, theirs []string) []string {
	var out []string
	for _, h := range mine {
		if slices.Contains(theirs, h) {
			out = append(out, h)
		}
	}
	return out
}

// tellNodes tells every node at once, and hears each in return.
func (a *API) tellNodes(ctx context.Context) {
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		log.Printf("agentflow: cluster: %v", err)
		return
	}
	var told sync.WaitGroup
	for _, p := range peers {
		if p.Enabled {
			told.Add(1)
			go a.tellNode(ctx, p.Name, &told)
		}
	}
	told.Wait()
}

func (a *API) tellNode(ctx context.Context, peer string, told *sync.WaitGroup) {
	defer told.Done()
	message, err := a.clusterMessage(ctx)
	if err != nil {
		log.Printf("agentflow: cluster: %v", err)
		return
	}
	var answer clusterMessage
	if err = a.moveCall(ctx, peer, "cluster", message, &answer); err == nil {
		err = a.hearNode(ctx, peer, answer)
	}
	a.clusterIssue(peer, err)
}

// clusterIssue remembers why a node was not heard, nil for heard.
func (a *API) clusterIssue(peer string, err error) {
	a.cluster.saidMu.Lock()
	defer a.cluster.saidMu.Unlock()
	if a.cluster.issues == nil {
		a.cluster.issues = map[string]nodeIssue{}
	}
	delete(a.cluster.issues, peer)
	if err != nil {
		a.cluster.issues[peer] = nodeIssue{text: err.Error(), away: notThere(err)}
	}
}

// notThere says whether a node could not be reached, or was not ready, rather than that it refused.
func notThere(err error) bool {
	var refused *store.FieldError
	if errors.As(err, &refused) {
		return false
	}
	var answer *peerclient.HTTPError
	return !errors.As(err, &answer) || answer.StatusCode >= http.StatusInternalServerError
}

// clusterRound decides once and acts on it. It says whether anything changed that the others should hear.
func (a *API) clusterRound(ctx context.Context) (bool, error) {
	a.cluster.mu.Lock()
	defer a.cluster.mu.Unlock()
	me, err := a.localNode(ctx)
	if err != nil {
		return false, err
	}
	others, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return false, err
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return false, err
	}
	now := time.Now()
	self := a.cluster.self
	self.Name, self.Homes = me.Name, me.Homes
	nodes := append([]cluster.Node{me}, others...)
	self, orders := self.Round(nodes, now, set.ClusterWaits)
	if self.Homes, err = a.claimHome(ctx, self, nodes, now, set.ClusterWaits); err != nil {
		return false, err
	}
	a.cluster.self = self
	if err := a.deps.Store.SaveClusterSelf(ctx, self, now); err != nil {
		return false, err
	}
	acted, err := a.followOrders(ctx, self, orders)
	return acted || !slices.Equal(me.Homes, self.Homes), err
}

// moveHome is the owner's decision that a home belongs on another node.
func (a *API) moveHome(ctx context.Context, home, node string, how cluster.Moving) error {
	a.cluster.mu.Lock()
	defer a.cluster.mu.Unlock()
	homes, _, err := a.deps.Store.ClusterSelf(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	homes, known := cluster.Move(homes, home, node, how, now)
	if !known {
		return fmt.Errorf("home %s: %w", home, store.ErrNotFound)
	}
	return a.deps.Store.SaveClusterSelf(ctx, cluster.Self{Homes: homes}, now)
}

// RunCluster keeps the nodes in touch until ctx ends: at the usual interval, and at once when another node has
// spoken or something was decided here.
func (a *API) RunCluster(ctx context.Context) {
	if err := errors.Join(pinNodeName(ctx, a.deps.Store), a.closeAwaySeats(ctx)); err != nil {
		log.Printf("agentflow: cluster: %v", err)
	}
	next := time.Now()
	for ctx.Err() == nil {
		tell := a.cluster.tell.Swap(false) || !time.Now().Before(next)
		if tell {
			next = time.Now().Add(a.clusterInterval(ctx))
		}
		a.clusterStep(ctx, tell)
		select {
		case <-ctx.Done():
		case <-a.cluster.wake:
		case <-time.After(time.Until(next)):
		}
	}
	if computerStops() {
		a.leaveCluster()
	}
}

// clusterInterval is how often the nodes tell each other: three times before one is taken to be silent.
func (a *API) clusterInterval(ctx context.Context) time.Duration {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return time.Minute
	}
	return min(cmp.Or(time.Duration(set.PeerPollSeconds)*time.Second, time.Minute), set.ClusterWaits.Silence/3)
}

// clusterStep tells the others if asked to, decides, and goes on telling and deciding while something changes.
func (a *API) clusterStep(ctx context.Context, tell bool) {
	defer a.fitChecks(ctx)
	if !a.clusterOn(ctx) {
		return
	}
	for i := 0; i < clusterRepeats; i++ {
		if tell {
			a.tellNodes(ctx)
		}
		a.keepUp(ctx)
		changed, err := a.clusterRound(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("agentflow: cluster: %v", err)
		}
		if !changed {
			return
		}
		a.emit("state.changed", nil)
		tell = true
	}
}

// fitChecks runs as many checks at once as this node and the others can take together.
func (a *API) fitChecks(ctx context.Context) {
	away, err := a.deps.Store.ChecksElsewhere(ctx, time.Now())
	if err == nil && int64(away) != a.cluster.checks.Swap(int64(away)) {
		err = a.deps.Engine.SyncLanes(ctx)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("agentflow: cluster: checks on other nodes: %v", err)
	}
}

// keepUp takes over newer settings and gets to know new nodes. A failure is logged once and shown on the page.
func (a *API) keepUp(ctx context.Context) {
	var issue nodeIssue
	if err := errors.Join(a.takeShared(ctx), a.keepAcquainted(ctx)); err != nil && ctx.Err() == nil {
		issue = nodeIssue{text: err.Error(), away: notThere(err)}
	}
	a.cluster.saidMu.Lock()
	defer a.cluster.saidMu.Unlock()
	if issue.text != "" && issue != a.cluster.ownIssue {
		log.Printf("agentflow: cluster: %s", issue.text)
	}
	a.cluster.ownIssue = issue
}

// tellSoon has the others hear at once what was decided here.
func (a *API) tellSoon() {
	a.cluster.tell.Store(true)
	a.wakeCluster()
}

func (a *API) wakeCluster() {
	select {
	case a.cluster.wake <- struct{}{}:
	default: // it is awake already
	}
}

// pinNodeName keeps the name this node was given at first: the others know it by that, whatever happens to the
// computer's own name.
func pinNodeName(ctx context.Context, s *store.Store) error {
	set, err := s.GetSettings(ctx)
	if err != nil || set.NodeName != "" {
		return err
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	name, _, _ := strings.Cut(host, ".")
	return s.UpdateSettings(ctx, "system", map[string]string{"node_name": name})
}
