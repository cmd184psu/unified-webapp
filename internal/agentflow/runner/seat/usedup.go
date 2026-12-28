package seat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// defaultUsedUpTexts is what a profile without UsedUpTexts treats as "the account has too little left for the model".
var defaultUsedUpTexts = []string{"Not enough hours for"}

// keyClearMessage clears a typed message that was not sent. At an empty prompt it would end the program when pressed twice.
const keyClearMessage = "C-c"

// maxKeysToPrompt is how many keys are pressed at most to get back to an empty prompt.
const maxKeysToPrompt = 6

// usedUpText is the line on which the program says that the account has too little left to start, or "". Only the
// program region counts: the bottom of the screen while the seat is not working, never the chat above it.
func usedUpText(prof Profile, screen string) string {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return ""
	}
	region := ProgramRegion(prof, screen, 12)
	if region == "" {
		return ""
	}
	texts := prof.UsedUpTexts
	if len(texts) == 0 {
		texts = defaultUsedUpTexts
	}
	for _, line := range strings.Split(region, "\n") {
		for _, text := range texts {
			if text != "" && strings.Contains(line, text) {
				return strings.Trim(line, " │|")
			}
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
