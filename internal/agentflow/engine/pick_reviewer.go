package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Choosing who reviews a piece of work. The check is only as good as the reviewer is independent of the writer
// (H2): somebody from another model family is preferred, another model of the writer's family is the fallback,
// and the writer's own model is used only by a project with allow_same_family_review.

// How far a reviewer is from the writer, the best first.
const (
	otherFamily = iota
	otherModel
	sameModel
	noReviewer
)

// pickTaskReviewer chooses the reviewer for task t, whose work was written by writer. The string is empty on
// success and otherwise the reason why nobody can review now, which is also recorded on the task (SV3). The
// writer's Backend may be empty: of a group only the model is known.
func (e *Engine) pickTaskReviewer(ctx context.Context, t model.Task, p store.Project, writer Pick) (Pick, string, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, "", err
	}
	e.noteSeatWant(v, p, "reviewer")
	pk, reason := reviewerFor(v, p, v.reviewers(p, t), writer, true)
	if reason != "" {
		return Pick{}, reason, e.setWaiting(ctx, t, reason)
	}
	return pk, "", nil
}

// reviewerFor walks the given reviewer candidates. needSlot false only asks whether some reviewer could ever be
// picked, ignoring free slots (the work stage has not used its slot yet, and a slot is a transient condition).
//
// When a reviewer of another family exists but has no free slot, the stage waits for it rather than settling
// for the weaker check. A reviewer no weaker than the writer is wanted, but when the pool has none the task
// would wait for ever for a model that is never coming: a weaker one reviews instead (H28).
func reviewerFor(v *view, p store.Project, candidates []store.Candidate, writer Pick, needSlot bool) (Pick, string) {
	if writer.Backend == "" && writer.Model != "" {
		writer.Backend = backendServing(v, writer.Model)
	}
	choice := reviewChoice{view: v, project: p, candidates: candidates, writer: writer, needSlot: needSlot, notWeaker: true}
	pk, why := choice.pick()
	if strings.Contains(why, "is weaker than the worker") {
		choice.notWeaker = false
		return choice.pick()
	}
	return pk, why
}

// backendServing finds a backend that serves a model: a listed one, or one a family label names.
func backendServing(v *view, name string) string {
	for _, b := range v.snap.Backends {
		for _, m := range b.Models {
			if m.Model == name {
				return b.Name
			}
		}
	}
	for key := range v.familyLabels().Labels {
		if backend, found := strings.CutSuffix(key, model.FamilyKey("", name)); found {
			return backend
		}
	}
	return ""
}

// familyLabels are the families of the snapshot; a view without any treats every model as its own family.
func (v *view) familyLabels() model.Families {
	switch {
	case v.families != nil:
		return *v.families
	case v.Families != nil:
		return *v.Families
	}
	return model.Families{}
}

// reviewChoice is one search for a reviewer.
type reviewChoice struct {
	view       *view
	project    store.Project
	candidates []store.Candidate
	writer     Pick
	needSlot   bool
	notWeaker  bool
}

// pick takes the first candidate that can review now, among those as far from the writer as the pool allows.
func (r reviewChoice) pick() (Pick, string) {
	best := noReviewer
	for _, c := range r.candidates {
		for _, p := range reviewOptions(r.view, c) {
			if r.skip(c, p, false) == "" {
				best = min(best, r.distance(p))
			}
		}
	}
	var reasons []string
	for _, c := range r.candidates {
		for _, p := range reviewOptions(r.view, c) {
			if best < noReviewer && r.distance(p) != best && (r.project.AllowSameFamilyReview || reviewModel(p) != reviewModel(r.writer)) {
				continue
			}
			why := r.skip(c, p, r.needSlot)
			if why == "" {
				return p, ""
			}
			reasons = append(reasons, why)
		}
	}
	if best < noReviewer {
		return Pick{}, noneFree("reviewer", reasons)
	}
	return Pick{}, noEligible("reviewer", reasons)
}

