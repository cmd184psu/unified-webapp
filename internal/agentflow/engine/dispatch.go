package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const defaultDispatchEvery = 30 * time.Second

// Pick is the backend and model chosen for a stage.
type Pick struct {
	Backend string
	Model   string
	// SeatModel is the target model selected for a terminal seat stage.
	SeatModel string
	// KeepSession is true when the seat keeps its open session without switching.
	KeepSession bool
	// FallbackAllowed is true when all three primary allowed models are used up for the seat's home.
	FallbackAllowed bool
	// UsedUpModels lists the models recorded used up for the seat's home.
	UsedUpModels []string
	// Note is set when a release reviewer had to be chosen from a family that also authored some of the
	// effort's tasks, so the release can say so (UNIFIED-201).
	Note string
}

// dispatcher is the engine's single submitting goroutine (TM4). It only
// creates attempts and submits their first stage; it never executes anything.
// Each pass reads one store Snapshot (SV2).
type dispatcher struct {
	e    *Engine
	wake chan struct{}

	// passMu serialises passes (the goroutine and DispatchOnce).
	passMu sync.Mutex

	mu   sync.Mutex
	stop chan struct{}
	done chan struct{}
}

func newDispatcher(e *Engine) *dispatcher {
	return &dispatcher{e: e, wake: make(chan struct{}, 1)}
}

// kick wakes the goroutine; kicks coalesce.
func (d *dispatcher) kick() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// start launches the goroutine: one wait on the kick channel and the safety
// tick, one pass per wake.
func (d *dispatcher) start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stop != nil {
		return
	}
	stop, done := make(chan struct{}), make(chan struct{})
	d.stop, d.done = stop, done
	ticks := d.e.deps.DispatchTick
	var stopTicker func()
	if ticks == nil {
		every := d.e.deps.DispatchEvery
		if every <= 0 {
			every = defaultDispatchEvery
		}
		t := time.NewTicker(every)
		ticks, stopTicker = t.C, t.Stop
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		defer cancel()
		if stopTicker != nil {
			defer stopTicker()
		}
		for {
			select {
			case <-stop:
				return
			case <-d.wake:
			case <-ticks:
			}
			_ = d.pass(ctx)
			d.e.runs.Settle(ctx)
		}
	}()
	d.kick()
}

func (d *dispatcher) halt() {
	d.mu.Lock()
	stop, done := d.stop, d.done
	d.stop, d.done = nil, nil
	d.mu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	<-done
}

// DispatchOnce runs one dispatcher pass synchronously, then settles draining
// projects. The goroutine does the same on every wake; tests and callers that
// want a pass now use this.
func (e *Engine) DispatchOnce(ctx context.Context) error {
	err := e.disp.pass(ctx)
	e.runs.Settle(ctx)
	return err
}

