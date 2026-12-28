package api

import "strings"

// Why a seat gets no work although its terminal is there. The Seats page shows it (UNIFIED-250).

// hasTerminal says whether a seat's terminal is there, also while it stands at a question or rests.
func hasTerminal(s ManagedSeat) bool {
	return s.State == "running" || s.Halt != "" || strings.HasPrefix(s.State, "resting")
}

// stuckWord puts the text that a seat stands at into plain words, empty for none.
func stuckWord(halt string) string {
	low := strings.ToLower(halt)
	switch {
	case halt == "":
		return ""
	case strings.HasPrefix(halt, programEnded):
		return "Its" + strings.TrimPrefix(halt, "its")
	case strings.Contains(low, "elsewhere"), strings.Contains(low, "take over"):
		return "Its account is in use elsewhere"
	case strings.Contains(low, "login"):
		return "It is not signed in"
	}
	return "It stopped at: " + halt
}
