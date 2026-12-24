package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Every node of a cluster is paired with every other one. The owner pairs a new node with one of them; that one
// then introduces it to the rest. A node that the owner removes on one page is removed by all: the names of the
// removed nodes are one of the shared settings.

func (a *API) registerAcquaint(mux muxer) {
	mux.HandleFunc("POST /api/peer/introduce", a.receiveIntroduce)
	mux.HandleFunc("POST /api/peer/invite", a.receiveInvite)
}

// nodeRequest names the node that another one asks about.
type nodeRequest struct {
	Node string `json:"node"`
}

// keepAcquainted drops the nodes that were removed and pairs with those that the others know.
func (a *API) keepAcquainted(ctx context.Context) error {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	if err := a.dropRemoved(ctx, set.RemovedNodes); err != nil {
		return err
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return err
	}
	nodes, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, other := range nodes {
		if time.Since(other.Heard) > set.ClusterWaits.Silence {
			continue
		}
		for name := range other.Met {
			if _, removed := set.RemovedNodes[name]; removed || peers[name] != "" || a.nodeName() >= name {
				continue // of two that do not know each other, the first in the alphabet asks
			}
			if err := a.getIntroduced(ctx, peers[other.Name], name); err != nil {
				failed = append(failed, fmt.Errorf("%s could not introduce %s: %w", other.Name, name, err))
				continue
			}
			peers[name] = name
		}
	}
	return errors.Join(failed...)
}

// dropRemoved ends the pairing with every node that was removed after it was paired.
func (a *API) dropRemoved(ctx context.Context, removed map[string]int64) error {
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for node, peer := range peers {
		p, err := a.deps.Store.GetPeer(ctx, peer)
		if err != nil {
			return err
		}
		if at, ok := removed[node]; ok && at/1000 >= p.PairedAt {
			failed = append(failed, a.unpair(ctx, peer))
		}
	}
	return errors.Join(failed...)
}

// getIntroduced pairs this node with one that a paired node knows.
func (a *API) getIntroduced(ctx context.Context, by, name string) error {
	var p pairing
	if err := a.moveCall(ctx, by, "introduce", nodeRequest{Node: name}, &p); err != nil {
		return err
	}
	p.Name = name
	_, err := a.pairWith(ctx, p)
	return err
}

// receiveIntroduce gets a node that asks a code from another one. Both are paired with this node, so it knows how
// each of them is reached.
func (a *API) receiveIntroduce(w http.ResponseWriter, r *http.Request) {
	asking, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var req nodeRequest
	if !decodeBody(w, r, &req, false) {
		return
	}
	p, err := a.introduce(r.Context(), asking, req.Node)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) introduce(ctx context.Context, asking, to string) (pairing, error) {
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return pairing{}, err
	}
	other, err := a.deps.Store.GetPeer(ctx, peers[to])
	if err != nil {
		return pairing{}, err
	}
	asker, err := a.deps.Store.GetPeer(ctx, asking)
	if err != nil {
		return pairing{}, err
	}
	name, err := a.deps.Store.ClusterNodeName(ctx, asking)
	if err != nil {
		return pairing{}, err
	}
	p := pairing{Address: other.BaseURL, Host: other.HostHeader, OwnURL: asker.BaseURL, OwnHost: asker.HostHeader}
	var invited pairing
	err = a.moveCall(ctx, other.Name, "invite", nodeRequest{Node: name}, &invited)
	p.Code = invited.Code
	return p, err
}

// receiveInvite makes a code for a node that a paired one wants to introduce.
func (a *API) receiveInvite(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var req nodeRequest
	if !decodeBody(w, r, &req, false) {
		return
	}
	set, err := a.deps.Store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if _, removed := set.RemovedNodes[req.Node]; removed {
		writeJSON(w, http.StatusForbidden, errorBody{Error: req.Node + " was removed"})
		return
	}
	code, status, err := a.invitation(r.Context(), req.Node)
	if err != nil {
		writeJSON(w, status, errorBody{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pairing{Code: code})
}

// markRemoved has every node drop the one named.
func (a *API) markRemoved(ctx context.Context, actor, name string) error {
	return a.changeRemoved(ctx, actor, map[string]int64{name: time.Now().UnixMilli()})
}

// letBackIn forgets that the owner once removed a node: it is being paired again.
func (a *API) letBackIn(ctx context.Context, names ...string) error {
	back := map[string]int64{}
	for _, name := range names {
		back[name] = 0
	}
	return a.changeRemoved(ctx, "system", back)
}

// changeRemoved sets when each node named was removed, 0 for not removed.
func (a *API) changeRemoved(ctx context.Context, actor string, change map[string]int64) error {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	next, changed := map[string]int64{}, false
	for name, at := range set.RemovedNodes {
		next[name] = at
	}
	for name, at := range change {
		if at == next[name] {
			continue
		}
		if changed = true; at == 0 {
			delete(next, name)
		} else {
			next[name] = at
		}
	}
	if !changed {
		return nil
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return a.deps.Store.UpdateSettings(ctx, actor, map[string]string{store.RemovedNodesKey: string(raw)})
}
