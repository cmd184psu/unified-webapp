package seat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// remind answers a seat that took its task and stopped with no result, which is mostly a question ("tell me if
// you want me to run the task"). Nobody reads the screen, so the answer is always to go on.
func (a *Adapter) remind(ctx context.Context, m mux.Multiplexer, st queueState, prof Profile) error {
	prof.NudgeText = reminderText(st)
	if err := a.nudge(ctx, m, st.Session, prof); err != nil {
		return err
	}
	a.noteNudge(st.Session)
	return nil
}

func reminderText(st queueState) string {
	task := strings.TrimSpace(st.TaskFile)
	if task == "" {
		task = st.QueueFile
	}
	return fmt.Sprintf("Yes, go on and do all of the task in %s now. It is finished when %s exists.", task, st.Result)
}

func (a *Adapter) reminderWait() time.Duration {
	if a.ReminderAfter > 0 {
		return a.ReminderAfter
	}
	return reminderAfter
}
