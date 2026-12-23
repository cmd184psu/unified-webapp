package seat

import (
	"context"
	"errors"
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

// atPrompt reports whether the input prompt shows at the bottom of the screen and the seat is not
// working there. The chat history above can hold any word ("error", "refused", "login", "ad"), so
// it says nothing about the seat's state now; only the bottom of the screen does.
func atPrompt(prof Profile, screen string) bool {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return false
	}
	tail := lastLines(screen, 12)
	if ReadScreenState(prof, tail) == ScreenStateWorking {
		return false
	}
	for _, t := range prof.ScreenTexts[ScreenStateIdle] {
		if t != "" && strings.Contains(tail, t) {
			return true
		}
	}
	return false
}

// resetReady reports whether a seat may be reset with the reset command: it is idle, or its prompt
// shows at the bottom of the screen whatever the history above says.
func resetReady(prof Profile, screen string) bool {
	return IdleState(prof, screen) || atPrompt(prof, screen)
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
	if !resetReady(prof, screen) {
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
		if time.Now().After(settled) && resetReady(prof, s) {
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

// maxEndedRestarts is how many times one stage restarts an ended session before the seat is blocked.
const maxEndedRestarts = 5

// defaultEndedTexts is what a profile without SessionEndedTexts treats as "the session ended": a stored
// per-seat profile carries none, and without this the recovery never ran on a real seat.
var defaultEndedTexts = []string{"free session ended"}

// endedCount is how many lines of the screen carry one of the profile's session-ended texts.
func endedCount(prof Profile, screen string) int {
	texts := prof.SessionEndedTexts
	if len(texts) == 0 {
		texts = defaultEndedTexts
	}
	n := 0
	for _, line := range normalizedLines(screen) {
		for _, text := range texts {
			if text != "" && lineContains([]string{line}, normalizeScreen(text)) {
				n++
				break
			}
		}
	}
	return n
}

// restartEndedSession starts a new session in a seat whose session ended (the reset command and two
// Enters, which is what the program wants) and, once it is settled, submits the stage again with the
// ordinary queue nudge.
//
// It returns the number of session-ended lines on the screen once the new session has settled and before
// the stage is given again: the caller's baseline. Lines that survive in the scrollback are in it; an
// ended line that shows up after the nudge, even at once, is a new one.
func (a *Adapter) restartEndedSession(ctx context.Context, m mux.Multiplexer, session string, prof Profile, stage int64, result string) (int, error) {
	if strings.TrimSpace(prof.ResetCommand) == "" {
		return 0, errors.New("seat: the profile has no reset command to start a new session")
	}
	shown := 0 // ended lines on the visible screen before the reset
	if s, err := m.Capture(ctx, session, 0); err == nil {
		shown = endedCount(prof, s)
	}
	if err := m.SendText(ctx, session, prof.ResetCommand); err != nil {
		return 0, err
	}
	if err := m.SendKeys(ctx, session, "Enter", "Enter"); err != nil {
		return 0, err
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(resetSettle):
	}
	// Freebuff can take seconds to redraw under load, and a line typed before it has is lost. The stage
	// has used its nudge by now, so nothing would send it again before the idle limit. Wait until the
	// ended text has left the visible screen and the prompt is back, for as long as the profile waits
	// for a screen to change; if it never leaves, go on as before.
	if shown > 0 {
		deadline := time.Now().Add(modelWait(prof))
		for {
			s, err := m.Capture(ctx, session, 0)
			if err == nil && endedCount(prof, s) == 0 && resetReady(prof, s) {
				break
			}
			if !time.Now().Before(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(modelPoll):
			}
		}
	}
	base := 0
	if s, err := m.Capture(ctx, session, 200); err == nil {
		base = endedCount(prof, s)
	}
	if err := a.nudge(ctx, m, session, nudgeWithResult(a.queueNudge(prof, stage, 0, session), result)); err != nil {
		return base, err
	}
	a.noteNudge(session)
	return base, nil
}

// defaultRetryTexts is what a profile without RetryTexts treats as "press Enter to retry".
var defaultRetryTexts = []string{"This session was released"}

// retryShown reports whether the screen asks for an Enter to start the program again. It is
// never true while a halt text or the in-use-elsewhere prompt shows: Enter there would take over
// the owner's own session (UNIFIED-205).
func retryShown(prof Profile, screen string) bool {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return false
	}
	texts := prof.RetryTexts
	if len(texts) == 0 {
		texts = defaultRetryTexts
	}
	for _, t := range texts {
		if t != "" && strings.Contains(screen, t) {
			return true
		}
	}
	return false
}

// defaultRecoverTexts is what a profile without RecoverTexts treats as "send a message to recover".
var defaultRecoverTexts = []string{"session ended before this request"}

// defaultRecoverMessage is what a profile without RecoverMessage sends to recover: the owner's own fix
// for Freebuff's "Your session ended before this request started" error. The seat keeps its context.
const defaultRecoverMessage = "continue"

// recoverCount is how many lines of the screen carry one of the profile's recover texts. It is 0
// while a halt text or the in-use-elsewhere prompt shows: nothing may be typed there.
func recoverCount(prof Profile, screen string) int {
	if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return 0
	}
	texts := prof.RecoverTexts
	if len(texts) == 0 {
		texts = defaultRecoverTexts
	}
	n := 0
	for _, line := range normalizedLines(screen) {
		for _, text := range texts {
			if text != "" && lineContains([]string{line}, normalizeScreen(text)) {
				n++
				break
			}
		}
	}
	return n
}

// recoverSession sends the recover message to a seat that refused the last message. The job it was
// working on carries on; unlike restartEndedSession there is no /new and no resubmitted stage.
func (a *Adapter) recoverSession(ctx context.Context, m mux.Multiplexer, session string, prof Profile) error {
	p := prof
	p.NudgeText = strings.TrimSpace(prof.RecoverMessage)
	if p.NudgeText == "" {
		p.NudgeText = defaultRecoverMessage
	}
	if err := a.nudge(ctx, m, session, p); err != nil {
		return err
	}
	a.noteNudge(session)
	return nil
}

// retryReleasedSession presses Enter once on a seat that waits to retry. The Enter may be all the
// seat needs: it can resend the message it already has and start working on its own. So after the
// Enter the screen is watched before anything is typed. A seat that reads as working gets no
// further input; one that comes back idle is given the stage once, as before.
func (a *Adapter) retryReleasedSession(ctx context.Context, m mux.Multiplexer, session string, prof Profile, stage int64, result string) error {
	if err := m.SendKeys(ctx, session, "Enter"); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * resetSettle); time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * modelPoll):
		}
		if s, err := m.Capture(ctx, session, 200); err == nil && ReadScreenState(prof, s) == ScreenStateWorking {
			return nil
		}
	}
	if err := a.nudge(ctx, m, session, nudgeWithResult(a.queueNudge(prof, stage, 0, session), result)); err != nil {
		return err
	}
	a.noteNudge(session)
	return nil
}
