package seat

import (
	"context"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// claimForJob makes an idle seat ready for a new job (H6): a fresh session first, then the model the job
// was given to. It says whether the session was reset, and gives an error when the seat runs another model
// and cannot be put on the right one: such a seat must not get the job.
func claimForJob(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) (reset bool, err error) {
	// The ContextUseLimit counts only between messages; a new job always gets a new session.
	if err := resetToIdle(ctx, m, prof.TmuxSession, prof, true); err != nil {
		return false, err
	}
	return true, putOnModel(ctx, m, prof, req)
}

// putOnModel switches the seat when its banner names another model than the job's, or the form of it that the
// seat's home is not set to. A screen without a
// banner says nothing about the model: the job goes on and the stage's log says so.
func putOnModel(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) error {
	if req.Family == "" {
		return nil
	}
	screen, err := m.Capture(ctx, prof.TmuxSession, 0)
	if err != nil {
		return err
	}
	banner := ModelBanner(screen)
	if banner == "" {
		tell(req, "seat.model_unknown", "the seat "+prof.TmuxSession+" does not show which model it runs")
		return nil
	}
	if entry, ok := approvedModelEntry(prof, req.Family); ok && shows(banner, entry) {
		return nil
	}
	res, err := EnsureModel(ctx, m, prof.TmuxSession, prof, req.Family)
	if err != nil {
		return fmt.Errorf("the seat %s could not be put on %s: %w", prof.TmuxSession, req.Family, err)
	}
	tell(req, "seat.model", "the seat "+prof.TmuxSession+" was put on "+res.Banner)
	return nil
}

func tell(req runner.Request, kind, text string) {
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: kind, Text: text})
	}
}
