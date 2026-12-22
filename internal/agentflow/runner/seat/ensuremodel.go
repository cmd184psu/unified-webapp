package seat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// EnsureResult reports what EnsureModel did.
type EnsureResult struct {
	// Banner is the seat's banner text when EnsureModel returned.
	Banner string
	// Steps is the number of Down key presses sent to reach the target entry.
	Steps int
	// Attempts is the number of menu attempts made; 0 when the seat was already on the target.
	Attempts int
}

// Errors returned by EnsureModel.
var (
	// ErrModelNotApproved: the family is not in the profile's approved models; nothing was sent.
	ErrModelNotApproved = errors.New("seat: model family is not approved")
	// ErrModelUnconfirmed: after 3 attempts the banner did not name the selected entry; it wraps the last screen.
	ErrModelUnconfirmed = errors.New("seat: model selection was not confirmed")
	// ErrModelNotInMenu: two full laps of the menu never highlighted the target; the menu was closed with Escape.
	ErrModelNotInMenu = errors.New("seat: approved model is not in the menu")
	// ErrSeatUnresponsive: the model menu did not open within ModelWait; nothing more was sent.
	ErrSeatUnresponsive = errors.New("seat: the screen did not change in time")
)

// maxModelAttempts is how many times EnsureModel opens the menu and tries to select the target.
const maxModelAttempts = 3

// modelPoll is how long EnsureModel waits between screen captures while it waits for the screen to change.
const modelPoll = 10 * time.Millisecond

// EnsureModel selects the approved model of family on the seat's model menu. It sends nothing
// when the family is not approved (ErrModelNotApproved), when the banner already names the
// entry, or when a halt text shows (ErrHalted). Otherwise it opens the menu, steps Down until
// the highlighted entry starts with the approved entry, presses Enter only on that entry, and
// confirms the banner names it.
func EnsureModel(ctx context.Context, m mux.Multiplexer, session string, prof Profile, family string) (EnsureResult, error) {
	target, ok := approvedModelEntry(prof, family)
	if !ok {
		return EnsureResult{}, ErrModelNotApproved
	}
	screen, err := m.Capture(ctx, session, 0)
	if err != nil {
		return EnsureResult{}, err
	}
	if halted(prof, screen) != "" {
		return EnsureResult{}, ErrHalted
	}
	if !modelMenuOpen(prof, screen) && strings.Contains(ModelBanner(screen), target) {
		return EnsureResult{Banner: ModelBanner(screen)}, nil
	}

	res := EnsureResult{}
	lastScreen := screen
	for attempt := 1; attempt <= maxModelAttempts; attempt++ {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		res.Attempts = attempt
		screen, err = m.Capture(ctx, session, 0)
		if err != nil {
			return res, err
		}
		if halted(prof, screen) != "" {
			return res, ErrHalted
		}
		if !modelMenuOpen(prof, screen) {
			if err := m.SendText(ctx, session, modelCommand(prof)); err != nil {
				return res, err
			}
			if err := m.SendKeys(ctx, session, "Enter"); err != nil {
				return res, err
			}
			screen, err = waitForModelMenu(ctx, m, session, prof)
			if err != nil {
				return res, err
			}
			lastScreen = screen
		}

		// Step Down until the settled highlight starts with the target entry. Two full laps
		// without the target mean it is not in the menu.
		steps := 0
		startEntry := ""
		laps := 0
		for {
			scr, hi, err := settledModelHighlight(ctx, m, session, prof)
			if err != nil {
				return res, err
			}
			lastScreen = scr
			if halted(prof, scr) != "" {
				return res, ErrHalted
			}
			if startEntry == "" {
				startEntry = hi
			} else if steps > 0 && hi == startEntry {
				laps++
				if laps >= 2 {
					if err := m.SendKeys(ctx, session, "Escape"); err != nil {
						return res, err
					}
					return res, ErrModelNotInMenu
				}
			}
			if strings.HasPrefix(hi, target) {
				break
			}
			if err := m.SendKeys(ctx, session, "Down"); err != nil {
				return res, err
			}
			steps++
		}
		res.Steps += steps

		if err := m.SendKeys(ctx, session, "Enter"); err != nil {
			return res, err
		}
		screen, err = waitForModelClosed(ctx, m, session, prof)
		if err != nil {
			return res, err
		}
		lastScreen = screen
		// A screen that still shows the menu has no confirmed banner: the selecting
		// Enter may have been dropped. Treat it as unconfirmed and retry.
		banner := ""
		if !modelMenuOpen(prof, screen) {
			banner = ModelBanner(screen)
		}
		res.Banner = banner
		if strings.Contains(banner, target) {
			return res, nil
		}
		// Not confirmed: close the menu if it is still open, then try again.
		if modelMenuOpen(prof, screen) {
			if err := m.SendKeys(ctx, session, "Escape"); err != nil {
				return res, err
			}
		}
	}
	return res, fmt.Errorf("%w: %s", ErrModelUnconfirmed, lastScreen)
}

