package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// OutcomeDetached is never stored: a seat stage whose call stopped (a shutdown) while the
// seat keeps working outside the process. The stage stays open and is adopted again.
const OutcomeDetached = "detached"

// SeatControl is what the engine needs from the seat runners (AF-9, AF-11). A seat is a
// stage worked outside agentflow (a BotChat callsign, an interactive program in a terminal
// session) that survives a restart. The composition root wires the concrete runners.
type SeatControl interface {
	// IsSeat says backends of this api type are seats.
	IsSeat(apiType string) bool
	// Alive says the stage's seat is still working and can be adopted.
	Alive(ctx context.Context, apiType string, stage int64, stageDir string) bool
	// Cancel stops the stage's seat (kills its session, cancels its task); the running
	// call then returns as cancelled rather than detached.
	Cancel(ctx context.Context, apiType string, stage int64, stageDir string) error
	// Answer hands the owner's answer to the stage's seat.
	Answer(ctx context.Context, apiType string, stage int64, stageDir, text string) error
	// Attach is the command that opens the stage's terminal, "" when it has none.
	Attach(ctx context.Context, apiType string, stage int64, stageDir string) string
	// Sweep ends seat sessions whose stage is no longer open.
	Sweep(ctx context.Context, open func(stage int64) bool) error
	// Notices lists the seat stages waiting on the owner.
	Notices() []runner.SeatNotice
}

// seatLimits is what a seat runner may say in addition: that a session takes no more messages for now.
type seatLimits interface {
	AtHourlyLimit(session string) bool
}

// seatBanners is what a seat runner may say in addition: the model banner its session shows.
type seatBanners interface {
	SeatBanner(ctx context.Context, session, profile string) string
}

// seatFallbacks is what a seat runner may say in addition: a home's free menu entries.
type seatFallbacks interface {
	HomeFallbackModels(ctx context.Context, home string) ([]string, bool)
}

// atHourlyLimit says that a job given to this session now would only wait there.
func (e *Engine) atHourlyLimit(session string) bool {
	l, ok := e.deps.Seats.(seatLimits)
	return ok && l.AtHourlyLimit(session)
}

// seatNoFallbackStore holds the homes of one engine that may not use fallback models.
// mu protects blocked.
type seatNoFallbackStore struct {
	mu      sync.Mutex
	blocked map[string]bool
}

// seatNoFallbackByEngine maps an *Engine to its *seatNoFallbackStore.
var seatNoFallbackByEngine sync.Map

func (e *Engine) seatNoFallback() *seatNoFallbackStore {
	if v, ok := seatNoFallbackByEngine.Load(e); ok {
		return v.(*seatNoFallbackStore)
	}
	st := &seatNoFallbackStore{blocked: map[string]bool{}}
	actual, _ := seatNoFallbackByEngine.LoadOrStore(e, st)
	return actual.(*seatNoFallbackStore)
}

// seatNoFallbackFlags copies the blocked homes of this engine.
func (e *Engine) seatNoFallbackFlags() map[string]bool {
	out := map[string]bool{}
	v, ok := seatNoFallbackByEngine.Load(e)
	if !ok {
		return out
	}
	st := v.(*seatNoFallbackStore)
	st.mu.Lock()
	defer st.mu.Unlock()
	for home := range st.blocked {
		out[home] = true
	}
	return out
}

// loadHomeLimits reads the home limits and seat model state into v.
func (e *Engine) loadHomeLimits(ctx context.Context, v *view, open []model.Stage, now time.Time) error {
	v.seatHome = map[string]string{}
	v.fastHome = map[string]bool{}
	v.homeUsedUp = map[string][]store.HomeUsedUp{}
	v.seatBanner = map[string]string{}
	v.seatState = map[string]store.SeatModelState{}
	v.openSeatModel = map[string]string{}
	v.homeFallbacks = map[string][]string{}
	v.homeFallbacksKnown = map[string]bool{}
	v.noFallback = map[string]bool{}
	for _, home := range v.snap.Settings.FastHomes {
		v.fastHome[home] = true
	}
	if err := e.seatLoadHomeUsedUp(ctx, v, now); err != nil {
		return err
	}
	states, err := e.deps.Store.SeatModelStates(ctx)
	if err != nil {
		return fmt.Errorf("load seat model states: %w", err)
	}
	if states != nil {
		v.seatState = states
	}
	e.seatLoadManagedSeats(ctx, v)
	seatOpenModels(v, open)
	e.seatLoadFallbacks(ctx, v)
	for home := range e.seatNoFallbackFlags() {
		v.noFallback[home] = true
	}
	seatRegisterFamilies(v)
	e.seatApplyNoFallback(v)
	return nil
}

