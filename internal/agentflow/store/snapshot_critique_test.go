package store

import "testing"

func TestCritiqueUsesTheReviewerCandidates(t *testing.T) {
	sn := Snapshot{Candidates: []Candidate{{Role: "reviewer", Scope: "global", Backend: "b", Model: "m"}}}
	got := sn.CandidatesFor("critique", "")
	if len(got) != 1 || got[0].Backend != "b" {
		t.Fatalf("critique candidates = %+v, want the reviewer's", got)
	}
}
