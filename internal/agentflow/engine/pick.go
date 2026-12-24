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
func pickWorker(v *view, p store.Project, avoid map[string]int, maxTier int, required workerRequirements) (Pick, string) {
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
		if _, why := reviewerFor(v, p, c.Backend, c.Model, false); why != "" {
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
				return pickWorker(v, p, avoid, 0, required)
			}
			return pickWorker(v, p, nil, 0, required)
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
// never the worker's model (MB6); workerModel is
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
	if role == "reviewer" {
		wb, wm := resolveWorkerArgs(v, workerArgs...)
		pk, reason = reviewerFor(v, p, wb, wm, true)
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
func reviewerFor(v *view, p store.Project, args ...interface{}) (Pick, string) {
	wb, wm, needSlot, _ := resolveReviewerArgs(v, args...)
	pk, why := reviewerPickImpl(v, p, wb, wm, needSlot, true)
	if why != "" && strings.Contains(why, "is weaker than the worker") {
		if pk2, why2 := reviewerPickImpl(v, p, wb, wm, needSlot, false); why2 == "" {
			return pk2, ""
		}
	}
	return pk, why
}

func reviewerPick(v *view, p store.Project, args ...interface{}) (Pick, string) {
	wb, wm, needSlot, notWeaker := resolveReviewerPickArgs(v, args...)
	return reviewerPickImpl(v, p, wb, wm, needSlot, notWeaker)
}

func reviewerPickImpl(v *view, p store.Project, workerBackend, workerModel string, needSlot, notWeaker bool) (Pick, string) {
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

func skipReviewer(v *view, p store.Project, c store.Candidate, workerModel string, needSlot, notWeaker bool) string {
	if c.Model == workerModel && !p.AllowSameFamilyReview {
		return "reviewer model equals worker model"
	}
	if wt := effectiveTier(v.snap, "", workerModel); notWeaker && effectiveTier(v.snap, c.Backend, c.Model) > wt {
		return fmt.Sprintf("reviewer model %s (tier %d) is weaker than the worker %s (tier %d)", c.Model, effectiveTier(v.snap, c.Backend, c.Model), workerModel, wt)
	}
	return skipReason(v, p, c, needSlot)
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
		return restReason(c, restTime(v, c), restWhy(v, c), v.snap.Settings)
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
