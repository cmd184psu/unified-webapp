package seat

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// dailyLimitText is what Freebuff says when the account has used its free-model requests for the day.
const dailyLimitText = "You've reached the daily limit on free-model requests"

// seatRefusal is a refusal Freebuff shows: its kind ("hours" or "daily") and what it said.
type seatRefusal struct {
	Kind string
	Said string
}

// detectRefusal reads a refusal from Freebuff's own box or input area on the screen.
func detectRefusal(prof Profile, screen string) (seatRefusal, bool) {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return seatRefusal{}, false
	}
	if line := usedUpText(prof, screen); line != "" {
		return seatRefusal{Kind: store.RefusalHours, Said: line}, true
	}
	if line := freebuffMatchLine(prof, screen, dailyLimitText); line != "" {
		return seatRefusal{Kind: store.RefusalDailyLimit, Said: line}, true
	}
	if line := freebuffMatchLine(prof, screen, "reached the daily limit on free-model requests"); line != "" {
		return seatRefusal{Kind: store.RefusalDailyLimit, Said: line}, true
	}
	return seatRefusal{}, false
}

// usedupAboutReset matches "resets in about N hours" or "resets in about N minutes".
var usedupAboutResetRe = regexp.MustCompile(`resets in about (\d+)\s*(hours?|minutes?)`)

// usedupResetTime parses the time a daily refusal names on screen ("resets in about N hours" or minutes).
func usedupResetTime(screen string, now time.Time) (time.Time, bool) {
	m := usedupAboutResetRe.FindStringSubmatch(strings.ToLower(screen))
	if m == nil {
		return time.Time{}, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	if strings.HasPrefix(m[2], "h") {
		return now.Add(time.Duration(n) * time.Hour), true
	}
	return now.Add(time.Duration(n) * time.Minute), true
}

// refusalResetTime returns when the refusal's limit is over: the time its screen names, the model
// menu's reset time, or one hour from now when neither shows a time.
func refusalResetTime(ctx context.Context, m mux.Multiplexer, session string, prof Profile, screen string, ref seatRefusal, now time.Time) time.Time {
	if at, ok := resetTime(screen, now); ok {
		return at
	}
	if ref.Kind == store.RefusalHours {
		if at, ok := hoursReset(ctx, m, session, prof, now); ok {
			return at
		}
	}
	if at, ok := usedupResetTime(screen, now); ok {
		return at
	}
	return now.Add(time.Hour)
}

// refusalSeatModel returns the model the seat shows on its banner, or the best known name for it.
func (a *Adapter) refusalSeatModel(ctx context.Context, req runner.Request, screen string) string {
	if mdl := store.BannerModelName(ModelBanner(screen)); mdl != "" {
		return mdl
	}
	if strings.TrimSpace(req.SeatModel) != "" {
		return req.SeatModel
	}
	if a.Store != nil {
		var found string
		if stages, err := a.Store.OpenStages(ctx); err == nil {
			for _, st := range stages {
				if strings.TrimSpace(st.Backend) != strings.TrimSpace(req.Backend.Name) {
					continue
				}
				if strings.TrimSpace(st.Model) == "" {
					continue
				}
				if req.Job.Stage != 0 && st.ID == req.Job.Stage {
					return st.Model
				}
				if found == "" {
					found = st.Model
				}
			}
		}
		if found != "" {
			return found
		}
	}
	if store.IsApprovedSeatModel(req.Model) {
		return req.Model
	}
	if a.Store != nil && strings.TrimSpace(req.Backend.Name) != "" {
		if state, err := a.Store.GetSeatModelState(ctx, req.Backend.Name); err == nil && strings.TrimSpace(state.Model) != "" {
			return state.Model
		}
	}
	return strings.TrimSpace(req.Family)
}

// handleRefusal rests the seat until the refusal is over and gives the job back to the queue.
func (a *Adapter) handleRefusal(ctx context.Context, m mux.Multiplexer, req runner.Request, st queueState, prof Profile, screen string, ref seatRefusal) (runner.Result, error) {
	var err error
	if asksForAChoice(prof, screen) {
		err = backToPrompt(ctx, m, st.Session, prof)
	} else {
		err = clearMessage(ctx, m, st.Session, prof, screen)
	}
	if err != nil {
		traceNote(m, "back to the prompt: "+err.Error())
	}
	now := a.now()
	until := refusalResetTime(ctx, m, st.Session, prof, screen, ref, now)
	home := a.seatHome(ctx, req, prof)
	recorded := store.RefusedRecordModel(a.refusalSeatModel(ctx, req, screen), ref.Kind)
	if a.Store != nil && recorded != "" {
		_ = a.Store.NoteHomeUsedUp(ctx, home, recorded, until.UnixMilli(), ref.Kind, now)
		_ = a.Store.NoteSeatRefused(ctx, req.Backend.Name, recorded, until.UnixMilli())
	}
	st.Cancelled = true
	_ = writeQueueState(req.StageDir, st)
	if a.Board != nil {
		a.Board.Clear(req.Job.Stage)
	}
	return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrSeatBusy, Msg: fmt.Sprintf("%s: %s It resets %s", st.Session, ref.Said, until.UTC().Format(time.RFC3339))}
}

