package api

import (
	"context"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A free seat writes tasks for the builds of other nodes (M39). The engine says what is to be written (step_away.go);
// this is how it gets there and back.

const asideRefs = "refs/agentflow/aside/" // where the engine keeps, and later drops, commits without a branch

var stepID = regexp.MustCompile("^[0-9]+-[a-f0-9]{16}$") // see awayID in the engine

// SeatsElsewhere are the seats that other nodes would lend now, each with its node.
func (a *API) SeatsElsewhere(ctx context.Context) map[string]string {
	usable, err := a.nodesForWork(ctx)
	if err != nil || len(usable) == 0 {
		return nil
	}
	nodes, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return nil
	}
	away, err := a.deps.Store.SeatsAway(ctx)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, n := range nodes {
		for _, seat := range n.Free {
			if slices.Contains(usable, n.Name) && away[seat] == store.SeatAway {
				out[seat] = n.Name
			}
		}
	}
	return out
}

// StepAway has a seat of another node write a task, and brings the commit with its work here.
func (a *API) StepAway(ctx context.Context, step engine.AwayStep, heard func()) (engine.AwayWork, error) {
	peer, err := a.peerOfSeat(ctx, step.Seat)
	if err != nil {
		return engine.AwayWork{}, stepFault(runner.ErrUnreachable, err)
	}
	if err := a.bringProject(ctx, peer, step.Project, ""); err != nil {
		return engine.AwayWork{}, stepFault(copyFault(err), err)
	}
	var answer guestAnswer
	if err := a.moveCall(ctx, peer, "steps", step, &answer); err != nil {
		return engine.AwayWork{}, stepFault(runner.ErrUnreachable, err)
	}
	answer, err = a.untilDone(ctx, peer, "steps/result", answer, heard)
	switch {
	case ctx.Err() != nil:
		return engine.AwayWork{}, stepFault(runner.ErrDetached, ctx.Err())
	case err != nil:
		return engine.AwayWork{}, stepFault(runner.ErrUnreachable, err)
	case answer.Why != "":
		return a.cutOffStep(ctx, peer, step, answer)
	case answer.Work == nil:
		return engine.AwayWork{}, stepFault(runner.ErrCrash, errors.New("the other node sent no work"))
	}
	defer a.StopStep(context.WithoutCancel(ctx), step.Seat, step.ID)
	return *answer.Work, a.fetchWork(ctx, peer, step.Project, answer.Work.Commit)
}

// cutOffStep fetches what a seat of another node had written when it was cut off. The step has failed either way.
func (a *API) cutOffStep(ctx context.Context, peer string, step engine.AwayStep, answer guestAnswer) (engine.AwayWork, error) {
	fault := stepFault(answer.Class, errors.New(answer.Why))
	if answer.Work == nil || answer.Work.Commit == "" {
		return engine.AwayWork{}, fault
	}
	defer a.StopStep(context.WithoutCancel(ctx), step.Seat, step.ID)
	if err := a.fetchWork(ctx, peer, step.Project, answer.Work.Commit); err != nil {
		log.Printf("agentflow: the files of the cut-off %s on another node are lost: %v", step.Task, err)
		return engine.AwayWork{}, fault
	}
	return *answer.Work, fault
}

// StopStep tells the node of a seat that nobody waits for a step any more.
func (a *API) StopStep(ctx context.Context, seat, id string) {
	peer, err := a.peerOfSeat(ctx, seat)
	if err == nil {
		err = a.moveCall(ctx, peer, "steps/stop", guestAnswer{ID: id}, &struct{}{})
	}
	if err != nil {
		log.Printf("agentflow: step %s on another node: %v", id, err)
	}
}

func stepFault(class runner.ErrClass, err error) error {
	if !class.Valid() || class == runner.ErrNone {
		class = runner.ErrCrash
	}
	return &runner.Error{Class: class, Msg: err.Error(), Cause: err}
}

// peerOfSeat is the node that works in a seat's home, by the name it has here.
func (a *API) peerOfSeat(ctx context.Context, seat string) (string, error) {
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return "", err
	}
	nodes, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return "", err
	}
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range seats {
		if s.Backend != seat {
			continue
		}
		if i := slices.IndexFunc(nodes, func(n cluster.Node) bool { return slices.Contains(n.Holds, s.home) }); i >= 0 {
			return peers[nodes[i].Name], nil
		}
	}
	return "", errors.New("no other node works in the home of " + seat)
}

