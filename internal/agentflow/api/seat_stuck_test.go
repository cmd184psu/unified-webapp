package api

import "testing"

func TestAStuckSeatSaysWhyAndKeepsItsTerminal(t *testing.T) {
	for halt, want := range map[string]string{
		"":                          "",
		"in use elsewhere":          "Its account is in use elsewhere",
		"Take over to move it here": "Its account is in use elsewhere",
		"Press ENTER to login":      "It is not signed in",
		"Something new":             "It stopped at: Something new",
	} {
		if got := stuckWord(halt); got != want {
			t.Errorf("%q: %q, want %q", halt, got, want)
		}
	}
	if !hasTerminal(ManagedSeat{State: "needs_attention", Halt: "in use elsewhere"}) || !hasTerminal(ManagedSeat{State: "resting, strike 2"}) || hasTerminal(ManagedSeat{State: "stopped"}) {
		t.Error("a seat with a terminal is shown as not running, or the other way round")
	}
}
