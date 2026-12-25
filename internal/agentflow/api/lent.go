package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A build that another node does is shown here as that node sees it, and is sent and brought back from the build
// screen (M3, M8). It comes home by itself when it is finished: the last check and the release are done here (M14).

// askBuildFor is how long a page waits for the node that does a build.
const askBuildFor = 2 * time.Second

// buildView is the build screen of an effort, wherever it is built.
func (a *API) buildView(ctx context.Context, project string, effort int64) (engine.BuildView, error) {
	view, err := a.deps.Engine.BuildView(ctx, project, effort)
	if err != nil {
		return view, err
	}
	if err := a.sayWhere(ctx, &view); err != nil {
		return view, err
	}
	if view, err = a.lentView(ctx, view); err != nil || view.Node != "" || view.BeforeBuild() || view.Phase == engine.PhaseDone {
		return view, err
	}
	view.Nodes, err = a.nodesForWork(ctx)
	return view, err
}

// nodesForWork are the other nodes that answer and take new work.
func (a *API) nodesForWork(ctx context.Context) ([]string, error) {
	if !a.clusterOn(ctx) {
		return nil, nil
	}
	view, err := a.nodesView(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range view.Nodes {
		if !n.Here && !n.Silent && !n.Draining {
			out = append(out, n.Name)
		}
	}
	return out, nil
}

// lentView puts what another node says about a build in place of what this one last knew.
func (a *API) lentView(ctx context.Context, view engine.BuildView) (engine.BuildView, error) {
	d, lent, err := a.deps.Store.LentBuild(ctx, view.Effort)
	if err != nil || !lent {
		return view, err
	}
	node, err := a.deps.Store.ClusterNodeName(ctx, d.Peer)
	if err != nil {
		return view, err
	}
	view.Node, view.Step = cmp.Or(node, d.Peer), ""
	if d.Status != "running" {
		view.Waiting = fmt.Sprintf("It is on its way to %s: %s.", view.Node, cmp.Or(d.Detail, "it is being sent"))
		return view, nil
	}
	ctx, cancel := context.WithTimeout(ctx, askBuildFor)
	defer cancel()
	var there engine.BuildView
	if err := a.moveCall(ctx, d.Peer, "build", buildAsked{Effort: d.RemoteEffort}, &there); err != nil {
		view.Silent, view.Waiting = true, view.Node+" does not answer now."
		return view, nil
	}
	return asLent(view, there), nil
}

// asLent is the other node's view under the names this node knows. Its workers cannot be watched from here, only
// on the Seats page, and what it needs the owner for is named with the node.
func asLent(here, there engine.BuildView) engine.BuildView {
	there.Project, there.Effort, there.Title, there.Started, there.Node = here.Project, here.Effort, here.Title, here.Started, here.Node
	there.Nodes, there.Worker = nil, nil
	if there.Phase == engine.PhaseDone {
		there.Phase, there.Finished = engine.PhaseBuilding, 0
		there.Step = here.Node + " has built it. The result is fetched and checked here."
	}
	for i := range there.Files {
		there.Files[i].Stage, there.Files[i].Seat = 0, false
	}
	for i, n := range there.Needs {
		there.Needs[i] = engine.Need{Project: here.Project, Effort: here.Effort, Kind: engine.NeedNode, Message: here.Node + ": " + n.Message, Since: n.Since}
	}
	return there
}

// lentCards brings the cards of lent builds up to date, and says what other nodes need the owner for.
func (a *API) lentCards(ctx context.Context, cards []engine.WorkCard) ([]engine.Need, error) {
	var needs []engine.Need
	for i, card := range cards {
		if _, lent, err := a.deps.Store.LentBuild(ctx, card.Effort); err != nil {
			return nil, err
		} else if !lent {
			continue
		}
		view, err := a.buildView(ctx, card.Project, card.Effort)
		if err != nil {
			return nil, err
		}
		cards[i] = view.Card()
		if !view.Silent {
			needs = append(needs, view.Needs...)
		}
	}
	return needs, nil
}

type buildAsked struct {
	Effort int64 `json:"effort"`
}

// receiveBuildAsked tells another node how a build it has lent to this one stands.
func (a *API) receiveBuildAsked(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var in buildAsked
	if !decodeBody(w, r, &in, false) {
		return
	}
	ef, err := a.deps.Store.GetEffort(r.Context(), in.Effort)
	if err != nil {
		writeErr(w, err)
		return
	}
	view, err := a.deps.Engine.BuildView(r.Context(), ef.Project, ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// putBuildNode has another node do a build, or brings it back when no node or this one is named.
func (a *API) putBuildNode(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.moveOperator(r)
	if !ok {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "only the owner moves a build, and only while other nodes are allowed"})
		return
	}
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Node string `json:"node"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	d, lent, err := a.deps.Store.LentBuild(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if lent && body.Node != "" && body.Node != a.nodeName() {
		writeJSON(w, http.StatusConflict, errorBody{Error: "another node has this build; bring it back first"})
		return
	}
	if lent {
		err = a.bringBack(r.Context(), d)
	} else {
		err = a.sendBuild(r.Context(), actor, body.Node, ef.Project, ef.ID)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.getBuild(w, r)
}

// sendBuild gives a build to the node named. What runs of it here is finished first.
func (a *API) sendBuild(ctx context.Context, actor, node, project string, effort int64) error {
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return err
	}
	if peers[node] == "" {
		return store.Invalid("node", fmt.Sprintf("there is no other node called %q", node))
	}
	out := moveWriter{header: make(http.Header), code: http.StatusOK}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	if err != nil {
		return err
	}
	a.moveFromHere(&out, r, peers[node], actor, moveScope{Request: newPeerSeatRequestID(), Project: project, Effort: effort})
	return moveRefused(out.code, out.Bytes())
}

// bringBack takes a build back: before it was sent by not sending it, and later by asking the node that has it.
func (a *API) bringBack(ctx context.Context, d store.Delegation) error {
	if d.Status == "draining" {
		return a.deps.Store.KeepDrainingEffort(ctx, d.Peer, d.Project, d.Request, d.Effort)
	}
	if d.Status == "sending" {
		return store.Invalid("node", "the build is being sent just now; try again in a minute")
	}
	var out remoteMoveResponse
	if err := a.moveCall(ctx, d.Peer, "delegate/request", moveScope{Request: newPeerSeatRequestID(), Project: d.Project, Effort: d.RemoteEffort}, &out); err != nil {
		return store.Invalid("node", d.Peer+" does not answer")
	}
	return moveRefused(out.Code, out.Body)
}

// moveRefused is why a move was not started, nil when it was.
func moveRefused(code int, answer []byte) error {
	if code < http.StatusBadRequest {
		return nil
	}
	var said struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(answer, &said) != nil || said.Error == "" {
		said.Error = strings.TrimSpace(string(answer))
	}
	if said.Error == "" {
		return errors.New("the build could not be moved")
	}
	return store.Invalid("node", said.Error)
}