// sayWhere notes for the files of a build whose seat works at another node, so that its terminal is looked for there.
func (a *API) sayWhere(ctx context.Context, view *engine.BuildView) error {
	away, err := a.deps.Store.SeatsAway(ctx)
	if err != nil || len(away) == 0 {
		return err
	}
	for i, f := range view.Files {
		if f.Seat && away[f.Backend] == store.SeatAway {
			view.Files[i].Peer, _ = a.peerOfSeat(ctx, f.Backend) // without it the page looks here, and says so
		}
	}
	return nil
}

// fetchWork gets the commit that a seat elsewhere left, and keeps it until the engine has laid it down.
func (a *API) fetchWork(ctx context.Context, peer, project, commit string) error {
	if commit == "" {
		return nil
	}
	if !objectID.MatchString(commit) {
		return stepFault(runner.ErrCrash, errors.New("the other node named no commit"))
	}
	proj, err := a.deps.Store.GetProject(ctx, project)
	if err != nil {
		return err
	}
	if err := a.fetchHistory(ctx, peer, project, proj.RepoPath, commit); err != nil {
		return stepFault(runner.ErrUnreachable, err)
	}
	if err := runGit(ctx, proj.RepoPath, nil, io.Discard, "update-ref", asideRefs+commit, commit); err != nil {
		return err
	}
	return runGit(ctx, proj.RepoPath, nil, io.Discard, "update-ref", "-d", copiedRefs+commit)
}

// receiveStep takes the writing of a task for another node, when the seat asked for is free. A node that asks for the
// same step again, as after a restart, gets the work already begun.
func (a *API) receiveStep(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var step engine.AwayStep
	if !decodeNode(w, r, &step) {
		return
	}
	if !objectID.MatchString(step.Commit) || !stepID.MatchString(step.ID) {
		badRequest(w, "commit", "must name a commit and a step")
		return
	}
	if answer := a.steps.ask(step.ID, peer); answer.Why == "" {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	proj, err := a.deps.Store.GetProject(r.Context(), step.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	if step.For, err = a.deps.Store.ClusterNodeName(r.Context(), peer); err != nil {
		writeErr(w, err)
		return
	}
	if busy := a.deps.Engine.Busy(r.Context()); busy != "" {
		writeJSON(w, http.StatusOK, guestAnswer{Why: "it is busy: " + busy, Class: runner.ErrSeatBusy})
		return
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
	id, _ := a.steps.begin(&guestJob{peer: peer, stop: stop, answer: guestAnswer{ID: step.ID}}, math.MaxInt)
	go a.runStep(ctx, id, peer, proj.RepoPath, step)
	writeJSON(w, http.StatusOK, guestAnswer{ID: id})
}

// runStep does a step for another node and keeps the answer, with its commit, until that node has it.
func (a *API) runStep(ctx context.Context, id, peer, repo string, step engine.AwayStep) {
	go a.steps.forget(ctx, id)
	work, err := a.stepFetched(ctx, peer, repo, step)
	if err != nil && ctx.Err() == nil {
		log.Printf("agentflow: %s of %s for %s: %v", step.Task, step.Project, peer, err)
	}
	a.steps.finish(id, guestAnswer{Work: &work}, err)
	a.steps.forget(ctx, id)
	if work.Commit == "" {
		return
	}
	if err := a.deps.Engine.DropWork(context.WithoutCancel(ctx), step.Project, work.Commit); err != nil {
		log.Printf("agentflow: %s of %s for %s: %v", step.Task, step.Project, peer, err)
	}
}

func (a *API) stepFetched(ctx context.Context, peer, repo string, step engine.AwayStep) (engine.AwayWork, error) {
	if !hasCommit(ctx, repo, step.Commit) {
		if err := a.fetchHistory(ctx, peer, step.Project, repo, step.Commit); err != nil {
			return engine.AwayWork{}, err
		}
		defer runGit(context.WithoutCancel(ctx), repo, nil, io.Discard, "update-ref", "-d", copiedRefs+step.Commit)
	}
	return a.deps.Engine.WorkForAnother(ctx, step)
}

// sendStepResult tells the asking node how its step stands.
func (a *API) sendStepResult(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var ask guestAnswer
	if decodeNode(w, r, &ask) {
		writeJSON(w, http.StatusOK, a.steps.ask(ask.ID, peer))
	}
}

// receiveStepStop ends a step that the asking node has, or no longer wants.
func (a *API) receiveStepStop(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var ask guestAnswer
	if decodeNode(w, r, &ask) {
		a.steps.drop(ask.ID, peer)
		writeJSON(w, http.StatusOK, struct{}{})
	}
}