// seatLoadHomeUsedUp loads the active home refusals and clears a stale fallback block
// when the home's three allowed models are no longer all used up.
func (e *Engine) seatLoadHomeUsedUp(ctx context.Context, v *view, now time.Time) error {
	list, err := e.deps.Store.ListHomeUsedUp(ctx)
	if err != nil {
		return fmt.Errorf("load home used up: %w", err)
	}
	touched := map[string]bool{}
	for _, r := range list {
		touched[r.Home] = true
		if r.Until > now.UnixMilli() {
			v.homeUsedUp[r.Home] = append(v.homeUsedUp[r.Home], r)
		}
	}
	for home := range e.seatNoFallbackFlags() {
		touched[home] = true
	}
	for home := range touched {
		if !seatUsedUpCoversAllModels(v, home) {
			e.ClearHomeNoFallback(home)
		}
	}
	return nil
}

// seatLoadManagedSeats finds the home-managed Freebuff seat backends and reads their banners.
func (e *Engine) seatLoadManagedSeats(ctx context.Context, v *view) {
	profiles := seatProfileNames(v.snap.Settings.SeatProfiles)
	seatsByBackend := map[string]store.Seat{}
	for _, s := range v.snap.Seats {
		if s.Backend != "" {
			seatsByBackend[s.Backend] = s
		}
	}
	homesWithState := map[string]bool{}
	for backend := range v.seatState {
		homesWithState[store.SeatHome(v.snap.Seats, v.snap.Settings.SeatProfiles, backend)] = true
	}
	banners, _ := e.deps.Seats.(seatBanners)
	for _, b := range v.snap.Backends {
		if b.APIType != seatType {
			continue
		}
		home := store.SeatHome(v.snap.Seats, v.snap.Settings.SeatProfiles, b.Name)
		banner := seatBannerFor(ctx, banners, b.Name, seatsByBackend)
		_, hasSeat := seatsByBackend[b.Name]
		managed := hasSeat || profiles[b.Name] || len(v.homeUsedUp[home]) > 0 || homesWithState[home] || banner != ""
		if !managed {
			continue
		}
		v.seatHome[b.Name] = home
		if banner != "" {
			v.seatBanner[b.Name] = banner
		}
	}
}

// seatBannerFor reads the model banner of a seat backend; a backend with no seat row
// is asked with its own name as session and profile.
func seatBannerFor(ctx context.Context, banners seatBanners, backend string, seatsByBackend map[string]store.Seat) string {
	if banners == nil {
		return ""
	}
	session, profile := backend, backend
	if s, ok := seatsByBackend[backend]; ok {
		session, profile = s.Session, s.Profile
	}
	return banners.SeatBanner(ctx, session, profile)
}

// seatProfileNames lists the profile names in the seat_profiles JSON setting.
func seatProfileNames(raw string) map[string]bool {
	out := map[string]bool{}
	if raw == "" {
		return out
	}
	var profiles map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &profiles) != nil {
		return out
	}
	for name := range profiles {
		out[name] = true
	}
	return out
}

// seatOpenModels records the model of each open stage on a home seat.
func seatOpenModels(v *view, open []model.Stage) {
	for _, st := range open {
		if st.Model == "" {
			continue
		}
		if _, ok := v.seatHome[st.Backend]; ok {
			v.openSeatModel[st.Backend] = st.Model
		}
	}
}

// seatLoadFallbacks reads the free fallback models of each seat home.
func (e *Engine) seatLoadFallbacks(ctx context.Context, v *view) {
	fb, ok := e.deps.Seats.(seatFallbacks)
	if !ok {
		return
	}
	for home := range seatHomesOf(v) {
		models, known := fb.HomeFallbackModels(ctx, home)
		v.homeFallbacks[home] = models
		v.homeFallbacksKnown[home] = known
	}
}

