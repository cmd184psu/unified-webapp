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
// seat's home is not set to. A seat whose model cannot be read gets no job: it may cost the account three times as much.
func putOnModel(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) error {
	if req.Family == "" {
		return nil
	}
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return err
	}
	if entry, ok := approvedModelEntry(prof, req.Family); ok && shows(ModelBanner(screen), entry) {
		return nil
	}
	res, err := EnsureModel(ctx, m, prof.TmuxSession, prof, req.Family)
	if err != nil {
		return fmt.Errorf("the seat %s could not be put on %s: %w", prof.TmuxSession, req.Family, err)
	}
	tell(req, "seat.model", "the seat "+prof.TmuxSession+" was put on "+res.Banner)
	return nil
}

// modelScreen is what the seat shows. When that does not say which approved model it runs, the program draws its
// screen again first: a window that was opened on the seat may have cut off the line.
func modelScreen(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (string, error) {
	screen, err := m.Capture(ctx, session, 0)
	if err != nil || halted(prof, screen) != "" || modelMenuOpen(prof, screen) || ApprovedFamily(prof, ModelBanner(screen)) != "" {
		return screen, err
	}
	if err := mux.Redraw(ctx, m, session); err != nil {
		return screen, err
	}
	return m.Capture(ctx, session, 0)
}

func tell(req runner.Request, kind, text string) {
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: kind, Text: text})
	}
}
