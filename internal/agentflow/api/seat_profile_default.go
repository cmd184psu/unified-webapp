package api

import (
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// defaultQueueProfile is the working queue profile a new managed seat gets:
// a freebuff terminal session driven by a queue file under the seat's callsign.
func defaultQueueProfile(session, queueFile string) seat.Profile {
	return seat.Profile{
		TmuxSession:  session,
		QueueFile:    queueFile,
		NudgeWait:    seat.Duration(60 * time.Second),
		BusyTexts:    []string{"working..."},
		HaltTexts:    []string{"in use elsewhere", "Take over to move it here", "Press ENTER to login"},
		ResetCommand: "/new",
		Idle:         seat.Duration(5 * time.Minute),
		ScreenTexts: map[seat.ScreenState][]string{
			seat.ScreenStateIdle:    {"Enter a coding task", "Type a message"},
			seat.ScreenStateWorking: {"working...", "thinking...", "generating...", "Add to the current task"},
		},
	}
}
