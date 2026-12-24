package seat

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
)

// The check word closes the block, and only a finished result has to repeat it.
func TestEndMarker(t *testing.T) {
	req := seatReq(t, "worker")
	body, err := queueTask(req, "/tmp/result.json")
	if err != nil {
		t.Fatal(err)
	}
	word := checkWord(promptRound(req))
	if !strings.HasSuffix(body, "Check word: `"+word+"`\n") || strings.Count(body, word) != 1 {
		t.Fatalf("the check word must be on the last line only: %q", body)
	}
	done := seatkit.Report{Status: seatkit.StatusDone}
	if checkEndMarker(word, done) == nil {
		t.Fatal("a finished result without the word must be refused")
	}
	done.EndMarker = word
	if err := checkEndMarker(word, done); err != nil {
		t.Fatal(err)
	}
	if err := checkEndMarker(word, seatkit.Report{Status: seatkit.StatusBlocked}); err != nil {
		t.Fatal(err)
	}
	// A block written before check words has none to repeat.
	if err := checkEndMarker("", seatkit.Report{Status: seatkit.StatusDone}); err != nil {
		t.Fatal(err)
	}
}

// A result with no status field still carries the word, and it is not part of the role's answer.
func TestEndMarkerOfABareObject(t *testing.T) {
	rep, err := seatkit.ParseReport([]byte(`{"verdict":"pass","summary":"ok","end_marker":"cw-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if rep.EndMarker != "cw-1" || strings.Contains(string(rep.Output), "end_marker") {
		t.Fatalf("report = %+v, output %s", rep, rep.Output)
	}
}
