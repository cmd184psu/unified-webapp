package seat

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// claimForJob makes an idle seat ready for a new job, in this order (H6): /model puts it on its own model, then /new
// gives it a clean session. Both are done for every job, whatever the screen shows. A session that has ended takes no
// command but /new, so it gets that first. touched says that something was typed; with an error the seat must not get
// the job.
func claimForJob(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) (touched bool, err error) {
	screen, err := m.Capture(ctx, prof.TmuxSession, 0)
	if err != nil {
		return false, err
	}
	if sessionEnded(prof, screen) {
		if err := resetToIdle(ctx, m, prof.TmuxSession, prof, true); err != nil {
			return true, err
		}
	}
	family := jobFamily(prof, req)
	if err := putOnModel(ctx, m, prof, req, family); err != nil {
		return true, err
	}
	if err := resetToIdle(ctx, m, prof.TmuxSession, prof, true); err != nil {
		return true, err
	}
	return true, checkModel(ctx, m, prof, family)
}

// jobFamily is the model family a job needs from its seat, empty when it does not matter. Grok has only one.
func jobFamily(prof Profile, req runner.Request) string {
	if isGrokProfile(prof) {
		return ""
	}
	if req.Family == "" && strings.TrimSpace(req.SeatModel) != "" {
		return store.SeatModelFamily(req.SeatModel)
	}
	return req.Family
}

// putOnModel chooses the seat's model on its menu, in the form of it that its home is set to.
func putOnModel(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request, family string) error {
	if family == "" {
		return nil
	}
	res, err := SelectModel(ctx, m, prof.TmuxSession, prof, family)
	if err != nil {
		return fmt.Errorf("the seat %s could not be put on %s: %w", prof.TmuxSession, family, err)
	}
	tell(req, "seat.model", "the seat "+prof.TmuxSession+" was put on "+res.Banner)
	return nil
}

// checkModel reads the screen once more: a seat whose model is not the job's, or cannot be read, gets no job. It may
// cost the account three times as much.
func checkModel(ctx context.Context, m mux.Multiplexer, prof Profile, family string) error {
	entry, ok := approvedModelEntry(prof, family)
	if !ok {
		return nil
	}
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return err
	}
	if banner := ModelBanner(screen); !shows(banner, entry) {
		return fmt.Errorf("the seat %s shows %q after /new, not %s", prof.TmuxSession, banner, entry)
	}
	return nil
}

// RecordClaimedModel records on the adapter's store the banner model the claimed seat runs, when the
// adapter has a store and the seat shows a banner. A caller invokes it after a successful claimForJob.
func (a *Adapter) RecordClaimedModel(ctx context.Context, req runner.Request) error {
	if a == nil || a.Store == nil || strings.TrimSpace(req.Backend.Name) == "" || a.Mux == nil {
		return nil
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return err
	}
	_, prof, err := a.profileForReq(ctx, req)
	if err != nil {
		return err
	}
	if prof.TmuxSession == "" {
		return nil
	}
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return err
	}
	banner := store.BannerModelName(ModelBanner(screen))
	if banner == "" {
		return nil
	}
	return a.Store.SetSeatLastModel(ctx, req.Backend.Name, banner)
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
