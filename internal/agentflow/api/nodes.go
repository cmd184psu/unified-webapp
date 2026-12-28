package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The Nodes page (M8): every node shows all of them and the homes, and controls them.

// NodeView is one node.
type NodeView struct {
	Name     string                   `json:"name"`
	Here     bool                     `json:"here"` // the node that answers
	Leads    bool                     `json:"leads"`
	Rank     int                      `json:"rank"`
	Silent   bool                     `json:"silent"`
	Closed   bool                     `json:"closed"`          // its computer was shut down, and it closed its homes
	Heard    int64                    `json:"heard"`           // when it last reported, Unix ms
	Issue    string                   `json:"issue,omitempty"` // why it was not heard
	Draining bool                     `json:"draining"`
	Homes    []string                 `json:"homes"` // that it works in
	Host     *peerclient.HostCapacity `json:"host,omitempty"`

	away bool // the issue is that it is not there
}

// NodeHome is where a home belongs and who uses it.
type NodeHome struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Node   string `json:"node"`
	Holder string `json:"holder"`
	Moving bool   `json:"moving"` // it is not yet used where it belongs
	Pinned bool   `json:"pinned"` // the owner chose its node; otherwise AF does
}

// NodesView is everything the Nodes page shows.
type NodesView struct {
	On    bool       `json:"on"`   // whether this node takes part with others
	Lost  bool       `json:"lost"` // it has heard no other for too long
	Nodes []NodeView `json:"nodes"`
	Homes []NodeHome `json:"homes"`
}

// nodeChange is what the owner can change about a node.
type nodeChange struct {
	Rank     *int  `json:"rank,omitempty"`
	Draining *bool `json:"draining,omitempty"`
}

// drainReason is shown wherever AF says why it starts nothing.
const drainReason = "This node is being drained."

func (a *API) registerNodes(mux muxer) {
	mux.HandleFunc("GET /api/nodes", a.getNodes)
	mux.HandleFunc("PUT /api/nodes/{name}", a.putNode)
	mux.HandleFunc("DELETE /api/nodes/{name}", a.deleteNode)
	mux.HandleFunc("PUT /api/nodes/homes/{name}", a.putNodeHome)
	mux.HandleFunc("POST /api/peer/node", a.receiveNodeChange)
}

func (a *API) getNodes(w http.ResponseWriter, r *http.Request) {
	view, err := a.nodesView(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) nodesView(ctx context.Context) (NodesView, error) {
	view := NodesView{On: a.clusterOn(ctx), Nodes: []NodeView{}, Homes: []NodeHome{}}
	me, err := a.localNode(ctx)
	if err != nil {
		return view, err
	}
	others, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return view, err
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return view, err
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return view, err
	}
	all, now := append([]cluster.Node{me}, others...), time.Now()
	leader := cluster.Master(all, now, set.ClusterWaits.Silence)
	view.Lost = view.On && cluster.Lost(me.Name, all, now, set.ClusterWaits.Grace)
	for _, n := range all {
		view.Nodes = append(view.Nodes, NodeView{Name: n.Name, Here: n.Name == me.Name, Leads: view.On && n.Name == leader, Rank: n.Rank,
			Silent: now.Sub(n.Heard) > set.ClusterWaits.Silence, Closed: n.Closed, Heard: n.Heard.UnixMilli(), Issue: a.issueOf(peers[n.Name]).text, away: a.issueOf(peers[n.Name]).away,
			Draining: n.Draining, Homes: append([]string{}, n.Holds...), Host: a.hostOf(ctx, n.Name == me.Name, peers[n.Name])})
	}
	slices.SortFunc(view.Nodes, byNodeRank)
	for _, h := range me.Homes {
		at, _ := cluster.NodeNamed(all, h.Node)
		view.Homes = append(view.Homes, NodeHome{Name: h.Name, Title: homeTitle(h.Name), Node: h.Node, Holder: h.Holder, Pinned: h.Pinned,
			Moving: h.Holder != h.Node || !slices.Contains(at.Holds, h.Name)})
	}
	return view, nil
}

