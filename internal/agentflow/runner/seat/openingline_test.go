package seat

import (
	"strings"
	"testing"
)

// The line that starts a job is picked at random, and never the one the seat or its home had last (H17).
func TestTheOpeningLineIsNeverTheLastOneOfTheSeatOrItsHome(t *testing.T) {
	a := &Adapter{}
	lines := []string{"Please look at", "Could you do", "Have a go at"}
	last := map[string]string{}
	seen := map[string]bool{}
	for i := range 60 {
		session := []string{"fb-1a", "fb-1b"}[i%2]
		text := a.queueNudge(Profile{QueueFile: "/q/x.md", NudgeTexts: lines, Home: "home-1"}, int64(i), session).NudgeText
		line, named := strings.CutSuffix(text, " /q/x.md")
		if !named {
			t.Fatalf("%q does not name the task file", text)
		}
		if line == last[session] || line == last["home"] {
			t.Fatalf("job %d: %q was the last line of the seat or its home", i, line)
		}
		last[session], last["home"] = line, line
		seen[line] = true
	}
	if len(seen) != len(lines) {
		t.Errorf("only %d of %d lines were ever used", len(seen), len(lines))
	}
}
