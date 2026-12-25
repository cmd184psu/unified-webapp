package api

import (
	"context"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// WorkPage is everything the Projects page shows.
type WorkPage struct {
	engine.WorkBoard
	Elsewhere []WorkElsewhere `json:"elsewhere"`
}

// WorkElsewhere is the work of its own that another node has under way.
type WorkElsewhere struct {
	Node  string            `json:"node"`
	URL   string            `json:"url"` // of that node's pages
	Cards []engine.WorkCard `json:"cards"`
}

// workElsewhere asks the other nodes what they have under way. One that does not answer adds nothing.
func (a *API) workElsewhere(ctx context.Context) ([]WorkElsewhere, error) {
	out := []WorkElsewhere{}
	nodes, err := a.nodesToAsk(ctx)
	if err != nil {
		return out, err
	}
	for _, n := range nodes {
		if cards := a.askWork(ctx, n.peer.Name); len(cards) > 0 {
			out = append(out, WorkElsewhere{Node: n.name, URL: n.peer.BaseURL, Cards: cards})
		}
	}
	return out, nil
}

// askedNode is a node that a page asks what it is doing.
type askedNode struct {
	name string
	peer store.Peer
}

// nodesToAsk are the other nodes, without the silent ones: a page would only wait for those.
func (a *API) nodesToAsk(ctx context.Context) ([]askedNode, error) {
	if !a.clusterOn(ctx) {
		return nil, nil
	}
	view, err := a.nodesView(ctx)
	if err != nil {
		return nil, err
	}
	names, err := a.peersByNode(ctx)
	if err != nil {
		return nil, err
	}
	var out []askedNode
	for _, n := range view.Nodes {
		if n.Here || n.Silent || names[n.Name] == "" {
			continue
		}
		peer, err := a.deps.Store.GetPeer(ctx, names[n.Name])
		if err != nil {
			return nil, err
		}
		out = append(out, askedNode{name: n.Name, peer: peer})
	}
	return out, nil
}

func (a *API) askWork(ctx context.Context, peer string) []engine.WorkCard {
	ctx, cancel := context.WithTimeout(ctx, askNodeFor)
	defer cancel()
	var cards []engine.WorkCard
	if a.moveCall(ctx, peer, "work", struct{}{}, &cards) != nil {
		return nil
	}
	return cards
}

// receiveWorkAsked tells another node what this one has under way. Builds that are lent or borrowed are left out:
// their owner's page shows them.
func (a *API) receiveWorkAsked(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	board, err := a.deps.Engine.WorkBoard(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	cards := []engine.WorkCard{}
	for _, card := range board.Cards {
		if !underWay(card.Phase) {
			continue
		}
		shared, err := a.sharedBuild(r.Context(), card.Effort)
		if err != nil {
			writeErr(w, err)
			return
		}
		if !shared {
			cards = append(cards, card)
		}
	}
	writeJSON(w, http.StatusOK, cards)
}

// sharedBuild says whether a build is lent to another node or came from one.
func (a *API) sharedBuild(ctx context.Context, effort int64) (bool, error) {
	_, lent, err := a.deps.Store.LentBuild(ctx, effort)
	if err != nil || lent {
		return lent, err
	}
	return a.deps.Store.BuiltForAnotherNode(ctx, effort)
}

func underWay(phase engine.Phase) bool {
	return phase != engine.PhaseDocuments && phase != engine.PhaseStopped && phase != engine.PhaseDone
}
