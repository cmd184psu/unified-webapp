package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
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

	// passMu serialises passes (the goroutine and DispatchOnce) and guards
	// cursor, the slug of the project served last (PJ3).
	passMu sync.Mutex
	cursor string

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
}

func modelKey(backend, model string) string { return backend + "\x00" + model }

func (e *Engine) newView(ctx context.Context) (*view, error) {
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
	v := &view{snap: snap, families: &families, Families: &families, free: map[string]int{}, down: map[string]bool{}, stoppedSeat: map[string]string{}, resting: map[string]time.Time{}, restModel: map[string]store.ModelRest{}, restSeat: map[string]store.SeatRest{}, metered: map[string]time.Time{}, modelFree: map[string]int{}, strikes: strikes, hold: hold.Active, avoid: map[string]bool{}, panelAvoid: map[string]bool{}}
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
	for _, st := range open {
		if _, ok := v.free[st.Backend]; ok {
			v.free[st.Backend]--
		}
		if _, ok := v.modelFree[modelKey(st.Backend, st.Model)]; ok {
			v.modelFree[modelKey(st.Backend, st.Model)]--
		}
	}
	return v, nil
}

// pass places stages for every running project, round-robin from the cursor,
// one task per project per round, until nothing more can be placed.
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
	if !d.e.LoadGateOK(ctx) {
		// AF-25 replaces the fixed cap with a load-aware gate: over the load
		// cap or under a memory/disk floor, no new stage starts. Running
		// stages finish and the next tick tries again.
		return nil
	}
	var running []store.Project
	var errs []error
	for _, p := range v.snap.Projects {
		if d.e.runs.State(p.Slug) != model.RunRunning {
			continue
		}
		// A project whose effort has used up its budget is stopped, not run (AT12).
		if stopped, err := d.e.enforceBudget(ctx, p.Slug); err != nil {
			errs = append(errs, fmt.Errorf("project %s: budget: %w", p.Slug, err))
		} else if stopped {
			continue
		}
		running = append(running, p)
	}
	sort.Slice(running, func(i, j int) bool { return running[i].Slug < running[j].Slug })
	start := sort.Search(len(running), func(i int) bool { return running[i].Slug > d.cursor })
	order := append(slices.Clone(running[start:]), running[:start]...)
	for len(order) > 0 {
		var next []store.Project
		for _, p := range order {
			placed, err := d.e.dispatchOne(ctx, v, p)
			if err != nil {
				errs = append(errs, fmt.Errorf("project %s: %w", p.Slug, err))
			}
			if placed {
				d.cursor = p.Slug
				next = append(next, p)
			}
		}
		order = next
	}
	return errors.Join(errs...)
}

