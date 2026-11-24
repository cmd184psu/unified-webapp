package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestStageHomePruneEligibility(t *testing.T) {
	ctx := context.Background()

	t.Run("rows", func(t *testing.T) {
		// Finished times are chosen so id order and finish order disagree.
		// Eligible homes are the closed attempts (9 at 100, 2 and 5 at 300)
		// and the effort stage (13 at 200).
		src := memHomes{
			stages: []model.Stage{
				{ID: 1, Attempt: 1, State: model.StageQueued, Finished: 1},
				{ID: 3, Attempt: 3, State: model.StageRunning, Finished: 1},
				{ID: 4, Attempt: 4, State: model.StageDone, Finished: 0},
				{ID: 6, Attempt: 6, State: "lost", Finished: 50},
				{ID: 7, Attempt: 7, State: model.StageDone, Finished: 40, Outcome: OutcomePass},
				{ID: 8, Attempt: 8, State: model.StageDone, Finished: 45, Outcome: OutcomeInfraTimeout},
				{ID: 10, Attempt: 10, State: model.StageDone, Finished: 60},
				{ID: 11, Attempt: 11, Effort: 11, State: model.StageDone, Finished: 70},
				{ID: 12, State: model.StageDone, Finished: 80},
				{ID: 9, Attempt: 9, State: model.StageDone, Finished: 100},
				{ID: 13, Effort: 13, State: model.StageDone, Finished: 200},
				{ID: 2, Attempt: 2, State: model.StageDone, Finished: 300},
				{ID: 5, Attempt: 5, State: model.StageDone, Finished: 300},
			},
			attempts: map[int64]model.Attempt{
				2: {ID: 2, Outcome: model.OutcomePassed},
				4: {ID: 4, Outcome: model.OutcomePassed},
				5: {ID: 5, Outcome: model.OutcomePassed},
				6: {ID: 6, Outcome: model.OutcomePassed},
				7: {ID: 7, Outcome: ""},
				8: {ID: 8, Outcome: ""},
				9: {ID: 9, Outcome: model.OutcomePassed},
			},
			missing: map[int64]bool{10: true},
		}
		got, err := StageHomeCandidates(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		want := []int64{9, 13, 2, 5}
		if len(got) != len(want) {
			t.Fatalf("candidates = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("candidates = %v, want %v", got, want)
			}
		}
	})

	t.Run("lookup error", func(t *testing.T) {
		src := memHomes{
			stages: []model.Stage{
				{ID: 1, Attempt: 1, State: model.StageDone, Finished: 10},
				{ID: 2, Attempt: 2, State: model.StageDone, Finished: 20},
			},
			attempts: map[int64]model.Attempt{
				1: {ID: 1, Outcome: model.OutcomePassed},
			},
			fail: map[int64]error{2: errors.New("attempt 2: database is locked")},
		}
		got, err := StageHomeCandidates(ctx, src)
		if err == nil {
			t.Fatal("lookup error returned candidates")
		}
		if len(got) != 0 {
			t.Fatalf("candidates = %v; a lookup error must protect the home", got)
		}
	})

	t.Run("store", func(t *testing.T) {
		st := openCandidateStore(t)
		ids := candidateTasks(t, st)
		closedOld := candidateStage(t, st, ids["OLD"], true, OutcomePass)
		time.Sleep(20 * time.Millisecond)
		effort := candidateEffortStage(t, st)
		time.Sleep(20 * time.Millisecond)
		closedNew := candidateStage(t, st, ids["NEW"], true, OutcomePass)
		live := candidateStage(t, st, ids["QUEUED"], false, "")
		running := candidateRunning(t, st, ids["RUN"])
		review := candidateStage(t, st, ids["REV"], false, OutcomePass)
		retry := candidateStage(t, st, ids["RET"], false, OutcomeInfraTimeout)

		got, err := StageHomeCandidates(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		old, err := st.GetStage(ctx, closedOld)
		if err != nil {
			t.Fatal(err)
		}
		mid, err := st.GetStage(ctx, effort)
		if err != nil {
			t.Fatal(err)
		}
		newer, err := st.GetStage(ctx, closedNew)
		if err != nil {
			t.Fatal(err)
		}
		if !(old.Finished < mid.Finished && mid.Finished < newer.Finished) {
			t.Fatalf("finish times old=%d effort=%d new=%d", old.Finished, mid.Finished, newer.Finished)
		}
		want := []int64{closedOld, effort, closedNew}
		if len(got) != len(want) {
			t.Fatalf("candidates = %v, want %v (live %d running %d review %d retry %d)", got, want, live, running, review, retry)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("candidates = %v, want %v", got, want)
			}
		}
		for _, id := range []int64{live, running, review, retry} {
			for _, g := range got {
				if g == id {
					t.Fatalf("protected stage %d was a candidate: %v", id, got)
				}
			}
		}
	})
}

// memHomes is a StageHomeSource of model rows, including states the table
// check does not allow.
type memHomes struct {
	stages   []model.Stage
	attempts map[int64]model.Attempt
	missing  map[int64]bool
	fail     map[int64]error
}

func (m memHomes) ListStages(context.Context) ([]model.Stage, error) { return m.stages, nil }

func (m memHomes) GetAttempt(_ context.Context, id int64) (model.Attempt, error) {
	if err := m.fail[id]; err != nil {
		return model.Attempt{}, err
	}
	if m.missing[id] {
		return model.Attempt{}, fmt.Errorf("attempt %d: %w", id, store.ErrNotFound)
	}
	a, ok := m.attempts[id]
	if !ok {
		return model.Attempt{}, fmt.Errorf("attempt %d: %w", id, store.ErrNotFound)
	}
	return a, nil
}

func openCandidateStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.CreateProject(ctx, "t", store.Project{Slug: "p", RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEffort(ctx, "t", "p", "e", false); err != nil {
		t.Fatal(err)
	}
	return s
}

func candidateTasks(t *testing.T, s *store.Store) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	efs, err := s.ListEfforts(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if len(efs) != 1 {
		t.Fatalf("efforts = %d", len(efs))
	}
	var defs []model.TaskDef
	for _, key := range []string{"OLD", "NEW", "QUEUED", "RUN", "REV", "RET"} {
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

// candidateStage finishes the stage. closeAttempt finishes the attempt too.
func candidateStage(t *testing.T, s *store.Store, task int64, closeAttempt bool, outcome string) int64 {
	t.Helper()
	ctx := context.Background()
	a, err := s.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m"})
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

func candidateRunning(t *testing.T, s *store.Store, task int64) int64 {
	t.Helper()
	ctx := context.Background()
	a, err := s.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartStage(ctx, st.ID, "job"); err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func candidateEffortStage(t *testing.T, s *store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	efs, err := s.ListEfforts(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStage(ctx, store.StageSpec{Effort: efs[0].ID, Role: "planner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStage(ctx, st.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	return st.ID
}
