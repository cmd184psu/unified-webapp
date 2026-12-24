package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A seat reads a prompt of limited length and can open files. Its rejected answer, which may be a long
// plan, is kept beside the stage and named, not quoted.
func TestSeatCorrectionNamesTheAnswerInsteadOfQuotingIt(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	rejected := "I have done all of it, every part of the task is in place and it should work now."
	seats.ch(c.openSeatStage().ID) <- rejected
	waitUntil(t, "the correction", func() bool { return seats.callCount() == 2 })

	second := seats.lastCall()
	text, err := os.ReadFile(second.PromptPath)
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(second.StageDir, previousReplyFile)
	if strings.Contains(string(text), rejected) || !strings.Contains(string(text), kept) || !strings.Contains(string(text), "could not be accepted") {
		t.Errorf("the correction should name %s and not quote the answer:\n%s", kept, text)
	}
	if b, err := os.ReadFile(kept); err != nil || string(b) != rejected {
		t.Errorf("kept answer = %q, %v", b, err)
	}
}
