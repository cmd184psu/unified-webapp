package verify

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// The page sees which command ended how, with the end of a long output and nothing of its beginning.
func TestAPageSeesHowACommandOfACheckEnded(t *testing.T) {
	var page strings.Builder
	p := &progress{to: &page}
	p.ended(CommandResult{Argv: Argv{"go", "vet"}, Output: "fine\n"}, nil, 2*time.Second)
	p.ended(CommandResult{Argv: Argv{"go", "test"}, ExitCode: 1, Node: "box", Output: "first\n" + strings.Repeat("more\n", shownLines) + "FAIL"}, nil, time.Minute)
	p.ended(CommandResult{Argv: Argv{"slow"}, TimedOut: true}, nil, time.Hour)
	p.ended(CommandResult{Argv: Argv{"gone"}}, errors.New("not found"), 0)
	got := page.String()
	for _, want := range []string{"$ go vet\nfine\n→ passed, after 2s\n", "more\nFAIL\n→ failed with exit code 1 on box, after 1m0s\n", "$ slow\n", "stopped: it took too long", "gone\nit could not run, after 0s: not found"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in\n%s", want, got)
		}
	}
	if strings.Contains(got, "first") {
		t.Error("the beginning of a long output is shown")
	}
	(&progress{}).say("nobody listens")
}
