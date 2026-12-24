package store

import (
	"errors"
	"testing"
	"time"
)

func TestUnavailableStageAtomicAndIdempotent(t *testing.T) {
	s, effort, _ := queueFixture(t)
	st, err := s.CreateStage(ctx, StageSpec{Effort: effort.ID, Role: "planner", Backend: "builder-alias", Model: "opencode-go/muse"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	finish := func() error {
		return s.FinishUnavailableStage(ctx, st.ID, "infra:crash", "original diagnostic", nil, time.Minute, 5*time.Minute, now)
	}
	if _, err := s.DB().ExecContext(ctx, `CREATE TRIGGER reject_rest BEFORE INSERT ON model_rest BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err == nil {
		t.Fatal("cooldown write should fail")
	}
	if got, err := s.GetStage(ctx, st.ID); err != nil || got.State != st.State || got.Outcome != "" {
		t.Fatalf("stage changed after rollback: %+v, %v", got, err)
	}
	if _, err := s.DB().ExecContext(ctx, `DROP TRIGGER reject_rest`); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := finish(); !errors.Is(err, ErrConflict) {
		t.Fatalf("replay: %v", err)
	}
	rs, err := s.ModelRests(ctx)
	if err != nil || len(rs) != 1 || rs[0].Streak != 1 || rs[0].Until != now.Add(-time.Minute).UnixMilli() || rs[0].Backend != st.Backend || rs[0].Model != st.Model {
		t.Fatalf("rests after replay: %+v, %v", rs, err)
	}
	if got, err := s.GetStage(ctx, st.ID); err != nil || got.Outcome != "infra:crash" || got.RawOutput != "original diagnostic" {
		t.Fatalf("stage after commit: %+v, %v", got, err)
	}
}
