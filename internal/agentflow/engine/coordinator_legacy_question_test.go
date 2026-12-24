package engine

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestLegacyCoordinatorQuestionAcknowledged(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	const legacy = "fs3-moods/23 T022 (needs_input), T024 (stuck) and T031 (needs_input), and fs3-yields/19 T030 and T032 (needs_attention), are halted. I couldn't read their attempt logs because the shell was denied. Should I look at them on the next check, or should the owner or coord-fs3 look first?"
	const sibling = "Should the owner approve the next effort?"
	recordRun := func() int64 {
		t.Helper()
		var id int64
		err := h.st.WithTx(ctx, func(tx *sql.Tx) error {
			var err error
			id, err = store.AppendEvent(tx, "coordinator:claude-sonnet-5-5", eventCoordinatorRun, coordinatorService, "", coordinatorRunEvent{Model: "claude-sonnet-5-5", Questions: []schema.CoordinatorQuestion{{Question: legacy}, {Question: sibling}}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	check := func(wantLegacy bool) {
		t.Helper()
		items, err := h.eng.Attention(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Kind == "coordinator_question" {
				if strings.Contains(it.Message, legacy) != wantLegacy || !strings.Contains(it.Message, sibling) {
					t.Fatalf("legacy visible = %t, want %t; sibling visible = %t", strings.Contains(it.Message, legacy), wantLegacy, strings.Contains(it.Message, sibling))
				}
				return
			}
		}
		t.Fatal("unanswered sibling disappeared")
	}
	run := recordRun()
	check(true)
	if err := h.st.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, "owner", "coordinator.question_ack", coordinatorService, fmt.Sprint(run), map[string]any{"run_event": run, "index": 0, "question": legacy})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check(false)
	recordRun()
	check(true)
}

func TestCoordinatorAttentionAfterServiceEventWindow(t *testing.T) {
	for _, withReceipt := range []bool{false, true} {
		t.Run(fmt.Sprintf("receipt=%t", withReceipt), func(t *testing.T) { reviewLatestAtWindow(t, withReceipt) })
	}
}
func reviewLatestAtWindow(t *testing.T, withReceipt bool) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	if err := h.st.WithTx(ctx, func(tx *sql.Tx) error {
		var existing int
		if err := tx.QueryRow("SELECT COUNT(*) FROM events WHERE subject_type='service'").Scan(&existing); err != nil {
			return err
		}
		for n := existing; n < coordinatorEventWindow-2; n++ {
			if _, err := store.AppendEvent(tx, "fixture", "unrelated", coordinatorService, "", nil); err != nil {
				return err
			}
		}
		body := coordinatorRunEvent{Model: "m", Questions: []schema.CoordinatorQuestion{{Question: "Same decision?"}}}
		old, err := store.AppendEvent(tx, "coordinator:m", eventCoordinatorRun, coordinatorService, "", body)
		if err != nil {
			return err
		}
		if withReceipt {
			if _, err = store.AppendEvent(tx, "fixture", eventCoordinatorQuestionAck, coordinatorService, fmt.Sprint(old), map[string]any{"run_event": old, "index": 0, "question": "Same decision?"}); err != nil {
				return err
			}
		}
		body.Model = "later"
		_, err = store.AppendEvent(tx, "coordinator:later", eventCoordinatorRun, coordinatorService, "", body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == "coordinator_question" && strings.Contains(it.Message, "(later) asked: Same decision?") {
			return
		}
	}
	t.Fatal("newer unanswered question absent after old run, exact receipt, later run crossed service-event window")
}

// A question from a run nobody answered for more than a day leaves the board;
// a question about an effort that no longer exists is already resolved.
func TestStaleCoordinatorQuestionLeavesTheBoard(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	err := h.st.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, "coordinator:claude-sonnet-5-5", eventCoordinatorRun, coordinatorService, "", coordinatorRunEvent{
			Model: "claude-sonnet-5-5", Questions: []schema.CoordinatorQuestion{{Question: "Should the owner look first?"}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	asked := func() bool {
		items, err := h.eng.Attention(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Kind == "coordinator_question" {
				return true
			}
		}
		return false
	}
	if !asked() {
		t.Fatal("a fresh question should be on the board")
	}
	now := h.eng.deps.Clock()
	h.eng.deps.Clock = func() time.Time { return now.Add(25 * time.Hour) }
	if asked() {
		t.Fatal("a question unanswered for more than a day should have left the board")
	}
}

func TestCoordinatorQuestionAboutAMissingEffortIsResolved(t *testing.T) {
	h := newHarness(t)
	h.start()
	if !h.eng.coordinatorQuestionResolved(context.Background(), schema.CoordinatorQuestion{Question: "q", Project: "gone", Effort: 999, Task: "T1"}) {
		t.Fatal("a question about an effort that does not exist is resolved")
	}
}