// view is what one pass knows: the configuration snapshot and the free slots
// of every backend, reduced as the pass places stages.
type view struct {
	snap store.Snapshot
	// families is the cached *model.Families snapshot loaded once per
	// scheduling pass (FR-2); every independence decision reads it.
	families *model.Families
	// Families is an exported alias of families for callers and tests.
	Families *model.Families
	free     map[string]int
	// down are the backends in their unreachable cooldown (MB7).
	down map[string]bool
	// stoppedSeat holds the backends of managed seats the owner stopped (UNIFIED-179). They are also in
	// down, so every picker passes them over; this map only gives the reason.
	stoppedSeat map[string]string
	// spentSeat holds the backends of seats that may not be written to until the hour rolls on. Also in down.
	spentSeat map[string]string
	// resting maps a backend under a duty cap (H20) that is resting to the time
	// it may start work again, for the reason a task waits.
	resting map[string]time.Time
	// restModel maps modelKey to a model that is resting after a rate limit or a stall.
	restModel map[string]store.ModelRest
	// restSeat maps modelKey to a seat that is resting after a rate limit or a stall;
	// a resting seat takes no new stage, so candidate selection passes it over.
	restSeat map[string]store.SeatRest
	// metered maps a backend that reached its metered token cap to the time the
	// reached window resets; its candidates fall through to the next one.
	metered map[string]time.Time
	// held is the set of models whose work waits for them while they rest.
	held map[string]bool
	// failing maps modelKey to a recent failed check of that model (H27).
	failing map[string]store.ModelCheck
	// modelFree is the remaining per-model concurrency (PX5) of every model
	// that has a limit, keyed by modelKey.
	modelFree map[string]int
	// strikes are the uncleared strikes per model and role (H7); StrikeLimit of them benches the model.
	strikes map[store.StrikeKey]int
	// avoid are models to pass over for this pick, for one retry: the model whose last reply was unreadable (H11).
	avoid map[string]bool
	// panelAvoid are models skipped because they are already represented in the review panel (AF-26).
	panelAvoid map[string]bool
	// need is the context a worker task needs; a worker candidate with a
	// smaller window is passed over (H15). 0 means no requirement.
	need int
	// hold is set while the whole service is held (AF-10): no project starts a
	// new stage, though the running ones finish.
	hold bool
	// elsewhere are the free seats of other nodes, each with its node (M39). They write and review tasks.
	elsewhere map[string]string
	// shut is set while this computer has no room: only the seats elsewhere get work.
	shut bool
	// seatHome maps a seat backend to its home.
	seatHome map[string]string
	// fastHome marks homes whose seats use the fast form of their model.
	fastHome map[string]bool
	// homeUsedUp is the active refusal of each home by model.
	homeUsedUp map[string][]store.HomeUsedUp
	// seatBanner is the model banner of each seat backend.
	seatBanner map[string]string
	// seatState is the model state of each seat backend.
	seatState map[string]store.SeatModelState
	// openSeatModel is the model of each seat backend's open job.
	openSeatModel map[string]string
	// homeFallbacks are the free fallback models of each home.
	homeFallbacks map[string][]string
	// homeFallbacksKnown says whether a home's fallback list was read.
	homeFallbacksKnown map[string]bool
	// noFallback marks homes that may not use fallback models.
	noFallback map[string]bool
}

func modelKey(backend, model string) string { return backend + "\x00" + model }

// newView is what this node and the free seats of the others can do now.
func (e *Engine) newView(ctx context.Context) (*view, error) {
	v, err := e.ownView(ctx)
	if err != nil {
		return nil, err
	}
	return v, e.addSeatsElsewhere(ctx, v)
}

