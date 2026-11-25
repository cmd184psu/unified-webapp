package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestStageHomePruneEligibility(t *testing.T) {
	s := openCandidateStore(t)
	ids := candidateTasks(t, s)
	closedOld := candidateStage(t, s, ids["OLD"], true, "pass")
	tieLow := candidateStage(t, s, ids["TIELO"], true, "pass")
	tieHigh := candidateStage(t, s, ids["TIEHI"], true, "pass")
	effort := candidateEffortStage(t, s)
	queued := candidateStage(t, s, ids["QUEUED"], false, "")
	running := candidateRunning(t, s, ids["RUN"])
	review := candidateStage(t, s, ids["REV"], false, "pass")
	retry := candidateStage(t, s, ids["RET"], false, "infra:timeout")
	unfinished := candidateStage(t, s, ids["BARE"], true, "pass")
	missing := candidateMissingAttempt(t, s)

	// Timestamps are assigned here so the tie and the protected older row do
	// not depend on the wall clock. queued is older than every candidate.
	setFinished(t, s, closedOld, 1000)
	setFinished(t, s, effort, 2000)
	setFinished(t, s, tieLow, 3000)
	setFinished(t, s, tieHigh, 3000)
	setFinished(t, s, queued, 1)
	setFinished(t, s, unfinished, 0)

	ctx := context.Background()
	got, err := s.StageHomeCandidates(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	wantLimit := []int64{closedOld, effort}
	if len(got) != len(wantLimit) {
		t.Fatalf("limit 2 = %v, want %v", got, wantLimit)
	}
	for i := range wantLimit {
		if got[i] != wantLimit[i] {
			t.Fatalf("limit 2 = %v, want %v", got, wantLimit)
		}
	}

	all, err := s.StageHomeCandidates(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	wantAll := []int64{closedOld, effort, tieLow, tieHigh}
	if len(all) != len(wantAll) {
		t.Fatalf("candidates = %v, want %v", all, wantAll)
	}
	for i := range wantAll {
		if all[i] != wantAll[i] {
			t.Fatalf("candidates = %v, want %v (tie keeps the lower id first)", all, wantAll)
		}
	}
	if tieLow > tieHigh {
		t.Fatalf("fixture ids tieLow=%d tieHigh=%d; lower id must be created first", tieLow, tieHigh)
	}

	for _, id := range []int64{queued, running, review, retry, unfinished, missing} {
		for _, g := range all {
			if g == id {
				t.Fatalf("protected stage %d was a candidate: %v", id, all)
			}
		}
	}

	none, err := s.StageHomeCandidates(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("limit 0 = %v, want none", none)
	}
	// SQLite treats LIMIT -1 as unlimited, so a negative limit must not query.
	none, err = s.StageHomeCandidates(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("limit -1 = %v, want none", none)
	}
}

func openCandidateStore(t testing.TB) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEffort(ctx, "t", "p", "e", false); err != nil {
		t.Fatal(err)
	}
	return s
}

func candidateTasks(t *testing.T, s *Store) map[string]int64 {
	t.Helper()
	efs, err := s.ListEfforts(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	var defs []model.TaskDef
	for _, key := range []string{"OLD", "TIELO", "TIEHI", "QUEUED", "RUN", "REV", "RET", "BARE"} {
		defs = append(defs, model.TaskDef{Key: key, Phase: "P1", Title: key, Prompt: "do", Acceptance: []string{"ok"}})
	}
	if _, err := s.SaveQueue(ctx, "t", efs[0].ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.ListTasks(ctx, efs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, tk := range tasks {
		out[tk.Key] = tk.ID
	}
	return out
}

func candidateStage(t *testing.T, s *Store, task int64, closeAttempt bool, outcome string) int64 {
	t.Helper()
	a, err := s.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != "" {
		if err := s.FinishStage(ctx, st.ID, outcome, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if closeAttempt {
		if err := s.FinishAttempt(ctx, a.ID, model.OutcomePassed, "", "r"); err != nil {
			t.Fatal(err)
		}
	}
	return st.ID
}

func candidateRunning(t *testing.T, s *Store, task int64) int64 {
	t.Helper()
	a, err := s.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartStage(ctx, st.ID, "job"); err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func candidateEffortStage(t *testing.T, s *Store) int64 {
	t.Helper()
	efs, err := s.ListEfforts(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, StageSpec{Effort: efs[0].ID, Role: "planner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStage(ctx, st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func setFinished(t *testing.T, s *Store, id, finished int64) {
	t.Helper()
	if _, err := s.db.ExecContext(ctx, `UPDATE stages SET finished = ? WHERE id = ?`, finished, id); err != nil {
		t.Fatal(err)
	}
}

// candidateMissingAttempt inserts a done stage whose attempt id does not exist.
// The foreign key is off only for that insert, on one connection.
func candidateMissingAttempt(t *testing.T, s *Store) int64 {
	t.Helper()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	res, err := conn.ExecContext(ctx, `INSERT INTO stages (attempt, role, state, outcome, finished) VALUES (999999, 'worker', 'done', 'pass', 50)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
