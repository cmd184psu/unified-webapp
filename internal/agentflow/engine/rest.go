package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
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
	modelMissingText  = "does not exist or you lack access"
)

// maxRateLimitRest caps a rest taken from a renewal time a provider states, so a
// wrong or hostile timestamp cannot park a model for long.
const maxRateLimitRest = 48 * time.Hour

// renewalRE finds the RFC 3339 time a provider gives for when a limit renews,
// as in "It renews at 00:00 UTC (2026-12-17T00:00:00Z)".
var renewalRE = regexp.MustCompile(`(?i)\brenews?\b[^()]*\((\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))\)`)

// parseRateLimitRenewal reads the renewal time out of a rate-limit message. It
// reports false when there is none or it is already past, and clamps a far one
// to maxRateLimitRest.
func parseRateLimitRenewal(msg string, now time.Time) (time.Time, bool) {
	m := renewalRE.FindStringSubmatch(msg)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, m[1])
	if err != nil || !t.After(now) {
		return time.Time{}, false
	}
	if limit := now.Add(maxRateLimitRest); t.After(limit) {
		t = limit
	}
	return t, true
}

// resetRE finds the RFC 3339 time a provider gives for when a used-up key resets, as in
// "resets 2026-12-22T00:00:00.000Z".
var resetRE = regexp.MustCompile(`(?i)\bresets?\b[^0-9]{0,40}(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))`)

// parseUsageReset reads the reset time out of a usage-tapped message. It reports false when there is
// none or it is already past, and clamps a far one to maxRateLimitRest.
func parseUsageReset(msg string, now time.Time) (time.Time, bool) {
	m := resetRE.FindStringSubmatch(msg)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, m[1])
	if err != nil || !t.After(now) {
		return time.Time{}, false
	}
	if limit := now.Add(maxRateLimitRest); t.After(limit) {
		t = limit
	}
	return t, true
}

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

// providerModelMissing reports whether a crash is the runner saying the model does
// not exist (or the account lacks access to it).
func providerModelMissing(req runner.Request, cause error) bool {
	var re *runner.Error
	if req.Model == "" || !errors.As(cause, &re) || re.Class != runner.ErrCrash {
		return false
	}
	return strings.Contains(re.Msg, modelMissingText)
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
	case OutcomeInfraUsageTapped:
		b, gerr := e.deps.Store.GetBackend(ctx, st.Backend)
		if gerr == nil && b.APIType == "freebuff_seat" {
			err = e.restSeatRefused(ctx, st, b, now)
		} else {
			e.noteBackend(ctx, eventUsedUp, st.Backend)
			err = e.noteUsedUp(ctx, st.Backend, st.Model, st.RawOutput)
		}
	case OutcomeInfraRateLimit:
		if until, ok := parseRateLimitRenewal(st.RawOutput, now); ok && until.Sub(now) > rateLimitRestMax {
			// The provider said when the limit renews and it is further off than the
			// backoff cap: rest until then instead of probing it every hour.
			err = e.deps.Store.RestModelUntil(ctx, st.Backend, st.Model, "rate limit renews "+until.Local().Format("15:04"), until, now)
		} else {
			_, err = e.deps.Store.RestModel(ctx, st.Backend, st.Model, "rate limited", rateLimitRestBase, rateLimitRestMax, now)
		}
	case OutcomeInfraTimeout, OutcomeTimeout:
		b, gerr := e.deps.Store.GetBackend(ctx, st.Backend)
		if gerr != nil || b.Host != "" {
			return gerr // a machine of your own that is slow is not being throttled
		}
		_, err = e.deps.Store.RestModel(ctx, st.Backend, st.Model, "stalled", stallRestBase, stallRestMax, now)
	case OutcomeInfraCrash:
		if why := e.crashRest(ctx, st); why != "" {
			_, err = e.deps.Store.RestModel(ctx, st.Backend, st.Model, why, stallRestBase, stallRestMax, now)
		}
	default:
		if !IsInfra(outcome) && outcome != OutcomeDiscarded {
			err = e.answered(ctx, st)
		}
	}
	if err == nil && e.deps.Kick != nil && (outcome == OutcomeInfraUsageTapped || outcome == OutcomeInfraRateLimit || outcome == OutcomeInfraTimeout || outcome == OutcomeTimeout) {
		e.deps.Kick()
	}
	return err
}

