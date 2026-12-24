package seat

import (
	"context"
	"errors"
)

// SetModel claims the seat's session for family: it resets the seat to idle and then selects
// the approved model of family on the /model menu (ClaimSeat). Nothing is typed while a halt
// text shows (ErrHalted), for an unapproved family (ErrModelNotApproved), or when the banner
// already names the approved entry.
func (a *Adapter) SetModel(ctx context.Context, session string, prof Profile, family string) (EnsureResult, error) {
	if a.Mux == nil {
		return EnsureResult{}, errors.New("seat: no terminal multiplexer")
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return EnsureResult{}, err
	}
	return ClaimSeat(ctx, m, session, prof, family)
}

// CurrentModel reads the session's screen only (it types nothing) and returns the banner text
// and the approved family whose entry the banner names, or "" when there is none.
func (a *Adapter) CurrentModel(ctx context.Context, session string, prof Profile) (banner, family string, err error) {
	screen, err := a.Capture(ctx, session, 0)
	if err != nil {
		return "", "", err
	}
	banner = ModelBanner(screen)
	return banner, ApprovedFamily(prof, banner), nil
}
