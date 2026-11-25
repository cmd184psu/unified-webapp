package store

import (
	"context"
	"sort"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// candidateRow is one expected eligible home: the finish timestamp the query
// orders by and the stage id it returns.
type candidateRow struct {
	finished int64
	id       int64
}

// BenchmarkStageHomeCandidates measures the bounded DISK-02 candidate query on
// synthetic history. Every size builds a fresh temporary store outside the
// timed section, checks the exact ids for limit 32 and the full eligible count,
// and then times only the query.
func BenchmarkStageHomeCandidates(b *testing.B) {
	for _, size := range []int{1000, 25000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			benchCandidateQuery(b, size)
		})
	}
}

func benchCandidateQuery(b *testing.B, size int) {
	b.Helper()
	s := openCandidateStore(b)
	eligible := seedCandidateHistory(b, s, size)
	ctx := context.Background()

	// The expectation comes from the fixture's own bookkeeping, not from the
	// query: oldest finished first, then the lower stage id.
	want := make([]int64, len(eligible))
	sorted := append([]candidateRow(nil), eligible...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].finished != sorted[j].finished {
			return sorted[i].finished < sorted[j].finished
		}
		return sorted[i].id < sorted[j].id
	})
	for i, row := range sorted {
		want[i] = row.id
	}

	got, err := s.StageHomeCandidates(ctx, 32)
	if err != nil {
		b.Fatal(err)
	}
	if len(got) != 32 {
		b.Fatalf("limit 32 = %d ids, want 32", len(got))
	}
	for i := range want[:32] {
		if got[i] != want[i] {
			b.Fatalf("limit 32 id %d = %d, want %d (oldest first, then id)", i, got[i], want[i])
		}
	}
	all, err := s.StageHomeCandidates(ctx, size)
	if err != nil {
		b.Fatal(err)
	}
	if len(all) != len(want) {
		b.Fatalf("limit %d = %d candidates, want %d", size, len(all), len(want))
	}
	for i := range want {
		if all[i] != want[i] {
			b.Fatalf("candidate %d = %d, want %d", i, all[i], want[i])
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids, err := s.StageHomeCandidates(ctx, 32)
		if err != nil {
			b.Fatal(err)
		}
		if len(ids) != 32 {
			b.Fatalf("limit 32 = %d ids, want 32", len(ids))
		}
	}
}

// seedCandidateHistory fills a fresh store with size stages in three groups,
// one third each: done stages of closed attempts (eligible), done stages whose
// attempt is still open (excluded), and done stages whose attempt row does not
// exist (terminal, no valid home owner, excluded). Older rows are inserted
// later, so a candidate list in insert order is not the expected order.
func seedCandidateHistory(tb testing.TB, s *Store, size int) []candidateRow {
	tb.Helper()
	var effort int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM efforts WHERE project = 'p'`).Scan(&effort); err != nil {
		tb.Fatal(err)
	}
	if _, err := s.SaveQueue(ctx, "t", effort, []model.TaskDef{
		{Key: "seed", Phase: "P1", Title: "seed", Prompt: "do", Acceptance: []string{"ok"}},
	}); err != nil {
		tb.Fatal(err)
	}
	var queue int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM queues WHERE effort = ?`, effort).Scan(&queue); err != nil {
		tb.Fatal(err)
	}

	// The orphan rows reference an attempt id that was never inserted, so this
	// one connection turns foreign keys off for the bulk load, as
	// candidateMissingAttempt does. The pragma cannot run inside a transaction.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		tb.Fatal(err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		tb.Fatal(err)
	}
	defer tx.Rollback()

	insTask, err := tx.PrepareContext(ctx, `INSERT INTO tasks (queue, task_key, phase, title, prompt, acceptance_json, files_touched_json)
		VALUES (?, ?, 'P1', 'stage fixture', 'do', '[]', '[]')`)
	if err != nil {
		tb.Fatal(err)
	}
	defer insTask.Close()
	insAttempt, err := tx.PrepareContext(ctx, `INSERT INTO attempts (task, n, kind, outcome, started) VALUES (?, 1, 'normal', ?, 1000)`)
	if err != nil {
		tb.Fatal(err)
	}
	defer insAttempt.Close()
	insStage, err := tx.PrepareContext(ctx, `INSERT INTO stages (attempt, role, state, outcome, finished)
		VALUES (?, 'worker', 'done', 'pass', ?)`)
	if err != nil {
		tb.Fatal(err)
	}
	defer insStage.Close()

	eligible := make([]candidateRow, 0, size/3+1)
	for i := 0; i < size; i++ {
		finished := int64(30000 - i)
		switch i % 3 {
		case 0: // a closed attempt owns the home
			task, err := insTask.ExecContext(ctx, queue, "closed-"+strconv.Itoa(i))
			if err != nil {
				tb.Fatal(err)
			}
			taskID, _ := task.LastInsertId()
			att, err := insAttempt.ExecContext(ctx, taskID, "passed")
			if err != nil {
				tb.Fatal(err)
			}
			attemptID, _ := att.LastInsertId()
			st, err := insStage.ExecContext(ctx, attemptID, finished)
			if err != nil {
				tb.Fatal(err)
			}
			stageID, _ := st.LastInsertId()
			eligible = append(eligible, candidateRow{finished: finished, id: stageID})
		case 1: // the attempt is still open, so the home is in use
			task, err := insTask.ExecContext(ctx, queue, "open-"+strconv.Itoa(i))
			if err != nil {
				tb.Fatal(err)
			}
			taskID, _ := task.LastInsertId()
			att, err := insAttempt.ExecContext(ctx, taskID, "")
			if err != nil {
				tb.Fatal(err)
			}
			attemptID, _ := att.LastInsertId()
			if _, err := insStage.ExecContext(ctx, attemptID, finished); err != nil {
				tb.Fatal(err)
			}
		case 2: // no attempt row, so the owner is unknown
			if _, err := insStage.ExecContext(ctx, int64(1_000_000+i), finished); err != nil {
				tb.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		tb.Fatal(err)
	}
	return eligible
}