// dispatchOne places the next eligible task of the project: it picks a
// backend (waiting_reason recorded on the task when none is eligible),
// then, with the run controller's admission, opens the attempt and submits its
// work stage. It reports whether a stage was submitted.
func (e *Engine) dispatchOne(ctx context.Context, v *view, p store.Project) (bool, error) {
	s := e.deps.Store
	ef, err := s.ActiveEffort(ctx, p.Slug)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fenced, err := s.TransferFenced(ctx, ef.ID)
	if err != nil || fenced {
		return false, err
	}
	hash, err := s.ApprovedQueueHash(ctx, ef.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// From 90% of a budget no new task attempt starts; the ones in flight go on (AT12).
	if b, err := e.budgetGate(ctx, ef); err != nil {
		return false, err
	} else if b.NoNewTasks() {
		return false, nil
	}
	tasks, err := s.ListTasks(ctx, ef.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	eff := v.snap.Effective[p.Slug]
	status, err := s.TaskStatuses(ctx, ef.ID, e.limitsFor(eff))
	if err != nil {
		return false, err
	}
	var inflight []model.Task
	for _, t := range tasks {
		if status[t.Key] == model.StatusRunning {
			inflight = append(inflight, t)
		}
	}
	var errs []error
	for _, t := range tasks {
		if st := status[t.Key]; (st != model.StatusReady && st != model.StatusRepair) || coScheduleConflict(tasks, t, inflight) {
			continue
		}
		sticky, err := e.stickyReviewer(ctx, t)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		avoid, err := e.repeatFailers(ctx, t, eff.StuckThreshold)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		maxTier, err := e.escalationTier(ctx, v, t)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		e.needFor(v, p, t)
		pk, reason := pickWorker(v, p, sticky, avoid, maxTier, e.workerRequirements(p.Slug, ef.ID, t))
		v.need = 0
		if reason != "" {
			errs = append(errs, e.setWaiting(ctx, t, reason))
			continue
		}
		done, ok := e.runs.admit(ctx, p.Slug, ef.ID)
		if !ok {
			return false, errors.Join(errs...)
		}
		err = e.submitWork(ctx, v, ef, hash, p, t, pk, status[t.Key] == model.StatusRepair)
		done()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ef.Status == model.EffortQueueAppr || ef.Status == model.EffortReady {
			st := model.EffortRunning
			if _, err := s.UpdateEffortStatusIf(ctx, SystemActor, ef.ID, ef.Status, st); err != nil {
				errs = append(errs, err)
			}
		}
		return true, errors.Join(errs...)
	}
	return false, errors.Join(errs...)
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
	if err := e.submitAdmission(ctx); err != nil {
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

// pickWorker chooses the worker backend. A worker is only taken when a
// reviewer other than it could still be picked (MB6), so a one-model pool
// waits instead of dispatching; the reviewer itself is picked when its stage
// is submitted. avoid holds the models that already failed this task the same
// way repeatedly (H7): they are passed over for another model, unless no other
// model could ever serve, in which case the repeat is allowed so the task
// reaches stuck instead of waiting for ever.
func pickWorker(v *view, p store.Project, sticky string, avoid map[string]int, maxTier int, required workerRequirements) (Pick, string) {
	var reasons []string
	cands := v.candidates("worker", p.Slug)
	skipExecution := func(c store.Candidate) string {
		if required.dotnet && sandboxedBackend(v, c) {
			return fmt.Sprintf("backend %s runs in the sandbox and this task needs an unconfined worker (dotnet)", c.Backend)
		}
		if required.hostVerification && !hostVerificationCandidate(v, c) {
			return fmt.Sprintf("%s / %s is not approved for unconfined verification", c.Backend, c.Model)
		}
		return ""
	}
	tierOK := func(c store.Candidate) bool {
		return maxTier == 0 || effectiveTier(v.snap, c.Backend, c.Model) <= maxTier
	}
	for _, c := range cands {
		if why := skipReason(v, p, c, true); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if why := skipExecution(c); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if n := avoid[c.Model]; n > 0 {
			reasons = append(reasons, fmt.Sprintf("model %s just failed this task the same way (%d in a row)", c.Model, n))
			continue
		}
		if !tierOK(c) {
			reasons = append(reasons, fmt.Sprintf("model %s (tier %d) is not stronger than the tier-%d model that failed this task twice", c.Model, effectiveTier(v.snap, c.Backend, c.Model), maxTier+1))
			continue
		}
		if _, why := reviewerFor(v, p, sticky, c.Backend, c.Model, false); why != "" {
			return Pick{}, why
		}
		return Pick{Backend: c.Backend, Model: c.Model}, ""
	}
	if len(avoid) > 0 || maxTier > 0 {
		ever := false
		for _, c := range cands {
			if avoid[c.Model] == 0 && tierOK(c) && skipReason(v, p, c, false) == "" && skipExecution(c) == "" {
				ever = true
			}
		}
		if !ever { // nothing better could ever serve: relax the escalation first, then the avoidance
			if maxTier > 0 {
				return pickWorker(v, p, sticky, avoid, 0, required)
			}
			return pickWorker(v, p, sticky, nil, 0, required)
		}
	}
	return Pick{}, noEligible("worker", reasons)
}

// escalateAfter is how many failed attempts in a row a task may have before
// its next attempt must go to a stronger model (H11).
const escalateAfter = 2

// escalationTier is the weakest tier the task's next worker may have: after
// escalateAfter failed attempts in a row it is one better than the tier of the
// worker that failed last (tier 1 stays tier 1), otherwise 0, meaning no limit.
func (e *Engine) escalationTier(ctx context.Context, v *view, t model.Task) (int, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return 0, err
	}
	run := 0
	for i := len(atts) - 1; i >= 0 && atts[i].Outcome == model.OutcomeFailed; i-- {
		run++
	}
	if run < escalateAfter {
		return 0, nil
	}
	return max(1, effectiveTier(v.snap, "", atts[len(atts)-1].WorkerModel)-1), nil
}

// repeatFailers names the worker model, if any, that has failed the task's
// latest attempts the same way: the trailing run of failed attempts with one
// fingerprint and one worker. From stuckThreshold-1 of them (at least 1) the
// model is passed over for the next attempt, so a different model gets a turn
// before the task is declared stuck. The value is the length of the run.
func (e *Engine) repeatFailers(ctx context.Context, t model.Task, stuckThreshold int) (map[string]int, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if n := len(atts); n > 0 && atts[n-1].Outcome == model.OutcomeFailed && (atts[n-1].Fingerprint == string(FailBlocked) || atts[n-1].Fingerprint == string(FailUnparseable) || atts[n-1].Fingerprint == string(FailTimeout)) {
		return map[string]int{atts[n-1].WorkerModel: 1}, nil // it said it was blocked, its reply was unreadable, or it ran out of time (H21): let another model look
	}
	run := 0
	for i := len(atts) - 1; i >= 0; i-- {
		a, last := atts[i], atts[len(atts)-1]
		if a.Outcome != model.OutcomeFailed || a.Fingerprint == "" || a.Fingerprint != last.Fingerprint || a.WorkerModel != last.WorkerModel {
			break
		}
		run++
	}
	if run == 0 || run < max(1, stuckThreshold-1) {
		return nil, nil
	}
	return map[string]int{atts[len(atts)-1].WorkerModel: run}, nil
}

// pickBackend chooses the backend and model for a stage of role for task t of
// project p, walking the role's candidates in order (MB4). A reviewer is
// sticky per task (AT3) and never the worker's model (MB6); workerModel is
// the attempt's worker model. It reads a fresh snapshot and the in-flight
// stages from the DB; the string is empty on success and otherwise the reason
// no candidate is eligible, which is also recorded on the task (SV3). C6 calls
// it when chaining work to review. The caller must make sure a successful
// pick is submitted before the next call, since slots are counted from open
// stages.
func (e *Engine) pickBackend(ctx context.Context, role string, t model.Task, p store.Project, workerArgs ...interface{}) (Pick, string, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, "", err
	}
	var pk Pick
	var reason string
	if role == "reviewer" || role == "critique" {
		sticky, err := e.stickyReviewer(ctx, t)
		if err != nil {
			return Pick{}, "", err
		}
		wb, wm := resolveWorkerArgs(v, workerArgs...)
		if role == "reviewer" {
			pk, reason = reviewerFor(v, p, sticky, wb, wm, true)
		} else {
			pk, reason = critiqueFor(v, p, wb, wm, true)
		}
	} else {
		var reasons []string
		for _, c := range v.candidates(role, p.Slug) {
			if why := skipReason(v, p, c, true); why != "" {
				reasons = append(reasons, why)
				continue
			}
			pk = Pick{Backend: c.Backend, Model: c.Model}
			break
		}
		if pk == (Pick{}) {
			reason = noEligible(role, reasons)
		}
	}
	if reason != "" {
		return Pick{}, reason, e.setWaiting(ctx, t, reason)
	}
	return pk, "", nil
}

// reviewerFor walks the reviewer candidates. needSlot false only asks whether
// some reviewer could ever be picked, ignoring free slots (the work stage has
// not used its slot yet, and a slot is a transient condition).
//
// The check is only as good as the reviewer is independent of the worker (H2):
// a reviewer from another model family is preferred, a different model of the
// worker's family is the fallback, and the worker's own model is used only by a project with allow_same_family_review.
// When a different-family reviewer exists but has no free slot, the stage
// waits for it rather than settling for the weaker check.
//
// A reviewer no weaker than the worker is wanted, but when the pool has none
// the task would wait for ever for a model that is never coming: a weaker
// one reviews instead (H28).
func reviewerFor(v *view, p store.Project, sticky string, args ...interface{}) (Pick, string) {
	wb, wm, needSlot, _ := resolveReviewerArgs(v, args...)
	pk, why := reviewerPickImpl(v, p, sticky, wb, wm, needSlot, true)
	if why != "" && strings.Contains(why, "is weaker than the worker") {
		if pk2, why2 := reviewerPickImpl(v, p, sticky, wb, wm, needSlot, false); why2 == "" {
			return pk2, ""
		}
	}
	return pk, why
}

func reviewerPick(v *view, p store.Project, sticky string, args ...interface{}) (Pick, string) {
	wb, wm, needSlot, notWeaker := resolveReviewerPickArgs(v, args...)
	return reviewerPickImpl(v, p, sticky, wb, wm, needSlot, notWeaker)
}

func reviewerPickImpl(v *view, p store.Project, sticky, workerBackend, workerModel string, needSlot, notWeaker bool) (Pick, string) {
	cands := v.candidates("reviewer", p.Slug)
	fams := v.families
	if fams == nil {
		if v.Families != nil {
			fams = v.Families
		} else {
			empty := model.Families{}
			fams = &empty
		}
	}
	// Honour the real worker backend passed in (FR-2); fall back to a snapshot
	// scan by model name only when it is unknown, and then to the resolver's
	// labels.
	if workerBackend == "" && workerModel != "" {
		for _, b := range v.snap.Backends {
			for _, m := range b.Models {
				if m.Model == workerModel {
					workerBackend = b.Name
					break
				}
			}
			if workerBackend != "" {
				break
			}
		}
	}
	if workerBackend == "" && workerModel != "" && fams != nil && fams.Labels != nil {
		for key := range fams.Labels {
			if len(key) > len(workerModel) && key[len(key)-len(workerModel):] == workerModel && key[len(key)-len(workerModel)-1] == '\x00' {
				workerBackend = key[:len(key)-len(workerModel)-1]
				break
			}
		}
	}
	workerFamily := ""
	if workerModel != "" {
		workerFamily = fams.Of(workerBackend, workerModel)
	}
	// Levels: 0 another family, 1 another model of the worker's family, 2 the
	// worker's own model, which only a project with allow_same_family_review
	// may use, and then only when nothing better can serve.
	level := func(c store.Candidate) int {
		if c.Model == workerModel && workerModel != "" {
			return 2
		}
		if fams.Of(c.Backend, c.Model) != workerFamily {
			return 0
		}
		return 1
	}
	best := 3
	for _, c := range cands {
		if skipReviewer(v, p, c, workerModel, false, notWeaker) == "" && level(c) < best {
			best = level(c)
		}
	}
	if sticky != "" {
		for _, c := range cands {
			if c.Model == sticky && level(c) == best && skipReviewer(v, p, c, workerModel, needSlot, notWeaker) == "" {
				return Pick{Backend: c.Backend, Model: c.Model}, ""
			}
		}
	}
	var reasons []string
	for _, c := range cands {
		if best < 3 && level(c) != best && (p.AllowSameFamilyReview || c.Model != workerModel) {
			continue
		}
		if why := skipReviewer(v, p, c, workerModel, needSlot, notWeaker); why != "" {
			reasons = append(reasons, why)
			continue
		}
		return Pick{Backend: c.Backend, Model: c.Model}, ""
	}
	return Pick{}, noEligible("reviewer", reasons)
}

// critiqueFor walks the critique candidates, requiring a different model family
// than the worker (FR8).
func critiqueFor(v *view, p store.Project, workerBackend, workerModel string, needSlot bool) (Pick, string) {
	cands := v.candidates("critique", p.Slug)
	fams := v.families
	if fams == nil {
		if v.Families != nil {
			fams = v.Families
		} else {
			empty := model.Families{}
			fams = &empty
		}
	}
	if workerBackend == "" && workerModel != "" {
		for _, b := range v.snap.Backends {
			for _, m := range b.Models {
				if m.Model == workerModel {
					workerBackend = b.Name
					break
				}
			}
			if workerBackend != "" {
				break
			}
		}
	}
	workerFamily := ""
	if workerModel != "" {
		workerFamily = fams.Of(workerBackend, workerModel)
	}
	var reasons []string
	for _, c := range cands {
		if why := skipReason(v, p, c, needSlot); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if workerFamily != "" && fams.Of(c.Backend, c.Model) == workerFamily {
			reasons = append(reasons, fmt.Sprintf("critique model %s is the same family as the worker", c.Model))
			continue
		}
		return Pick{Backend: c.Backend, Model: c.Model}, ""
	}
	return Pick{}, noEligible("critique", reasons)
}

func skipReviewer(v *view, p store.Project, c store.Candidate, workerModel string, needSlot, notWeaker bool) string {
	if c.Model == workerModel && !p.AllowSameFamilyReview {
		return "reviewer model equals worker model"
	}
	if wt := effectiveTier(v.snap, "", workerModel); notWeaker && effectiveTier(v.snap, c.Backend, c.Model) > wt {
		return fmt.Sprintf("reviewer model %s (tier %d) is weaker than the worker %s (tier %d)", c.Model, effectiveTier(v.snap, c.Backend, c.Model), workerModel, wt)
	}
	return skipReason(v, p, c, needSlot)
}

// stickyReviewer is the reviewer model of the task's earliest attempt that
// had one, or "" (AT3).
func (e *Engine) stickyReviewer(ctx context.Context, t model.Task) (string, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return "", err
	}
	for _, a := range atts {
		if a.ReviewerModel != "" {
			return a.ReviewerModel, nil
		}
	}
	return "", nil
}

func (v *view) candidateBackend(name string) *store.Backend {
	for i := range v.snap.Backends {
		if v.snap.Backends[i].Name == name {
			return &v.snap.Backends[i]
		}
	}
	return nil
}

// skipReason says why candidate c cannot be used, or "" when it can. A
// candidate exists only because it was listed explicitly, so a paid model is
// used only when named (MB5); this also guards a candidate whose backend
// changed since it was listed. needSlot false asks only whether the candidate
// could ever serve, so a transient lack (no free slot, in its unreachable
// cooldown) does not count against it.
func skipReason(v *view, p store.Project, c store.Candidate, needSlot bool) string {
	b := v.candidateBackend(c.Backend)
	switch {
	case b == nil || b.Retired:
		return "backend " + c.Backend + " is unavailable"
	case c.Role == "coordinator" && !model.CoordinatorModelAllowed(b.APIType, c.Model):
		return "Claude is ineligible for the coordinator role"
	case b.Hosted && p.ModelScope == "local":
		return "hosted under local scope"
	case v.panelAvoid[c.Model]:
		return fmt.Sprintf("model %s is already represented in the review panel", c.Model)
	case v.avoid[c.Model]:
		return fmt.Sprintf("model %s's last reply could not be read", c.Model)
	case v.strikes[store.StrikeKey{Backend: c.Backend, Model: c.Model, Role: c.Role}] >= store.StrikeLimit:
		return fmt.Sprintf("model %s is benched for %s: %d strikes (clear them on the Stats tab)", c.Model, c.Role, store.StrikeLimit)
	case v.failing[modelKey(c.Backend, c.Model)].Model != "":
		ck := v.failing[modelKey(c.Backend, c.Model)]
		return fmt.Sprintf("model %s failed its check (%s) at %s: run Check models on %s to try it again", c.Model, ck.Class, time.UnixMilli(ck.Checked).Format("15:04"), c.Backend)
	case v.need > 0 && c.Role == "worker" && windowOf(v, c) < v.need:
		return fmt.Sprintf("model %s has a %d-token context window and this task needs about %d", c.Model, windowOf(v, c), v.need)
	case lacksTools(v, c):
		return fmt.Sprintf("model %s does not support tool calls, which every role needs", c.Model)
	case tooBig(v, c):
		return fmt.Sprintf("model %s does not fit its host's memory budget", c.Model)
	case lightForRole(v, c):
		return fmt.Sprintf("model %s is rated light (tier 3), too weak for role %s", c.Model, c.Role)
	case needSlot && !v.metered[c.Backend].IsZero():
		return fmt.Sprintf("backend %s is at its metered token cap until %s", c.Backend, v.metered[c.Backend].UTC().Format("2006-01-02 15:04"))
	case needSlot && func() bool { _, ok := v.restSeat[modelKey(c.Backend, c.Model)]; return ok }():
		r := v.restSeat[modelKey(c.Backend, c.Model)]
		return fmt.Sprintf("model %s on %s is resting until %s (%s)", c.Model, c.Backend, time.UnixMilli(r.Until).Format("15:04"), r.Reason)
	case needSlot && !restTime(v, c).IsZero():
		return restReason(c, restTime(v, c), restWhy(v, c))
	case needSlot && v.stoppedSeat[c.Backend] != "":
		return "seat " + v.stoppedSeat[c.Backend] + " is stopped"
	case needSlot && v.down[c.Backend]:
		return "backend " + c.Backend + " is down"
	case needSlot && !v.resting[c.Backend].IsZero():
		return fmt.Sprintf("backend %s is resting under its duty cap until %s", c.Backend, v.resting[c.Backend].Format("15:04"))
	case needSlot && v.free[c.Backend] <= 0:
		return "no free slot on " + c.Backend
	case needSlot && modelFull(v, c):
		return "model " + c.Model + " is at its concurrency limit on " + c.Backend
	}
	return ""
}

// lacksTools says the host reported that the candidate's model does not support
// tool calls (H10). A model whose support is not known is not blocked.
func lacksTools(v *view, c store.Candidate) bool {
	for _, b := range v.snap.Backends {
		if b.Name != c.Backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == c.Model {
				return m.Tools == "no"
			}
		}
	}
	return false
}

