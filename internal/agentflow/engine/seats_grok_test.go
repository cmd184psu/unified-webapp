package engine

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Home 1 of Grok and Home 1 of Freebuff are two accounts: a Grok seat works on Grok, also while DeepSeek is used up.
func TestAGrokSeatWorksOnGrok(t *testing.T) {
	now := time.Now()
	v := limitView("home-1", "b-grok-home-1-a")
	v.homeUsedUp["home-1"] = []store.HomeUsedUp{limitRefusal("home-1", "DeepSeek", now.Add(time.Hour), now)}
	pk, reason := resolveSeatPick(v, limitCandidate("b-grok-home-1-a"), true)
	if reason != "" || pk.SeatModel != "Grok" || !store.IsApprovedSeatModel(pk.Model) || store.SeatModelFamily(pk.Model) != "grok" {
		t.Errorf("a Grok seat works on %+v (%s)", pk, reason)
	}
}
