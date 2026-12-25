package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/botchat"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The tasks and the log of a lent build are asked from the node that builds it: it may have split tasks since, and
// it alone knows how they go.

func (a *API) registerLentTasks(mux muxer) {
	mux.HandleFunc("POST /api/peer/build/task", a.receiveTaskAsked)
	mux.HandleFunc("POST /api/peer/build/retry", a.receiveRetryAsked)
	mux.HandleFunc("POST /api/peer/build/log", a.receiveLogAsked)
}

// taskAsked names a task of a build by the number the build has on the node that is asked.
type taskAsked struct {
	Effort int64  `json:"effort"`
	Task   string `json:"task"`
	Clean  bool   `json:"clean,omitempty"` // for another try: start from nothing
}

// askBuilder asks the node that does a build now. It says false when this node does it itself.
func (a *API) askBuilder(ctx context.Context, effort int64, path string, ask taskAsked, answer any) (bool, error) {
	d, lent, err := a.deps.Store.LentBuild(ctx, effort)
	if err != nil || !lent || d.Status != "running" {
		return false, err
	}
	ask.Effort = d.RemoteEffort
	err = a.moveCall(ctx, d.Peer, path, ask, answer)
	var refused *peerclient.HTTPError
	if errors.As(err, &refused) && refused.StatusCode == http.StatusNotFound {
		return true, fmt.Errorf("%s on %s: %w", ask.Task, d.Peer, store.ErrNotFound)
	}
	if refused != nil {
		return true, fmt.Errorf("%s refused it: %w", d.Peer, store.ErrConflict)
	}
	if err != nil {
		return true, store.Invalid("node", d.Peer+" does not answer")
	}
	return true, nil
}

// buildAskedFor reads which build of this node another one asks about.
func (a *API) buildAskedFor(w http.ResponseWriter, r *http.Request) (model.Effort, taskAsked, bool) {
	var in taskAsked
	if _, ok := a.clusterPeer(w, r); !ok {
		return model.Effort{}, in, false
	}
	if !decodeBody(w, r, &in, false) {
		return model.Effort{}, in, false
	}
	ef, err := a.deps.Store.GetEffort(r.Context(), in.Effort)
	if err != nil {
		writeErr(w, err)
		return ef, in, false
	}
	return ef, in, true
}

func (a *API) receiveTaskAsked(w http.ResponseWriter, r *http.Request) {
	ef, in, ok := a.buildAskedFor(w, r)
	if !ok {
		return
	}
	detail, err := a.taskDetail(r.Context(), ef, in.Task)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (a *API) receiveRetryAsked(w http.ResponseWriter, r *http.Request) {
	ef, in, ok := a.buildAskedFor(w, r)
	if !ok {
		return
	}
	if err := a.retryHere(r, ef.ID, in.Task, in.Clean); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("task.update", map[string]any{"project": ef.Project, "effort": ef.ID, "task": in.Task})
	writeJSON(w, http.StatusOK, struct{}{})
}

func (a *API) receiveLogAsked(w http.ResponseWriter, r *http.Request) {
	ef, _, ok := a.buildAskedFor(w, r)
	if !ok {
		return
	}
	lines, err := botchat.EffortLog(r.Context(), a.deps.Store, ef.ID, logLines)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, lines)
}
