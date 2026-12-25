package seat

import (
	"context"
	"regexp"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// resetsIn finds how long an account waits for new hours, as in "FREE · 0:44/30:00 hours daily · resets in 12h 4m".
var resetsIn = regexp.MustCompile(`resets in ((?:\d+ ?[hms] ?)+)`)

// resetTime reads from a screen when the account has hours again.
func resetTime(screen string, now time.Time) (time.Time, bool) {
	m := resetsIn.FindStringSubmatch(screen)
	if m == nil {
		return time.Time{}, false
	}
	wait, err := time.ParseDuration(strings.ReplaceAll(m[1], " ", ""))
	if err != nil {
		return time.Time{}, false
	}
	return now.Add(wait), true
}

// hoursReset looks up in the model menu when the account of a used-up seat has hours again. The menu is walked,
// since the line stands between the models, and nothing is chosen in it.
func hoursReset(ctx context.Context, m mux.Multiplexer, session string, prof Profile, now time.Time) (time.Time, bool) {
	if m.SendText(ctx, session, modelCommand(prof)) != nil || m.SendKeys(ctx, session, "Enter") != nil {
		return time.Time{}, false
	}
	defer leaveModelMenu(ctx, m, session, prof)
	screen, err := waitForModelMenu(ctx, m, session, prof)
	entry := ""
	for range maxModelSteps {
		if err != nil || halted(prof, screen) != "" {
			return time.Time{}, false
		}
		if at, ok := resetTime(screen, now); ok {
			return at, true
		}
		if m.SendKeys(ctx, session, "Down") != nil {
			return time.Time{}, false
		}
		screen, entry, err = nextModelHighlight(ctx, m, session, prof, entry)
	}
	return time.Time{}, false
}

func leaveModelMenu(ctx context.Context, m mux.Multiplexer, session string, prof Profile) {
	if closeModelMenu(ctx, m, session, prof) {
		_, _ = waitForModelClosed(ctx, m, session, prof)
	}
}