// restResetsInRE finds how long a refusal says it lasts, as in "resets in 2 hours"
// or "resets in about 45 minutes" or "resets in 2h 4m".
var restResetsInRE = regexp.MustCompile(`(?i)\bresets?\s+in\s+(?:about\s+)?((?:\d+\s*(?:hours?|minutes?|mins?|seconds?|secs?|h|m|s)\b\s*(?:and\s+)?)+)`)

// restPartRE reads one number and unit out of a wait like "2 hours 30 minutes".
var restPartRE = regexp.MustCompile(`(\d+)\s*([a-zA-Z]+)`)

// restSeatReset is when a Freebuff seat refusal says it is back: the stated reset
// time, else the wait it names, else one hour from now.
func restSeatReset(msg string, now time.Time) time.Time {
	if at, ok := parseUsageReset(msg, now); ok {
		return at
	}
	if d, ok := restSeatWait(msg); ok {
		return now.Add(d)
	}
	return now.Add(time.Hour)
}

// restSeatWait reads the wait out of "resets in ..." and clamps a long one.
func restSeatWait(msg string) (time.Duration, bool) {
	m := restResetsInRE.FindStringSubmatch(msg)
	if m == nil {
		return 0, false
	}
	var d time.Duration
	for _, tok := range restPartRE.FindAllStringSubmatch(m[1], -1) {
		n, err := strconv.Atoi(tok[1])
		if err != nil {
			continue
		}
		switch strings.ToLower(tok[2]) {
		case "h", "hour", "hours":
			d += time.Duration(n) * time.Hour
		case "m", "min", "mins", "minute", "minutes":
			d += time.Duration(n) * time.Minute
		case "s", "sec", "secs", "second", "seconds":
			d += time.Duration(n) * time.Second
		}
	}
	if d <= 0 {
		return 0, false
	}
	if d > maxRateLimitRest {
		d = maxRateLimitRest
	}
	return d, true
}

// restSeatModel resolves the model to record for a Freebuff seat refusal: the
// banner's model, else the seat's model when it is not a free menu entry, else
// the last model AF put on the seat.
func (e *Engine) restSeatModel(ctx context.Context, st model.Stage, b store.Backend) string {
	if name := store.BannerModelName(e.readSeatBannerForBackend(ctx, st.Backend)); name != "" {
		return name
	}
	if st.Model != "" && (len(b.Models) == 0 || st.Model != b.Models[0].Model || store.IsApprovedSeatModel(st.Model)) {
		return st.Model
	}
	state, _ := e.deps.Store.GetSeatModelState(ctx, st.Backend)
	return state.Model
}

// restSeatRefused records a Freebuff seat refusal for its home and model without
// resting the seat's backend. An active record already in place is left alone,
// because the seat adapter wrote it with its exact reset time.
func (e *Engine) restSeatRefused(ctx context.Context, st model.Stage, b store.Backend, now time.Time) error {
	home := e.backendHome(ctx, st.Backend)
	if strings.Contains(st.RawOutput, "no fallback model available") {
		e.setNoFallback(home, true)
		return nil
	}
	kind := store.RefusalDailyLimit
	if strings.Contains(strings.ToLower(st.RawOutput), "not enough hours") {
		kind = store.RefusalHours
	}
	recorded := store.RefusedRecordModel(e.restSeatModel(ctx, st, b), kind)
	if recorded == "" {
		return nil
	}
	active, _ := e.deps.Store.ActiveHomeUsedUp(ctx, home, now)
	for _, r := range active {
		if store.HomeModelMatches(r.Model, recorded) {
			return e.deps.Store.NoteSeatRefused(ctx, st.Backend, recorded, r.Until)
		}
	}
	until := restSeatReset(st.RawOutput, now)
	if err := e.deps.Store.NoteHomeUsedUp(ctx, home, recorded, until.UnixMilli(), kind, now); err != nil {
		return err
	}
	return e.deps.Store.NoteSeatRefused(ctx, st.Backend, recorded, until.UnixMilli())
}

// crashRest is why a model rests after a crash, or "" when it need not. A model that does not exist crashes every time,
// and so does a seat whose terminal is broken: without a rest it takes job after job and uses up what their tasks may fail.
func (e *Engine) crashRest(ctx context.Context, st model.Stage) string {
	if strings.Contains(st.RawOutput, modelMissingText) {
		return "model does not exist"
	}
	if _, seat := e.seatType(ctx, st); seat {
		return "its terminal failed a job"
	}
	return ""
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

func restReason(c store.Candidate, until time.Time, why string, set store.Settings) string {
	if why == store.RestUsedUp {
		return usedUpReason(c.Backend, set)
	}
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
