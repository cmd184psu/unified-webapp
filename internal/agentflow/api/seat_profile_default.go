package api

import (
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// defaultQueueProfile is the working queue profile a new managed seat gets:
// a freebuff terminal session driven by a queue file under the seat's callsign.
func defaultQueueProfile(session, queueFile string) seat.Profile {
	return seat.Profile{
		TmuxSession: session,
		QueueFile:   queueFile,
		NudgeTexts: []string{
			"A new task for you is in {queue} (stage {stage}). Please read that file and do the task as written.",
			"Check {queue}: there is work for stage {stage} waiting. Do it as written there.",
			"Your next task is in the file {queue}, stage {stage}. Open it and carry it out.",
			"Task ready for stage {stage}: read {queue} and follow it.",
		},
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
