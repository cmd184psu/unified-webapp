package seat

import (
	"context"
	"path/filepath"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// How long a Grok home rests. Grok does not say when an account has usage again, so AF tries once an hour.
const (
	grokReasonOutOfUsage = "out of usage"
	grokReasonFailed     = "failed"
	grokFailureRest      = 30 * time.Minute
	grokOutOfUsageRest   = time.Hour
)

// The offer to upgrade that a used-up Grok shows over its prompt, and the key that takes it away.
const (
	grokOfferOpen   = "Shift+x:dismiss"
	keyDismissOffer = "X"
)

// grokMessageLines is how far above the bottom a message of Grok can stand: its input box, its key line and its notice
// about training data take ten lines.
const grokMessageLines = 24

// Grok is the built-in profile: the Grok CLI, given the network. Its texts are those of Grok Build 1.0.116. One sign-in
// runs several sessions at once, so there is no in-use text, and it offers one model, so none is chosen.
func Grok() Profile {
	return Profile{
		Command:      []string{"grok"},
		StartupWait:  Duration(60 * time.Second),
		ReadyText:    "│ ❯",
		SubmitKeys:   []string{"Enter"},
		Net:          true,
		Env:          map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"},
		ConfigDir:    "~/.grok",
		CopyFiles:    []string{"auth.json"},
		LinkFiles:    []string{"bin/grok"},
		HideDirs:     []string{"~/.grok"},
		ResetCommand: "/new",
		Idle:         Duration(5 * time.Minute),
		UsedUpTexts: []string{
			"free Grok Build usage limit", "You hit your free usage limit", "You hit your weekly limit",
			"hit the credit limit", "hit your spending cap", "run out of credits",
		},
		ScreenTexts: map[ScreenState][]string{
			ScreenStateIdle:       {"│ ❯"},
			ScreenStateWorking:    {"Ctrl+c:cancel"}, // the key line, only while it works
			ScreenStateNeedsLogin: {"Sign in to Grok"},
		},
	}
}

// isGrokProfile reports whether the resolved profile runs the grok program.
func isGrokProfile(prof Profile) bool {
	return len(prof.Command) > 0 && filepath.Base(prof.Command[0]) == "grok"
}

// messageLines is how many lines at the bottom of the screen can hold a message of the program itself.
func messageLines(prof Profile) int {
	if isGrokProfile(prof) {
		return grokMessageLines
	}
	return programMessageLines
}

// restHome rests the whole home: through RestHome when set, otherwise through the store for
// the current backend and model.
func (a *Adapter) restHome(ctx context.Context, prof Profile, req runner.Request, reason string, until time.Time) {
	if a.RestHome != nil {
		_ = a.RestHome(ctx, prof.Home, reason, until)
		return
	}
	if a.Store != nil {
		_, _ = a.Store.RestSeat(ctx, req.Backend.Name, req.Model, reason, 1, a.now(), until)
	}
}

// restUsedUpGrokHome rests the home of a Grok seat whose screen says that the account is out of usage. The limit is the
// account's, so the home rests on every computer. rested is set once that is done for this job.
func (a *Adapter) restUsedUpGrokHome(ctx context.Context, prof Profile, req runner.Request, screen string, rested *bool) {
	if *rested || usedUpText(prof, screen) == "" {
		return
	}
	*rested = true
	a.restHome(ctx, prof, req, grokReasonOutOfUsage, a.now().Add(grokOutOfUsageRest))
}
