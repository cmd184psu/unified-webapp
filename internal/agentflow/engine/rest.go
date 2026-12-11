package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/modelref"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A hosted model has no usage meter to read: the provider answers "rate limit
// exceeded" or goes quiet. So a model that does either is rested, the work goes to
// the next candidate, and the model is tried again when its rest ends. A repeat
// doubles the rest up to a cap; any stage the model answers clears it.
const (
	rateLimitRestBase = 5 * time.Minute
	rateLimitRestMax  = 60 * time.Minute
	stallRestBase     = 3 * time.Minute
	stallRestMax      = 20 * time.Minute
)

// providerModelUnavailable checks the exact model reference sent by the adapter.
// For example opencode-free dispatches an unqualified model as opencode/<id>.
func providerModelUnavailable(req runner.Request, cause error) bool {
	var re *runner.Error
	if req.Model == "" || !errors.As(cause, &re) || re.Class != runner.ErrCrash {
		return false
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(re.Msg), "Model unavailable:")
	if !ok {
		return false
	}
	name = strings.TrimSpace(name)
	expected := req.Model
	if !store.HostlessAPIType(req.Backend.APIType) || req.Backend.APIType == "opencode" {
		expected = modelref.OpenCode(req.Backend.APIType, req.Backend.Name, req.Model)
	}
	return name == expected
}

// noteRest rests or clears the model of a stage that just ended, by its outcome.
func (e *Engine) noteRest(ctx context.Context, stage int64, outcome string) error {
	st, err := e.deps.Store.GetStage(ctx, stage)
	if err != nil {
		return err
	}
	if st.Backend == "" || st.Model == "" || st.Backend == verifyBackend || st.Backend == mergeBackend {
		return nil
	}
	now := e.deps.Clock()
	switch outcome {
	case OutcomeInfraRateLimit:
		_, err = e.deps.Store.RestModel(ctx, st.Backend, st.Model, "rate limited", rateLimitRestBase, rateLimitRestMax, now)
	case OutcomeInfraTimeout, OutcomeTimeout:
		b, gerr := e.deps.Store.GetBackend(ctx, st.Backend)
		if gerr != nil || b.Host != "" {
			return gerr // a machine of your own that is slow is not being throttled
		}
		_, err = e.deps.Store.RestModel(ctx, st.Backend, st.Model, "stalled", stallRestBase, stallRestMax, now)
	default:
		if !IsInfra(outcome) && outcome != OutcomeDiscarded {
			_, err = e.deps.Store.ClearModelRest(ctx, st.Backend, st.Model)
		}
	}
	if err == nil && e.deps.Kick != nil && (outcome == OutcomeInfraRateLimit || outcome == OutcomeInfraTimeout || outcome == OutcomeTimeout) {
		e.deps.Kick()
	}
	return err
}

// restingUntil is when the candidate's model or seat may take work again, or the
// zero time.
func restingUntil(v *view, c store.Candidate) (time.Time, string) {
	k := modelKey(c.Backend, c.Model)
	if r, ok := v.restModel[k]; ok {
		return time.UnixMilli(r.Until), r.Reason
	}
	if r, ok := v.restSeat[k]; ok {
		return time.UnixMilli(r.Until), r.Reason
	}
	return time.Time{}, ""
}

func restReason(c store.Candidate, until time.Time, why string) string {
	return fmt.Sprintf("model %s on %s is resting until %s (%s)", c.Model, c.Backend, until.Format("15:04"), why)
}

func restTime(v *view, c store.Candidate) time.Time { t, _ := restingUntil(v, c); return t }
func restWhy(v *view, c store.Candidate) string     { _, w := restingUntil(v, c); return w }

// candidates is the role's candidate list as the pickers walk it. A held model
// (store.ModelHold) that is resting ends the list: its work waits for it rather
// than falling to a lower candidate, and the dispatcher's next tick after the rest
// ends takes it up again.
func (v *view) candidates(role, slug string) []store.Candidate {
	all := v.snap.CandidatesFor(role, slug)
	for i, c := range all {
		k := modelKey(c.Backend, c.Model)
		_, restingModel := v.restModel[k]
		_, restingSeat := v.restSeat[k]
		if (restingModel || restingSeat) && v.held[k] {
			// A forbidden coordinator must never hold up its eligible successors.
			if role == "coordinator" {
				b := v.candidateBackend(c.Backend)
				if b == nil || !model.CoordinatorModelAllowed(b.APIType, c.Model) {
					continue
				}
			}
			return all[:i+1]
		}
	}
	return all
}
