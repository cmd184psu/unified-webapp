package seat

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestEachRestAfterInUseElsewhereIsTwiceAsLongUntilAJobIsDone(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	a := &Adapter{Store: st, Clock: func() time.Time { return now }}
	req := runner.Request{Model: "q", Backend: runner.Backend{Name: "fb"}}
	var got []time.Duration
	for i := 0; i < 6; i++ {
		got = append(got, a.restInUse(ctx, req, "s", "a@example.com").Sub(now))
	}
	want := []time.Duration{10 * time.Minute, 20 * time.Minute, 40 * time.Minute, 80 * time.Minute, 2 * time.Hour, 2 * time.Hour}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rests = %v, want %v", got, want)
		}
	}
	a.jobFinished(ctx, req)
	if d := a.restInUse(ctx, req, "s", "a@example.com").Sub(now); d != 10*time.Minute {
		t.Fatalf("the first rest after a finished job is %v, want 10m", d)
	}
}