// tooBig says Extend windows found the candidate's weights leave no room for the
// minimum context inside the host's memory budget (H15e).
func tooBig(v *view, c store.Candidate) bool {
	for _, b := range v.snap.Backends {
		if b.Name != c.Backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == c.Model {
				return m.TooBig
			}
		}
	}
	return false
}

// Model tiers (H3): 1 strong, 2 capable, 3 light. A model the owner has not
// rated counts as 2 if hosted and 3 if local, and a local model never counts
// as stronger than tier 2 (H29).
const defaultTier = 2

// localDefaultTier is what a local model counts as until the owner rates it
// (H29): a model small enough to run on the owner's own machines is weaker
// than a hosted one, so it is not trusted with planning roles or to review a
// hosted model's work, and a task that keeps failing on it escalates to the
// hosted pool. A rating the owner sets always wins.
const localDefaultTier = 3

func unratedTier(hosted bool) int {
	if hosted {
		return defaultTier
	}
	return localDefaultTier
}

// effectiveTier is the tier of a model: of that backend's entry when backend
// is given, else of the first backend that lists it.
func effectiveTier(snap store.Snapshot, backend, mdl string) int {
	for _, b := range snap.Backends {
		if backend != "" && b.Name != backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model != mdl {
				continue
			}
			t := m.Tier
			if t == 0 {
				t = unratedTier(b.Hosted)
			}
			// the hardware behind a local model is weaker than a datacenter's, so
			// whatever its rating it never counts as stronger than a capable
			// hosted model (H29)
			if !b.Hosted && t < defaultTier {
				t = defaultTier
			}
			return t
		}
	}
	return defaultTier
}

