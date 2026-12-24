package store

import (
	"testing"
	"time"
)

// A planner's short side job (wording an answer) says nothing about how long a plan takes, and a plan
// nothing about a side job.
func TestTypicalStageKeepsSideJobsApart(t *testing.T) {
	s, e, _ := queueFixture(t)
	runs := []struct {
		ref     string
		minutes int64
	}{{"", 8}, {"", 9}, {"", 10}, {"reword:1", 1}, {"reword:2", 1}, {"reword:3", 1}, {"reword:4", 1}}
	for _, r := range runs {
		st, err := s.CreateStage(ctx, StageSpec{Effort: e.ID, Role: "planner", Backend: "b", Model: "m", PromptRef: r.ref})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE stages SET state = 'done', outcome = 'pass', started = 1000, finished = ? WHERE id = ?`, 1000+r.minutes*60_000, st.ID); err != nil {
			t.Fatal(err)
		}
	}
	for ref, want := range map[string]time.Duration{"": 9 * time.Minute, "reword:9": time.Minute} {
		if got, err := s.TypicalStage(ctx, "planner", ref); err != nil || got != want {
			t.Errorf("TypicalStage(planner, %q) = %v, %v, want %v", ref, got, err, want)
		}
	}
}
