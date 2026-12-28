package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Who does a piece of work: the candidates of a role, in order, and why each one is passed over.

// pickWorker chooses the worker backend. A worker is only taken when a
// reviewer other than it could still be picked (MB6), so a one-model pool
// waits instead of dispatching; the reviewer itself is picked when its stage
// is submitted. avoid holds the models that already failed this task the same
// way repeatedly (H7): they are passed over for another model, unless no other
// model could ever serve, in which case the repeat is allowed so the task
// reaches stuck instead of waiting for ever.
func pickWorker(v *view, p store.Project, cands []store.Candidate, avoid map[string]int, maxTier int, required workerRequirements) (Pick, string) {
	var reasons []string
	now := time.Now()
	skipExecution := func(c store.Candidate, pk Pick) string {
		if required.dotnet && sandboxedBackend(v, c) {
			return fmt.Sprintf("backend %s runs in the sandbox and this task needs an unconfined worker (dotnet)", c.Backend)
		}
		if required.hostVerification && !hostVerificationCandidate(v, c) {
			return fmt.Sprintf("%s / %s is not approved for unconfined verification", c.Backend, pk.Model)
		}
		return ""
	}
	tierOK := func(c store.Candidate, pk Pick) bool {
		return maxTier == 0 || effectiveTier(v.snap, c.Backend, pk.Model) <= maxTier
	}
	for _, c := range cands {
		pk := Pick{Backend: c.Backend, Model: c.Model}
		if v.seatHome[c.Backend] != "" {
			var seatWhy string
			pk, seatWhy = resolveSeatPick(v, c, true)
			if seatWhy != "" {
				reasons = append(reasons, seatWhy)
				continue
			}
		}
		if why := skipReasonAt(v, p, c, true, now); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if why := skipExecution(c, pk); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if n := avoid[pk.Model]; n > 0 {
			reasons = append(reasons, fmt.Sprintf("model %s just failed this task the same way (%d in a row)", pk.Model, n))
			continue
		}
		if !tierOK(c, pk) {
			reasons = append(reasons, fmt.Sprintf("model %s (tier %d) is not stronger than the tier-%d model that failed this task twice", pk.Model, effectiveTier(v.snap, c.Backend, pk.Model), maxTier+1))
			continue
		}
		if _, why := reviewerFor(v, p, v.candidates("reviewer", p.Slug), pk, false); why != "" {
			return Pick{}, why
		}
		return pk, ""
	}
	for _, c := range cands {
		pk := Pick{Backend: c.Backend, Model: c.Model}
		if v.seatHome[c.Backend] != "" {
			var seatWhy string
			pk, seatWhy = resolveSeatPick(v, c, false)
			if seatWhy != "" {
				continue
			}
		}
		if avoid[pk.Model] == 0 && tierOK(c, pk) && skipReasonAt(v, p, c, false, now) == "" && skipExecution(c, pk) == "" {
			return Pick{}, noneFree("worker", reasons)
		}
	}
	switch { // nothing better could ever serve: relax the escalation first, then the avoidance
	case maxTier > 0:
		return pickWorker(v, p, cands, avoid, 0, required)
	case len(avoid) > 0:
		return pickWorker(v, p, cands, nil, 0, required)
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
// project p, walking the role's candidates in order (MB4). A reviewer is chosen
// by pickTaskReviewer. It reads a fresh snapshot and the in-flight
// stages from the DB; the string is empty on success and otherwise the reason
// no candidate is eligible, which is also recorded on the task (SV3). C6 calls
// it when chaining work to review. The caller must make sure a successful
// pick is submitted before the next call, since slots are counted from open
// stages.
func (e *Engine) pickBackend(ctx context.Context, role string, t model.Task, p store.Project) (Pick, string, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, "", err
	}
	var reasons []string
	word := noEligible
	now := e.deps.Clock()
	for _, c := range v.candidates(role, p.Slug) {
		pk := Pick{Backend: c.Backend, Model: c.Model}
		if v.seatHome[c.Backend] != "" {
			var seatWhy string
			pk, seatWhy = resolveSeatPick(v, c, true)
			if seatWhy != "" {
				if _, why := resolveSeatPick(v, c, false); why == "" {
					word = noneFree
				}
				reasons = append(reasons, seatWhy)
				continue
			}
		}
		why := skipReasonAt(v, p, c, true, now)
		if why == "" {
			return pk, "", nil
		}
		if skipReasonAt(v, p, c, false, now) == "" {
			word = noneFree
		}
		reasons = append(reasons, why)
	}
	reason := word(role, reasons)
	return Pick{}, reason, e.setWaiting(ctx, t, reason)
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
	return skipReasonAt(v, p, c, needSlot, time.Now())
}

// skipReasonAt is skipReason with the time the seat home limits are checked at.
func skipReasonAt(v *view, p store.Project, c store.Candidate, needSlot bool, now time.Time) string {
	b := v.candidateBackend(c.Backend)
	switch {
	case b == nil || b.Retired && v.elsewhere[c.Backend] == "":
		return "backend " + c.Backend + " is unavailable"
	case c.Role == "coordinator" && !model.CoordinatorModelAllowed(b.APIType, c.Model):
		return "Claude is ineligible for the coordinator role"
	case b.Hosted && p.ModelScope == "local":
		return "hosted under local scope"
	case v.snap.Settings.ProvidersOff[c.Backend]:
		return "provider " + c.Backend + " is switched off on this computer"
	}
	mdl := c.Model
	if v.seatHome[c.Backend] != "" {
		pk, why := resolveSeatPick(v, c, needSlot)
		if why != "" {
			return why
		}
		if pk.Model != "" {
			mdl = pk.Model
		}
	}
	switch {
	case v.panelAvoid[mdl]:
		return fmt.Sprintf("model %s is already represented in the review panel", mdl)
	case v.avoid[mdl]:
		return fmt.Sprintf("model %s's last reply could not be read", mdl)
	case v.strikes[store.StrikeKey{Backend: c.Backend, Model: c.Model, Role: c.Role}] >= store.StrikeLimit:
		return fmt.Sprintf("model %s is benched for %s: %d strikes (clear them on the Stats tab)", c.Model, c.Role, store.StrikeLimit)
	case v.failing[modelKey(c.Backend, c.Model)].Model != "":
		ck := v.failing[modelKey(c.Backend, c.Model)]
		return fmt.Sprintf("model %s on %s failed its check (%s) at %s; AF asks it again every %d minutes", c.Model, c.Backend, ck.Class, time.UnixMilli(ck.Checked).Format("15:04"), v.snap.Settings.Tuned(store.TuneUsageCheck))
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
		return restReason(c, restTime(v, c), restWhy(v, c), v.snap.Settings)
	case needSlot && v.stoppedSeat[c.Backend] != "":
		return "seat " + v.stoppedSeat[c.Backend] + " is stopped"
	case needSlot && v.spentSeat[c.Backend] != "":
		return "seat " + v.spentSeat[c.Backend] + " has had its messages for this hour"
	case needSlot && v.down[c.Backend]:
		return "backend " + c.Backend + " is down"
	case needSlot && !v.resting[c.Backend].IsZero():
		return fmt.Sprintf("backend %s is resting under its duty cap until %s", c.Backend, v.resting[c.Backend].Format("15:04"))
	case needSlot && v.free[c.Backend] <= 0:
		return noFreeSlot + c.Backend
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
				switch {
				case store.IsApprovedSeatModel(mdl):
					t = defaultTier
				case b.APIType == seatType:
					t = localDefaultTier
				default:
					t = unratedTier(b.Hosted)
				}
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

// What a waiting task says: that no candidate can ever serve, which the owner has to settle, or that those who can are
// busy or resting, which passes by itself.
const (
	noOneCan   = "no eligible backend for role "
	noOneFree  = "no free backend for role "
	noFreeSlot = "no free slot on "
)

// noneFree words the wait for a candidate that is busy or resting now.
func noneFree(role string, reasons []string) string {
	var why []string
	for _, r := range reasons {
		if strings.HasPrefix(r, noFreeSlot) {
			r = "busy"
		}
		if !slices.Contains(why, r) {
			why = append(why, r)
		}
	}
	return noOneFree + role + " now: " + strings.Join(why, "; ")
}

// noHoursUntil is when a home has hours again for a model, in unix ms, or 0 when it has some.
func (v *view) noHoursUntil(home, mdl string) int64 {
	var until int64
	for _, r := range v.homeUsedUp[home] {
		if store.HomeModelMatches(r.Model, mdl) {
			until = max(until, r.Until)
		}
	}
	return until
}

// resolveSeatPick is the pick of a Freebuff seat: always its own model (H2). When its home has no hours left for
// that model, only the seats with it rest.
func resolveSeatPick(v *view, c store.Candidate, needSlot bool) (Pick, string) {
	home := v.seatHome[c.Backend]
	mdl := store.FixedSeatModel(c.Backend, v.fastHome[home])
	if until := v.noHoursUntil(home, mdl); needSlot && until > 0 {
		return Pick{}, fmt.Sprintf("%s has no hours left for %s until %s", home, mdl, time.UnixMilli(until).Format("15:04"))
	}
	return Pick{Backend: c.Backend, Model: mdl, SeatModel: mdl}, ""
}

// pickOf is what a stage asks of a candidate. A Freebuff seat is listed under its own name, and that is not a model: it
// is asked for the one it has. why says that its home has no hours left for it.
func (v *view) pickOf(c store.Candidate) (pk Pick, why string) {
	if v.seatHome[c.Backend] == "" {
		return Pick{Backend: c.Backend, Model: c.Model}, ""
	}
	return resolveSeatPick(v, c, true)
}

// seatModelTier is the tier of a seat model.
func seatModelTier(snap store.Snapshot, backend, mdl string) int {
	for _, b := range snap.Backends {
		if backend != "" && b.Name != backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == mdl && m.Tier != 0 {
				return m.Tier
			}
		}
		if b.APIType == seatType && !store.IsApprovedSeatModel(mdl) {
			return localDefaultTier
		}
	}
	if store.IsApprovedSeatModel(mdl) {
		return defaultTier
	}
	return effectiveTier(snap, backend, mdl)
}

// noEligible words the reason a role has no usable candidate; when every
// candidate was skipped for the same reason it says so.
func noEligible(role string, reasons []string) string {
	if len(reasons) == 0 {
		return noOneCan + role + ": no candidates configured"
	}
	uniq := reasons[:0:0]
	for _, r := range reasons {
		if !slices.Contains(uniq, r) {
			uniq = append(uniq, r)
		}
	}
	if len(uniq) == 1 && len(reasons) > 1 {
		return noOneCan + role + ": all candidates " + strings.TrimPrefix(uniq[0], "no ")
	}
	return noOneCan + role + ": " + strings.Join(uniq, "; ")
}