// lightForRole reports whether c is rated light and its role is a planning one.
func lightForRole(v *view, c store.Candidate) bool {
	if !model.IsPlanningRole(c.Role) {
		return false
	}
	// only a rating the owner set bars a model: the default tier of an unrated
	// local model (H29) ranks it below hosted ones but does not leave a
	// local-only setup with no planner
	for _, b := range v.snap.Backends {
		if b.Name != c.Backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == c.Model {
				return m.Tier == 3
			}
		}
	}
	return false
}

// modelFull reports whether c's model has a concurrency limit and it is used up.
func modelFull(v *view, c store.Candidate) bool {
	free, limited := v.modelFree[modelKey(c.Backend, c.Model)]
	return limited && free <= 0
}

// resolveStrings turns the worker-side string arguments into a (backend, model)
// pair. A single string is treated as a model name (the legacy call shape);
// two strings are resolved by backend name when one of them is a known backend,
// otherwise the first is taken as the backend (backend-first, the natural order
// of a backend/model pair).
func resolveStrings(v *view, strs []string) (string, string) {
	switch len(strs) {
	case 0:
		return "", ""
	case 1:
		return "", strs[0]
	}
	a, b := strs[0], strs[1]
	isBackend := func(name string) bool {
		if name == "" || v == nil {
			return false
		}
		for _, bb := range v.snap.Backends {
			if bb.Name == name {
				return true
			}
		}
		return false
	}
	aBack := isBackend(a)
	bBack := isBackend(b)
	if aBack && !bBack {
		return a, b
	}
	if bBack && !aBack {
		return b, a
	}
	return a, b
}

