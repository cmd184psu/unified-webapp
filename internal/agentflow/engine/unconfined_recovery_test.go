package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestUnconfinedVerificationAuditAfterRestart(t *testing.T) {
	ctx := context.Background()
	h := newStageHarness(t)
	for _, tc := range []struct{ before, after string }{
		{"started", "interrupted"}, {"passed", "passed"},
	} {
		t.Run(tc.before, func(t *testing.T) {
			f := h.attemptStage("alpha", "verify")
			if err := h.st.StartStage(ctx, f.stage.ID, "job-from-previous-process"); err != nil {
				t.Fatal(err)
			}
			id := strconv.FormatInt(f.stage.ID, 10)
			started := unconfinedAudit{Attempt: f.attempt.ID, Profile: "fixture", Backend: "grok", Model: "grok-4.7", Result: "started"}
			if err := h.st.WithTx(ctx, func(tx *sql.Tx) error {
				if _, err := store.AppendEvent(tx, "system", "unconfined_verification.started", "unconfined_verification", id, started); err != nil {
					return err
				}
				if tc.before == "passed" {
					complete := started
					complete.Result = "passed"
					_, err := store.AppendEvent(tx, "system", "unconfined_verification.finished", "unconfined_verification", id, complete)
					return err
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := h.eng.reconcile(ctx, true); err != nil {
					t.Fatal(err)
				}
			}
			events, err := h.st.ListLatestEvents(ctx, "unconfined_verification", id, 5)
			if err != nil || len(events) != 2 || events[0].Action != "unconfined_verification.finished" {
				t.Fatalf("audit event sequence = %+v, %v", events, err)
			}
			var finished unconfinedAudit
			if err := json.Unmarshal([]byte(events[0].DetailJSON), &finished); err != nil {
				t.Fatal(err)
			}
			started.Result = tc.after
			if finished != started {
				t.Fatalf("finished audit = %+v; want %+v", finished, started)
			}
		})
	}
}