// ClaimSeat resets the seat to idle and then selects the approved model of family. The reset
// command always goes first, even when the profile's ContextUseLimit would skip it; an error
// from either step is returned as is.
func ClaimSeat(ctx context.Context, m mux.Multiplexer, session string, prof Profile, family string) (EnsureResult, error) {
	if err := resetToIdle(ctx, m, session, prof, true); err != nil {
		return EnsureResult{}, err
	}
	return EnsureModel(ctx, m, session, prof, family)
}

// ApprovedModels is the profile's approved models. A stored per-seat profile has none of its
// own, so it falls back to the built-in freebuff list.
func ApprovedModels(prof Profile) []ApprovedModel {
	if len(prof.Models) > 0 {
		return prof.Models
	}
	return Freebuff().Models
}

// approvedModelEntry returns the approved menu entry text for family.
func approvedModelEntry(prof Profile, family string) (string, bool) {
	for _, m := range ApprovedModels(prof) {
		if m.Family == family && strings.TrimSpace(m.Entry) != "" {
			return m.Entry, true
		}
	}
	return "", false
}

// modelMenuOpen reports whether the screen shows the model menu.
func modelMenuOpen(prof Profile, screen string) bool {
	for _, t := range modelMenuTexts(prof) {
		if t != "" && strings.Contains(screen, t) {
			return true
		}
	}
	return false
}

// modelHighlight is the entry on the line marked with the profile's model cursor, or "".
func modelHighlight(prof Profile, screen string) string {
	cursor := modelCursor(prof)
	for _, line := range strings.Split(screen, "\n") {
		i := strings.Index(line, cursor)
		if i < 0 {
			continue
		}
		rest := strings.TrimSpace(line[i+len(cursor):])
		rest = strings.TrimRight(rest, "│ ")
		rest = strings.TrimSpace(rest)
		if rest != "" {
			return rest
		}
	}
	return ""
}

// waitForModelMenu waits until the model menu shows on the screen, up to ModelWait.
func waitForModelMenu(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (string, error) {
	deadline := time.Now().Add(modelWait(prof))
	for {
		screen, err := m.Capture(ctx, session, 0)
		if err != nil {
			return "", err
		}
		if halted(prof, screen) != "" {
			return "", ErrHalted
		}
		if modelMenuOpen(prof, screen) {
			return screen, nil
		}
		if !time.Now().Before(deadline) {
			return "", ErrSeatUnresponsive
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(modelPoll):
		}
	}
}

// settledModelHighlight reads the highlighted entry from a settled screen: the same
// non-empty highlighted entry in two consecutive captures.
func settledModelHighlight(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (string, string, error) {
	prev := ""
	prevSet := false
	for {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		screen, err := m.Capture(ctx, session, 0)
		if err != nil {
			return "", "", err
		}
		if halted(prof, screen) != "" {
			return screen, "", nil
		}
		if !modelMenuOpen(prof, screen) {
			return screen, "", ErrSeatUnresponsive
		}
		hi := modelHighlight(prof, screen)
		if hi != "" {
			if prevSet && hi == prev {
				return screen, hi, nil
			}
			prev, prevSet = hi, true
		} else {
			prevSet = false
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(modelPoll):
		}
	}
}

// waitForModelClosed waits until the model menu is closed and its screen settles, up to
// ModelWait. If the menu is still open when ModelWait passes, it returns that screen so the
// caller can treat the attempt as unconfirmed and retry.
func waitForModelClosed(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (string, error) {
	deadline := time.Now().Add(modelWait(prof))
	prev := ""
	prevSet := false
	last := ""
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		screen, err := m.Capture(ctx, session, 0)
		if err != nil {
			return "", err
		}
		last = screen
		if halted(prof, screen) != "" {
			return "", ErrHalted
		}
		if !modelMenuOpen(prof, screen) {
			if prevSet && screen == prev {
				return screen, nil
			}
			prev, prevSet = screen, true
		} else {
			prevSet = false
		}
		if !time.Now().Before(deadline) {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(modelPoll):
		}
	}
}