// peersByNode finds the name a node has here by the name it gives itself.
func (a *API) peersByNode(ctx context.Context) (map[string]string, error) {
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range peers {
		name, err := a.deps.Store.ClusterNodeName(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		out[name] = p.Name
	}
	return out, nil
}

// issueOf is what went wrong last with a node, or with this one when no name is given.
func (a *API) issueOf(peer string) nodeIssue {
	a.cluster.saidMu.Lock()
	defer a.cluster.saidMu.Unlock()
	if peer == "" {
		return a.cluster.ownIssue
	}
	return a.cluster.issues[peer]
}

// hostOf is how busy a node is, nil when that is not known.
func (a *API) hostOf(ctx context.Context, here bool, peer string) *peerclient.HostCapacity {
	if here {
		if v, err := a.localVisibility(ctx); err == nil {
			return &v.Host
		}
		return nil
	}
	a.peerMu.Lock()
	defer a.peerMu.Unlock()
	if v := a.peerBoardCache[peer].Visibility; v != nil {
		return &v.Host
	}
	return nil
}

// putNodeHome moves a home to a node, and says whether it stays there. Without a node the home stays where it is.
func (a *API) putNodeHome(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Node  string `json:"node"`
		Now   bool   `json:"now"`
		Force bool   `json:"force"`
		Pin   *bool  `json:"pin"` // true keeps it on the node, false leaves the place to AF again
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	view, err := a.nodesView(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if body.Node == "" && body.Pin != nil {
		body.Node = nodeOfHome(view, r.PathValue("name"))
	}
	if !hasNode(view, body.Node) {
		badRequest(w, "node", fmt.Sprintf("there is no node called %q", body.Node))
		return
	}
	if err := a.moveHome(r.Context(), r.PathValue("name"), body.Node, cluster.Moving{Now: body.Now, Forced: body.Force, Pin: body.Pin}); err != nil {
		writeErr(w, err)
		return
	}
	a.clusterDecided()
	a.getNodes(w, r)
}

func nodeOfHome(view NodesView, name string) string {
	for _, h := range view.Homes {
		if h.Name == name {
			return h.Node
		}
	}
	return ""
}

func hasNode(view NodesView, name string) bool {
	for _, n := range view.Nodes {
		if n.Name == name {
			return true
		}
	}
	return false
}

// putNode ranks a node, or drains it and lets it work again. Another node is asked to do it itself.
func (a *API) putNode(w http.ResponseWriter, r *http.Request) {
	var change nodeChange
	if !decodeBody(w, r, &change, false) {
		return
	}
	err := a.changeNamedNode(r.Context(), actorOf(r), r.PathValue("name"), change)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.clusterDecided()
	a.getNodes(w, r)
}

func (a *API) changeNamedNode(ctx context.Context, actor, name string, change nodeChange) error {
	if name == a.nodeName() {
		return a.changeNode(ctx, actor, change)
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return err
	}
	if peers[name] == "" {
		return fmt.Errorf("node %s: %w", name, store.ErrNotFound)
	}
	var done struct{}
	return a.moveCall(ctx, peers[name], "node", change, &done)
}

// receiveNodeChange does what the owner asked for on another node's page.
func (a *API) receiveNodeChange(w http.ResponseWriter, r *http.Request) {
	name, ok := a.peerMoveIdentity(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return
	}
	var change nodeChange
	if !decodeBody(w, r, &change, false) {
		return
	}
	if err := a.changeNode(r.Context(), "peer:"+name, change); err != nil {
		writeErr(w, err)
		return
	}
	a.clusterDecided()
	writeJSON(w, http.StatusOK, struct{}{})
}

func (a *API) changeNode(ctx context.Context, actor string, change nodeChange) error {
	if change.Rank != nil {
		if err := a.deps.Store.UpdateSettings(ctx, actor, map[string]string{"node_rank": strconv.Itoa(*change.Rank)}); err != nil {
			return err
		}
	}
	if change.Draining == nil {
		return nil
	}
	if *change.Draining {
		_, err := a.holdNow(ctx, actor, drainReason, false)
		return err
	}
	_, err := a.liftHoldNow(ctx, actor)
	return err
}

// deleteNode ends the pairing with a node that has nothing left to give back (M11).
func (a *API) deleteNode(w http.ResponseWriter, r *http.Request) {
	ctx, name := r.Context(), r.PathValue("name")
	if name == a.nodeName() {
		badRequest(w, "name", "remove this node on the page of another one")
		return
	}
	peers, err := a.peersByNode(ctx)
	if err == nil && peers[name] == "" {
		err = fmt.Errorf("node %s: %w", name, store.ErrNotFound)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	left, err := a.leftOnNode(ctx, name, peers[name])
	if err != nil {
		writeErr(w, err)
		return
	}
	if left != "" {
		writeJSON(w, http.StatusConflict, errorBody{Error: name + " still has " + left + ". Move it to another node first."})
		return
	}
	if err := errors.Join(a.markRemoved(ctx, actorOf(r), name), a.unpair(ctx, peers[name])); err != nil {
		writeErr(w, err)
		return
	}
	a.clusterDecided()
	a.getNodes(w, r)
}

// unpair ends the pairing with a node here, and tells it so if it answers.
func (a *API) unpair(ctx context.Context, peer string) error {
	if p, err := a.deps.Store.GetPeer(ctx, peer); err == nil {
		client := &peerclient.Client{Peer: peer, Timeout: 10 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}
		key, _ := a.readPeerKey(peer)
		_ = client.Do(ctx, http.MethodPost, peerURL(p, "/api/peer/unpair"), key, p.HostHeader, struct{}{}, nil)
	}
	return a.revokeLocalPeer(ctx, peer, "")
}

// leftOnNode names the homes and the lent work of a node, empty for none.
func (a *API) leftOnNode(ctx context.Context, name, peer string) (string, error) {
	homes, _, err := a.deps.Store.ClusterSelf(ctx)
	if err != nil {
		return "", err
	}
	var left []string
	for _, h := range homes {
		if h.Node == name || h.Holder == name {
			left = append(left, homeTitle(h.Name))
		}
	}
	lent, err := a.deps.Store.LentTo(ctx, peer)
	if err != nil {
		return "", err
	}
	if lent > 0 {
		left = append(left, strconv.Itoa(lent)+" of your builds")
	}
	return strings.Join(left, " and "), nil
}

// clusterDecided spreads a decision made here at once, or has it wait for the next round when nobody is there.
func (a *API) clusterDecided() {
	a.emit("state.changed", nil)
	a.tellSoon()
}

func byNodeRank(x, y NodeView) int {
	return cmp.Or(cmp.Compare(y.Rank, x.Rank), cmp.Compare(x.Name, y.Name))
}

// nodeNeeds are the nodes that only the owner can bring back (U14). A silent node that has nothing is no matter.
func (a *API) nodeNeeds(ctx context.Context) ([]engine.Need, error) {
	if !a.clusterOn(ctx) {
		return nil, nil
	}
	view, err := a.nodesView(ctx)
	if err != nil {
		return nil, err
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return nil, err
	}
	var out []engine.Need
	if view.Lost {
		out = append(out, engine.Need{Kind: engine.NeedNode, Message: "This node has lost the others and has closed its homes."})
	}
	for _, n := range view.Nodes {
		message := ""
		switch {
		case n.Silent:
			left, err := a.leftOnNode(ctx, n.Name, peers[n.Name])
			if err != nil {
				return nil, err
			}
			if left != "" {
				message = fmt.Sprintf("%s has not answered since %s. It has %s.", n.Name, time.UnixMilli(n.Heard).Format("Jan 2, 15:04"), left)
			}
		case n.Issue != "" && !n.away:
			message = n.Name + ": " + n.Issue
		}
		if message != "" {
			out = append(out, engine.Need{Kind: engine.NeedNode, Message: message, Since: n.Heard})
		}
	}
	return out, nil
}
