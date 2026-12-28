package seat

import (
	"context"
	"regexp"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// Grok checks its own commands. One that it finds doubtful it does not run, and asks. AF always says no: nobody watches
// a seat, and what a job needs is allowed without a question.

// maxPermissionsRefused is how often a job is told to go on without a command before the seat is given up.
const maxPermissionsRefused = 5

const goOnWithoutCommand = "That command is not allowed here. Go on with the task in another way, and write the result file as the task says."

// rejectPermissionRE finds the answer "No" and its number, which differs from question to question.
var rejectPermissionRE = regexp.MustCompile(`(?m)^\W*(\d) \(.\) No, reject`)

// permissionNo is the key that says no to a question of Grok about a command or a file, empty when it asks nothing. The
// key answers at once, with no Enter.
func permissionNo(prof Profile, screen string) string {
	if !isGrokProfile(prof) {
		return ""
	}
	if found := rejectPermissionRE.FindStringSubmatch(lastLines(screen, grokMessageLines)); found != nil {
		return found[1]
	}
	return ""
}

// asksPermission says that Grok waits for an answer.
func asksPermission(prof Profile, screen string) bool { return permissionNo(prof, screen) != "" }

// refusePermission rejects the command, which ends Grok's turn, and has it go on with the task.
func refusePermission(ctx context.Context, m mux.Multiplexer, session string, prof Profile) error {
	screen, err := m.Capture(ctx, session, 0)
	no := permissionNo(prof, screen)
	if err != nil || no == "" {
		return err
	}
	if err := m.SendText(ctx, session, no); err != nil {
		return err
	}
	if ready, err := waitForPrompt(ctx, m, session, prof); err != nil || !ready {
		return err // still busy or asking: the next look at the seat decides
	}
	if err := m.SendText(ctx, session, goOnWithoutCommand); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond) // a key in the same burst as a paste can get lost
	return m.SendKeys(ctx, session, "Enter")
}

// waitForPrompt waits a while until the seat takes text again, and says whether it does.
func waitForPrompt(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (bool, error) {
	for deadline := time.Now().Add(defaultModelWait); time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(modelPoll):
		}
		if screen, err := m.Capture(ctx, session, 0); err != nil || resetReady(prof, screen) {
			return err == nil, err
		}
	}
	return false, nil
}

// stopKey is the key that ends what the seat's program is doing. Escape would only take Grok out of its input box.
func stopKey(prof Profile) string {
	if isGrokProfile(prof) {
		return "C-c"
	}
	return "Escape"
}
