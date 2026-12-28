package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// holdRestartReason is the reason of the hold that keeps new work away until the service is back.
const holdRestartReason = "AF restarts when the running steps have ended"

// restartPoll is how often a pending restart looks for the work to have ended.
var restartPoll = 2 * time.Second

func (a *API) registerService(mux muxer) {
	mux.HandleFunc("GET /api/service/restart", a.restartStatus)
	mux.HandleFunc("POST /api/service/restart", a.restartService)
	mux.HandleFunc("DELETE /api/service/restart", a.cancelRestart)
}

// restartPlan is a restart that is waiting for running work to end.
type restartPlan struct {
	Requested time.Time `json:"requested"`
	// CancelRunning says running stages were cancelled instead of awaited.
	CancelRunning bool `json:"cancel_running"`
	// Resume says the projects in Paused are started again once the service is back.
	Resume bool `json:"resume"`
	// Paused are the projects that were running and were paused (or stopped) for
	// the restart; cancelling the restart starts them again.
	Paused []string `json:"paused"`
	// Held says the restart holds the service. It is false when the owner held it already: that hold stays on.
	Held   bool `json:"held,omitempty"`
	cancel context.CancelFunc
}

// RestartView is the restart state GET /api/service/restart reports.
type RestartView struct {
	// State is "idle" or "draining".
	State      string       `json:"state"`
	Plan       *restartPlan `json:"plan,omitempty"`
	OpenStages int          `json:"open_stages"`
	PID        int          `json:"pid"`
	Started    int64        `json:"started"`
}

type restartState struct {
	mu   sync.Mutex
	plan *restartPlan
}

var processStarted = time.Now()

func (a *API) terminate() {
	if a.deps.Terminate != nil {
		a.deps.Terminate()
		return
	}
	// The service shuts down gracefully on SIGTERM and systemd (Restart=always)
	// starts it again, on whatever binary is then on disk.
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
}

func (a *API) restartView(ctx context.Context) RestartView {
	v := RestartView{State: "idle", PID: os.Getpid(), Started: processStarted.UnixMilli()}
	if open, err := a.deps.Engine.OpenStagesExceptSeats(ctx); err == nil {
		v.OpenStages = open
	}
	a.restart.mu.Lock()
	defer a.restart.mu.Unlock()
	if a.restart.plan != nil {
		v.State, v.Plan = "draining", a.restart.plan
	}
	return v
}

// restartPlanNow returns the pending restart plan, if any.
func (a *API) restartPlanNow() *restartPlan {
	a.restart.mu.Lock()
	defer a.restart.mu.Unlock()
	return a.restart.plan
}

// takePlan removes the pending restart plan and stops its watcher, returning it.
func (a *API) takePlan() *restartPlan {
	a.restart.mu.Lock()
	plan := a.restart.plan
	a.restart.plan = nil
	a.restart.mu.Unlock()
	if plan != nil && plan.cancel != nil {
		plan.cancel()
	}
	return plan
}

func (a *API) restartStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.restartView(r.Context()))
}

