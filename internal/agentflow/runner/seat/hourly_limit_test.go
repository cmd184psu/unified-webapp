package seat

import "testing"

func TestAtHourlyLimit(t *testing.T) {
	a := &Adapter{NudgeHourlyMax: 2}
	a.noteNudge("s1")
	if a.AtHourlyLimit("s1") {
		t.Fatal("one of two messages used")
	}
	a.noteNudge("s1")
	if !a.AtHourlyLimit("s1") || a.AtHourlyLimit("s2") {
		t.Fatalf("s1 %v, s2 %v", a.AtHourlyLimit("s1"), a.AtHourlyLimit("s2"))
	}
	if (&Adapter{}).AtHourlyLimit("s1") {
		t.Fatal("no cap, never at it")
	}
}
