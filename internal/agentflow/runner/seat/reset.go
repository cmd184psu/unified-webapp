package seat

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// IdleState reports whether screen is classified as idle for prof.
func IdleState(prof Profile, screen string) bool {
	return ReadScreenState(prof, screen) == ScreenStateIdle
}

// ContextUse extracts the seat's current context use from screen using prof's
// ContextUsePattern. It returns the parsed integer and true when the pattern
// matches and yields an integer.
func ContextUse(prof Profile, screen string) (int, bool) {
	if strings.TrimSpace(prof.ContextUsePattern) == "" {
		return 0, false
	}
	re, err := regexp.Compile(prof.ContextUsePattern)
	if err != nil {
		return 0, false
	}
	m := re.FindStringSubmatch(screen)
	if m == nil {
		return 0, false
	}
	candidate := ""
	if len(m) > 1 {
		for i := 1; i < len(m); i++ {
			if strings.TrimSpace(m[i]) != "" {
				candidate = m[i]
				break
			}
		}
	}
	if candidate == "" {
		candidate = m[0]
	}
	// Pull the first run of digits out of the captured text ("85%", "85").
	digits := ""
	for _, c := range candidate {
		if c >= '0' && c <= '9' {
			digits += string(c)
		} else if digits != "" {
			break
		}
	}
	if digits == "" {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ResetToIdle sends prof's ResetCommand to session only when the seat is idle,
// then waits for the seat to be idle again. When prof.ContextUseLimit is set,
// the reset happens only when the current context use is over that limit; an
// unset (zero) limit resets any idle seat.
func ResetToIdle(ctx context.Context, m mux.Multiplexer, session string, prof Profile) error {
	return resetToIdle(ctx, m, session, prof, false)
}

// resetToIdle is ResetToIdle with an explicit bypass for the ContextUseLimit
// gate. With bypassLimit true, any idle seat is reset regardless of context use.
func resetToIdle(ctx context.Context, m mux.Multiplexer, session string, prof Profile, bypassLimit bool) error {
	screen, err := m.Capture(ctx, session, 0)
	if err != nil {
		return err
	}
	if !IdleState(prof, screen) {
		return nil
	}
	needReset := true
	if !bypassLimit && prof.ContextUseLimit > 0 {
		if use, ok := ContextUse(prof, screen); ok {
			needReset = use > prof.ContextUseLimit
		}
	}
	if !needReset || strings.TrimSpace(prof.ResetCommand) == "" {
		return nil
	}
	if err := m.SendText(ctx, session, prof.ResetCommand); err != nil {
		return err
	}
	keys := prof.SubmitKeys
	if len(keys) == 0 {
		keys = []string{"Enter"}
	}
	if err := m.SendKeys(ctx, session, keys...); err != nil {
		return err
	}
	// Until the seat has acted on the reset its screen still looks idle; give it the settle time
	// before trusting the screen, or the task typed next arrives in the same chunk as the reset.
	settled := time.Now().Add(resetSettle)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		s, err := m.Capture(ctx, session, 0)
		if err != nil {
			return err
		}
		if time.Now().After(settled) && IdleState(prof, s) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// resetSettle is the least time ResetToIdle waits after sending the reset: Freebuff needs about a
// second to clear the chat, and a task typed sooner is read together with the reset.
var resetSettle = 1200 * time.Millisecond