// seatHomesOf lists the homes of the seat backends in v.
func seatHomesOf(v *view) map[string]bool {
	out := map[string]bool{}
	for _, home := range v.seatHome {
		out[home] = true
	}
	for home := range v.homeUsedUp {
		out[home] = true
	}
	return out
}

// seatUsedUpCoversAllModels says whether the active refusals of home cover its three allowed models.
func seatUsedUpCoversAllModels(v *view, home string) bool {
	records := v.homeUsedUp[home]
	for _, mdl := range store.AllowedSeatModels(v.fastHome[home]) {
		covered := false
		for _, r := range records {
			if store.HomeModelMatches(r.Model, mdl) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// seatHomeHasFreeFallback says whether any fallback model of home is free of active refusals.
func seatHomeHasFreeFallback(v *view, home string) bool {
	for _, entry := range v.homeFallbacks[home] {
		if store.BannerModelName(entry) == "" {
			continue
		}
		used := false
		for _, r := range v.homeUsedUp[home] {
			if store.HomeModelMatches(r.Model, entry) {
				used = true
				break
			}
		}
		if !used {
			return true
		}
	}
	return false
}

// seatApplyNoFallback blocks fallback on a home whose three allowed models are used up
// and that has no known fallback model free to answer.
func (e *Engine) seatApplyNoFallback(v *view) {
	for home := range seatHomesOf(v) {
		if !seatUsedUpCoversAllModels(v, home) || !v.homeFallbacksKnown[home] {
			continue
		}
		if seatHomeHasFreeFallback(v, home) {
			continue
		}
		e.setNoFallback(home, true)
		v.noFallback[home] = true
	}
}

// seatRegisterFamilies labels the models of Freebuff seats and home seats with their family.
func seatRegisterFamilies(v *view) {
	fams := v.families
	if fams == nil {
		fams = v.Families
	}
	if fams == nil {
		fams = &model.Families{}
	}
	v.families = fams
	if v.Families == nil {
		v.Families = fams
	}
	for _, b := range v.snap.Backends {
		if b.APIType != seatType {
			continue
		}
		for _, m := range b.Models {
			seatRegisterFamily(fams, b.Name, m.Model)
		}
	}
	for backend, home := range v.seatHome {
		seatRegisterFamily(fams, backend, v.seatBanner[backend])
		if st, ok := v.seatState[backend]; ok {
			seatRegisterFamily(fams, backend, st.Model)
			seatRegisterFamily(fams, backend, st.RefusedModel)
		}
		seatRegisterFamily(fams, backend, v.openSeatModel[backend])
		for _, mdl := range store.AllowedSeatModels(v.fastHome[home]) {
			seatRegisterFamily(fams, backend, mdl)
		}
		for _, entry := range v.homeFallbacks[home] {
			seatRegisterFamily(fams, backend, entry)
		}
	}
}

// seatRegisterFamily labels one model with its family unless a label already exists.
func seatRegisterFamily(fams *model.Families, backend, mdl string) {
	name := store.BannerModelName(mdl)
	if backend == "" || name == "" || fams.Has(backend, name) {
		return
	}
	fams.Set(backend, name, store.SeatModelFamily(name))
}

// backendHome names the home of a backend.
func (e *Engine) backendHome(ctx context.Context, backend string) string {
	seats, err := e.deps.Store.ListSeats(ctx)
	if err != nil {
		return ""
	}
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return ""
	}
	return store.SeatHome(seats, set.SeatProfiles, backend)
}

// readSeatBannerForBackend reads the model banner of a backend's seat.
func (e *Engine) readSeatBannerForBackend(ctx context.Context, backend string) string {
	banners, ok := e.deps.Seats.(seatBanners)
	if !ok {
		return ""
	}
	seats, err := e.deps.Store.ListSeats(ctx)
	if err != nil {
		return ""
	}
	byBackend := map[string]store.Seat{}
	for _, s := range seats {
		if s.Backend != "" {
			byBackend[s.Backend] = s
		}
	}
	return seatBannerFor(ctx, banners, backend, byBackend)
}

// setNoFallback records that a home may not use fallback models.
func (e *Engine) setNoFallback(home string, blocked bool) {
	if home == "" {
		return
	}
	st := e.seatNoFallback()
	st.mu.Lock()
	defer st.mu.Unlock()
	if blocked {
		st.blocked[home] = true
	} else {
		delete(st.blocked, home)
	}
}

// ClearHomeNoFallback clears the fallback block of a home.
func (e *Engine) ClearHomeNoFallback(home string) {
	if home == "" {
		return
	}
	st := e.seatNoFallback()
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.blocked, home)
}

// HomeNoFallback says whether a home may not use fallback models.
func (e *Engine) HomeNoFallback(home string) bool {
	v, ok := seatNoFallbackByEngine.Load(e)
	if !ok {
		return false
	}
	st := v.(*seatNoFallbackStore)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.blocked[home]
}

// SeatStage is one running seat stage, for the API and the UI.
type SeatStage struct {
	Stage   int64  `json:"stage"`
	Project string `json:"project"`
	Effort  int64  `json:"effort"`
	Task    string `json:"task,omitempty"`
	Role    string `json:"role"`
	// State is the seat's current screen state.
	State   string `json:"state"`
	Backend string `json:"backend"`
	APIType string `json:"api_type"`
	Model   string `json:"model"`
	Family  string `json:"family,omitempty"`
	// Attach is the command that opens the seat's terminal, empty for a BotChat seat.
	Attach string `json:"attach,omitempty"`
	// Waiting is the notice the seat is waiting on the owner with, if any.
	Waiting *runner.SeatNotice `json:"waiting,omitempty"`
}

// ErrNotSeat is returned for a stage that is not an open seat stage.
var ErrNotSeat = errors.New("not an open seat stage")

// Test-tunable reroute windows for a blocked seat. A zero value falls back to
// the effort's stall_minutes (in stallUnit) for that seat's project.
var (
	seatRerouteWindow         time.Duration
	seatBlockedRerouteWindow  time.Duration
	seatBlockRerouteWindow    time.Duration
	seatRerouteMinutes        int
	seatBlockedRerouteMinutes int
	seatBlockRerouteMinutes   int
)

// seatBlockTracker remembers, per engine, which seat stages are currently blocked
// so a seat.blocked event is emitted once per block and seat.unblocked on recovery.
type seatBlockTracker struct {
	mu      sync.Mutex
	since   map[int64]time.Time
	emitted map[int64]bool
}

var seatBlockTrackers sync.Map

func (e *Engine) seatBlockTracker() *seatBlockTracker {
	if v, ok := seatBlockTrackers.Load(e); ok {
		return v.(*seatBlockTracker)
	}
	tr := &seatBlockTracker{since: map[int64]time.Time{}, emitted: map[int64]bool{}}
	actual, _ := seatBlockTrackers.LoadOrStore(e, tr)
	return actual.(*seatBlockTracker)
}

// seatType returns the api type of the stage's backend when it is a seat.
func (e *Engine) seatType(ctx context.Context, st model.Stage) (string, bool) {
	if e.deps.Seats == nil || st.Backend == "" {
		return "", false
	}
	b, err := e.deps.Store.GetBackend(ctx, st.Backend)
	if err != nil || !e.deps.Seats.IsSeat(b.APIType) {
		return "", false
	}
	return b.APIType, true
}

// isSeatAPI says a backend api type is a seat type.
func (e *Engine) isSeatAPI(apiType string) bool {
	return e.deps.Seats != nil && e.deps.Seats.IsSeat(apiType)
}

// cancelSeat stops a seat stage's seat before its lane job is cancelled, so the call ends as
// cancelled and not detached. A non-seat stage is left alone.
func (e *Engine) cancelSeat(ctx context.Context, st model.Stage) {
	e.stopAway(context.WithoutCancel(ctx), st)
	if t, ok := e.seatType(ctx, st); ok {
		_ = e.deps.Seats.Cancel(context.WithoutCancel(ctx), t, st.ID, e.StageDir(st.ID))
	}
}

// adoptSeat resubmits the lane job of an open seat stage whose job is gone (a restart) while
// its seat is still working. payload is the earlier job's; without one the stage cannot be
// placed and is left to be closed as lost.
func (e *Engine) adoptSeat(ctx context.Context, st model.Stage, refs []jobRef) bool {
	t, ok := e.seatType(ctx, st)
	if !ok || !e.isElsewhere(ctx, st.Backend) && !e.deps.Seats.Alive(ctx, t, st.ID, e.StageDir(st.ID)) {
		return false
	}
	var p StagePayload
	found := false
	for i := len(refs) - 1; i >= 0; i-- {
		if json.Unmarshal(refs[i].job.Payload, &p) == nil && p.Stage == st.ID {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	l, ok := e.Lane(BackendLane(st.Backend))
	if !ok {
		return false
	}
	if _, err := l.Submit(kindForRole(st.Role), fmt.Sprintf("%s stage %d (seat adopted)", st.Role, st.ID), p); err != nil {
		return false
	}
	e.auditStage(ctx, SystemActor, "stage.seat_adopted", st.ID, map[string]string{"backend": st.Backend})
	return true
}

// seatResultWaits says a stopped project keeps the attempt whose last stage is a seat stage
// that finished with a real result. After a crash restart every project boots stopped (RC1)
// while an adopted seat keeps working; its result is kept and applied when the project runs
// again, instead of being abandoned with the attempt. An operator stop never gets here with
// one: it cancels the seat first and abandons the attempt itself.
func (e *Engine) seatResultWaits(ctx context.Context, last model.Stage) bool {
	if _, ok := e.seatType(ctx, last); !ok {
		return false
	}
	return last.Outcome != "" && last.Outcome != OutcomeDiscarded && !IsInfra(last.Outcome)
}

// sweepSeats ends the seat sessions whose stage is closed.
func (e *Engine) sweepSeats(ctx context.Context) {
	if e.deps.Seats == nil {
		return
	}
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return
	}
	ids := map[int64]bool{}
	for _, st := range open {
		ids[st.ID] = true
	}
	for _, id := range e.openJobStages() {
		ids[id] = true
	}
	_ = e.deps.Seats.Sweep(ctx, func(id int64) bool { return ids[id] })
}

// stageWhere names the project, effort and task a stage belongs to.
func (e *Engine) stageWhere(ctx context.Context, st model.Stage) (project string, effort int64, task string) {
	s := e.deps.Store
	effort = st.Effort
	if st.Attempt != 0 {
		if att, err := s.GetAttempt(ctx, st.Attempt); err == nil {
			if t, err := s.GetTask(ctx, att.Task); err == nil {
				task = t.Key
				if effort == 0 {
					effort, _ = s.QueueEffort(ctx, t.Queue)
				}
			}
		}
	}
	// The jobs of all lanes are read one by one for this, which takes long, so it comes last.
	if effort == 0 {
		if job, ok := e.jobPayload(st.ID); ok {
			effort = job.Effort
			project = job.Project
		}
	}
	if project == "" && effort != 0 {
		if ef, err := s.GetEffort(ctx, effort); err == nil {
			project = ef.Project
		}
	}
	return project, effort, task
}

// jobPayload finds the stage's lane job payload.
func (e *Engine) jobPayload(stage int64) (StagePayload, bool) {
	idx, err := e.indexJobs()
	if err != nil {
		return StagePayload{}, false
	}
	refs := idx[stage]
	for i := len(refs) - 1; i >= 0; i-- {
		var p StagePayload
		if json.Unmarshal(refs[i].job.Payload, &p) == nil && p.Stage == stage {
			return p, true
		}
	}
	return StagePayload{}, false
}

// SeatStages lists the open seat stages with how to reach each.
func (e *Engine) SeatStages(ctx context.Context) ([]SeatStage, error) {
	out := []SeatStage{}
	if e.deps.Seats == nil {
		return out, nil
	}
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return nil, err
	}
	notices := map[int64]runner.SeatNotice{}
	for _, n := range e.deps.Seats.Notices() {
		notices[n.Stage] = n
	}
	for _, st := range open {
		t, ok := e.seatType(ctx, st)
		if !ok {
			continue
		}
		project, effort, task := e.stageWhere(ctx, st)
		fams := e.deps.Families
		if fams == nil {
			m, err := e.deps.Store.LoadFamilies(ctx)
			if err != nil {
				return nil, err
			}
			f := model.NewFamilies(m)
			fams = &f
		}
		family := ""
		if fams != nil {
			family = fams.Of(st.Backend, st.Model)
		}
		if family == st.Model {
			family = ""
		}
		ss := SeatStage{Stage: st.ID, Project: project, Effort: effort, Task: task, Role: st.Role,
			State: st.State, Backend: st.Backend, APIType: t, Model: st.Model, Family: family,
			Attach: e.deps.Seats.Attach(ctx, t, st.ID, e.StageDir(st.ID))}
		if n, ok := notices[st.ID]; ok {
			n := n
			ss.Waiting = &n
		}
		out = append(out, ss)
	}
	return out, nil
}

func (e *Engine) openSeatStage(ctx context.Context, stage int64) (model.Stage, string, error) {
	st, err := e.deps.Store.GetStage(ctx, stage)
	if err != nil {
		return st, "", err
	}
	t, ok := e.seatType(ctx, st)
	if !ok || st.State == model.StageDone {
		return st, "", ErrNotSeat
	}
	return st, t, nil
}

// AnswerSeat hands the owner's answer to a seat stage's seat.
func (e *Engine) AnswerSeat(ctx context.Context, actor string, stage int64, text string) error {
	st, t, err := e.openSeatStage(ctx, stage)
	if err != nil {
		return err
	}
	if err := e.deps.Seats.Answer(ctx, t, st.ID, e.StageDir(st.ID), text); err != nil {
		return err
	}
	e.auditStage(ctx, actor, "stage.seat_answered", st.ID, nil)
	e.changed()
	return nil
}

// CancelSeat stops a seat stage: its seat first, then its lane job. The stage ends as
// infra:cancel and its attempt is abandoned like any stage the operator stopped.
func (e *Engine) CancelSeat(ctx context.Context, actor string, stage int64) error {
	st, _, err := e.openSeatStage(ctx, stage)
	if err != nil {
		return err
	}
	e.cancelSeat(ctx, st)
	e.submitMu.Lock()
	idx, err := e.indexJobs()
	e.submitMu.Unlock()
	if err != nil {
		return err
	}
	for _, ref := range idx[st.ID] {
		if !jobTerminal(ref.job.Status) {
			_, _ = ref.lane.Cancel(ref.job.ID)
		}
	}
	cur, err := e.deps.Store.GetStage(ctx, st.ID)
	if err == nil && cur.State != model.StageDone {
		err = e.deps.Store.FinishStage(ctx, st.ID, OutcomeInfraCancel, "seat stage cancelled by "+actor, nil)
	}
	if err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	e.auditStage(ctx, actor, "stage.seat_cancelled", st.ID, nil)
	if e.deps.Git != nil {
		_ = e.Advance(context.WithoutCancel(ctx))
	}
	e.changed()
	return nil
}

// OpenStagesExceptSeats counts the open stages a restart must wait for: a seat stage
// survives a restart, so it is not one of them.
func (e *Engine) OpenStagesExceptSeats(ctx context.Context) (int, error) {
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, st := range open {
		if _, ok := e.seatType(ctx, st); ok {
			continue
		}
		n++
	}
	return n, nil
}

// seatAttention turns the seat notices into attention items.
func (e *Engine) seatAttention(ctx context.Context) []AttentionItem {
	e.watchSeats(ctx)
	if e.deps.Seats == nil {
		return nil
	}
	var out []AttentionItem
	for _, n := range e.deps.Seats.Notices() {
		st, err := e.deps.Store.GetStage(ctx, n.Stage)
		if err != nil || st.State == model.StageDone {
			continue
		}
		project, effort, task := e.stageWhere(ctx, st)
		msg := fmt.Sprintf("Stage %d (%s on %s): %s", st.ID, st.Role, st.Backend, n.Message)
		if n.Attach != "" {
			msg += " — " + n.Attach
		}
		if n.Question != "" { // the owner's to answer: say so, and leave the plumbing out
			who := task
			if who == "" {
				who = "The " + st.Role
			}
			msg = fmt.Sprintf("%s is waiting for your answer, just below: %s", who, n.Question)
		}
		out = append(out, AttentionItem{Project: project, Effort: effort, Task: task, Kind: n.Kind,
			Message: msg, Since: n.Since.UnixMilli(), Stage: st.ID})
	}
	return out
}

// watchSeats notices seat stages that have become blocked (a SeatBlocked notice) or
// recovered, emitting seat.blocked once per block and seat.unblocked on recovery, and
// rerouting a stage that has stayed blocked beyond the configured window.
func (e *Engine) watchSeats(ctx context.Context) {
	if e.deps.Seats == nil {
		return
	}
	notices := e.deps.Seats.Notices()
	blocked := map[int64]runner.SeatNotice{}
	for _, n := range notices {
		if n.Kind == runner.SeatBlocked {
			blocked[n.Stage] = n
		}
	}
	tr := e.seatBlockTracker()
	tr.mu.Lock()
	// Recovery: a stage that was blocked and is no longer.
	for stage := range tr.since {
		if _, ok := blocked[stage]; ok {
			continue
		}
		if tr.emitted[stage] {
			tr.mu.Unlock()
			e.auditStage(ctx, SystemActor, "seat.unblocked", stage, nil)
			tr.mu.Lock()
		}
		delete(tr.since, stage)
		delete(tr.emitted, stage)
	}
	// New blocks.
	for stage, n := range blocked {
		if _, ok := tr.since[stage]; ok {
			continue
		}
		since := n.Since
		if since.IsZero() {
			since = e.deps.Clock()
		}
		tr.since[stage] = since
		tr.mu.Unlock()
		e.auditStage(ctx, SystemActor, "seat.blocked", stage, map[string]any{"since": since.UnixMilli(), "message": n.Message})
		tr.mu.Lock()
		tr.emitted[stage] = true
	}
	// Snapshot blocked stages that may need rerouting.
	type pending struct {
		stage int64
		since time.Time
	}
	var todo []pending
	for stage, since := range tr.since {
		if n, ok := blocked[stage]; ok {
			if since.IsZero() {
				since = n.Since
			}
			todo = append(todo, pending{stage: stage, since: since})
		}
	}
	tr.mu.Unlock()

	now := e.deps.Clock()
	for _, p := range todo {
		st, err := e.deps.Store.GetStage(ctx, p.stage)
		if err != nil || st.State == model.StageDone {
			continue
		}
		project, _, _ := e.stageWhere(ctx, st)
		minutes := 0
		if project != "" {
			if set, err := e.deps.Store.EffectiveSettings(ctx, project); err == nil {
				minutes = set.StallMinutes
			}
		}
		window := time.Duration(minutes) * stallUnit
		for _, g := range []time.Duration{seatRerouteWindow, seatBlockedRerouteWindow, seatBlockRerouteWindow} {
			if g > 0 {
				window = g
				break
			}
		}
		if window <= 0 {
			for _, m := range []int{seatRerouteMinutes, seatBlockedRerouteMinutes, seatBlockRerouteMinutes} {
				if m > 0 {
					window = time.Duration(m) * stallUnit
					break
				}
			}
		}
		if window <= 0 {
			continue
		}
		if now.Sub(p.since) < window {
			continue
		}
		e.rerouteBlockedSeat(ctx, st)
		tr.mu.Lock()
		delete(tr.since, p.stage)
		delete(tr.emitted, p.stage)
		tr.mu.Unlock()
	}
}

// rerouteBlockedSeat stops a seat that has been blocked too long and reopens its
// stage as infra:rerouted so the engine can place it again.
func (e *Engine) rerouteBlockedSeat(ctx context.Context, st model.Stage) {
	e.cancelSeat(ctx, st)
	e.submitMu.Lock()
	idx, _ := e.indexJobs()
	e.submitMu.Unlock()
	for _, ref := range idx[st.ID] {
		if !jobTerminal(ref.job.Status) {
			_, _ = ref.lane.Cancel(ref.job.ID)
		}
	}
	cur, err := e.deps.Store.GetStage(ctx, st.ID)
	if err == nil && cur.State != model.StageDone {
		_ = e.deps.Store.FinishStage(ctx, st.ID, OutcomeInfraRerouted, "seat blocked too long", nil)
	}
	if e.deps.Git != nil {
		_ = e.Advance(context.WithoutCancel(ctx))
	}
	e.changed()
}

// auditStage records an audit event about a stage; a failure to record is not the caller's.
func (e *Engine) auditStage(ctx context.Context, actor, action string, stage int64, detail any) {
	_ = e.deps.Store.WithTx(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, actor, action, "stage", strconv.FormatInt(stage, 10), detail)
		return err
	})
}