// ownView is what this node can do by itself. It asks no other node, so a node can also say with it what it lends.
func (e *Engine) ownView(ctx context.Context) (*view, error) {
	snap, err := e.deps.Store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return nil, err
	}
	strikes, err := e.deps.Store.StrikeCounts(ctx)
	if err != nil {
		return nil, err
	}
	hold, err := e.deps.Store.ServiceHold(ctx)
	if err != nil {
		return nil, err
	}
	familiesMap, err := e.deps.Store.LoadFamilies(ctx)
	if err != nil {
		return nil, err
	}
	families := model.NewFamilies(familiesMap)
	v := &view{snap: snap, families: &families, Families: &families, free: map[string]int{}, down: map[string]bool{}, stoppedSeat: map[string]string{}, spentSeat: map[string]string{}, resting: map[string]time.Time{}, restModel: map[string]store.ModelRest{}, restSeat: map[string]store.SeatRest{}, metered: map[string]time.Time{}, modelFree: map[string]int{}, strikes: strikes, hold: hold.Active, avoid: map[string]bool{}, panelAvoid: map[string]bool{}}
	now := e.deps.Clock()
	if v.failing, err = e.failedChecks(ctx, now); err != nil {
		return nil, err
	}
	rests, err := e.deps.Store.ModelRests(ctx)
	if err != nil {
		return nil, err
	}
	seatRests, err := e.deps.Store.SeatRests(ctx)
	if err != nil {
		return nil, err
	}
	holds, err := e.deps.Store.ModelHolds(ctx)
	if err != nil {
		return nil, err
	}
	v.held = map[string]bool{}
	for _, h := range holds {
		v.held[modelKey(h.Backend, h.Model)] = true
	}
	for _, r := range rests {
		if r.Until > now.UnixMilli() {
			v.restModel[modelKey(r.Backend, r.Model)] = r
		}
	}
	for _, r := range seatRests {
		if r.Until > now.UnixMilli() {
			v.restSeat[modelKey(r.Backend, r.Model)] = r
		}
	}
	for b := range e.health.active(e.deps.Clock()) {
		v.down[b] = true
	}
	// A managed seat whose desired state is stopped takes no new stage: AF never starts its session,
	// so a stage sent to it would wait for ever.
	seats, err := e.deps.Store.ListSeats(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range seats {
		if s.DesiredState == "stopped" {
			v.down[s.Backend] = true
			v.stoppedSeat[s.Backend] = s.Callsign
		}
		if e.atHourlyLimit(s.Session) {
			v.down[s.Backend] = true
			v.spentSeat[s.Backend] = s.Callsign
		}
	}
	for _, b := range snap.Backends {
		if e.health.credentialDeadline(b.Name, b.CredentialRevision, b.CredentialRejectedUntil) > now.UnixMilli() {
			v.down[b.Name] = true
		}
		if !b.Retired {
			v.free[b.Name] = b.Slots
			if until, err := e.deps.Store.BackendRestUntil(ctx, b.Name, b.DutyPercent, now); err != nil {
				return nil, err
			} else if until > 0 {
				v.resting[b.Name] = time.UnixMilli(until)
			}
			for _, m := range b.Models {
				if m.MaxConcurrent > 0 {
					v.modelFree[modelKey(b.Name, m.Model)] = m.MaxConcurrent
				}
			}
		}
	}
	// A metered backend at its daily or monthly token cap rests every model on
	// it until the window resets, so its work falls through to the next candidate.
	for _, b := range snap.Backends {
		if b.Retired || !b.Metered {
			continue
		}
		u, err := e.deps.Store.BackendUsage(ctx, b.Name, now)
		if err != nil {
			return nil, err
		}
		atCap, until, _ := u.AtCap(b.DailyTokenCap, b.MonthlyTokenCap)
		if !atCap {
			continue
		}
		v.metered[b.Name] = time.UnixMilli(until)
		for _, m := range b.Models {
			k := modelKey(b.Name, m.Model)
			if r, ok := v.restModel[k]; ok && r.Reason == "budget" && r.Until >= until {
				continue
			}
			if err := e.deps.Store.RestModelUntil(ctx, b.Name, m.Model, "budget", time.UnixMilli(until), now); err != nil {
				return nil, err
			}
			v.restModel[k] = store.ModelRest{Backend: b.Name, Model: m.Model, Until: until, Reason: "budget", Streak: 1, Since: now.UnixMilli()}
		}
	}
	for seat := range e.lent.all() {
		v.free[seat] = 0
	}
	for _, st := range open {
		if _, ok := v.free[st.Backend]; ok {
			v.free[st.Backend]--
		}
		if _, ok := v.modelFree[modelKey(st.Backend, st.Model)]; ok {
			v.modelFree[modelKey(st.Backend, st.Model)]--
		}
	}
	for _, lease := range e.jobLeases() {
		if lease.seat == "" {
			continue
		}
		backend, _, _ := strings.Cut(lease.seat, "\x00")
		if _, ok := v.free[backend]; ok {
			v.free[backend]--
		}
		if _, ok := v.modelFree[lease.seat]; ok {
			v.modelFree[lease.seat]--
		}
	}
	if err := e.loadHomeLimits(ctx, v, open, now); err != nil {
		return nil, err
	}
	return v, nil
}

// pass places stages for every running project in the order they may claim seats (seatorder.go), each
// project as many as it can use, until nothing more can be placed.
func (d *dispatcher) pass(ctx context.Context) error {
	d.passMu.Lock()
	defer d.passMu.Unlock()
	v, err := d.e.newView(ctx)
	if err != nil {
		return err
	}
	if v.hold {
		// The service is held (AF-10): stages already running finish, but no
		// project starts a new one until the hold is lifted.
		return nil
	}
	if busy := d.e.Busy(ctx); busy != "" {
		// AF-25 replaces the fixed cap with a load-aware gate: over the load
		// cap or under a memory/disk floor, no new stage starts. Running
		// stages finish and the next tick tries again. A seat of another node takes nothing from this one.
		d.e.gate.note(d.e.deps.Clock(), busy)
		if len(v.elsewhere) == 0 {
			return nil
		}
		v.shutHere()
	}
	var running []store.Project
	var errs []error
	for _, p := range v.snap.Projects {
		if d.e.runs.State(p.Slug) != model.RunRunning {
			continue
		}
		running = append(running, p)
	}
	order, err := d.e.projectsInSeatOrder(ctx, running)
	if err != nil {
		return err
	}
	for _, p := range order {
		for placed := true; placed; {
			if placed, err = d.e.dispatchOne(ctx, v, p); err != nil {
				errs = append(errs, fmt.Errorf("project %s: %w", p.Slug, err))
			}
		}
	}
	return errors.Join(errs...)
}

