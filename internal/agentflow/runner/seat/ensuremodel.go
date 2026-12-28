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

// modelStepWait is how long a cursor key is given to move the menu's highlight.
var modelStepWait = 500 * time.Millisecond

// maxModelSteps bounds the cursor keys of one walk through the menu.
const maxModelSteps = 60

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
	screen, err := modelScreen(ctx, m, session, prof)
	if err != nil {
		return EnsureResult{}, err
	}
	if halted(prof, screen) != "" {
		return EnsureResult{}, ErrHalted
	}
	if !modelMenuOpen(prof, screen) && strings.Contains(ModelBanner(screen), target) {
		return EnsureResult{Banner: ModelBanner(screen)}, nil
	}
	return SelectModel(ctx, m, session, prof, family)
}

// SelectModel does the same without looking first which model the seat shows: it always opens the menu.
func SelectModel(ctx context.Context, m mux.Multiplexer, session string, prof Profile, family string) (res EnsureResult, err error) {
	target, ok := approvedModelEntry(prof, family)
	if !ok {
		return EnsureResult{}, ErrModelNotApproved
	}
	screen, err := modelScreen(ctx, m, session, prof)
	if err != nil {
		return EnsureResult{}, err
	}
	if halted(prof, screen) != "" {
		return EnsureResult{}, ErrHalted
	}

	// A switch that fails leaves no menu open. Nothing is typed at a halt text.
	defer func() {
		if err != nil && !errors.Is(err, ErrHalted) && !errors.Is(err, ErrModelNotInMenu) {
			closeShownMenu(context.WithoutCancel(ctx), m, session, prof)
		}
	}()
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

		// Step through the menu until the highlight starts with the target entry, going Down
		// first. A menu that wraps is walked in one direction: two full laps without the target
		// mean it is not there. One that stops at an end, or on a row that carries no marker,
		// stops moving the highlight, and the walk turns round.
		scr, hi, err := nextModelHighlight(ctx, m, session, prof, "")
		if err != nil {
			return res, err
		}
		key, steps, turns, laps, startEntry := "Down", 0, 0, 0, hi
		for {
			lastScreen = scr
			if halted(prof, scr) != "" {
				return res, ErrHalted
			}
			if hi != "" && strings.HasPrefix(hi, target) {
				break
			}
			if turns == 0 && steps > 0 && hi != "" && hi == startEntry {
				laps++
			}
			if laps >= 2 || turns >= 3 || steps >= maxModelSteps {
				if err := m.SendKeys(ctx, session, "Escape"); err != nil {
					return res, err
				}
				return res, ErrModelNotInMenu
			}
			if err := m.SendKeys(ctx, session, key); err != nil {
				return res, err
			}
			steps++
			next, nextHi, err := nextModelHighlight(ctx, m, session, prof, hi)
			if err != nil {
				return res, err
			}
			if nextHi == hi {
				turns++
				if key == "Down" {
					key = "Up"
				} else {
					key = "Down"
				}
			}
			scr, hi = next, nextHi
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
	// A menu left open would swallow the reset command.
	if closeModelMenu(ctx, m, session, prof) {
		if _, err := waitForModelClosed(ctx, m, session, prof); err != nil {
			return EnsureResult{}, err
		}
	}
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

// approvedModelEntry returns the approved menu entry text for family, that of its fast form for a fast seat.
func approvedModelEntry(prof Profile, family string) (string, bool) {
	for _, m := range ApprovedModels(prof) {
		if m.Family != family || strings.TrimSpace(m.Entry) == "" {
			continue
		}
		if prof.Fast && m.FastEntry != "" {
			return m.FastEntry, true
		}
		return m.Entry, true
	}
	return "", false
}

// modelMenuOpen reports whether the screen shows the model menu. The menu takes the place of the input box, and is
// taller than the program region: its title is far above the last lines, with the marked row somewhere below it.
func modelMenuOpen(prof Profile, screen string) bool {
	titles := modelMenuTexts(prof)
	if ProgramSays(prof, screen, programMessageLines, titles) {
		return true
	}
	if ProgramRegion(prof, screen, programMessageLines) == "" || atPrompt(prof, screen) {
		return false
	}
	for _, title := range titles {
		at := strings.LastIndex(screen, title)
		if title != "" && at >= 0 && modelHighlight(prof, screen[at:]) != "" {
			return true
		}
	}
	return false
}

// modelMenuShown reports whether a menu that was open is still on the screen. Freebuff marks no row while its
// "Show fewer" row is chosen, so then only the title tells. Text of a chat can hold the title too: use this only
// for a menu that AF has opened itself.
func modelMenuShown(prof Profile, screen string) bool {
	if modelMenuOpen(prof, screen) {
		return true
	}
	if atPrompt(prof, screen) {
		return false
	}
	for _, title := range modelMenuTexts(prof) {
		if title != "" && strings.Contains(screen, title) {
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

// nextModelHighlight returns the screen once a highlighted entry other than before shows in two
// consecutive captures. When none does within modelStepWait it returns the screen as it is, with
// the highlight it holds, which may be before again or "".
func nextModelHighlight(ctx context.Context, m mux.Multiplexer, session string, prof Profile, before string) (string, string, error) {
	deadline := time.Now().Add(modelStepWait)
	prev := ""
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
		if !modelMenuShown(prof, screen) {
			return screen, "", ErrSeatUnresponsive
		}
		hi := modelHighlight(prof, screen)
		if hi != "" && hi != before && hi == prev {
			return screen, hi, nil
		}
		prev = hi
		if !time.Now().Before(deadline) {
			return screen, hi, nil
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(modelPoll):
		}
	}
}

// closeModelMenu sends Escape when the model menu is on screen and no halt text is, and
// reports whether it did.
func closeModelMenu(ctx context.Context, m mux.Multiplexer, session string, prof Profile) bool {
	screen, err := m.Capture(ctx, session, 0)
	if err != nil || halted(prof, screen) != "" || !modelMenuOpen(prof, screen) {
		return false
	}
	return m.SendKeys(ctx, session, "Escape") == nil
}

// closeShownMenu closes the menu that a failed switch left, also when no row is marked.
func closeShownMenu(ctx context.Context, m mux.Multiplexer, session string, prof Profile) {
	screen, err := m.Capture(ctx, session, 0)
	if err == nil && halted(prof, screen) == "" && modelMenuShown(prof, screen) {
		_ = m.SendKeys(ctx, session, "Escape")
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
