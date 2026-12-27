package engine

import (
	"context"
	"fmt"
	"strings"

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
		if r.skip(c, false) == "" {
			best = min(best, r.distance(c))
		}
	}
	var reasons []string
	for _, c := range r.candidates {
		if best < noReviewer && r.distance(c) != best && (r.project.AllowSameFamilyReview || c.Model != r.writer.Model) {
			continue
		}
		why := r.skip(c, r.needSlot)
		if why == "" {
			return Pick{Backend: c.Backend, Model: c.Model}, ""
		}
		reasons = append(reasons, why)
	}
	if best < noReviewer {
		return Pick{}, noneFree("reviewer", reasons)
	}
	return Pick{}, noEligible("reviewer", reasons)
}

// distance says how independent of the writer a candidate is.
func (r reviewChoice) distance(c store.Candidate) int {
	families := r.view.familyLabels()
	switch {
	case r.writer.Model == "":
		return otherFamily
	case c.Model == r.writer.Model:
		return sameModel
	case families.SameFamily(c.Backend, c.Model, r.writer.Backend, r.writer.Model):
		return otherModel
	}
	return otherFamily
}

// seatCandidatesFor lists the seat picks a candidate may serve on.
func seatCandidatesFor(v *view, c store.Candidate) []Pick {
	return nil
}

// seatAwareFamily names the family of a seat model.
func seatAwareFamily(v *view, backend, mdl string) string {
	return ""
}

// skip says why a candidate cannot review this work, or "" when it can.
func (r reviewChoice) skip(c store.Candidate, needSlot bool) string {
	if c.Model == r.writer.Model && !r.project.AllowSameFamilyReview {
		return "reviewer model equals worker model"
	}
	writerTier, tier := effectiveTier(r.view.snap, "", r.writer.Model), effectiveTier(r.view.snap, c.Backend, c.Model)
	if r.notWeaker && tier > writerTier {
		return fmt.Sprintf("reviewer model %s (tier %d) is weaker than the worker %s (tier %d)", c.Model, tier, r.writer.Model, writerTier)
	}
	return skipReason(r.view, r.project, c, needSlot)
}