// openWork is what one pass knows about a project's effort: its queue, and where every task stands.
type openWork struct {
	proj   store.Project
	eff    model.Effort
	hash   string
	tasks  []model.Task
	status map[string]model.Status
}

// inflight are the tasks being worked on.
func (w *openWork) inflight() []model.Task {
	var out []model.Task
	for _, t := range w.tasks {
		if w.status[t.Key] == model.StatusRunning {
			out = append(out, t)
		}
	}
	return out
}

// openWorkOfEffort reads one effort of a project. It is nil when the effort has nothing that could be placed.
func (e *Engine) openWorkOfEffort(ctx context.Context, v *view, p store.Project, ef model.Effort) (*openWork, error) {
	s := e.deps.Store
	w := &openWork{proj: p, eff: ef}
	var err error
	if fenced, err := s.TransferFenced(ctx, ef.ID); err != nil || fenced {
		return nil, err
	}
	if w.hash, err = s.ApprovedQueueHash(ctx, ef.ID); err != nil {
		return nil, ignoreMissing(err)
	}
	if w.tasks, err = s.ListTasks(ctx, ef.ID); err != nil {
		return nil, ignoreMissing(err)
	}
	w.status, err = s.TaskStatuses(ctx, ef.ID, e.limitsFor(v.snap.Effective[p.Slug]))
	return w, err
}