// restartService keeps new work away, waits for the running stages to end (or cancels them when asked), then ends the
// process so the supervisor starts it again. It never cuts a stage short unless cancel_running is set.
func (a *API) restartService(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CancelRunning bool `json:"cancel_running"`
		// Resume starts again, after the restart, the projects that were running;
		// absent means yes.
		Resume *bool `json:"resume"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	a.restart.mu.Lock()
	if a.restart.plan != nil {
		a.restart.mu.Unlock()
		writeJSON(w, http.StatusConflict, errorBody{Error: "a restart is already waiting for the running work to end"})
		return
	}
	a.restart.plan = &restartPlan{Requested: time.Now(), CancelRunning: body.CancelRunning, Resume: body.Resume == nil || *body.Resume}
	a.restart.mu.Unlock()

	paused, held, err := a.holdForRestart(r.Context(), actorOf(r), body.CancelRunning)
	if err != nil {
		a.clearRestart()
		writeErr(w, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.restart.mu.Lock()
	a.restart.plan.Paused, a.restart.plan.Held, a.restart.plan.cancel = paused, held, cancel
	a.restart.mu.Unlock()
	go a.awaitRestart(ctx)
	writeJSON(w, http.StatusAccepted, a.restartView(r.Context()))
}

// holdForRestart holds the service and returns the projects that this paused; with stop it also cancels what they are
// running. A service that the owner holds already is left as it is, and held is false.
func (a *API) holdForRestart(ctx context.Context, actor string, stop bool) (paused []string, held bool, err error) {
	h, err := a.deps.Store.ServiceHold(ctx)
	if err != nil || h.Active {
		return nil, false, err
	}
	if paused, err = a.holdNow(ctx, actor, holdRestartReason, true); err != nil || !stop {
		return paused, true, err
	}
	for _, slug := range paused {
		if err := a.deps.Engine.Runs().Stop(ctx, actor, slug); err != nil {
			return paused, true, err
		}
	}
	return paused, true, nil
}

func (a *API) clearRestart() {
	a.restart.mu.Lock()
	a.restart.plan = nil
	a.restart.mu.Unlock()
}

// awaitRestart ends the process once no stage is open, however long that takes.
func (a *API) awaitRestart(ctx context.Context) {
	tick := time.NewTicker(restartPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if plan := a.restartPlanNow(); plan == nil || a.restartNow(ctx, plan) {
				return
			}
		}
	}
}

// restartNow ends the process and says so, unless a stage is still open. A seat's stage survives the restart (its
// session or task is adopted again), so the restart does not wait for it. The hold stays on until the next process
// lifts it (ResumeAfterRestart), so that nothing starts in between.
func (a *API) restartNow(ctx context.Context, plan *restartPlan) bool {
	a.deps.Engine.Runs().Settle(ctx)
	open, err := a.deps.Engine.OpenStagesExceptSeats(ctx)
	if err != nil || open > 0 {
		return false
	}
	switch again := a.runAgain(plan); {
	case plan.Resume && len(again) > 0:
		// Written before the process ends, so the next one finds it.
		err = a.noteService(ctx, "service.restart", again)
	case !plan.Resume && plan.Held:
		_, err = a.deps.Store.LiftServiceHold(ctx, SystemActorName)
	}
	if err != nil {
		log.Printf("agentflow: restart: could not record what runs again: %v", err)
		return false
	}
	a.terminate()
	return true
}

// runAgain are the projects that a restart paused and that go on after it. One that a person stopped in the meantime
// stays stopped.
func (a *API) runAgain(plan *restartPlan) []string {
	var out []string
	for _, slug := range plan.Paused {
		if plan.CancelRunning || a.deps.Engine.Runs().State(slug) != model.RunStopped {
			out = append(out, slug)
		}
	}
	return out
}

// cancelRestart abandons a pending restart and starts the projects it paused.
func (a *API) cancelRestart(w http.ResponseWriter, r *http.Request) {
	ctx, actor := r.Context(), actorOf(r)
	plan := a.takePlan()
	if plan == nil {
		writeJSON(w, http.StatusOK, a.restartView(ctx))
		return
	}
	again := a.runAgain(plan)
	if plan.Held {
		if _, err := a.deps.Store.LiftServiceHold(ctx, actor); err != nil {
			writeErr(w, err)
			return
		}
	}
	for _, slug := range again {
		if err := a.deps.Engine.Runs().Start(ctx, actor, slug); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, a.restartView(ctx))
}

// noteService records, in the audit log, that a restart is about to end the
// process with these projects running (service.restart), or that the next
// process started them again (service.restarted).
func (a *API) noteService(ctx context.Context, action string, projects []string) error {
	return a.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, SystemActorName, action, "service", "restart", map[string]any{"projects": projects})
		return err
	})
}

// SystemActorName is the actor recorded for what the service does by itself.
const SystemActorName = "system"

// ResumeAfterRestart starts again the projects a restart paused, once, when the
// service is back. It does nothing when the last restart request was already
// answered or none carried projects.
func (a *API) ResumeAfterRestart(ctx context.Context) {
	h, err := a.deps.Store.ServiceHold(ctx)
	if err != nil {
		return
	}
	if h.Active && !h.Restart {
		// The owner's hold survives the restart: what it paused stays paused until it is lifted.
		for _, slug := range h.Paused {
			a.deps.Engine.Runs().KeepHeld(slug)
		}
		return
	}
	if h.Active {
		if _, err := a.liftHoldNow(ctx, SystemActorName); err != nil {
			log.Printf("agentflow: could not lift the hold of the restart: %v", err)
			return
		}
	}
	evs, err := a.deps.Store.ListEvents(ctx, "service", "restart", 100000)
	if err != nil || len(evs) == 0 {
		return
	}
	last := evs[len(evs)-1]
	if last.Action != "service.restart" {
		return
	}
	var d struct {
		Projects []string `json:"projects"`
	}
	if json.Unmarshal([]byte(last.DetailJSON), &d) != nil {
		return
	}
	var started []string
	for _, slug := range d.Projects {
		if err := a.deps.Engine.Runs().Start(ctx, SystemActorName, slug); err != nil {
			log.Printf("agentflow: resume %s after the restart: %v", slug, err)
			continue
		}
		started = append(started, slug)
	}
	if err := a.noteService(ctx, "service.restarted", started); err != nil {
		log.Printf("agentflow: could not record the resumed projects: %v", err)
	}
}