// reviewOptions lists the picks a candidate can serve on: its seat models for a home seat, else its one pick.
func reviewOptions(v *view, c store.Candidate) []Pick {
	if v.seatHome[c.Backend] != "" {
		return seatCandidatesFor(v, c)
	}
	return []Pick{{Backend: c.Backend, Model: c.Model}}
}

// reviewModel names the model a pick runs on: the seat model of a seat pick, else its model.
func reviewModel(p Pick) string {
	if p.SeatModel != "" {
		return p.SeatModel
	}
	return p.Model
}

// distance says how independent of the writer a candidate is.
func (r reviewChoice) distance(p Pick) int {
	writer, candidate := reviewModel(r.writer), reviewModel(p)
	switch {
	case writer == "":
		return otherFamily
	case candidate == writer:
		return sameModel
	case seatAwareFamily(r.view, p.Backend, candidate) == seatAwareFamily(r.view, r.writer.Backend, writer):
		return otherModel
	}
	return otherFamily
}

// seatCandidatesFor lists the seat picks a candidate may serve on.
func seatCandidatesFor(v *view, c store.Candidate) []Pick {
	home := v.seatHome[c.Backend]
	if home == "" {
		return nil
	}
	if open := seatOpenSessionPick(v, c); open != nil {
		return []Pick{*open}
	}
	var picks []Pick
	for _, mdl := range store.AllowedSeatModels(v.fastHome[home]) {
		if seatModelEligible(v, c, home, mdl) {
			picks = append(picks, Pick{Backend: c.Backend, Model: mdl, SeatModel: mdl})
		}
	}
	if v.allThreeAllowedUsedUp(home) && !v.noFallback[home] {
		for _, mdl := range v.homeFallbacks[home] {
			if seatModelEligible(v, c, home, mdl) {
				picks = append(picks, Pick{Backend: c.Backend, Model: mdl, SeatModel: mdl})
			}
		}
	}
	return picks
}

// seatOpenSessionPick is the pick that keeps the seat's active unrefused, unreclaimed open session.
func seatOpenSessionPick(v *view, c store.Candidate) *Pick {
	banner := store.BannerModelName(v.seatBanner[c.Backend])
	if banner == "" {
		return nil
	}
	st := v.seatState[c.Backend]
	if st.Reclaim {
		return nil
	}
	if pickSeatSelfRefused(banner, st, time.Now()) {
		return nil
	}
	return &Pick{Backend: c.Backend, Model: banner, SeatModel: banner, KeepSession: true}
}

// seatModelEligible says whether a seat of home may take mdl: not used up, and under the one-open-Solar cap.
func seatModelEligible(v *view, c store.Candidate, home, mdl string) bool {
	if mdl == "" || v.isHomeModelUsedUp(home, mdl) {
		return false
	}
	return !store.IsSolarModel(mdl) || v.otherOpenSolarCount(home, c.Backend) == 0
}

// seatAwareFamily names the family of a seat model.
func seatAwareFamily(v *view, backend, mdl string) string {
	if v.familyLabels().Has(backend, mdl) {
		return v.familyLabels().Of(backend, mdl)
	}
	if v.seatHome[backend] != "" || store.IsApprovedSeatModel(mdl) {
		return store.SeatModelFamily(mdl)
	}
	return v.familyLabels().Of(backend, mdl)
}

// skip says why a candidate cannot review this work, or "" when it can.
func (r reviewChoice) skip(c store.Candidate, p Pick, needSlot bool) string {
	writer, candidate := reviewModel(r.writer), reviewModel(p)
	if candidate == writer && !r.project.AllowSameFamilyReview {
		return "reviewer model equals worker model"
	}
	writerTier, tier := seatModelTier(r.view.snap, r.writer.Backend, writer), seatModelTier(r.view.snap, p.Backend, candidate)
	if r.notWeaker && tier > writerTier {
		return fmt.Sprintf("reviewer model %s (tier %d) is weaker than the worker %s (tier %d)", candidate, tier, writer, writerTier)
	}
	c.Model = candidate
	return skipReason(r.view, r.project, c, needSlot)
}