func ignoreMissing(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// dispatchOne places the next eligible task of every active effort of the project, one task per
// effort per round, until no effort places one. It reports whether one was placed.
func (e *Engine) dispatchOne(ctx context.Context, v *view, p store.Project) (bool, error) {
	efforts, err := e.deps.Store.ActiveEfforts(ctx, p.Slug)
	if err != nil {
		return false, err
	}
	var errs []error
	placed := false
	for {
		more := false
		for _, ef := range efforts {
			one, err := e.dispatchOneOfEffort(ctx, v, p, ef)
			if err != nil {
				errs = append(errs, fmt.Errorf("effort %d: %w", ef.ID, err))
			}
			if one {
				placed = true
				more = true
			}
		}
		if !more {
			break
		}
	}
	return placed, errors.Join(errs...)
}

// dispatchOneOfEffort places the next eligible task of one effort. It reports whether one was placed.
func (e *Engine) dispatchOneOfEffort(ctx context.Context, v *view, p store.Project, ef model.Effort) (bool, error) {
	w, err := e.openWorkOfEffort(ctx, v, p, ef)
	if err != nil || w == nil {
		return false, err
	}
	inflight := w.inflight()
	var errs []error
	for _, t := range w.tasks {
		if st := w.status[t.Key]; (st != model.StatusReady && st != model.StatusRepair) || coScheduleConflict(w.tasks, t, inflight) {
			continue
		}
		placed, err := e.placeTask(ctx, v, w, t)
		if errors.Is(err, errNotAdmitted) {
			return false, errors.Join(errs...)
		}
		if err != nil {
			errs = append(errs, err)
		}
		if placed {
			return true, errors.Join(append(errs, e.markRunning(ctx, w.eff))...)
		}
	}
	return false, errors.Join(errs...)
}

// errNotAdmitted says that the project may not start anything now.
var errNotAdmitted = errors.New("the project takes no new work")

// placeTask picks a backend for a task's work (waiting_reason recorded on the task when none is eligible)
// and, with the run controller's admission, starts it. A finished group is closed instead: nobody writes for it.
func (e *Engine) placeTask(ctx context.Context, v *view, w *openWork, t model.Task) (bool, error) {
	if v.shut && t.ClosesCluster() {
		return false, nil // its checks would run here
	}
	var pk Pick
	if !t.ClosesCluster() {
		avoid, err := e.repeatFailers(ctx, t, v.snap.Effective[w.proj.Slug].StuckThreshold)
		if err != nil {
			return false, err
		}
		maxTier, err := e.escalationTier(ctx, v, t)
		if err != nil {
			return false, err
		}
		e.needFor(v, w.proj, t)
		var reason string
		pk, reason = pickWorker(v, w.proj, v.writers(w.proj, t), avoid, maxTier, e.workerRequirements(w.proj.Slug, w.eff.ID, t))
		v.need = 0
		e.noteSeatWant(v, w.proj, "worker")
		if reason != "" && v.shut {
			return false, nil // it waits for this computer, which the pages say already
		}
		if reason != "" {
			return false, e.setWaiting(ctx, t, reason)
		}
	}
	done, ok := e.runs.admit(ctx, w.proj.Slug, w.eff.ID)
	if !ok {
		return false, errNotAdmitted
	}
	defer done()
	var err error
	if t.ClosesCluster() {
		err = e.closeCluster(ctx, w.eff, w.hash, w.proj, t)
	} else {
		err = e.submitWork(ctx, v, w.eff, w.hash, w.proj, t, pk, w.status[t.Key] == model.StatusRepair)
	}
	return err == nil, err
}

// markRunning notes that the effort's first task has started.
func (e *Engine) markRunning(ctx context.Context, ef model.Effort) error {
	if ef.Status != model.EffortQueueAppr && ef.Status != model.EffortReady {
		return nil
	}
	_, err := e.deps.Store.UpdateEffortStatusIf(ctx, SystemActor, ef.ID, ef.Status, model.EffortRunning)
	return err
}

// submitWork opens the task's attempt and submits its work stage on the
// chosen backend's lane. The worktree path is the task's planned location in
// gitsvc's layout; the work stage creates the worktree when it starts (C6). A
// repair attempt (AT2) is the same call with kind repair: the planned path is
// the previous attempt's worktree, which the work stage reuses.
func (e *Engine) submitWork(ctx context.Context, v *view, ef model.Effort, hash string, p store.Project, t model.Task, pk Pick, repair bool) error {
	s := e.deps.Store
	wt := e.taskWorktreePath(p.Slug, ef.ID, t)
	kind := model.AttemptNormal
	if repair {
		kind = model.AttemptRepair
	}
	// Do not open an attempt that Submit will refuse: a refused submit used to
	// leave one abandoned attempt per tick and inflate the attempt number.
	if err := e.submitAdmission(ctx, BackendLane(pk.Backend)); err != nil {
		return err
	}
	att, err := s.StartAttempt(ctx, t.ID, kind, wt, pk.Model)
	if err != nil {
		return err
	}
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Attempt: att.ID, Role: "worker", Backend: pk.Backend, Model: pk.Model, QueueHash: hash, Relaxations: workerRelaxations(t)},
		StagePayload{Project: p.Slug, Effort: ef.ID, Task: t.ID, Attempt: att.ID, QueueHash: hash})
	if err != nil {
		// Nothing runs: close the attempt so the task is not left "running".
		_ = s.FinishAttempt(context.WithoutCancel(ctx), att.ID, model.OutcomeAbandoned, "", "")
		return err
	}
	v.free[pk.Backend]--
	if _, ok := v.modelFree[modelKey(pk.Backend, pk.Model)]; ok {
		v.modelFree[modelKey(pk.Backend, pk.Model)]--
	}
	if v.seatHome[pk.Backend] != "" && pk.Model != "" {
		if v.openSeatModel == nil {
			v.openSeatModel = map[string]string{}
		}
		v.openSeatModel[pk.Backend] = pk.Model
	}
	if t.WaitingReason != "" {
		return s.SetWaitingReason(ctx, t.ID, "")
	}
	return nil
}

func (e *Engine) setWaiting(ctx context.Context, t model.Task, reason string) error {
	if t.WaitingReason == reason {
		return nil
	}
	return e.deps.Store.SetWaitingReason(ctx, t.ID, reason)
}

// coScheduleConflict reports whether a dependency path joins t and any
// in-flight task, in either direction (PX4).
func coScheduleConflict(tasks []model.Task, t model.Task, inflight []model.Task) bool {
	deps := map[string][]string{}
	for _, x := range tasks {
		deps[x.Key] = x.DependsOn
	}
	for _, o := range inflight {
		if o.Key != t.Key && (reaches(deps, t.Key, o.Key) || reaches(deps, o.Key, t.Key)) {
			return true
		}
	}
	return false
}

// reaches reports whether from depends, directly or not, on to.
func reaches(deps map[string][]string, from, to string) bool {
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		k := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, d := range deps[k] {
			if d == to {
				return true
			}
			if !seen[d] {
				seen[d] = true
				stack = append(stack, d)
			}
		}
	}
	return false
}
