package seat

import (
	"context"
	"errors"
)

// The external seats module (AF-13, the coordinator in agentflow) watches and nudges the seats
// the owner runs by hand with the same rules as a queue seat: these are those rules.

// ErrHalted is returned by Nudge when the screen shows a halt text: nothing was typed.
var ErrHalted = errHalted

// NudgeResult says what a nudge actually delivered. Typed is true once the
// nudge text reached the session; Submitted is true once the first Enter was
// pressed. A later failure can therefore be reported as uncertain rather than
// as a request that never arrived.
type NudgeResult struct {
	Typed     bool
	Submitted bool
}

// StillView is the screen as silence detection compares it: without the profile's quiet lines.
func StillView(prof Profile, screen string) string { return stillView(prof, screen) }

// Halted returns the profile's halt text the screen shows, or "".
func Halted(prof Profile, screen string) string { return halted(prof, screen) }

// Nudge types the profile's nudge text into session, then Enter, waits, and presses Enter
// again, unless a halt text shows (ErrHalted). It never starts or kills the session.
func (a *Adapter) Nudge(ctx context.Context, session string, prof Profile) error {
	_, err := a.NudgeResult(ctx, session, prof)
	return err
}

// NudgeResult is Nudge with the point it reached: typed means the text reached
// the session, submitted means the first Enter was pressed. It never starts or
// kills the session and presses no key while a halt text shows.
func (a *Adapter) NudgeResult(ctx context.Context, session string, prof Profile) (NudgeResult, error) {
	if a.Mux == nil {
		return NudgeResult{}, errors.New("seat: no terminal multiplexer")
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return NudgeResult{}, err
	}
	return a.nudgeResult(ctx, m, session, prof)
}

// Capture returns the session's screen (the last lines lines).
func (a *Adapter) Capture(ctx context.Context, session string, lines int) (string, error) {
	if a.Mux == nil {
		return "", errors.New("seat: no terminal multiplexer")
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return "", err
	}
	return m.Capture(ctx, session, lines)
}

// Profiles returns the configured profiles by name (built-in ones included).
func (a *Adapter) ProfileNamed(ctx context.Context, name string) (Profile, error) {
	return a.profile(ctx, name)
}
