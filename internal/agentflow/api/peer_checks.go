package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Checks run on a node that has room (M34). The node whose build it is asks another one, which checks the commit on
// its own copy of the project. The asking node looks for the answer every few seconds; a check nobody asks about any
// more is stopped, so nothing is left behind when a node goes away.

const (
	checkAsk       = 2 * time.Second // how often the asking node looks for the answer
	checkForgotten = 2 * time.Minute // how long either node waits for a silent one
	checkOutput    = 64 << 10        // bytes of one command's output that travel
)

// checkJob is a check this node runs for another one.
type checkJob struct {
	order   engine.AwayCheck
	peer    string
	started time.Time
	asked   time.Time
	stop    context.CancelFunc
	answer  checkAnswer
}

// checkJobs are the checks this node runs for others, by their ids.
type checkJobs struct {
	mu   sync.Mutex
	jobs map[string]*checkJob
}

// checkAnswer is what a node says about a check it was asked for.
type checkAnswer struct {
	ID      string                 `json:"id"`
	Why     string                 `json:"why,omitempty"` // why there is no result
	Done    bool                   `json:"done"`
	Results []verify.CommandResult `json:"results,omitempty"`
}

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
	var answer checkAnswer
	if err := a.moveCall(ctx, peer, "checks", order, &answer); err != nil {
		return nil, err
	}
	id, heard := answer.ID, time.Now()
	for !answer.Done && answer.Why == "" {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(checkAsk):
		}
		next := checkAnswer{}
		err := a.moveCall(ctx, peer, "checks/result", checkAnswer{ID: id}, &next)
		if err == nil {
			answer, heard = next, time.Now()
		} else if time.Since(heard) > checkForgotten {
			return nil, fmt.Errorf("it went silent: %w", err)
		}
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
		writeJSON(w, http.StatusOK, checkAnswer{Why: "it is busy: " + busy})
		return
	}
	if order.For, err = a.deps.Store.ClusterNodeName(r.Context(), peer); err != nil {
		writeErr(w, err)
		return
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
	id, ok := a.checks.begin(&checkJob{order: order, peer: peer, stop: stop}, set.Tuned(store.TuneTakeChecks))
	if !ok {
		stop()
		writeJSON(w, http.StatusOK, checkAnswer{Why: "it has no room for another check"})
		return
	}
	go a.runCheck(ctx, id, peer, proj.RepoPath, order)
	writeJSON(w, http.StatusOK, checkAnswer{ID: id})
}

// sendCheckResult tells the asking node how its check stands.
func (a *API) sendCheckResult(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var ask checkAnswer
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
	a.checks.finish(id, results, err)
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

// begin notes a check, unless as many run as this node takes.
func (c *checkJobs) begin(job *checkJob, most int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	running := 0
	for _, j := range c.jobs {
		if !j.answer.Done && j.answer.Why == "" {
			running++
		}
	}
	if running >= most {
		return "", false
	}
	if c.jobs == nil {
		c.jobs = map[string]*checkJob{}
	}
	id := rand.Text()
	job.answer.ID, job.started, job.asked = id, time.Now(), time.Now()
	c.jobs[id] = job
	return id, true
}

// ask gives the answer so far to the node that ordered the check.
func (c *checkJobs) ask(id, peer string) checkAnswer {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil || job.peer != peer {
		return checkAnswer{ID: id, Why: "it does not know this check any more"}
	}
	job.asked = time.Now()
	return job.answer
}

func (c *checkJobs) finish(id string, results []verify.CommandResult, err error) {
	for i := range results {
		if len(results[i].Output) > checkOutput {
			results[i].Output, results[i].Truncated = results[i].Output[:checkOutput], true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil {
		return
	}
	job.answer.Results, job.answer.Done = results, err == nil
	if err != nil {
		job.answer.Why = "it could not run the check: " + err.Error()
	}
}

// forget drops a check, and stops it when it still runs, once nobody has asked about it for a while.
func (c *checkJobs) forget(ctx context.Context, id string) {
	tick := time.NewTicker(checkAsk)
	defer tick.Stop()
	for !c.dropForgotten(id, time.Now()) {
		<-tick.C
	}
}

func (c *checkJobs) dropForgotten(id string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil {
		return true
	}
	if now.Sub(job.asked) <= checkForgotten {
		return false
	}
	job.stop()
	delete(c.jobs, id)
	return true
}