func resolveWorkerArgs(v *view, args ...interface{}) (string, string) {
	var strs []string
	for _, a := range args {
		if s, ok := a.(string); ok {
			strs = append(strs, s)
		}
	}
	return resolveStrings(v, strs)
}

func resolveReviewerArgs(v *view, args ...interface{}) (string, string, bool, bool) {
	var strs []string
	var bools []bool
	for _, a := range args {
		switch x := a.(type) {
		case string:
			strs = append(strs, x)
		case bool:
			bools = append(bools, x)
		}
	}
	wb, wm := resolveStrings(v, strs)
	needSlot := true
	hasNeed := false
	if len(bools) > 0 {
		needSlot = bools[0]
		hasNeed = true
	}
	return wb, wm, needSlot, hasNeed
}

func resolveReviewerPickArgs(v *view, args ...interface{}) (string, string, bool, bool) {
	var strs []string
	var bools []bool
	for _, a := range args {
		switch x := a.(type) {
		case string:
			strs = append(strs, x)
		case bool:
			bools = append(bools, x)
		}
	}
	wb, wm := resolveStrings(v, strs)
	needSlot := true
	notWeaker := true
	if len(bools) > 0 {
		needSlot = bools[0]
	}
	if len(bools) > 1 {
		notWeaker = bools[1]
	}
	return wb, wm, needSlot, notWeaker
}

// noEligible words the reason a role has no usable candidate; when every
// candidate was skipped for the same reason it says so.
func noEligible(role string, reasons []string) string {
	if len(reasons) == 0 {
		return "no eligible backend for role " + role + ": no candidates configured"
	}
	uniq := reasons[:0:0]
	for _, r := range reasons {
		if !slices.Contains(uniq, r) {
			uniq = append(uniq, r)
		}
	}
	if len(uniq) == 1 && len(reasons) > 1 {
		return fmt.Sprintf("no eligible backend for role %s: all candidates %s", role, strings.TrimPrefix(uniq[0], "no "))
	}
	return fmt.Sprintf("no eligible backend for role %s: %s", role, strings.Join(uniq, "; "))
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
