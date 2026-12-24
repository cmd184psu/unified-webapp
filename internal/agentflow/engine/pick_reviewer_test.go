package engine

import "testing"

// A group knows only the model that wrote most of it, not its backend, and the model of a seat has the name of
// its backend. The seat must still not review its own work, even when it is listed first.
func TestAGroupIsNotReviewedByTheSeatThatWroteIt(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	c.addBackend("seat", 4, false, false, "seat")
	c.candidates("global", "", "worker", "seat/seat")
	c.candidates("global", "", "reviewer", "seat/seat", "gpu/m2")
	c.work(3, goodWriters().write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("reviewer")
	if len(calls) == 0 || calls[0].Request.Model != "m2" {
		t.Errorf("the group was reviewed by %q, which wrote it", calls[0].Request.Model)
	}
}
