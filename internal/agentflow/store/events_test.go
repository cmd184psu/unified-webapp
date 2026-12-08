package store

import (
	"context"
	"database/sql"
	"testing"
)

func TestLatestReleaseEventIncludesVerifyingAndReviewing(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	appendEvent := func(action string) {
		t.Helper()
		err := s.WithTx(ctx, func(tx *sql.Tx) error {
			_, err := AppendEvent(tx, "engine", action, "effort", "1", nil)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	appendEvent("release.prepared")
	ev, err := s.LatestReleaseEvent(ctx, 1, "")
	if err != nil || ev.Action != "release.prepared" {
		t.Fatalf("got %v %v, want release.prepared", ev, err)
	}

	appendEvent("release.verifying")
	ev, err = s.LatestReleaseEvent(ctx, 1, "")
	if err != nil || ev.Action != "release.verifying" {
		t.Fatalf("got %v %v, want release.verifying", ev, err)
	}

	appendEvent("release.reviewing")
	ev, err = s.LatestReleaseEvent(ctx, 1, "")
	if err != nil || ev.Action != "release.reviewing" {
		t.Fatalf("got %v %v, want release.reviewing", ev, err)
	}

	// Non-release actions are excluded from the no-action filter.
	appendEvent("task.done")
	ev, err = s.LatestReleaseEvent(ctx, 1, "")
	if err != nil || ev.Action != "release.reviewing" {
		t.Fatalf("got %v %v, want release.reviewing (unchanged)", ev, err)
	}

	appendEvent("release.blocked")
	ev, err = s.LatestReleaseEvent(ctx, 1, "")
	if err != nil || ev.Action != "release.blocked" {
		t.Fatalf("got %v %v, want release.blocked", ev, err)
	}

	// Action-specific lookup still works for the new actions.
	appendEvent("release.merged")
	if ev, err := s.LatestReleaseEvent(ctx, 1, "release.verifying"); err != nil || ev.Action != "release.verifying" {
		t.Fatalf("verifying lookup = %v %v", ev, err)
	}
}