// defaultUsedUpTexts is what a profile without UsedUpTexts treats as "the account has too little left for the model".
var defaultUsedUpTexts = []string{"Not enough hours for"}

// keyClearMessage clears a typed message that was not sent. At an empty prompt it would end the program when pressed twice.
const keyClearMessage = "C-c"

// maxKeysToPrompt is how many keys are pressed at most to get back to an empty prompt.
const maxKeysToPrompt = 6

// usedUpText is the line on which the program says that the account has too little left to start, or "".
func usedUpText(prof Profile, screen string) string {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return ""
	}
	texts := prof.UsedUpTexts
	if len(texts) == 0 {
		texts = defaultUsedUpTexts
	}
	for _, text := range texts {
		if text == "" {
			continue
		}
		if line := freebuffMatchLine(prof, screen, text); line != "" {
			return strings.Trim(line, " │|")
		}
	}
	return ""
}

// asksForAChoice reports whether the program waits for a choice about the model. An Enter would choose something.
func asksForAChoice(prof Profile, screen string) bool {
	return usedUpText(prof, screen) != "" || modelMenuOpen(prof, screen)
}

// backToPrompt closes what the program shows over its prompt and clears the message that was not sent, so that the
// next task finds an empty prompt.
func backToPrompt(ctx context.Context, m mux.Multiplexer, session string, prof Profile) error {
	for range maxKeysToPrompt {
		screen, err := m.Capture(ctx, session, 0)
		if err != nil {
			return err
		}
		if halted(prof, screen) != "" || inUseHalt(prof, screen) {
			return errHalted
		}
		if !asksForAChoice(prof, screen) {
			return clearMessage(ctx, m, session, prof, screen)
		}
		if err := m.SendKeys(ctx, session, "Escape"); err != nil {
			return err
		}
		if err := waitForChange(ctx, m, session, screen, modelWait(prof)); err != nil {
			return err
		}
	}
	return fmt.Errorf("seat: %s did not get back to its prompt", session)
}

// waitForChange waits until the screen shows something else than before, or until the time is over.
func waitForChange(ctx context.Context, m mux.Multiplexer, session, before string, atMost time.Duration) error {
	for deadline := time.Now().Add(atMost); time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(modelPoll):
		}
		if screen, err := m.Capture(ctx, session, 0); err != nil || screen != before {
			return err
		}
	}
	return nil
}

// clearMessage clears the prompt, unless the screen shows that it is empty or the profile cannot tell.
func clearMessage(ctx context.Context, m mux.Multiplexer, session string, prof Profile, screen string) error {
	if len(prof.ScreenTexts[ScreenStateIdle]) == 0 || atPrompt(prof, screen) {
		return nil
	}
	return m.SendKeys(ctx, session, keyClearMessage)
}

// notTaken ends a stage that the seat's program did not take because it wants a choice about the model. A used-up
// account rests, and either way the stage goes to another seat.
func (a *Adapter) notTaken(ctx context.Context, m mux.Multiplexer, req runner.Request, st queueState, prof Profile, said string) (runner.Result, error) {
	if err := backToPrompt(ctx, m, st.Session, prof); err != nil {
		traceNote(m, "back to the prompt: "+err.Error())
	}
	st.Cancelled = true
	_ = writeQueueState(req.StageDir, st)
	if said == "" {
		return gaveUp("seat %s showed its model menu and did not take the task", st.Session)
	}
	msg := st.Session + ": " + said
	if at, ok := hoursReset(ctx, m, st.Session, prof, a.now()); ok {
		msg += " It resets " + at.UTC().Format(time.RFC3339)
	}
	return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrUsageTapped, Msg: msg}
}
