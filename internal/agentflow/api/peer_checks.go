package api

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Checks run on a node that has room (M34). The node whose build it is asks another one, which checks the commit on
// its own copy of the project. The asking node looks for the answer every few seconds; a check nobody asks about any
// more is stopped, so nothing is left behind when a node goes away.

const checkOutput = 64 << 10 // bytes of one command's output that travel

// CheckAway runs checks on the first other node that can take them. An error says why none did.
func (a *API) CheckAway(ctx context.Context, order engine.AwayCheck) ([]verify.CommandResult, error) {
	nodes, err := a.nodesForWork(ctx)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, engine.ErrNoOtherNode
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return nil, err
	}
	var said []string
	for _, node := range nodes {
		results, err := a.checkOn(ctx, node, peers[node], order)
		if err == nil || ctx.Err() != nil {
			return results, err
		}
		said = append(said, node+": "+err.Error())
	}
	return nil, errors.New(strings.Join(said, "; "))
}

// checkOn has one other node run the checks and waits for its answer.
func (a *API) checkOn(ctx context.Context, node, peer string, order engine.AwayCheck) ([]verify.CommandResult, error) {
	if err := a.bringProject(ctx, peer, order.Project, ""); err != nil {
		return nil, err
	}
	var answer guestAnswer
	if err := a.moveCall(ctx, peer, "checks", order, &answer); err != nil {
		return nil, err
	}
	answer, err := a.untilDone(ctx, peer, "checks/result", answer, nil)
	if err != nil {
		return nil, err
	}
	if answer.Why != "" {
		return nil, errors.New(answer.Why)
	}
	for i := range answer.Results {
		answer.Results[i].Node = node
	}
	return answer.Results, nil
}

// receiveCheck takes a check for another node, when there is room for it.
func (a *API) receiveCheck(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var order engine.AwayCheck
	if !decodeNode(w, r, &order) {
		return
	}
	if !objectID.MatchString(order.Commit) {
		badRequest(w, "commit", "must name a commit")
		return
	}
	set, err := a.deps.Store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	proj, err := a.deps.Store.GetProject(r.Context(), order.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	if busy := a.deps.Engine.Busy(r.Context()); busy != "" {
		writeJSON(w, http.StatusOK, guestAnswer{Why: "it is busy: " + busy})
		return
	}
	if order.For, err = a.deps.Store.ClusterNodeName(r.Context(), peer); err != nil {
		writeErr(w, err)
		return
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
	id, ok := a.checks.begin(&guestJob{peer: peer, stop: stop}, set.Tuned(store.TuneTakeChecks))
	if !ok {
		stop()
		writeJSON(w, http.StatusOK, guestAnswer{Why: "it has no room for another check"})
		return
	}
	go a.runCheck(ctx, id, peer, proj.RepoPath, order)
	writeJSON(w, http.StatusOK, guestAnswer{ID: id})
}

// sendCheckResult tells the asking node how its check stands.
func (a *API) sendCheckResult(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var ask guestAnswer
	if !decodeNode(w, r, &ask) {
		return
	}
	writeJSON(w, http.StatusOK, a.checks.ask(ask.ID, peer))
}

// runCheck fetches the commit, runs the check, and keeps the answer until nobody asks for it any more.
func (a *API) runCheck(ctx context.Context, id, peer, repo string, order engine.AwayCheck) {
	go a.checks.forget(ctx, id)
	results, err := a.checkFetched(ctx, peer, repo, order)
	if err != nil && ctx.Err() == nil {
		log.Printf("agentflow: a check of %s for %s: %v", order.Project, peer, err)
	}
	for i := range results {
		if len(results[i].Output) > checkOutput {
			results[i].Output, results[i].Truncated = results[i].Output[:checkOutput], true
		}
	}
	a.checks.finish(id, guestAnswer{Results: results}, err)
}

func (a *API) checkFetched(ctx context.Context, peer, repo string, order engine.AwayCheck) ([]verify.CommandResult, error) {
	if !hasCommit(ctx, repo, order.Commit) {
		if err := a.fetchHistory(ctx, peer, order.Project, repo, order.Commit); err != nil {
			return nil, err
		}
		defer runGit(context.WithoutCancel(ctx), repo, nil, io.Discard, "update-ref", "-d", copiedRefs+order.Commit)
	}
	return a.deps.Engine.CheckForAnother(ctx, order)
}
